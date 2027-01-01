# 安全设计

本文件说明 Viorka 控制平面在认证、权限、输入校验、静态加密、Agent 信任边界及外部探测方面已落地的安全控制。

## 信任边界

- **浏览器只与 Panel 通信**：浏览器永不直连 Agent，也不接触 Agent 私钥或引擎底层秘密文件。
- **Agent 仅主动出站**。Agent 经 HTTPS/WSS 连接 Panel，无须在节点暴露管理端口。Agent 接口不启用 CORS。注册、挑战、会话签发与管理 WSS 均拒绝 `Origin`、`Cookie` 与查询串。指标和历史补传共用管理 WSS，旧 HTTP 指标上传入口已移除。注册与会话签发分别校验注册令牌和挑战签名。
- **无通用远程 Shell**：Panel 与 Agent 之间只允许白名单类型化任务，禁止命令字符串、脚本或任意路径。
- **隔离第三方代理服务**：Agent 检测到非 Viorka 标记的同类二进制或系统服务时拒绝操作，不停止或接管第三方服务。

## Web 认证、会话与 CSRF

实现位于 `internal/auth/` 与 `internal/httpapi/`：

- **密码策略**：bcrypt 默认代价哈希，通过 4 槽并发信号量限流，未知用户名执行恒定时间虚拟校验以缓解用户枚举；新设密码长度要求 `12–72` 字节。
- **浏览器人机验证**：首次访问和登录使用独立开关。Panel 调用 Cloudflare Siteverify，校验一次性令牌、动作（`access` 或 `login`）及获准 Origin 的主机名。首次访问通过后签发同站点 HttpOnly 会话 Cookie，受配置修订和最长 12 小时有效期约束。浏览器数据接口、公开 SSE、控制台 WS 和文档页执行站点验证。登录时复用有效的站点凭证，仅登录模式在校验密码或签发 Passkey 挑战前单独验证。验证服务故障时拒绝该次验证。Agent、证书扫描钩子、健康检查和订阅客户端下载沿用各自的访问协议。
- **会话 Cookie**：`viorka_session` 为 64 位十六进制随机令牌，数据库仅存 SHA-256 哈希，TTL 12 小时；设置 `HttpOnly`、`SameSite=Strict`，HTTPS 公开地址启用 `Secure`。支持多端并发会话、单会话注销与全部注销，按会话和来源 IP 以 60 秒为间隔记录活动，每个会话保留最近使用的 100 个来源 IP。
- **CSRF 与 Origin 校验**：所有非 `GET`/`HEAD` 已认证请求必须匹配精确 Origin（`active_origin` 或 `VIORKA_ALLOWED_ORIGINS`）并通过恒定时间 `X-CSRF-Token` 校验（失败返回 `403 csrf_rejected`）。
- **通行密钥（WebAuthn / Passkey）**：要求安全上下文（`https://` 或 `http://localhost`），RP ID 为 `active_origin` 主机名（不包含 `VIORKA_ALLOWED_ORIGINS`），强制 `UserVerification=required` 与 `ResidentKey=required`，单用户上限 20 枚。注册须先验证当前密码并绑定当前会话，仪式 Cookie（`viorka_webauthn_{register,login}`）5 分钟单次有效；登录直接开始可发现凭据验证，按认证器返回的 userHandle 读取启用账号，验证凭据归属、签名和 `CloneWarning`。登录选项不包含账号专属凭据列表。用户可在安全设置中重命名自己的通行密钥。
- 管理员可在团队成员页恢复已停用的控制台账号，恢复后需要重新登录。永久删除须先停用账号并移交名下订阅，删除会释放用户名、移除登录凭据并保留审计关联。
- 订阅用户由管理员直接创建，无密码与控制台会话。成员页通过 `GET /api/v1/subscription-links/{token}/portal` 按链接令牌读取对应成员的资源。控制台 API、浏览器 WebSocket 与私有事件流均要求 `viewer` 或更高权限。
- **邀请机制**：仅管理员可签发邀请，64 位十六进制单次令牌存 SHA-256 哈希，有效期 24 小时。

## 角色与节点级授权

Viorka 按实例授予控制台角色，普通用户通过独立的个人页访问管理员分配的资源。

