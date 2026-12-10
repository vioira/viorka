# AGENTS.md — Viorka 控制平面协作规范

本文件约束 `viorka` 仓库的开发与交付。一切能力以实际源码、调用链和测试为准，文档、表结构或页面占位不代表功能已交付。

## 0. 基本原则

- **以当前需求与代码事实为准**：动手前先查 `git status`、相关源码与测试，保留用户已有改动。
- **小范围精准交付**：按职责修改，不预建空包、泛化框架或无关重构；禁止假成功、吞错、空实现或用演示数据冒充运行数据。
- **高风险操作须明确授权**：真实节点变更、数据清理、密钥轮换、扩大监听面及发布（`make release`/打标签/推送）未经授权不得执行。
- **如实报告验证边界**：明确区分代码存在、本机单测、PostgreSQL/并发测试、跨仓同步、实机验收与已发布状态。

### 按任务查阅

| 主题 | 文档 / 源码 |
| --- | --- |
| 启动、配置与架构 | `docs/GETTING_STARTED.md`、`docs/ARCHITECTURE.md`、`docs/DEPLOYMENT.md` |
| 存储、安全与协议 | `docs/DATABASE.md`、`docs/SECURITY.md`、`docs/PROTOCOL.md`、`api/agent/v1/` |
| 浏览器 WS 与监控 | `docs/BROWSER_WS.md`、`docs/MONITORING.md`、`docs/PUBLIC_STATUS.md` |
| 引擎、出口与中转 | `docs/ENGINE_SERVICES.md`、`docs/OUTBOUNDS.md`、`docs/NAT_AND_RELAY.md` |
| 订阅、任务与告警 | `docs/SUBSCRIPTIONS.md`、`docs/TASK_CENTER.md`、`docs/NOTIFICATIONS.md` |
| Web、设计与发布 | `docs/DESIGN.md`、`docs/DEVELOPMENT.md`、`web/README.md`、`.agents/skills/arc/SKILL.md` 及第 5 节 |

## 1. 当前实现与边界

- **后端**：Go `1.26` 模块化单体（见 `go.mod`），标准库 HTTP、`coder/websocket`、Huma v2（仅作 OpenAPI 3.1 元数据生成，不替代运行时校验）、`modernc.org/sqlite` 与 `pgx/v5`（PostgreSQL 16+）。两种数据库均按**单 Panel 进程**、单写连接运行。PostgreSQL 另设最多 4 个连接的主库只读池，可选历史遥测只读副本。
- **前端**：React 19 + TypeScript strict + Vite 8 + React Router 8 + Tailwind CSS 4 + Arc UI（`@uiarc`）+ Ky + Vitest + Biome（pnpm 11）。Go 从 `VIORKA_WEB_DIR`（默认 `web/dist`）直接托管静态构建产物，不嵌入二进制。
- **核心模块**：`cmd/{server,openapi}`、`internal/{app,httpapi,auth,inventory,gateway,monitoring,proxy,subscription,alerts,agentupdate,relayprobe,scheduler,settings,audit,realtime,storage}`、`internal/platform/{config,geoip,exchange}`、`protocol/v1`、`migrations/`。
- **当前能力基线**（以 `protocol/v1` 为准）：Envelope `1.0`、引擎 `engine.manage.v9`（sing-box 1.x 自 1.14.5、Xray 26.x 自 26.10.31、Realm 2.x 自 2.9.6）+ `engine.recovery.v1` / `engine.endpoints.v1` / `engine.outbound.shadowsocks.v1` / `engine.inbound.shadowsocks.v1` / `engine.inbound.socks5.v1` / `engine.inbound.http.v1` / `engine.inbound.hysteria2.v1` / `engine.inbound.tuic.v1` / `engine.relay.probe.v1` / `engine.relay.udp.v1` / `engine.relay.admission.v1` / `engine.user.xray.v1`、监控 `node.telemetry.v3` + `node.tcp_probe.v2` + `node.traffic.daily.v1` + `node.uptime.slow.v1` + `node.resources.v1`、自更新 `agent.update.v1`、地址迁移 `panel.origin.v1`、浏览器 WS `viorka.browser.v1`。
- **明确未实现 / 占位**：
  - 入站执行链支持 Hysteria2（sing-box 和 Xray）、TUIC v5（sing-box），两种 QUIC 入站均需相应的协议能力及证书，可使用节点本地证书或经 `engine.certificate.v1` 协商的集中证书。另支持使用服务级用户名与密码认证的 SOCKS5、HTTP 明文 TCP 代理（sing-box 和 Xray）、Shadowsocks TCP（sing-box 和 Xray，需 `engine.inbound.shadowsocks.v1`）、VLESS + TCP + REALITY + `xtls-rprx-vision`（`fp=chrome`）与 Realm TCP/UDP 转发；中转仅支持单跳 Realm；订阅支持 Mihomo、sing-box、Loon、Shadowrocket、Quantumult X、Surge、Stash 与通用 Base64；外部告警支持 Telegram、Bark、签名 Webhook、SMTP、飞书、钉钉、企业微信、Discord 与 Slack。
  - 节点详情端口池支持管理员登记、批量导入、编辑与删除映射；历史 UI 债务与待收敛项见 `docs/DESIGN.md` 第 7 节。

