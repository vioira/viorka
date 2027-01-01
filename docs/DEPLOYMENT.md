# 部署与运维手册

Viorka Panel 为单 Go 进程，直接在同一端口提供 Web 页面、REST API、OpenAPI 文档、SSE、浏览器 WebSocket 与 Agent HTTPS/WSS 入口。静态资源位于 `VIORKA_WEB_DIR`（默认 `web/dist`），不嵌入 Go 二进制。

## Web 静态资源与升级

- 部署完整的 `web/dist`，包括隐藏的 `.vite/manifest.json`。Go 在首次请求规范的 `/assets/` 文件时读取一次清单。旧构建缺少清单、解析失败或清单超过 2 MiB 时仍可访问页面，静态资源沿用 `no-store`。
- 将同一次构建的入口、清单和资源一起切换，并重启 Panel 载入新清单。仅重载 TLS 证书不会刷新清单。内容变更须生成新哈希 URL，禁止覆盖已发布的哈希文件。升级窗口可短暂保留上一版资源，供已打开的标签页加载旧分包。旧分包已移除时，用户需重新加载页面获取新入口。
- 反向代理透传上游的 `Cache-Control`、`ETag` 和条件请求头，勿按扩展名或路径前缀统一强制缓存。仅[通过清单校验的资源](SECURITY.md#http-防护与输入校验)可长期缓存。验证时检查入口和缺失资源返回 `no-store`，以真实构建 JS 的 `ETag` 发起 `If-None-Match` 请求应得到 304 和相同缓存策略。

## Docker Compose 部署

`deploy/compose.yaml` 默认使用多架构镜像 `ghcr.io/vioira/viorka:latest`（支持 `linux/amd64` 与 `linux/arm64`），也可基于 `deploy/Dockerfile` 本地构建。

版本镜像可能早于 GitHub Release 公开。工作流仅在确认正式版已成为 GitHub Latest 后才更新 `latest`，预发布不会更新它。需要固定镜像时，可用正式版资产 `viorka-image.json` 中的 `image` 和 `digest` 组成 `VIORKA_IMAGE=ghcr.io/vioira/viorka@sha256:…`。详见[发布流程](DEVELOPMENT.md#版本镜像和发布顺序)。

在仓库根目录创建 `deploy/.env`：

```dotenv
VIORKA_ORIGIN=https://panel.example.com
VIORKA_BIND_IP=0.0.0.0
VIORKA_PORT=443
VIORKA_TLS_DIR=/absolute/path/to/tls
```

- `VIORKA_TLS_DIR` 以只读挂载到 `/app/tls`，须包含 `fullchain.pem` 与 `privkey.pem`（建议目录 `0700`、私钥 `0600`）。Panel 每分钟重新读取证书对，也可在续期钩子中向 Panel 发送 SIGHUP。加载失败时继续使用上一次成功加载的证书，已有连接持续服务。
- 使用 Certbot 为集中证书库导入证书时，在自定义 Compose 配置中将所需的 `live` 和 `archive` 目录分别只读挂载到 `/acme/live` 和 `/acme/archive`，并在 `deploy/.env` 设置 `VIORKA_CERTIFICATES_DIR=/acme/live`。续期钩子可使用 `VIORKA_CERTIFICATE_SCAN_TOKEN` 触发扫描。
- 容器基于 `gcr.io/distroless/static-debian12:nonroot`，以 `0:0` 运行以读取宿主机 root 持有的证书并写入数据卷，同时移除全部 Linux capabilities（`cap_drop: [ALL]`、`no-new-privileges: true`）、根文件系统只读（`/tmp` 64m tmpfs）、`stop_grace_period: 30s`。
- 两种镜像均设置 `SQLITE_TMPDIR=/app/data`，让大索引排序可使用数据卷，避免耗尽 64 MiB 的 `/tmp`。卷中还需同时容纳原库、日志、展开中的快照和恢复前副本。非容器部署也可将 `SQLITE_TMPDIR` 指向空间充足、仅 Panel 用户可写的本地目录。
- 命名卷 `viorka-data` 挂载于 `/app/data`，持久化数据库、`.engine-key`、初始密码与 `.backups/`；`docker compose down` 保留数据卷，`down -v` 会清空数据卷。

启动或拉取镜像：

```bash
# 本地构建并启动
docker compose --env-file deploy/.env -f deploy/compose.yaml up -d --build

# 或拉取指定发布镜像（在 deploy/.env 中设置 VIORKA_IMAGE=ghcr.io/vioira/viorka:v0.2.0）
docker compose --env-file deploy/.env -f deploy/compose.yaml up -d --no-build --pull always

docker compose --env-file deploy/.env -f deploy/compose.yaml logs --tail=100 viorka-server
```

镜像无 Shell，首次启动后按日志提示的路径复制初始管理员密码文件：

```bash
docker compose --env-file deploy/.env -f deploy/compose.yaml cp \
  viorka-server:/app/data/viorka.db.initial-password-实际后缀 ./initial-password
chmod 600 ./initial-password && cat ./initial-password
```

### 宿主机 Nginx 反向代理

#### 方式一：Go 保持原生 HTTPS，Nginx 通过固定 Docker Bridge 回源

`deploy/compose.yaml` 定义了固定 bridge 子网（默认 `172.30.240.0/24`，网关 `172.30.240.1`）：

```dotenv
VIORKA_BIND_IP=127.0.0.1
VIORKA_PORT=8443
VIORKA_BRIDGE_SUBNET=172.30.240.0/24
VIORKA_BRIDGE_GATEWAY=172.30.240.1
VIORKA_TRUSTED_PROXIES=${VIORKA_BRIDGE_GATEWAY}/32
```

仅当经该网关联通面板的宿主机进程均可信时启用 `VIORKA_TRUSTED_PROXIES`。Nginx 在校验上游（如 Cloudflare）并还原客户端 IP 后，使用 `proxy_set_header X-Forwarded-For $remote_addr;` 覆盖转发头。

#### 方式二：宿主机 Nginx 终止 TLS，HTTP 回源容器

在自定义 Compose 配置中移除 TLS 环境变量和证书挂载，改用明文回源：

```yaml
environment:
  VIORKA_LISTEN: "0.0.0.0:8080"
  VIORKA_ORIGIN: "https://panel.example.com"
  VIORKA_PROXY_TERMINATES_TLS: "true"
ports:
  - "127.0.0.1:8080:8080"
```

反向代理必须满足：

- 透传 `Host`、`Authorization` 与 WebSocket `Upgrade` / `Connection` 头。不要给 `/api/v1/agents/` 注入 `Origin`、`Cookie` 或查询参数。
- 多节点共用出口时，按[握手配额](PROTOCOL.md#wss-帧规范限流与生命周期)错开集中重启。正确配置可信代理和来源 IP，透传 HTTP 429 及 `Retry-After`。
- 使用明文回源时，仅允许可信反向代理访问 Panel 监听端口。跨不可信网络时启用 TLS 回源并验证上游证书。禁止记录 Agent 请求正文、会话响应正文和 WebSocket 载荷。
- 对 `/api/v1/status/events` 关闭响应缓冲（`proxy_buffering off`）；
- **禁止记录敏感路径与凭据**：不得将 `/api/v1/subscription-links/` 完整路径、查询参数、`Authorization` 或 `Cookie` 写入访问日志。

## 裸机运行

```bash
pnpm --dir web install --frozen-lockfile
pnpm --dir web run build
make build
VIORKA_ORIGIN=https://panel.example.com \
VIORKA_LISTEN=0.0.0.0:443 \
VIORKA_TLS_CERT=/etc/viorka/fullchain.pem \
VIORKA_TLS_KEY=/etc/viorka/privkey.pem \
./bin/viorka-server
```

- 从非仓库根目录启动时，须通过 `VIORKA_WEB_DIR` 指定 `web/dist` 绝对路径。
- `deploy/systemd/viorka-server.service.example` 使用系统用户和组 `viorka`、私有状态目录 `/var/lib/viorka` 和静态目录 `/usr/local/share/viorka/web/dist`。将实际配置写入 `/etc/viorka/panel.env`，续期后可运行 `systemctl reload viorka-server`。
- 两种容器镜像均通过内置 `viorka-server healthcheck` 探测本地 `/readyz`。该接口在存储可用时返回实际驱动与 Panel 版本。镜像为启动恢复预留 30 分钟健康检查宽限期，首次探测成功即结束宽限期。超大实例可按实测恢复时间调整 Compose 的 `healthcheck.start_period` 和外部启动探针。原生 HTTPS 模式使用配置的证书链和 `VIORKA_ORIGIN` 主机名校验本地连接。

## 公开 Origin 切换与多浏览器来源

### 公开 Origin 迁移（`panel.origin.v1`）

公开地址使用 HTTPS，仅本机开发可配置回环 HTTP。端口范围为 1 至 65535，IPv6 地址须加方括号。用户信息、路径（含末尾斜杠）、空端口、查询和片段（含单独的 `?` 或 `#`）都会被拒绝，保存失败保留原活动地址。

激活前将国际化域名转为小写 ASCII，移除单个末尾点和默认端口，规范化 IPv6。比如 `https://Panel.Example.org.:443` 保存为 `https://panel.example.org`。安装器、新注册和迁移均使用保存后的地址，签名验证保留原始字节。升级前已保存的地址不会被自动重写，管理员应先核对新域名证书和回源，再在系统设置中确认保存。[跨仓地址样例](../api/agent/v1/panel-origins.json)覆盖兼容格式和拒绝条件。

首次启动将 `VIORKA_ORIGIN` 写入 `system_settings.public_origin`，后续以数据库保存值为准。在系统设置中更新公开 Origin 后立即生效（禁止从 `https://` 降级到 `http://`）：

- 切换前先备好新域名的证书与回源配置，旧地址保留到所有节点迁移确认完成，**不要配置跨域 HTTP 重定向**。
- 支持 `panel.origin.v1` 的在线节点会收到 `4002` 关闭码并重新握手，离线节点在下次调用 `POST /api/v1/agents/challenge` 时经 `migrate_to` 获知新地址；新握手确认后状态转为 `confirmed`。

### 额外浏览器来源

```dotenv
VIORKA_ALLOWED_ORIGINS=https://console.example.com,https://admin.example.com
```

- 最多 32 项精确 HTTP(S) Origin（不含路径/查询/fragment，禁止通配符，HTTP 仅允许 `localhost` 或回环 IP），重启生效。
- 仅用于 Web API 的 CORS 校验（`Access-Control-Allow-Credentials: true`，允许方法 `GET/HEAD/POST/PUT/PATCH/DELETE`，允许头 `Content-Type`、`X-CSRF-Token`、`Last-Event-ID`），不影响 Agent 签名绑定或 WebAuthn RP ID。
- Cookie 维持 `HttpOnly`、`SameSite=Strict` 与 HTTPS `Secure`，因此仅适用于同站多子域/多端口；Agent 接口不启用 CORS。

## 节点 User-Agent 与 Cloudflare

管理员进入「系统设置 → 安全 → 节点 User-Agent」。默认关闭。全局 UA 用于过滤无关请求，已授权的节点仍须完成注册、签名挑战与短期会话认证。反向代理必须原样转发单个 `User-Agent` 头，并允许 WebSocket 升级。请避免在访问日志中记录该头。

1. 先升级 Panel，再分批升级 Agent。输入自定义 UA 或随机生成，选择「保存并进入观察模式」。观察模式接受旧版 Agent。在线新版 Agent 经 WSS 保存配置后自动重连，离线节点在下次成功连接时同步。
2. 刷新节点 UA 状态，核对已注册节点的最近一次认证握手。未验证、旧版、下发失败及不匹配节点都要逐个检查。收到下发回执不能证明代理保留了这个头。确认备用节点也能回连后再启用强制模式。强制模式不为旧版 Agent 放行。
3. 选择「复制 Cloudflare 规则」，到 Cloudflare WAF 的自定义规则编辑器粘贴表达式，操作选「阻止」。规则只覆盖当前公开域名的 `/api/v1/agents/`，包含 WSS 的 HTTP 握手。修改公开地址后同步更新规则。面板不会操作 Cloudflare 账户。若希望流量只能通过 Cloudflare 到达，另在源站配置访问限制。
4. 强制模式下新增或重新注册节点，请重新复制安装命令并使用支持此功能的新版安装器和 Agent。命令包括可还原的 UA 和注册令牌，按敏感信息处理，避免留在历史记录或工单中。观察期间的旧安装命令只含原始令牌。

### 平滑轮换与恢复

- 选择「准备轮换」，保存下一个 UA。此时面板允许两个值，节点仍使用当前值。先复制并部署包含双 UA 的 Cloudflare 规则。取消准备后同样要更新边缘规则。
- 确认双值规则生效，再选择「切换并下发新 UA」。新旧 UA 都能连接，离线节点可用旧值上线并接收新值。出现问题可点「回滚下发」交换两者，继续保留双值规则。
- 等待节点以当前值重新握手，尤其要核对曾离线的节点。确认后「停用旧 UA」，再将 Cloudflare 规则替换为最新的单值版本。面板不会按固定时间自行停用旧值。
- 误拦截时，先暂停或修正 Cloudflare 规则，再把面板切回观察模式并等待重连。已因代理返回 403 停止的 Agent 需重新启动。关闭 UA 校验前先移除相关 WAF 规则，支持此功能的节点将在下次可用连接恢复默认请求头。面板保留已配置的值，供再次启用。

## 备份、S3 副本与重启恢复

备份由 `internal/settings/backups.go` 管理，目录固定为 `<VIORKA_DATABASE>.backups/`（`0700`），文件权限 `0600`：

- **手动备份**。管理员调用 `POST /api/v1/backups`，Panel 将 `running` 记录持久化后返回 `202` 和备份 ID。收到 `202` 仅表示已受理。任务和定时备份共用一个后台执行器，总时限 30 分钟，关闭页面或断开连接不影响执行。创建备份无需延长反向代理超时。其他备份操作占用执行位时，新提交返回 `409 backup_busy`。
- **重试与进度**。同一管理员重试时复用 `Idempotency-Key`（1 至 128 个英文字母、数字、点号、下划线或连字符），在记录保留期间返回原 ID 和当前状态。`GET /api/v1/backups` 的 `active_id` 跨分页指示执行中的任务。`phase` 区分导出、加密、校验、上传和终态。控制台收到 [WebSocket 变更事件](BROWSER_WS.md) 后刷新记录，关闭实时更新时可手动刷新。
- **失败排查**。先看本地 `status`，再看独立的 `remote_status`。失败原因见 `error_code` 和 `error_detail`，清理告警单列在 `cleanup_warning`。服务重启会将未完成的本地任务标记为 `failed`，中断的 S3 上传标记为 `unknown`，已验证的本地副本仍可下载。导出慢时查看日志中的表名、已读取行数和耗时。PostgreSQL 导出事务内的单条 SQL 时限仍为 120 秒。
- **统一加密格式**。默认 `VIORKA_BACKUP_FORMAT=v3`，读端兼容 V1 单块与 V2 分帧。V3 的单个 `.backup` 使用 `<db>.backups/encryption.key`（32 字节 AES-256-GCM），每个 64 MiB 逻辑段内逐帧 gzip 并加密。每帧至多 256 KiB，鉴别格式、备份 ID、总长、段号、帧号和帧明文长度，末尾有认证空帧。紧凑快照限 1 GiB，恢复展开限 8 GiB 和 2,400 万行成员小时记录。排除监控不会去掉成员历史和按日流量。创建前要留出完整试恢复的临时空间。恢复预检仍在 HTTP 请求内执行，时限为 30 分钟。
- **下载**。控制台先用带会话的 `HEAD` 确认备份可读，再交给浏览器下载。代理应允许同一路径的 `HEAD`、`GET` 和 `Range` 请求，下载时限为 15 分钟。请在浏览器中确认保存结果。
- **临时文件**。备份、预检和启动恢复在私有目录内处理明文。Unix 上启动时会清理遗留的 `.capture-*`、`<db>.restoring-*` 中可确认的临时文件及旧版暂存文件，仅处理本进程用户持有的私有文件。符号链接、未知内容、恢复计划、密钥和 `.before-restore-*` 保护副本会保留。异常退出后请检查启动日志和卷中剩余文件。
- **兼容与回滚**。旧程序不能读取 V3。升级前将最近验证过的旧备份及元数据保存在自动清理范围之外，密钥另行安全保管。回退写入可配置 `VIORKA_BACKUP_FORMAT=v2` 后重启。仅在完整普通快照不超过 256 MiB 且目标程序支持该迁移序列时，才可用新写出的 V2 进行旧版本恢复。超过限制会失败，不会删减成员历史。
- **定时与保留策略**。支持 5 段 UTC Cron（默认 `0 3 * * *`）、保留天数（默认 14）与最大份数（默认 0 不限）。计划到期时先创建快照，再逐项清理，总时限 30 分钟。服务在线期间，执行器忙碌时错过的一个或多个计划点会在空闲后合并执行一次。停机、策略禁用或策略版本变更前错过的计划点不补跑。关闭自动备份后仍每分钟尝试清理。单轮清理限时 30 秒，遇到其他备份操作占用时跳过本轮，恢复计划中的快照受保护。手动备份已经保存但清理失败时，控制台单独提示清理异常。定时备份或清理失败会记录服务日志、审计并经已配置的告警渠道通知。
- 单个 `.record` 无法读取时，备份列表标记该条记录，其他记录仍可下载和按策略保留。若现有备份归档或加密的远端元数据缺少对应的 `.backups/encryption.key`，请从安全副本恢复原密钥，然后再创建或清理备份。
- 最大份数分别适用于本地成功快照和已确认上传的 S3 副本。上传失败或关闭 S3 后，仍保留最近成功上传的记录及其本地文件，直到新的远端副本替代它们或达到保留天数。
- **可选 S3 远端副本**。单次上传请求限时 8 分钟，单个远端删除连同重试限时 15 秒。支持 AWS S3 或兼容 HTTPS Endpoint（可配 Region、Bucket、前缀与 Path-style），仅上传加密 `.backup`，**不上传任何密钥**。Secret Access Key 使用 `.engine-key` 加密保存，备份记录分别显示本地和远端状态，上传失败后仍可下载、恢复本地文件。迁移主机时必须另行安全备份 `.backups/encryption.key`、`.record` 元数据与 `<db>.engine-key`。
- **重启恢复流程**：
  1. 管理员在「系统设置 → 备份」选择快照并验证当前密码，写入 `.backups/restore.json`。重启前可通过 `DELETE /api/v1/backups/restore` 取消。若其他备份操作正在执行，接口返回 `409 backup_busy`，计划仍然有效，请在重启前重试并确认取消成功。
  2. 停止并重新启动唯一的 Panel 进程。
  3. 启动时验证快照完整性与迁移校验和。快照含有业务密文且缺少 `.engine-key` 时，Panel 保留恢复计划，补回原密钥后可重新启动。校验通过后先保存 `.before-restore-*` 副本，再替换 SQLite 文件或在 PostgreSQL 单事务内分批导入业务表。
  4. `PrepareRestoredSnapshot` 自动执行安全清理：清空活跃会话/挑战/邀请/告警队列与状态、清除 S3 与外部告警渠道密钥、关闭自动备份与 Agent 自动更新、吊销注册与订阅令牌、将执行中任务标为失败、并将托管引擎标记为待恢复核对（详见 [客户端订阅](SUBSCRIPTIONS.md#从备份恢复)）。
  5. 若快照或密钥校验失败，进程中止启动并保留原库；排查无果时可离线删除 `.backups/restore.json` 恢复正常启动。

## 节点 IP 地区解析与可信代理

### 本地 MaxMind GeoIP

```dotenv
VIORKA_GEOIP_DATABASE=/absolute/path/to/GeoLite2-City.mmdb
```

- 仅接受 City 类型 MMDB（不自动下载）；显式配置了缺失、损坏或非 City 数据库时拒绝启动。
- 同时用于节点公网 IP 与登录来源 IP 解析，优先本地化 `zh-CN`，回退 `en`；更新文件时请勿原地覆盖已打开的 MMDB，替换后重启 Panel。

### 节点在线兜底（IPinfo）

```dotenv
VIORKA_IPINFO_FALLBACK=true
VIORKA_IPINFO_TOKEN=
```

- 仅作用于节点公网 IP（不用于登录历史 IP），当本地查询未命中国家代码时调用 `https://ipinfo.io/<IP>/json`（3 秒超时、禁止重定向、64 KiB 响应上限，Token 经 `Authorization: Bearer` 发送）。
- 内存缓存上限 4096 个 IP，失败最多重试 3 次，不阻塞节点查询接口。

### 可信代理与登录 IP

未配置 `VIORKA_TRUSTED_PROXIES` 时直接使用 TCP 对端 IP；配置后（最多 32 个 CIDR，禁止 `/0`）从右向左沿 `X-Forwarded-For` 解析客户端真实 IP（最多 32 跳、单头不超过 2048 字节）。

## 中转线路公网探测点

Panel 在托管 Realm 确认运行后按线路传输协议检查公网入口。未混淆的 Hysteria2 和 TUIC 线路要求探测点收到与请求匹配的 QUIC 版本协商响应。独立网络上的 Panel 或 Viorka 外部探测程序支持此检查。现有标准 HTTPS CONNECT 代理可继续验证 TCP。

Hysteria2 落地启用 Salamander 时，需要使用独立网络上的 `VIORKA_RELAY_PROBE_SOURCE=panel`。Panel 使用混淆密码与已授权的中转入口完成 QUIC 握手并验证落地证书，外部探测点不会收到密码。

| 部署网络 | 配置方式 |
| --- | --- |
| Panel 具备独立外网视角且与入口不在同网段 | `VIORKA_RELAY_PROBE_SOURCE=panel` |
| Panel 与入口同内网、共享 NAT 或网络关系不确定 | `VIORKA_RELAY_PROBE_SOURCE=https://probe.example.net:8443` 并设置 `VIORKA_RELAY_PROBE_AUTH_FILE=/run/secrets/probe-auth`（单行 `Basic ...` 或 `Bearer ...`） |

`make build` 生成 `bin/viorka-relay-probe`。在独立网络的探测主机上放置匹配目标系统的二进制、TLS 证书、授权文件和目标白名单。白名单每行一个允许的公网数字 IP 与端口，IPv6 地址用方括号包裹。确保 Panel 能以配置的 HTTPS 域名验证探测点的 TLS 证书。在探测点上执行以下命令，并把监听地址替换为已授权的接口地址。

```sh
./viorka-relay-probe -listen 192.0.2.10:8443 -cert tls.crt -key tls.key -auth-file probe-auth -allow-file targets.txt
```

探测程序用 `CONNECT` 检查 TCP，用 `POST /v1/probe/quic-vn` 检查 UDP。它校验凭证、数字目标白名单与本机网段，最多同时执行 4 次握手。

- 留空时探测点不可用，中转线路不会进入订阅分发。
- Panel 侧使用系统 DNS 解析客户端域名并严格校验全部返回 IP 属于授权公网地址（拒绝私网、特殊保留段及 `.localhost`/`.local`/`.internal`/`.arpa`/`.onion`），向外部代理发起 `CONNECT` 时只传递核准后的数字 IP 与端口。
- `panel` 模式下会比对本机网卡网段，拒绝与目标或入口处于同一本地网段的探测。
- 单 Panel 并发 1 个公网探测任务，总超时 12 秒，单次拨号 2.5 秒，最多 2 轮、每轮最多 4 个 IP，建连成功即关闭。