| 角色 | 实例权限范围 |
| --- | --- |
| `viewer` | 查看节点、指标、任务、总览和站内通知，读取订阅分发规则与模板列表，测试规则匹配。可导出获授 `can_export` 节点的连接信息 |
| `operator` | 继承 `viewer`，可执行 `node.inspect`、管理协议预设与共享出口，查询获授 `can_export` 节点的订阅候选服务。在获授 `can_manage` 的节点上可管理引擎、中转及订阅恢复核对，采纳恢复配置或撤销孤立授权还需 `can_export` |
| `admin` | 全实例管理：用户/邀请、节点增删/改名/计费/监控设置/流量校准/吊销/重注册、批量令牌、Agent 更新、节点引擎授权、订阅成员列表与详情、成员授权与配额、成员订阅和链接的签发/轮换/撤销、恢复后认领成员订阅、订阅规则与模板管理、公开状态页、告警设置、备份恢复、审计日志 |

- **节点引擎授权（`engine_node_grants`）**：`admin` 默认拥有所有节点权限；`operator` 与 `viewer` 必须按节点显式授予 `can_manage`（仅 `operator` 生效）或 `can_export`，越权返回 `403 engine_forbidden`。
- **中转与订阅双侧复核**：托管中转分别校验入口管理权与落地导出权；每次订阅拉取重新核验订阅所有者的账户状态、角色与所有已选节点的实时导出权。

## HTTP 防护与输入校验

