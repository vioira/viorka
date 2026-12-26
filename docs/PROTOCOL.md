# Agent 通信协议

Panel 与 `viorka-agent` 之间采用 HTTPS 引导。管理、遥测和补传均使用主动出站的 WSS 连接。Wire Schema 的唯一权威定义位于 [`api/agent/v1/envelope.schema.json`](../api/agent/v1/envelope.schema.json)，内置引擎清单位于 [`api/agent/v1/engine-releases.json`](../api/agent/v1/engine-releases.json)，Telemetry v3 字段细节见 [`api/agent/v1/TELEMETRY_V3.md`](../api/agent/v1/TELEMETRY_V3.md)。

## 传输端点一览

注册、兼容注册、挑战与会话端点分别按来源 IP 限流，每条路由每个 IP 每分钟最多 600 次。WSS 拒绝浏览器 `Origin` 头与 URL 查询串。遥测帧受独立接入额度约束。

| 端点 | 鉴权 | 用途 |
| --- | --- | --- |
| `POST /api/v1/agents/register` | 注册令牌 | 统一单节点 / 批量自动注册入口（请求体上限 3 MiB） |
| `POST /api/v1/agents/enroll` | 单节点令牌 | 兼容单节点预建注册入口（请求体上限 3 MiB） |
| `POST /api/v1/agents/challenge` | 节点 ID | 申请 1 分钟一次性签名挑战，并检查 Origin 迁移 |
| `POST /api/v1/agents/session` | Ed25519 签名 | 验签换取 15 分钟 Bearer 会话令牌 |
| `GET /api/v1/agents/ws` | `Bearer` 会话令牌 | 持久化管理通道 WSS（每 Panel 上限 1024 条并发连接） |

## 全局节点 User-Agent

管理员通过 `GET /api/v1/settings/agent-user-agent` 读取模式、阶段、修订和最近握手统计，`PUT` 需携带当前 `revision`。明文与 WAF 表达式仅经管理员专用的 `GET /api/v1/settings/agent-user-agent/secret` 按需获取。普通设置的 `agent_user_agent_required` 只提示安装器是否需要该请求头。

