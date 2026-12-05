# Viorka

面向 VPS、NAT VPS 与代理/中转服务的统一控制平面。本仓库提供 Go Panel 服务端、React Web 控制台、OpenAPI 定义与 Agent 协议权威规范。节点端守护进程位于独立仓库 [`viorka-agent`](https://github.com/vioira/viorka-agent)。

## 设计边界

- **控制平面与数据平面隔离**：Panel 与 Agent 均不转发用户代理业务流量，由节点上的 `sing-box`、`Xray`、`Realm` 承担数据平面；Panel 失联、重启或 Agent 停止/卸载均不影响已运行的代理服务。
- **Agent 主动出站**：Agent 经 HTTPS 注册与短期 Challenge-Response 会话后，主动建立出站 WSS（`/api/v1/agents/ws`）连接 Panel，不要求节点开放入站管理端口或支持 UDP。
- **无通用远程 Shell**：Panel 仅下发经过严格校验与能力协商的类型化任务，不通过 SSH 或命令字符串控制节点。
- **单实例模块化单体**：Go 单进程同时托管静态 Web、REST API、SSE 与 WebSocket；默认使用 SQLite（WAL），支持切换 PostgreSQL 16+，两种模式均按单 Panel 进程运行。

## 当前实现能力

- **账号、认证与权限**：`viewer` / `operator` / `admin` 三级实例角色、bcrypt 密码、邀请注册、WebAuthn 通行密钥（Passkey）、多会话管理与登录 IP 历史、节点级引擎管理/导出授权（`engine_node_grants`）以及全局审计日志。
- **节点资产与 Agent 生命周期**：单节点与批量令牌注册、换钥重注册、身份吊销、Panel 公开地址迁移（`panel.origin.v1`）、GeoIP / 可选 IPinfo 地区解析、节点分组与标签、租期与费用管理，以及 GitHub Release 轮询与签名自更新调度（`agent.update.v1`）。
- **Telemetry v3 监控与公开状态页**：主机 CPU、内存/Swap、套接字、网卡速率、负载、进程数、文件系统容量、磁盘 I/O、公网地址、运行时长、TCP 线路探测（`node.tcp_probe.v2`）与月/日流量账本及校准；支持 30 秒历史聚合桶（保留 7–14 天）、管理端统一 WebSocket（`/api/v1/ws`）与可发布的访客状态页（`/status`）。
- **托管代理引擎与单跳中转**：在 Linux `amd64`/`arm64` 节点上按 `engine.manage.v8` 管理 `sing-box`、`Xray`、`Realm`；支持草稿/修订/期望状态调和、端口冲突预检、VLESS、Shadowsocks、Hysteria2 和 TUIC v5 协议预设、共享出口与 `sing-box` 分流（含内置 GeoIP/GeoSite 目录）、单跳 Realm 中转及双层探测、托管引擎恢复核对；拒绝接管第三方服务。
- **客户端订阅**：面向已发布 VLESS REALITY 服务（含已验证中转入口）生成 Mihomo YAML、sing-box JSON 与 Loon 远程配置；支持独立 Bearer 令牌、轮换/吊销、UA 应用规则、自定义配置模板（含条件正则与沙箱化 Goja JavaScript 处理）、版本历史、影响预览、脱敏对比与备份恢复核对。
- **运维、告警与备份**：统一任务中心与持久任务状态机、站内通知与外部告警引擎（CPU/内存/磁盘/速率/离线/月流量规则，Telegram 与 Bark 渠道、自定义模板与持久重试队列）、AES-256-GCM 加密定时备份、可选 S3 副本与重启一致性恢复。

> **当前限制**：引擎、入站与证书的部署条件见[引擎文档](docs/ENGINE_SERVICES.md)。中转支持单跳 Realm，拓扑页仍为占位。

## 快速开始

### 本机开发

依赖 **Go 1.26+**、**Node.js 22+** 与 **pnpm 11**（以 `go.mod` 与 `web/package.json` 为准）：

```bash
# 1. 启动 Panel 后端（默认监听 127.0.0.1:8080，SQLite 位于 data/viorka.db）
cp .env.example .env
go run ./cmd/server

# 2. 启动前端开发服务（默认 https://127.0.0.1:8143，自动代理 /api 与 /healthz 到 127.0.0.1:8080）
cd web
pnpm install --frozen-lockfile
pnpm run dev
```

首次空库启动会自动为管理员账号（默认 `admin`）生成随机密码并写入 `data/viorka.db.initial-password-*`（`0600`），日志仅输出路径。使用 Vite HTTPS 开发服务器时，请在 `.env` 中通过 `VIORKA_ALLOWED_ORIGINS` 允许对应来源。

### 生产构建与运行

```bash
pnpm --dir web install --frozen-lockfile
pnpm --dir web run build
make build
VIORKA_ORIGIN=http://127.0.0.1:8080 ./bin/viorka-server
```

Docker Compose 部署（支持 Go 原生 HTTPS 或宿主机 Nginx 终止 TLS）详见 [部署与运维手册](docs/DEPLOYMENT.md)。

## 文档索引

| 文档 | 内容 |
| --- | --- |
| [入门指南](docs/GETTING_STARTED.md) | 本地启动、环境变量、管理员初始化、PostgreSQL、批量注册与验证 |
| [架构总览](docs/ARCHITECTURE.md) | 双仓库边界、通信拓扑、状态分工与版本策略 |
| [部署与运维手册](docs/DEPLOYMENT.md) | Docker Compose、TLS 与 Nginx 回源、备份/S3/恢复、GeoIP、中转探测点 |
| [数据模型与存储](docs/DATABASE.md) | SQLite / PostgreSQL 运行约束、加密密钥与快照恢复 |
| [安全设计](docs/SECURITY.md) | 会话/CSRF/Passkey、RBAC 与节点授权、Agent 信任边界与静态加密 |
| [Agent 通信协议](docs/PROTOCOL.md) | 注册/重注册、Challenge-Response 会话、WSS 帧约束、能力协商与 Origin 迁移 |
| [浏览器统一 WebSocket](docs/BROWSER_WS.md) | `/api/v1/ws`（`viorka.browser.v1`）握手、RPC 白名单与多路订阅 |
| [节点主机监控](docs/MONITORING.md) | Telemetry v3 双通道、实时租约、聚合与保留策略、流量账本与 TCP 探测 |
| [引擎、服务与预设](docs/ENGINE_SERVICES.md) | `sing-box` / `Xray` / `Realm` 托管模型、草稿与修订、VLESS 和 Shadowsocks 预设与托管恢复 |
| [共享出口与分流](docs/OUTBOUNDS.md) | 共享出口类型、链接解析、`sing-box` 路由规则与内置 GeoIP/GeoSite 目录 |
| [NAT 与托管中转](docs/NAT_AND_RELAY.md) | NAT 端口分配模型、Realm 单跳中转发布、双层探测与回退约束 |
| [客户端订阅](docs/SUBSCRIPTIONS.md) | Mihomo / sing-box / Loon 导出、应用规则、Goja 模板引擎与恢复核对 |
| [任务中心与 Agent 更新](docs/TASK_CENTER.md) | 任务状态机、创建入口、租约与恢复语义、Agent 自动/手动更新 |
| [通知规则与外部告警](docs/NOTIFICATIONS.md) | 站内通知、告警规则与滚动窗口、Telegram/Bark 渠道、模板与投递队列 |
| [公开节点状态页](docs/PUBLIC_STATUS.md) | `/status` 访客页、节点分类、估值汇率、公开 SSE 增量与历史接口 |
| [开发、验证与发布](docs/DEVELOPMENT.md) | 协议生成与同步、本地验证与发布入口 |

## 许可证

当前仓库尚未包含 `LICENSE` 文件，正式公开分发前请补充相应许可证声明。
