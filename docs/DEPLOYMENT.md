# 部署与运维手册

Viorka Panel 为单 Go 进程，直接在同一端口提供 Web 页面、REST API、OpenAPI 文档、SSE、浏览器 WebSocket 与 Agent HTTPS/WSS 入口。静态资源位于 `VIORKA_WEB_DIR`（默认 `web/dist`），不嵌入 Go 二进制。

## Docker Compose 部署

`deploy/compose.yaml` 默认使用多架构镜像 `ghcr.io/vioira/viorka:latest`（支持 `linux/amd64` 与 `linux/arm64`），也可基于 `deploy/Dockerfile` 本地构建。

在仓库根目录创建 `deploy/.env`：

```dotenv
VIORKA_ORIGIN=https://panel.example.com
VIORKA_BIND_IP=0.0.0.0
VIORKA_PORT=443
VIORKA_TLS_DIR=/absolute/path/to/tls
```

- `VIORKA_TLS_DIR` 以只读挂载到 `/app/tls`，须包含 `fullchain.pem` 与 `privkey.pem`（建议目录 `0700`、私钥 `0600`）。证书更新后需重启容器生效。
- 容器基于 `gcr.io/distroless/static-debian12:nonroot`，以 `0:0` 运行以读取宿主机 root 持有的证书并写入数据卷，同时移除全部 Linux capabilities（`cap_drop: [ALL]`、`no-new-privileges: true`）、根文件系统只读（`/tmp` 64m tmpfs）、`stop_grace_period: 30s`。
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

- 透传 `Host`、`Authorization` 与 WebSocket `Upgrade` / `Connection` 头；
- 对 `/api/v1/events`、`/api/v1/metrics/events`、`/api/v1/status/events` 关闭响应缓冲（`proxy_buffering off`）；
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
- `deploy/systemd/viorka-server.service.example` 仅提供基础单元模板，生产使用前请按实际路径、TLS 与环境变量调整。

## 公开 Origin 切换与多浏览器来源

### 公开 Origin 迁移（`panel.origin.v1`）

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

## 备份、S3 副本与重启恢复

备份由 `internal/settings/backups.go` 管理，目录固定为 `<VIORKA_DATABASE>.backups/`（`0700`），文件权限 `0600`：

- **统一加密格式**：SQLite 与 PostgreSQL 均导出为一致性 SQLite 快照，经一致性校验后使用 `<db>.backups/encryption.key`（32 字节 AES-256-GCM，AAD 为备份 ID）加密保存为 `.backup`；单快照明文上限 **256 MiB**。
- **定时与保留策略**：支持 5 段 UTC Cron（默认 `0 3 * * *`）、保留天数（默认 14）与最大份数（默认 0 不限）；后台每分钟执行过期与超额清理（即使关闭自动备份仍继续清理，处于恢复计划中的快照受保护）；停机错过的 Cron 不补跑。
- **可选 S3 远端副本**：支持 AWS S3 或兼容 HTTPS Endpoint（可配 Region、Bucket、前缀与 Path-style），仅上传加密 `.backup`，**不上传任何密钥**。Secret Access Key 使用 `.engine-key` 加密保存，本地文件仍用于下载与恢复；迁移主机时必须另行安全备份 `.backups/encryption.key`、`.record` 元数据与 `<db>.engine-key`。
- **重启恢复流程**：
  1. 管理员在「系统设置 → 备份」选择快照并验证当前密码，写入 `.backups/restore.json`（重启前可通过 `DELETE /api/v1/backups/restore` 取消）。
  2. 停止并重新启动唯一的 Panel 进程。
  3. 启动流程验证快照完整性与迁移校验和，保留 `.before-restore-*` 副本后替换 SQLite 文件（或在 PostgreSQL 单事务内清空并导入全部业务表）。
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

Panel 在托管 Realm 确认运行后按线路传输协议检查公网入口。TCP 线路支持下列两种探测点。Hysteria2 和 TUIC 线路需要具备独立外网视角的 Panel，通过 UDP 收到与请求匹配的 QUIC 版本协商响应后才可分发。HTTPS CONNECT 探测点只支持 TCP。

| 部署网络 | 配置方式 |
| --- | --- |
| Panel 具备独立外网视角且与入口不在同网段 | `VIORKA_RELAY_PROBE_SOURCE=panel` |
| Panel 与入口同内网、共享 NAT 或网络关系不确定 | `VIORKA_RELAY_PROBE_SOURCE=https://probe.example.net:8443` 并设置 `VIORKA_RELAY_PROBE_AUTH_FILE=/run/secrets/probe-auth`（单行 `Basic ...` 或 `Bearer ...`） |

- 留空时探测点不可用，中转线路不会进入订阅分发。
- Panel 侧使用系统 DNS 解析客户端域名并严格校验全部返回 IP 属于授权公网地址（拒绝私网、特殊保留段及 `.localhost`/`.local`/`.internal`/`.arpa`/`.onion`），向外部代理发起 `CONNECT` 时只传递核准后的数字 IP 与端口。
- `panel` 模式下会比对本机网卡网段，拒绝与目标或入口处于同一本地网段的探测。
- 单 Panel 并发 1 个公网探测任务，总超时 12 秒，单次拨号 2.5 秒，最多 2 轮、每轮最多 4 个 IP，建连成功即关闭。