## 2. 仓库与架构约束

- **双仓库解耦**：本仓库为控制平面，`viorka-agent` 为独立节点执行平面，不共享内部 Go package；Panel 与 Agent 不转发代理业务流量，Panel 失联、重启或 Agent 停止/卸载不得中断已运行代理进程。
- **无通用远程 Shell**：仅下发白名单类型化任务，禁止命令字符串、脚本或绕过 Agent 的 SSH 控制；第三方同类代理服务只读发现，绝不停止或接管。
- **保持单体克制**：不引入 Redis、NATS、Kubernetes 或分布式锁；按职责在既有 package 内组织代码，不按行数机械拆分，不建通用 `utils`/`common` 包。

## 3. 后端、安全与存储规范

- **Go 与生命周期**：遵循 `gofmt`，用 `%w` 包装错误并以 `errors.Is/As` 分类；I/O 传递 `context.Context` 与有界超时；持久任务脱离 HTTP 请求 Context；每个 goroutine、队列、缓存与连接均有界且优雅回收。
- **REST 与 OpenAPI**：基线 `/api/v1`，路由通过 `internal/httpapi` 的 `routeRegistry.handle` 维护；改动后运行 `make generate-openapi`，**禁止手改 `api/openapi/openapi.yaml`**。保留严格 JSON 解码（拒未知字段/尾随内容/超限请求体）与 `{"code","message"}` 错误结构，不泄露 SQL、堆栈或凭据。
- **实时通道**：已登录控制台使用 `/api/v1/ws`（`viorka.browser.v1` 白名单 RPC 和多路订阅），公开页使用 `/api/v1/status/events`；均须鉴权（公开页除外）、限流、先订后读与断线重同步，缺失监控数据绝不补零。
- **认证、权限与加密**：
  - Web 会话 Cookie（`HttpOnly`、`SameSite=Strict`、HTTPS `Secure`）+ 精确 Origin + 恒定时间 `X-CSRF-Token` + Passkey。Agent WSS 与指标上传使用 15 分钟短期 Bearer 令牌，均拒绝浏览器 `Origin` 与查询串，指标上传另拒绝 Cookie。Agent 吊销同时断开活跃 WSS。
  - 服务端强制校验实例角色（`viewer < operator < admin`）与节点级授权（`engine_node_grants`）。
  - 敏感凭据与引擎目标用 `<db>.engine-key`（AES-256-GCM）加密，备份快照用 `.backups/encryption.key` 加密且不上传密钥至 S3；日志、审计、Toast 与普通任务响应严禁泄露明文凭据。
