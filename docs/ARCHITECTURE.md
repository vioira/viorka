# 架构总览

Viorka 由两个独立仓库协作构成：本仓库 `viorka` 实现控制平面（Panel 后端与 Web 控制台），独立仓库 `viorka-agent` 实现节点执行平面。

## 系统拓扑与边界

```text
Browser (React SPA)
   │  HTTPS: REST (/api/v1/*) + Browser WS (/api/v1/ws) + Public SSE (/api/v1/status/events)
   ▼
Viorka Panel (单 Go 进程)
   ├── internal/httpapi       REST / OpenAPI / CORS / CSRF / SSE / Browser WS
   ├── internal/gateway       Agent WSS 网关 (/api/v1/agents/ws) + 能力协商 + 任务派发
   ├── internal/monitoring    Telemetry v3 接入 + 实时缓存 + 30s 聚合桶 + 历史落盘
   ├── internal/proxy         引擎/服务/预设/出口/分流/中转模型与 Geo 目录
   ├── internal/subscription  Mihomo / sing-box / Loon 订阅渲染与 Goja 模板引擎
   ├── internal/alerts        告警规则评估 + 模板 + Telegram/Bark 持久投递
   ├── internal/agentupdate   GitHub Release 轮询 + Agent 自动更新调度
   ├── internal/relayprobe    中转公网 TCP 探测（本机或 HTTPS CONNECT 代理）
   └── internal/storage       SQLite (WAL) / PostgreSQL 16+ 统一持久层 + AES-GCM 加密
   ▲
   │  主动出站 HTTPS (注册 / Challenge / Session / Telemetry POST) + WSS (管理通道)
   │
viorka-agent (节点守护进程)
   └── 受控生命周期管理: sing-box / Xray / Realm (数据平面独立运行)
```

核心架构约束：

1. **双仓库与单进程单体**：`viorka` 与 `viorka-agent` 独立构建与发布，不共享内部 Go package，仅通过 `api/agent/v1/` 契约交互。Panel 运行为单个 Go 进程，不依赖 Redis、NATS 或分布式锁。
2. **控制面与数据面解耦**：代理业务流量由节点上的 `sing-box`、`Xray`、`Realm` 进程直接转发，不经过 Panel。Panel 失联、重启或 Agent 停止/卸载均不中断已运行的代理进程。
3. **声明式期望状态与幂等任务**：配置变更先在草稿中校验，发布后形成加密目标（`engine_targets`）与不可变修订（`config_revisions`），由持久任务至少一次投递至 Agent；Observed 状态仅按匹配节点、资源、任务、尝试次数与修订号的可信回报推进。
4. **严格最小权限与无通用 Shell**：Agent 仅执行白名单类型化任务，不接受命令字符串或脚本；发现第三方代理服务时只读报告，绝不停止或接管。

## 后端模块职责

| 包路径 | 当前真实职责 |
| --- | --- |
| `cmd/server`、`internal/app` | 启动配置加载、存储与待执行恢复应用、管理员初始化、后台任务调度与优雅关闭 |
| `cmd/openapi` | 离线导出与校验 `api/openapi/openapi.yaml` |
| `internal/platform/config` | `.env` 与环境变量集中解析、TLS/Origin/代理 CIDR 校验 |
| `internal/platform/geoip` | MaxMind City 本地解析与节点专用 `ipinfo.io` 在线兜底 |
| `internal/platform/exchange` | Frankfurter USD 汇率日缓存（用于公开状态页外币估值折算） |
| `internal/httpapi` | REST 路由、Huma OpenAPI 3.1 元数据注册、严格 JSON 解码、鉴权/CSRF/限流、SSE 与 `/api/v1/ws` 浏览器多路复用 |
| `internal/auth` | bcrypt 密码与 Cookie 会话、邀请、WebAuthn Passkey、登录 IP 历史、Agent 单节点/批量注册与 Challenge-Response 会话 |
| `internal/inventory` | 节点资产模型、地区解析工作循环、租期与费用模型、公开状态页聚合与节点分类 |
| `internal/gateway` | Agent WSS 连接池（上限 1024）、帧与速率限制、能力协商、Origin 迁移、任务派发与实时采样需求协调 |
| `internal/monitoring` | Telemetry v3 HTTP/WSS 共享接入、速率令牌桶、运行代次去重、实时缓存、30s 聚合桶与 7–14 天分区落盘 |
| `internal/proxy`、`internal/proxy/geo` | 引擎/服务/端口冲突校验、VLESS 和 Shadowsocks 协议预设、共享出口、`sing-box` 分流规则、中转模型与内嵌 GeoIP/GeoSite 目录 |
| `internal/subscription` | Mihomo/sing-box/Loon 渲染、UA 应用规则、模板变量/正则/Goja JS 沙箱、预览/脱敏对比与版本历史 |
| `internal/alerts` | 规则配置、内存滚动窗口评估、三阶段模板渲染与 Telegram/Bark 投递客户端 |
| `internal/agentupdate` | 定时轮询 `vioira/viorka-agent` GitHub Release 并为启用自动更新的节点排入 `agent.update` |
| `internal/relayprobe` | 中转线路公网 TCP 可达性探测（支持 Panel 直连与外网 HTTPS CONNECT 代理） |
| `internal/scheduler` | 通用只读任务服务（`POST /api/v1/nodes/{id}/tasks` 仅允许 `node.inspect`） |
| `internal/settings` | 系统设置、AES-256-GCM 加密备份、S3 远端副本、定时清理与重启恢复编排 |
| `internal/audit` | 审计读取接口、来源 IP 上下文传递与 63 项操作中文标签 |
| `internal/realtime` | 进程内变更通知 Hub（按订阅过滤与合并，非持久化） |
| `internal/storage` | SQLite / PostgreSQL 统一存储、短事务、`.engine-key` 静态加密、快照导出/校验/恢复 |
| `protocol/v1` | `api/agent/v1/envelope.schema.json` 生成的 Go 模型、内嵌 `engine-releases.json` 与语义校验 |

