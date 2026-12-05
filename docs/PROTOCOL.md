# Agent 通信协议

Panel 与 `viorka-agent` 之间采用 **HTTPS 引导与指标补传 + 主动出站 WSS 管理通道**。Wire Schema 的唯一权威定义位于 [`api/agent/v1/envelope.schema.json`](../api/agent/v1/envelope.schema.json)，固定引擎清单位于 [`api/agent/v1/engine-releases.json`](../api/agent/v1/engine-releases.json)，Telemetry v3 字段细节见 [`api/agent/v1/TELEMETRY_V3.md`](../api/agent/v1/TELEMETRY_V3.md)。

## 传输端点一览

注册、兼容注册、挑战与会话端点分别按来源 IP 限流，每条路由每个 IP 每分钟最多 600 次。指标上传使用独立的并发准入和节点配额，WSS 使用连接数和消息配额。指标上传和 WSS 均拒绝浏览器 `Origin` 头与 URL 查询串，指标上传另拒绝 Cookie。

| 端点 | 鉴权 | 用途 |
| --- | --- | --- |
| `POST /api/v1/agents/register` | 注册令牌 | 统一单节点 / 批量自动注册入口（请求体上限 3 MiB） |
| `POST /api/v1/agents/enroll` | 单节点令牌 | 兼容单节点预建注册入口（请求体上限 3 MiB） |
| `POST /api/v1/agents/challenge` | 节点 ID | 申请 1 分钟一次性签名挑战，并检查 Origin 迁移 |
| `POST /api/v1/agents/session` | Ed25519 签名 | 验签换取 15 分钟 Bearer 会话令牌 |
| `POST /api/v1/agents/metrics` | `Bearer` 会话令牌 | Telemetry v3 HTTP 批上报（上限 1 MiB，无须 WSS 在线） |
| `GET /api/v1/agents/ws` | `Bearer` 会话令牌 | 持久化管理通道 WSS（每 Panel 上限 1024 条并发连接） |

## 批量自动注册 REST 契约

`POST /api/v1/agents/register` 同时受理单节点一次性令牌与共享批量令牌：

1. 服务端先尝试按单节点预建令牌执行绑定（支持同令牌同公钥的丢响应幂等恢复）；若返回未授权，再匹配有效期内未撤销且有剩余配额的批量注册令牌。
2. 批量注册通过后，服务端在单事务内创建节点记录、绑定 Agent 上报的 Ed25519 公钥、扣减令牌使用次数并写入 `node_registrations`。
3. 请求体必填 `token`、`public_key`、`protocol_version`，可选 `name`、`hostname` 和最多 3 条已核对的托管引擎快照 `engines`（`EngineRecovery`）。OS、架构和 Agent 版本由后续 WSS 握手上报。
4. 批量令牌管理接口（仅管理员）：`POST/GET /api/v1/node-registration-tokens`、`GET .../{id}/secret`、`DELETE .../{id}`、`GET .../{id}/nodes`。

## Challenge-Response 短期会话与 Origin 迁移

1. Agent 向 `POST /api/v1/agents/challenge` 提交 `node_id`，响应包含有效期 1 分钟的挑战 `id`、待签名的 `message` 和 `expires_at`。该节点此前未消费的挑战自动作废。若请求携带的 `Viorka-Agent-Origin` 与 Panel 当前 HTTPS `public_origin` 不一致，响应附带 `migrate_to`。
2. Agent 使用本地 Ed25519 私钥签名响应中的 `message`。消息格式如下。

   ```text
   viorka-agent-session-v1
   <origin>
   <node_id>
   <challenge_id>
   <expires_at_rfc3339nano>
   ```

3. Agent 向 `POST /api/v1/agents/session` 提交 `challenge_id`（挑战响应中的 `id`）和标准 Base64 编码的 `signature`。Panel 验签并单次消费挑战，取代旧会话并签发有效期 **15 分钟**的 64 字符十六进制 Bearer 令牌，同时记录 `signed_origin`。
4. **Origin 迁移（`panel.origin.v1`）**：管理员在系统设置修改公开 Origin 后，Panel 检测 `signed_origin != system_settings.public_origin`，向在线 WSS 发送关闭码 `4002`（`OriginRefreshCloseCode`）。Agent 重连至新地址并在 `node.heartbeat` 上报 `applied_origin` 后，Panel 将节点 `origin_migration` 标记为 `confirmed`。