- 全站**安全响应头**包括 `X-Content-Type-Options: nosniff`、`Referrer-Policy: no-referrer`，默认 `Cache-Control: no-store`。HTML 入口、SPA 回退、认证、API、成员页面、订阅下载、凭据、重定向和错误响应均保留禁止存储策略，部分私有响应额外标记 `private`。
- Go 的**长期缓存例外**仅适用于 `GET` / `HEAD` 请求的 `/assets/<名称>-<8 位哈希>.<扩展名>` 常规文件。只有路径规范且无查询串、列入 Vite 清单的 JS、CSS、字体或图片在返回 200、206 或 304 时才设置 `public, max-age=31536000, immutable`。哈希使用大小写字母、数字、下划线和连字符。未列出的同形文件、源映射、清单本身以及缺失资源均不享受例外。清单是受信构建产物，服务端不重新计算 Vite 哈希，部署时须保护整个静态目录免受非授权写入。
- **请求时限**。普通请求（含提交手动备份）限时 10 秒。恢复预检 30 分钟，下载 15 分钟，删除备份和取消恢复 3 分钟。流式接口和 WS 单独控制。仅在请求有正文时设置 10 秒读取时限，JSON 解码读到末尾后解除。客户端断开会取消请求。已受理的备份由 Panel 独立执行，限时 30 分钟，审计保留提交管理员及可信来源 IP。
- **连接与体积上限**。HTTP 服务器设置 `ReadHeaderTimeout=5s`、`IdleTimeout=60s`、`MaxHeaderBytes=16 KiB`、`TLS MinVersion=1.2`。JSON 解码强制 `application/json`、`DisallowUnknownFields()` 并拒绝尾随内容。请求体默认上限 `16 KiB`（模板 `1 MiB`、Agent 注册 `3 MiB`、引擎草稿 `8 MiB`）。
- **速率限制**。浏览器认证路由按来源 IP 限流 `60 req/min`，Agent 注册、兼容注册、挑战与会话路由分别按来源 IP 限流 `600 req/min`（单路由跟踪上限 4096 IP）。Agent WSS 在查询会话前按来源 IP 和全局分别限流，升级后另有连接数、消息和遥测配额，详见[握手限制](PROTOCOL.md#wss-帧规范限流与生命周期)。订阅下载、门户与单链导出使用令牌桶。来源 IP 每分钟 120 次，无效令牌的 404 响应每 IP 每分钟 12 次，有效令牌每分钟 60 次。全局每分钟最多准入 1800 次令牌检查和 600 次有效请求。
- **公开与匿名入口**。健康检查、OpenAPI 文档、登录/邀请/Passkey 登录、Agent 引导、公开状态页（默认关闭）及带 Bearer 令牌的订阅和成员门户接口无须会话 Cookie。公开节点的资源趋势与线路观测历史仅允许匿名查询近 24 小时以内的数据，2 天、7 天查询须有有效控制台会话。其余 `/api/v1/*` 默认拒绝未认证访问。

## Agent 身份、会话与吊销

- **注册令牌**：单节点令牌有效期 15 分钟、原子消费（仅保留同令牌同公钥的丢响应恢复语义）；批量令牌支持 1–720 小时与 1–10000 配额，随时可撤销。
- **短期会话**：`POST /api/v1/agents/challenge` 签发 1 分钟一次性 Challenge，绑定精确 `origin`、`node_id`、`challenge_id` 与过期时间；Agent 用 Ed25519 私钥签名换取 15 分钟 Bearer 会话令牌，每次颁发自动取代该节点旧会话。 WSS 遥测帧复用本连接最近一次主库鉴权，最长 1 分钟且不超过令牌到期时间。颁发、续签、吊销、身份重置和节点删除在提交前使对应缓存失效。
- **即时吊销**：吊销节点同时作废凭据、删除会话/挑战、取消活动任务并立即断开活跃 WSS；认证拒绝优先区分永久吊销/禁用与普通过期，阻止静默续期。
- **任务与回报隔离**：`task.result` 必须匹配已认证节点 ID、资源 ID、任务 ID 与 `attempt`；Agent 引擎配置校验与任务日志脱敏，不向通知、审计或普通任务响应泄露明文密钥。

### 节点 User-Agent

可选全局 UA 用于 Cloudflare 和源站的预过滤，持有者可以复制该头。不要将节点私钥、会话令牌或其他凭据用作 UA。Cloudflare 规则、访问日志及安装命令可能暴露它。仅管理员可读取或更改配置，普通设置和审计事件不包含原值。存储层使用 `.engine-key` 和独立 AAD 加密两个允许值，只有匹配的握手保存带密钥的标记，未知 UA 不落库。恢复备份时保留当前实例已修改的策略，丢弃历史握手记录。启用与轮换顺序见[部署手册](DEPLOYMENT.md#节点-user-agent-与-cloudflare)。

## 静态加密与敏感数据边界

- **业务密钥（`<db>.engine-key`）**：32 字节 AES-256-GCM 密钥（`0600`），配合资源 ID 绑定的 AAD（`engine-v1:<id>`）静态加密引擎目标/操作/凭据、共享出口、托管恢复快照、批量注册令牌、订阅令牌、外部告警渠道凭据与 S3 Secret Access Key。
- **备份加密（`<db>.backups/encryption.key`）**：独立 32 字节 AES-256-GCM 密钥加密 `.backup` 快照，S3 远端仅存储密文，不上传任何密钥。
- **审计与脱敏**。账号退役、订阅接管、证书吊销等管理操作写入 `audit_logs` 并记录解析后的来源 IP。每份订阅保留最近 20 条访问日志，对 User-Agent 中的 URL、令牌、64 位十六进制串和 UUID 脱敏，省略访客 IP。

## 沙箱与防 SSRF 边界

- **订阅模板 JavaScript（Goja）**：严格模式执行，无文件系统/网络/进程/宿主对象绑定，强制 100 ms 超时、128 层调用栈上限、16 KiB 脚本上限与 2 MiB 输出上限。
- **中转公网探测**：仅允许探测经 `relay_public_bindings` 与 `port_allocations`/节点上报公网 IP 授权的目标；拒绝私网、保留段、本地网段及内部域名后缀；外部 HTTPS 探测点仅接收 Panel 核准后的数字 IP 与端口；`cmd/relay-probe` 独立复核凭证、端点白名单与本机网段，执行固定 TCP 握手或 QUIC 版本协商。启用 Salamander 时仅允许 Panel 在独立网络执行带证书校验的 QUIC 握手，混淆密码不会发给 Realm 或外部探测点。
- **Hysteria2 网站伪装**。静态页仅接收公开的纯文本，渲染时转义。反向代理仅允许无凭据的 HTTPS 域名根地址，固定使用 443。Agent 在应用、启动与升级前检查所有解析结果，拒绝非公网和本机地址。引擎运行时独立解析域名，必须选择可信的站点及 DNS，并限制节点访问敏感网络。
- **外部 HTTP 客户端**：IPinfo、Frankfurter 汇率、GitHub Releases、Telegram/Bark 投递与 S3 上传均配置明确超时与响应体上限，且在关键路径禁用 HTTP 重定向。


## 节点引擎授权

管理员可在团队成员详情或节点设置的安全分区管理节点授权。节点维度使用 `GET /api/v1/nodes/{id}/engine-access`，成员维度使用 `GET /api/v1/users/{id}/engine-access`。提交 `PUT /api/v1/nodes/{id}/engine-access` 授予查看权限，可单独启用凭据导出，操作员还可启用引擎管理。普通订阅用户无法获得节点授权。使用 `DELETE /api/v1/users/{id}/engine-access/{nodeId}` 或 `DELETE /api/v1/nodes/{id}/engine-access/{userId}` 可彻底收回该授权。授予和撤销会记录目标用户与节点。