### 占位与未接入包

以下目录当前**不包含可运行业务代码**，请勿描述为已实现模块：

- `internal/orchestrator/doc.go`：占位说明，实际引擎目标与任务编排在 `internal/storage/engine_*.go` 与 `internal/gateway/`。
- `internal/telemetry/doc.go`：占位说明，实际监控接入与聚合在 `internal/monitoring/`。
- `internal/platform/events/doc.go`：占位说明，实际进程内事件广播在 `internal/realtime/`。
- `internal/domain/models.go`：早期模型定义，当前未被任何包引用。

## 前端模块与实时通道

前端位于 `web/`，采用 React 19 + TypeScript strict + Vite 8 + React Router 8 + Tailwind CSS 4 + Arc UI（`@uiarc`）：

- **构建托管**：前后端分离构建，Go 服务通过 `VIORKA_WEB_DIR`（默认 `web/dist`）直接托管静态资源，不嵌入 Go 二进制。
- **已接入控制台页面（18 个路由视图）**：总览（`/`）、节点列表与详情（`/nodes`、`/nodes/:nodeId`）、代理服务/中转线路/协议预设/共享出口（`/proxy/*`）、订阅/规则/模板/恢复核对（`/subscriptions/*`）、任务中心与审计日志（`/operations/*`）、用户与角色（`/users`）、通知与告警（`/notification-settings`，管理员）、系统设置（`/settings`）、登录与邀请接受（`/login`、`/accept-invitation`）及匿名公开状态页（`/status/:nodeId?`）。
- **未接入页面**：`/topology` 仅渲染占位空状态，侧边栏导航已隐藏。
- **实时通道分工**：
  - 已登录控制台统一使用 `GET /api/v1/ws`（子协议 `viorka.browser.v1`），在同一条连接上复用 43 个白名单 JSON RPC 与业务/总览/任务/历史/实时指标订阅。
  - `GET /api/v1/events` 与 `GET /api/v1/metrics/events` SSE 接口继续保留供兼容调用方使用。
  - 公开状态页 `/status` 使用独立匿名 SSE `GET /api/v1/status/events`。

## 后台工作循环与优雅关闭

`internal/app/app.go` 统一管理以下后台循环：

1. **任务过期、离线判定与中转探测调度**：每秒执行 `Expire` 与 `ExpireOffline`；每分钟执行 `ScheduleRelayProbes`。
2. **中转公网探测工作器**：每秒领取 `relay_public_probes` 待检任务。
3. **Agent 版本轮询与自动更新调度**：每 1 小时拉取最新正式 Release（失败 5 分钟重试），每 15 秒扫描启用自动更新的在线节点。
4. **外部告警投递器**：持续消费 `alert_deliveries` 持久队列。
5. **定时备份与保留清理**：每分钟检查过期/超额快照并按 UTC Cron 执行备份。
6. **节点地区解析器**（可选）：配置 `VIORKA_GEOIP_DATABASE` 或 `VIORKA_IPINFO_FALLBACK=true` 时每 5 秒解析待更新节点 IP。
7. **Telemetry 聚合落盘器**：每 5 秒批量刷盘 30 秒聚合桶与 TCP 探测点，每分钟检查周分区轮转。

收到 `SIGINT` / `SIGTERM` 后：关闭 Agent 网关 → 10 秒超时关闭 HTTP 服务 → 执行 5 秒超时 Telemetry 最终刷盘 → 停止并等待全部后台工作器退出 → 关闭数据库连接。

## 独立版本体系

| 维度 | 权威来源 | 当前值 |
| --- | --- | --- |
| Panel 产品版本 | `internal/httpapi/router.go`（同步 `web/package.json`、`api/openapi/openapi.yaml`） | `0.2.0` |
| REST API 基线 | `internal/httpapi/` | `/api/v1` |
| Agent Envelope 版本 | `api/agent/v1/envelope.schema.json` | `1.0` |
| 引擎托管能力 | `protocol/v1/engine.go` | `engine.manage.v8` |
| 主机监控能力 | `protocol/v1/telemetry.go` | `node.telemetry.v3` |
| Agent 自更新能力 | `protocol/v1/agent_update.go` | `agent.update.v1` |
| 浏览器 WS 子协议 | `internal/httpapi/browser_socket.go` | `viorka.browser.v1` |

产品版本、REST 版本、Envelope 版本与能力版本各自独立演进；跨仓库同步 Schema 不代表制品已发布或旧版 Agent 自动兼容。
