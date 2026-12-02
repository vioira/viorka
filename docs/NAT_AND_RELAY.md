# NAT 与托管中转

本文件说明 Viorka 对 NAT 节点地址/端口映射的数据建模，以及基于 Realm 的**单跳托管中转线路**与双层探测机制。实现位于 `internal/proxy/relay.go`、`internal/storage/relay_*.go`、`internal/httpapi/relay_routes.go` 与 `internal/relayprobe/tcp.go`。

## NAT 节点与端口分配模型

NAT VPS 通常同时具备共享公网 IP、服务商分配的有限公私端口映射与受限 UDP。Viorka 通过以下数据表表达节点网络能力，而非仅依赖 `nodes.kind`（`vps` / `nat`）：

- `node_addresses` / `node_public_addresses`：记录节点上报的公网/内网 IPv4、IPv6 与域名。
- `port_allocations`：记录 `(public_host, public_port) -> (private_host, private_port)` 的 `tcp`/`udp` 映射、归属（`provider` / `node` / `manual`）与状态（`assigned` / `active` / `inactive`）。
- **当前范围说明**：`port_allocations` 当前**尚未提供独立 REST CRUD 接口**，主要用于托管中转发布时核对同一传输协议的服务商端口映射与公网探测目标授权；服务商公网映射视为只读，Agent 不修改云商端口转发；前端 `/topology` 拓扑编排页尚未接入。

## 托管 Realm 单跳线路

入口节点的托管 Realm 实例可将流量转发到 sing-box 或 Xray 上已发布、运行且可导出的落地服务。每条线路根据落地协议选择传输方式。

| 落地协议 | Realm 转发 | 公网可达性检查 |
| --- | --- | --- |
| VLESS REALITY、Shadowsocks、SOCKS5、HTTP | TCP | TCP 建连 |
| Hysteria2、TUIC v5 | UDP，入口 Agent 须支持 `engine.relay.udp.v1` | Panel 从独立网络验证 QUIC 版本协商响应 |

- **不支持多跳中转**：落地校验明确拒绝 `realm` 引擎，且禁止入口引擎与落地引擎为同一实例。
- **规则保护**：托管中转写入 Realm 的转发规则受 `protectRelayRules` 保护，禁止通过普通 Realm 草稿接口直接修改或删除。
- **权限分离**：分别校验操作人对入口节点的 `can_manage` 权限与对落地节点的 `can_export` 权限；入口管理员即使后续失去落地导出权，仍可停用并撤除已有规则。

### 生命周期与订阅联动

管理路由位于 `/api/v1/relays`（配合 `GET /api/v1/relay-entries`、`GET /api/v1/relay-landings`）：

1. **保存草稿**。通过 `POST /api/v1/relays` 创建，通过 `PUT /api/v1/relays/{id}` 更新。保存时校验入口、落地、监听与公网端口冲突（含 `relay_public_bindings` 与跨引擎公网端点查重，PostgreSQL 下辅以 Advisory Lock）及 `port_allocations` 映射。
2. **发布（`POST /api/v1/relays/{id}/publish`，返回 `202`）**：请求须携带草稿版本、幂等键与详情返回的 `publish_base`（经 `review` 传回），提交 Realm `engine.apply` 任务并登记待检公网端点。
3. **停用与删除（`withdraw` / `DELETE`）**：停用排入延迟或即时撤除任务；已发布线路须待节点确认撤除后方可删除。

| 线路状态变化 | 订阅下次拉取行为 |
| --- | --- |
| 新建草稿或仅修改草稿 | 新线路不可选；已有线路继续输出上次确认的发布版本 |
| 发布新修订 | 暂停该线路分发，直到 Realm 确认运行且对应传输协议的公网探测通过 |
| 已确认运行且公网探测通过 | 输出入口公网地址和端口，保留落地协议、凭据以及该协议使用的 TLS 或 REALITY 参数 |
| 入口单次周期拨号超时或管理连接离线 | 若配置指纹仍匹配，保留已确认版本并标记观测状态（公网记录超 24 小时标记过期） |
| 发起公网重测 / 停用 / 落地变更 / 探测失败 | 立即从订阅输出中排除，直至新检测通过或问题解除 |
| 同端口切换落地但发布失败 | 仅当入口确认保留或回滚至旧配置，且映射、监听、规则、落地指纹与旧验证全部一致时恢复旧版输出 |
| 备份恢复 | 隔离并吊销旧订阅，待入口与落地完成恢复核对并取得恢复后的新公网探测成功结果后恢复资格 |

## 双层探测机制

### 1. TCP 线路的入口节点内部探测（`engine.relay.probe.v1`）

- 手动触发：`POST /api/v1/relays/{id}/probe`（返回 `202`，同线路冷却 60 秒）。
- 定时触发：后台每分钟执行 `ScheduleRelayProbes`，至多选取 8 条距离上次探测或发布超过 30 分钟的线路。
- 网关派发携带 `relay_probe` 的 `engine.inspect` 任务至入口节点（不创建新配置修订）；Agent 对照本机托管配置分别回报 `listen`（`passed|timeout|refused|unreachable`）与上游 `dial`（`passed|dns|timeout|refused|unreachable`）。

### 2. Panel 侧公网探测（`internal/relayprobe`）

- 后台 `RunRelayPublicProbes` 每秒扫描 `relay_public_probes`（30 秒持久租约，进程中断后自动重新领取），仅在对应 Realm 成功应用并运行时执行；也可通过 `POST /api/v1/relays/{id}/public-probe` 手动重测。
- **目标防 SSRF 授权**：公网端点须存在 `relay_public_bindings` 记录，且满足：
  - `port_allocations` 存在与线路传输协议匹配的公私端口映射；或
  - VPS 节点直连同端口，或由管理员在发布时显式授权探测节点上报公网 IP 上的指定端口（既有分配记录优先）。
- 部署配置（`VIORKA_RELAY_PROBE_SOURCE`、`VIORKA_RELAY_PROBE_AUTH_FILE`）详见 [中转线路公网探测点](DEPLOYMENT.md#中转线路公网探测点)。

## 验收与回退

- 生产上线或版本验收时，应在真实 VPS / NAT 节点核对入口监听、上游拨号、外网公网探测与对应协议的客户端实际连接，覆盖正常发布、错误映射、落地拒绝、同端口切换回滚与离线撤除场景。
- 数据库回退应使用发布前的一致性备份，重启恢复后按 [客户端订阅](SUBSCRIPTIONS.md#从备份恢复) 完成入口与落地核对并等待自动重测通过。