- **存储、状态机与防冲突**：
  - 统一经 `internal/storage` 参数化访问 SQLite/PostgreSQL，短事务且网络 I/O 不入事务；建库/迁移变更同步 SQLite 与 PostgreSQL 迁移 SQL 及快照校验。
  - 维护草稿乐观锁、加密期望目标与不可变修订。按所属流程原子提交目标、修订、任务与审计，提交后才允许派发。Observed 仅按匹配节点/资源/任务/attempt/修订的可信回报推进。任务 `202`/ACK 不等于执行成功。结果未知时先查询或调和 Observed，再决定是否重投。恢复快照不复活已轮换旧凭据。
  - 端口冲突检查覆盖通配监听、已停用/待删保留、节点级占用与公网端点；不为无 UDP 能力节点生成 UDP/QUIC 部署；外部探测严守目标授权与防 SSRF 校验。

## 4. 协议生成与跨仓同步

- `api/agent/v1/envelope.schema.json` 与 `api/agent/v1/engine-releases.json` 为双仓权威源。
- 修改 Schema 后运行 `python3 scripts/generate_protocol.py` 生成 `protocol/v1/models.gen.go`（**禁止手改**），并用 `--check` 与 `python3 scripts/check_protocol.py` 校验。
- `python3 scripts/sync_engine_protocol.py` 默认同步至相邻 `../viorka-agent`（可用 `--agent` 指定，`--check` 仅检查）。
- 新增功能同时涉及 Panel 和 Agent 时，直接同步修改 `viorka` 和 `viorka-agent` 两个仓库，无需单独确认。所有跨仓改动均须按各仓库规范分别验证。
- 产品版本以 `internal/httpapi/router.go` 的 `Version` 为源，同步 `web/package.json` 与 `api/openapi/openapi.yaml`。

## 5. 前端与 UI 规范（强制）

> 完整设计令牌、四类产品表面布局、交互载体矩阵与已知债务以 `docs/DESIGN.md` 为**单一事实源（SSOT）**，以下为核心强制摘要。

### 5.1 架构与组件体系

- 页面放 `web/src/views/<kebab-case>/index.tsx`，局部组件放同目录 `components/`，API 在 `web/src/api/`，路由在 `web/src/router/`，全局样式在 `web/src/assets/styles/`。
- 请求统一经 `web/src/api/client.ts`（`apiRequest`，并由 `RealtimeProvider` 将白名单操作透明路由至 `/api/v1/ws`）；会话由路由 loader 驱动，不另建持久化会话 store；SSE/WS 关闭时不擅自降级为轮询。
- **Arc 为唯一基础组件体系**：修改 UI 前先读 `docs/DESIGN.md` 与 `.agents/skills/arc/SKILL.md`（冲突时以 `docs/DESIGN.md` 为准）。优先复用 `web/src/components/arc` 与现有业务封装；确需新增在 `web/` 执行 `pnpm exec shadcn add @uiarc/<id>`。自写样式仅用 Tailwind utility classes，不新增业务 CSS Modules 或页面 CSS。
- **强制继承全局主题**：禁止新增页面专属配色变量，或在局部作用域/`theme.css` 页面选择器中重定义 `--background`、`--surface`、`--foreground`、`--border`、`--button-*` 等主题变量；调整主次优先选 Arc 组件变体。

### 5.2 视觉与文案 11 条规则