## WSS 帧规范、限流与生命周期

实现位于 `protocol/v1/decode.go` 与 `internal/gateway/gateway.go`：

- **Envelope 版本**：`1.0`，JSON 严格解码（拒绝未知字段、尾随内容与超过 16 层的嵌套）。
- **帧大小限制**：默认文本帧上限 **64 KiB**；仅当活跃连接存在正在执行的 `engine.recover` 任务且 `correlation_id` 匹配其 `task.result` 时，放宽至 **128 KiB**（`MaxEngineRecoveryReplyBytes`）。
- **并发与队列**：单 reader goroutine（入站缓冲 8 条，溢出即断开）+ 主循环单 writer（5 秒写超时）；入站限流 **120 条/分钟**（持有有效实时租约时的 `node.metrics.v3` 帧豁免该配额）。
- **握手与心跳**：连接建立后 10 秒内必须发送 `system.hello`；服务端校验版本与能力（最多 32 项）后回复 `system.hello_ack`（`heartbeat_seconds: 30`）。主循环每秒检测超时（对照 `system_settings.heartbeat_timeout_seconds`，默认 60 秒）。
- **优雅停机关闭码**：Agent 收到停止信号时发送关闭码 `4001`，Panel 标记节点离线但不触发节点异常离线告警。

### Wire 消息类型

消息类型、方向相关载荷和可选字段见 [Envelope Schema](../api/agent/v1/envelope.schema.json) 与 [wire 示例](../api/agent/v1/examples/)。任务接收回执与终态结果有独立含义，按节点、资源、任务和派发尝试关联。

## 能力协商清单

Panel 与 Agent 在 `system.hello` 中按精确能力字符串协商功能（未宣告的能力绝不下发对应任务）：

精确能力名见 [协议实现](../protocol/v1/) 和各域协议。以下说明字段结构之外的兼容和协商约束。

QUIC 入站分别协商 `engine.inbound.hysteria2.v1` 和 `engine.inbound.tuic.v1`。服务携带 `certificate_id`、SNI 和独立密码，TUIC v5 另带 UUID。本地证书按该标识读取节点预置的证书和私钥。

集中证书协议定义了能力 `engine.certificate.v1`、任务 `certificate.sync` 和 `certificate.inspect`。面板证书引用使用 `certificate_source=panel`、`certificate_version` 和叶子证书 DER 的 `certificate_sha256`。旧本地证书的下发省略这三个字段。Agent 宣告能力且 Panel 在 hello_ack 确认 `certificate_management` 后，才接受版本化证书任务。Panel 只向获授权的节点发送证书材料。同步按节点合并，并逐个校验运行中服务的本地 QUIC 握手。超时和快照恢复首先派发只读核对任务。

SS 入站使用独立能力 `engine.inbound.shadowsocks.v1`。仅 sing-box 和 Xray 接受 TCP SS 服务。命令携带服务级 `protocol=shadowsocks`、`method` 和 `password`，目标端口为 0，握手与 REALITY 字段为空。此前 VLESS 和 Realm 服务保留原有格式。

REALITY 握手检测协商 `engine.reality.probe.v1`。Panel 在 hello ACK 返回 `reality_probe=true` 后，可发送 `engine.reality_probe`，Agent 通过 `engine.reality_probe_result` 回传请求消息 ID 对应的结果。两端分别校验目标和数量上限，每个节点最多同时检测四个目标。检测只在当前连接内有效，不写入引擎任务或部署状态。

## 任务派发与协议同步

- 网关在 WSS 主循环每秒按优先级领取任务：**引擎操作优先**（包含延迟撤除、重注册核对、目标调和与单并发引擎任务，45 秒租约），其次领取节点任务（`node.inspect`、`traffic.calibrate`、`agent.update`、`engine.recover`，30 秒租约）。同一节点任意时刻最多执行 1 项活跃任务。
- 共享协议的生成与同步入口见[开发指南](DEVELOPMENT.md#生成与同步)。