- `off` 默认不校验。首次配置进入 `observe`，记录成功认证的 WSS 使用情况，允许不匹配的请求继续认证。`enforce` 对上表所有端点要求单一且精确匹配的 UA。值为 1 到 192 个可打印 ASCII 字符，排除首尾空格、双引号与反斜杠。策略不满足时返回 HTTP 412，原有握手限流、签名、会话校验继续生效。
- `stable` 只允许当前值。`prepare` 进入 `prepared`，新增允许值但继续下发原值。`activate` 进入 `rotating`，交换两个值并下发新值。`rollback` 再次交换，`retire` 删除非当前值。`cancel` 只可取消尚未切换的准备操作。运维顺序见 [部署手册](DEPLOYMENT.md#节点-user-agent-与-cloudflare)。
- 完成 `system.hello_ack` 后，仅对声明 `panel.user_agent.v1` 的已认证节点发送 `panel.user_agent`，载荷为正整数 `revision` 和 `value`。关闭已启用的策略时下发显式空串，缺失字段不能清空。一个连接只允许一条待确认指令，30 秒未确认断开重试。
- Agent 先持久化，再以 `panel.user_agent_result` 返回同一修订和 `state`（`applied`、`failed` 或 `stale`），用 `correlation_id` 关联原消息，禁止回显值。值变化时 Agent 自动重连。节点统计以实际 WSS 握手为准，回执只说明本地保存情况。另按当前策略修订汇总通过初步限流和浏览器头检查的 HTTP 请求及 WSS 握手次数和 UA 不匹配次数，包含未认证请求。该计数仅保存在内存中，重启或修改策略后清零。

## 批量自动注册 REST 契约

`POST /api/v1/agents/register` 同时受理单节点一次性令牌与共享批量令牌：

1. 服务端先尝试按单节点预建令牌执行绑定。若返回未授权，再匹配有效期内未撤销的批量注册令牌。只有注册新身份时才要求剩余配额。
2. 批量注册通过后，服务端在单事务内创建节点、应用令牌关联的分组与标签、绑定 Agent 上报的 Ed25519 公钥、扣减令牌使用次数并写入 `node_registrations`。有效令牌与相同公钥重试时，保留节点当前分类且不重复计次。
3. 请求体必填 `token`、`public_key`、`protocol_version`，可选 `name`、`hostname` 和最多 3 条已核对的托管引擎快照 `engines`（`EngineRecovery`）。OS、架构和 Agent 版本由后续 WSS 握手上报。
4. 批量令牌管理接口（仅管理员）：`POST/GET /api/v1/node-registration-tokens`、`GET .../{id}/secret`、`DELETE .../{id}`、`GET .../{id}/nodes`。
5. 创建令牌时可传 `categories`，结构与单节点创建一致。使用当前目录的 `revision` 和 `items` 数组，每项提供 `kind` 及已有分类的 `id` 或新私有分类的 `name`。版本过期返回 `409 category_conflict`。创建和列表响应的 `category_ids` 指向当前分类目录。分类由 Panel 管理，Agent 请求无需传入。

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

实现位于 `internal/httpapi/agent_websocket.go`、`protocol/v1/decode.go` 与 `internal/gateway/gateway.go`。

- **请求边界**。Agent 引导与 WSS 请求均不得携带 `Origin`、`Cookie` 或查询串。握手使用无请求体的 GET，且只允许一个 `Authorization: Bearer <token>` 头。令牌为 64 位小写十六进制字符串。Panel 在访问会话存储前检查升级头及令牌格式。
- **握手准入**。每个 Panel 进程按来源 IP 每秒补充 10 次，最多积累 120 次。全局每秒补充 60 次，最多积累 600 次。单独记录最多 4096 个来源，更多来源共享 128 个散列桶。最多同时执行 64 次初次鉴权，初查与网关复核各有 5 秒超时。长连接不占初查名额。
- **重试**。握手超限返回 HTTP 429 及 `Retry-After: 1`，会话存储暂不可用时返回 503。两种情况均可退避重试。已建立连接的遥测帧不消耗握手额度。

- **Envelope 版本**：`1.0`，JSON 严格解码（拒绝未知字段、尾随内容与超过 16 层的嵌套）。
- **帧大小限制**：默认文本帧上限 **64 KiB**；仅当活跃连接存在正在执行的 `engine.recover` 任务且 `correlation_id` 匹配其 `task.result` 时，放宽至 **128 KiB**（`MaxEngineRecoveryReplyBytes`）。
- **并发与队列**：单 reader goroutine（入站缓冲 8 条，溢出即断开）+ 主循环单 writer（5 秒写超时）；入站限流 **120 条/分钟**（已激活会话的 `node.metrics.v3` 帧使用遥测入口配额）。
- **握手与心跳**：连接建立后 10 秒内必须发送 `system.hello`。服务端校验版本与能力（最多 48 项）后回复 `system.hello_ack`（`heartbeat_seconds: 30`）。主循环每秒检测超时（对照 `system_settings.heartbeat_timeout_seconds`，默认 60 秒）。
- **优雅停机关闭码**：Agent 收到停止信号时发送关闭码 `4001`。Panel 立即标记节点离线并开始计时，持续离线达到规则阈值后才触发告警。

### Wire 消息类型

| 方向 | 消息类型 | 用途 |
| --- | --- | --- |
| Agent → Panel | `system.hello` | 声明协议版本、节点元数据与能力列表 |
| Panel → Agent | `system.hello_ack` | 确认心跳周期、Origin 迁移状态、资产版本与已知 CPU 核数 |
| Agent → Panel | `node.heartbeat`、`node.inventory` | 心跳保活（含 `applied_origin`）与主机资产/地址/CPU 核数上报 |
| Panel → Agent | `task.dispatch`、`engine.endpoints` | 下发类型化任务与已发布公网端点备份 |
| Agent → Panel | `task.ack`、`task.result` | 任务接收回执与终态结果（按 `node_id`/`resource_id`/`task_id`/`attempt` 校验） |
| 双向（Telemetry v3） | `node.telemetry.ready`、`node.telemetry.activated`、`node.settings.v3`、`node.settings.v3_result`、`node.metrics.v3`、`node.metrics.receipt`、`node.metrics.demand`、`node.metrics.demand_result` | 监控激活、配置下发与确认、WSS 批次上报、收据与实时需求租约 |

## 能力协商清单

Panel 与 Agent 在 `system.hello` 中按精确能力字符串协商功能（未宣告的能力绝不下发对应任务）：

| 能力字符串 | 作用 |
| --- | --- |
| `node.inspect`、`node.inventory.v1`、`node.cpu_cores.v1` | 只读节点巡检、主机资产与 CPU 核数上报 |
| `node.telemetry.v3`、`node.telemetry.activation.v1` | Telemetry v3 监控协议与显式激活确认 |
| `node.uptime.slow.v1` | 经慢速通道上报主机运行时长 |
| `node.resources.v1` | Linux 完整采样组上报可见 cgroup v2 额度、归属和 Agent RSS |
| `node.tcp_probe.v2`、`node.tcp_probe.settings.v2` | TCP 线路探测与探测目标/名称下发 |
| `node.tcp_probe.status.v1` | 在配置应用回执中报告[实际探测目标来源](../api/agent/v1/TELEMETRY_V3.md#实际探测目标来源)与数量 |
| `node.tcp_probe.concurrency.v1` | 按模式下发[探测并发上限](../api/agent/v1/TELEMETRY_V3.md#探测并发上限)。普通模式默认 8，低资源模式默认 2，均为 1 至 30。旧 Agent 不接收新增字段。 |
| `node.traffic.v1`、`node.traffic.daily.v1`、`node.traffic.daily.reconcile.v1` | 月流量账本/校准、日流量持久化确认和回退对账 |
| `node.diagnostics.v1` | Panel 在 `system.hello_ack` 确认 `diagnostics`，遥测激活后可通过 `node.heartbeat.diagnostics` 报告受限运行快照 |
| `node.traffic.calibration.errors.v1` | `system.hello_ack.calibration_errors` 确认后，校准回执可区分账本不可用、周期变化和次数耗尽。旧会话沿用原通用拒绝码 |
| `engine.download.proxy.v1` | 引擎安装、升级的 `release_proxy` 为可选 HTTPS 下载前缀，随任务固定，仅用于安装包 |
| `engine.manage.v9` | `sing-box` / `Xray` / `Realm` 托管引擎全生命周期、选版安装、同大版本升级与实际安装修订核对 |
| `engine.profile.sing-box.v1`、`engine.profile.xray.v1`、`engine.profile.realm.v1` | 当前握手声明的单引擎限制，最多一项。仍须协商管理能力。无标签的旧版按已有能力处理 |
| `engine.recovery.v1` | `engine.recover` 托管引擎配置快照读取 |
| `engine.endpoints.v1` | 下发已发布公网端点元数据到节点 |
| `engine.service.activity.v1` | 完整遥测中的托管服务连接和可用的监听器字节读数 |
| `engine.service.meter.v1` | Linux 独享代理服务即时计量和心跳诊断，由 `system.hello_ack.service_meter` 确认 |
| `engine.outbound.shadowsocks.v1` | `sing-box` Shadowsocks 共享出口支持 |
| `engine.outbound.ip_mode.v1` | sing-box 和 Xray 按引擎配置本机出站地址族 |
| `engine.user.xray.v1` | Xray 的 VLESS 个人身份增删与只读核对，协商后完整样本可附用户级上下行累计值 |
| `engine.user.singbox.v1` | sing-box 的共享授权批次、计量读数及尾量确认 |
| `engine.singbox.admission.v1` | sing-box 用户暂停、恢复以及按原策略版本只读核对 |
| `engine.relay.admission.v1` | Linux 托管 Realm 的逐监听准入。目标可携带 `admission_blocked`，仅调整准入时使用 `relay_admission_only` |
| `engine.relay.probe.v1` | Realm TCP 规则的本机监听与上游拨号探测 |
| `engine.relay.udp.v1` | Realm 规则使用 `protocol=udp` 转发 Hysteria2 和 TUIC 流量 |
| `agent.update.v1` | Linux `amd64`/`arm64` 签名自更新 |
| `agent.update.delivery.v1` | 监管程序支持节点下载代理与结构化终态。派发时附 `update_delivery.proxy`（空字符串为直连），失败结果可附 `update_diagnostic`（阶段、原因码和可选 HTTP 状态码）。 |
| `panel.origin.v1` | Panel 公开 Origin 无损迁移 |
| `panel.user_agent.v1` | 保存 Panel 专用的全局 User-Agent 并在值变化后重连 |

只有 sing-box 和 Xray 的 `engine.apply` 任务可携带 `outbound_ip_mode`，取值为 `ipv4_only` 或 `dual_stack`，缺省为双栈。Panel 仅在协商后下发 `ipv4_only`，双栈命令省略该字段以兼容旧 Agent。草稿保存接口在省略此字段时保留已有模式，显式传 `dual_stack` 可移除 IPv4 限制。完整能力集可能超过旧 Panel 的 40 项上限，须先升级 Panel。

QUIC 入站分别协商 `engine.inbound.hysteria2.v1` 和 `engine.inbound.tuic.v1`。两种入站都要求 `engine.certificate.v1`。服务携带面板证书的 `certificate_id`、实际 SNI 和独立密码，TUIC v5 另带 UUID。

集中证书协议定义了能力 `engine.certificate.v1`、任务 `certificate.sync` 和 `certificate.inspect`。面板证书引用必须携带 `certificate_source=panel`、`certificate_version` 和叶子证书 DER 的 `certificate_sha256`。缺少任一字段或使用其他证书来源的 QUIC 服务均无法通过校验。Agent 宣告能力且 Panel 在 hello_ack 确认 `certificate_management` 后，才接受版本化证书任务。Panel 只向获授权的节点发送证书材料。同步按节点合并，并逐个校验运行中服务的本地 QUIC 握手。超时和快照恢复首先派发只读核对任务。

SOCKS5 与 HTTP 明文代理分别使用 `engine.inbound.socks5.v1` 和 `engine.inbound.http.v1`。sing-box 和 Xray 的服务命令使用 `protocol=socks5` 或 `protocol=http`，携带服务独立的 `username` 和 `password`，监听 TCP 端口。仅向已协商对应能力的 Agent 下发。

共享 Xray 入站在基础配置中携带 `shared_users=true`。日常开户使用 `engine.user.change`，绑定节点、引擎、已发布修订、服务、授权 ID 与授权版本。`ensure` 携带个人 UUID，`revoke` 撤销单个身份，`inspect` 核对节点账本与运行状态。回执的 `persistence_pending` 表示两者仍需调和。恢复所用 `engine.user.list` 按节点账本代次和游标分页，每页最多 64 个身份；返回服务、授权 ID、版本和状态。个人 UUID 仅通过任务下发和获准的订阅配置交付。

sing-box 的 `engine.singbox.users` 批次绑定基础配置修订。`sync` 最多携带 96 项授权变更，批次 JSON 上限为 56 KiB，每项携带授权意图版本和凭据版本。`inspect` 携带批次 ID，核对已运行的配置，也可根据节点已落盘的撤销围栏完成中断的安全切换。结果确认已生效授权和实际计量基线，或列出安全回滚确认的撤销。活动读数随 Telemetry v3 携带意图版本、凭据版本、引擎修订及计数器代次。`collect` 获取冻结的退役计数器读数，Panel 在用量事务提交后用 `settle` 确认精确读数，Agent 据此清理对象。

`engine.singbox.admission` 是内部白名单任务，不能经通用引擎操作接口提交。命令绑定当前引擎修订、版本、运行意图和递增的 `sequence`。`blocks` 为完整拒绝列表，必须显式传入，空数组表示解除全部限制。独享项携带服务 ID 和分配摘要，共享项携带授权 ID、授权版本和凭据版本。每项带原因，每份策略最多 32 个独享入口和 256 个共享授权，策略与结果分别限制在 56 KiB。地址、端口、套接字和标记均由节点本地解析。

`inspect=true` 仅查询同一策略，摘要按省略查询标志的结构计算。ACK 仅表示接收。结果的节点、资源、任务、尝试、修订、序号和摘要必须匹配。`applied` 携带变更边界计数，`cleanup_pending` 表示已拦截但存量清理尚未完成，`meter_pending` 表示已拦截但缺少边界读数。`absent`、`drift`、`unprotected` 仅供核对，不结算流量。`drift` 可报告较新的 `observed_sequence`，Panel 以更高版本重新调和。`unprotected` 要求节点确实读到已尝试安装的拦截缺失。新策略经事务提交后派发，结果未知时先查询原版本。

SS 入站使用独立能力 `engine.inbound.shadowsocks.v1`。仅 sing-box 和 Xray 接受 TCP SS 服务。命令携带服务级 `protocol=shadowsocks`、`method` 和 `password`，目标端口为 0，握手与 REALITY 字段为空。此前 VLESS 和 Realm 服务保留原有格式。

REALITY 握手检测协商 `engine.reality.probe.v1`。Panel 在 hello ACK 返回 `reality_probe=true` 后，可发送 `engine.reality_probe`，Agent 通过 `engine.reality_probe_result` 回传请求消息 ID 对应的结果。两端分别校验目标和数量上限，每个节点最多同时检测四个目标。检测只在当前连接内有效，不写入引擎任务或部署状态。

独享服务计量需要 Linux 托管引擎、服务观测和 WSS 遥测。协商并激活后，`node.heartbeat.service_meter` 报告最近的读取状态，取值为 `ready`、`permission_denied`、`unsupported`、`table_error` 或 `waiting`。心跳不提供计费基线。未协商的会话不发送新字段或新消息。

Panel 通过 [engine.service_meter](../api/agent/v1/examples/engine.service_meter.json) 请求当前节点的 1 至 96 个不同入口。Agent 按本机应用记录核对引擎、服务和修订，只读获取双向合计，按原顺序返回 [engine.service_meter_result](../api/agent/v1/examples/engine.service_meter_result.json)。响应的 `correlation_id` 对应请求的 `message_id`。仅 `ready` 可带样本，每项必须显式携带 `bytes` 和 `counter_epoch`。修订或目标不匹配返回 `revision_mismatch`，繁忙时返回 `busy`。不接受部分成功、缺字段补零或跨会话回包。

每个会话同时处理一个请求，每分钟最多派发 30 次。Agent 读取超时 2 秒，Panel 单节点最多等待 4 秒，单次编辑最多并发读取 4 个节点，总采样超时 5 秒。采样时间允许相对请求和接收时刻各 2 秒偏差，提交前还须在本账期、距当前不超过 8 秒。即时采样不派发引擎任务，也不重置计数器。

### Hysteria2 网站伪装和流量混淆

`engine.inbound.hysteria2.options.v1` 依赖 Hysteria2 与面板证书能力。Panel 按节点和实际派发会话校验。旧配置省略全部新增字段，无须该能力。只有 `protocol=hysteria2` 的服务可携带这些字段。

- `masquerade=static` 可携带纯文本 `masquerade_title`（80 字符以内）及 `masquerade_body`（400 字符以内）。
- `masquerade=proxy` 只携带 `masquerade_url`，须为公网 HTTPS 域名的根地址，端口为 443。Agent 在预检中复核解析结果。
- `obfs=salamander` 和 `obfs_password` 必须成对下发。混淆密码由 Panel 随机生成，使用 64 位小写十六进制字符串。草稿和公开快照只保存 `obfs`。加密目标与已认证的恢复消息保存完整设置。
- 客户端端口跳跃与上述设置独立。未认证的普通 HTTP/3 客户端无法直接使用开启混淆的服务。

### Hysteria2 跳跃能力

在 Hysteria2 和面板证书能力之上，`engine.inbound.hysteria2.port_hopping.v1` 允许 `engine.apply` 的 Hysteria2 服务带可选的 `hopping_ports`。这里使用节点本地 UDP 范围。启用、替换或移除范围时均核对节点及当前会话能力，缺少能力时不派发。引擎命令不带客户端跳跃间隔。

`engine.endpoints` 的对应公网端点可同时携带公网 `hopping_ports` 和秒数 `hop_interval`，用于恢复。原有 `port` 仍是公网主端口。恢复时校验命令摘要、公网映射和端口冲突，不能从内网端口推断 NAT 的公网范围。

## 任务派发与协议同步

- 网关在 WSS 主循环每秒按优先级领取任务：**引擎操作优先**（包含延迟撤除、重注册核对、目标调和与单并发引擎任务，45 秒租约），其次领取节点任务（`node.inspect`、`traffic.calibrate`、`agent.update`、`engine.recover`，30 秒租约）。同一节点任意时刻最多执行 1 项活跃任务。
- 修改 `api/agent/v1/envelope.schema.json` 或 `engine-releases.json` 后，须运行 `python3 scripts/generate_protocol.py` 更新 `protocol/v1/models.gen.go`，并使用 `python3 scripts/check_protocol.py` 及 `python3 scripts/sync_engine_protocol.py` 校验与同步至 `viorka-agent`。