1. **不用中点 `·` 分隔文案**（不改动用户输入、真实标识或第三方原文）。
2. **删除冗余解释**：不堆砌“这里可以……”式说明，只保留必要约束、风险、单位与上下文。
3. **术语准确克制**：面向 VPS/NAT 与代理管理者，按钮采用“动词 + 对象”，错误给原因与恢复方式，危险确认写清对象与后果。
4. **语义令牌驱动配色**：以 `theme.css` 四套定制语义调色板（翠脉新生、钴蓝智控、鸢尾星云、北欧岩灰，浅/深双模）及语义 token 契约为准，页面禁写原始 hex/rgb/hsl/oklch 或 Tailwind 原始色阶（`docs/DESIGN.md` 第 2.5 节白名单除外）。
5. **单层对齐与同心圆角**：保持单层主容器（主分区 `.v-card`/`--radius-surface`、浮层 `--radius-panel`、内嵌与控件 `--radius-control`）、4px 网格与光学对齐。
6. **1px 边框与分隔线**：容器、控件、表格统一 1px 语义边框，保留 Arc `:focus-visible` 焦点环。
7. **极简动效**：禁装饰性入场、循环、发光或 `transition: all`；必要补间复用动效令牌并尊重 `prefers-reduced-motion`。
8. **字号克制**：每页 3–4 种字号、最小 `12px`，优先用 `--text-*`、400/500 字重与留白拉开层级，变化数字用 `tabular-nums`。
9. **减少多余选择**：每页一个 `h1`、每区一个主操作，常规操作直接完成，危险操作保留确认。
10. **受控品牌质感，拒绝局部装饰**：品牌渐变（`--brand-gradient`/`--brand-panel`）、洗色背景（`--workspace-wash`）与激活态投影仅限主题语义令牌规定位置；严禁业务页面或卡片自造装饰渐变、侧彩条、彩色阴影、发光与图标背景底板。
11. **减少 Eyebrow / Overline**：不使用全大写 `uppercase` 或装饰眉标，仅在提供主标题未表达的关键分类信息时保留。

### 5.3 全局消息、交互覆写与验收

- 成功、失败、警告及请求异常统一走 `web/src/main.tsx` 挂载的单一 Arc `ToastStack`（`useToastStack` / `useToastFeedback`），稳定 ID 去重，取消请求不提示，凭据不入 Toast。
- 禁止用行内结果提示、错误横幅或整页错误卡替换主体导致布局跳动；失败保留用户输入与已有数据，首次加载失败保持未知状态并禁用依赖操作；危险操作统一用 `Dialog` + `Button variant="danger"`；剪贴板统一用 `CopyButton` 或 `useCopyFeedback`（以上规则覆盖 Arc skill 默认建议）。
- UI 改动须按 `docs/DESIGN.md` 第 8 节核对 390/768/1024/1440px、浅/深主题、键盘焦点（`:focus-visible`）、对比度（正文 ≥4.5:1，大字/控件 ≥3:1）及加载/空/失败/离线状态；未做浏览器实测须如实说明。

## 6. 验证矩阵与提交

| 改动范围 | 必要验证 |
| --- | --- |
| Go 业务 / API / 协议 | `gofmt` + `./scripts/validate.sh`（含 `go test`、`go vet`、构建、版本/Schema/协议/OpenAPI 检查） |
| 并发 / Gateway / 监控 / 任务 | 上述 + `go test -race ./...` |
| SQLite / PostgreSQL 迁移 | 临时库验证初始化、约束、事务与快照恢复；涉及 PG 时带 `VIORKA_TEST_POSTGRES` 跑存储测试 |
| Web / UI | `web/` 下 `pnpm run typecheck`、`pnpm run test`、`pnpm run build`、对改动文件跑 `pnpm exec biome check <文件>` 及第 5 节验收 |
| 纯文档 | 检查路径/锚点/代码事实一致性 + `git diff --check` |

- `scripts/validate.sh` 不含 `-race` 与 Web；未设 `VIORKA_TEST_AGENT_BINARY` 时真实 Agent 进程测试会跳过，交付时须如实注明。
- 仅在明确要求提交时使用 Conventional Commits（`<type>[scope]: <description>`）。交付前确认：`git status` 与 `git diff --check` 干净、无越界改动、生成文件与文档同步、验证结果如实汇报。
