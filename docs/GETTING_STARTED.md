# 入门指南

本指南说明如何在本地运行 Viorka Panel、初始化管理员账号、配置 PostgreSQL 与前端开发服务，以及完成节点单机或批量注册。

## 环境要求

- **Go**：`1.26.0` 及以上（见 `go.mod`）
- **Node.js / pnpm**：Node 22 + pnpm 11（见 `web/package.json`）
- **Python 3**（可选）：用于运行协议校验、Schema 检查与代码生成脚本，依赖见 `scripts/requirements-dev.txt`

## 启动 Panel 后端

```bash
cp .env.example .env
go run ./cmd/server
```

验证服务存活与版本：

```bash
curl -fsS http://127.0.0.1:8080/healthz
curl -fsS http://127.0.0.1:8080/readyz
curl -fsS http://127.0.0.1:8080/api/v1/version
```

- 默认监听 `127.0.0.1:8080`，默认数据库为 `data/viorka.db`（SQLite WAL），默认公开地址 `VIORKA_ORIGIN=http://127.0.0.1:8080`。
- `.env` 位于启动工作目录，也可通过 `VIORKA_ENV_FILE` 指定路径；系统进程环境变量优先于文件值，文件仅做字面量解析，不执行 Shell 展开。
- 非回环地址监听时，必须配置 `VIORKA_TLS_CERT` + `VIORKA_TLS_KEY` 与 `https://` 的 `VIORKA_ORIGIN`，或显式启用 `VIORKA_PROXY_TERMINATES_TLS=true`（此时仍要求 `https://` Origin 且不得提供 TLS 证书路径）。

### 管理员初始化

首次空库启动自动创建管理员用户（用户名取 `VIORKA_ADMIN_USERNAME`，默认 `admin`）：

- 未设置 `VIORKA_ADMIN_PASSWORD_FILE` 时，服务端生成 24 字节随机密码（`base64.RawURLEncoding`），写入 `<VIORKA_DATABASE>.initial-password-*`（`0600`），日志仅输出文件路径。
- 若提供 `VIORKA_ADMIN_PASSWORD_FILE`，文件必须是 `0600`（`perm & 0077 == 0`）的普通文件且不超过 1024 字节。
- 数据库已有任意用户时跳过初始化，不重置密码。

### 为浏览器访问和登录启用 Turnstile

1. 在 Cloudflare Turnstile 创建小组件，将实际访问 Panel 的主机名加入允许列表，取得 Site Key 和 Secret Key。
2. 以管理员身份进入「系统设置 → 安全」，填写密钥并选择「首次访问时验证」或「登录时验证」。两项默认关闭，任一项开启都需要完整密钥。更新其他选项时，Secret Key 留空可沿用现有密钥。
3. 用新浏览器会话访问公开状态页或直接打开后台链接。「首次访问时验证」覆盖所有浏览器页面，通过后回到原地址。同一浏览器会话在同站点共享访问凭证，最多有效 12 小时。只开「登录时验证」时，密码和通行密钥每次登录都需要验证。两项同时开启时，有效的首次访问验证也满足登录要求。

升级后，原先两个开关都开启的实例仅启用登录验证，其余组合保持免验证。已保存的密钥继续可用。

## 环境变量一览

配置加载与校验位于 `internal/platform/config/`：

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `VIORKA_ENV_FILE` | `.env`（可选） | 环境配置文件路径；显式设置时文件必须存在 |
| `VIORKA_LISTEN` | `127.0.0.1:8080` | HTTP/HTTPS 监听地址 |
| `VIORKA_ORIGIN` | `http://127.0.0.1:8080` | 首次启动写入数据库的公开 Origin（不含路径/查询/userinfo） |
| `VIORKA_ALLOWED_ORIGINS` | 空 | 额外可信浏览器 Origin，逗号分隔，最多 32 项，禁止通配符 |
| `VIORKA_CERTIFICATES_DIR` | 空 | 证书库扫描的只读绝对目录。每个一级子目录放置 `fullchain.pem` 与 `privkey.pem`，也可直接指定 Certbot 的 `live` 目录，需保证同级 `archive` 对 Panel 只读可访问。 |
| `VIORKA_CERTIFICATE_SCAN_TOKEN` | 空 | 续期钩子专用令牌，可用 `openssl rand -hex 32` 生成。配置后重启 Panel，以 `Authorization: Bearer <token>` 向 `POST /api/v1/certificates/scanner/trigger` 发送无请求体的 HTTPS 请求。扫描全部成功返回 204。 |
| `VIORKA_TLS_CERT` / `VIORKA_TLS_KEY` | 空 | Go 原生 TLS 证书与私钥路径，须成对配置（强制 TLS 1.2+） |
| `VIORKA_PROXY_TERMINATES_TLS` | `false` | 设为 `true` 表示由受信任反向代理终止 TLS |
| `VIORKA_TRUSTED_PROXIES` | 空 | 可信代理 CIDR 列表（最多 32 项，禁止 `/0`），用于解析 `X-Forwarded-For` |
| `VIORKA_DATABASE_DRIVER` | `sqlite` | 数据库驱动：`sqlite` 或 `postgres` |
| `VIORKA_DATABASE` | `data/viorka.db` | SQLite 路径；PostgreSQL 模式下作为 `.engine-key`、`.backups/` 等本地文件前缀 |
| `VIORKA_BACKUP_FORMAT` | `v3` | 新备份使用的格式，可选 `v3` 或 `v2`。两种配置均可恢复 V1、V2 和 V3。回退前请核对[容量和版本限制](DEPLOYMENT.md#备份s3-副本与重启恢复) |
| `VIORKA_DATABASE_URL` | 空 | PostgreSQL 16+ 连接 URL（仅 `postgres` 驱动允许） |
| `VIORKA_DATABASE_READ_URL` | 空 | 可选 PostgreSQL 历史遥测只读副本 URL，与主库使用同一数据库和 schema |
| `VIORKA_WEB_DIR` | `web/dist` | Go 托管的静态 Web 目录 |
| `VIORKA_ADMIN_USERNAME` | `admin` | 初始管理员用户名（最长 64 字节） |
| `VIORKA_ADMIN_PASSWORD_FILE` | 空 | 可选初始管理员密码文件路径 |
| `VIORKA_TELEMETRY_V3` | `true` | Telemetry v3 接入开关 |
| `VIORKA_GEOIP_DATABASE` | 空 | 本地 MaxMind GeoLite2/GeoIP2 City `.mmdb` 路径 |
| `VIORKA_IPINFO_FALLBACK` | `false` | 仅限节点 IP 的 `ipinfo.io/<IP>/json` 在线地区兜底 |
| `VIORKA_IPINFO_TOKEN` | 空 | 可选 IPinfo Bearer Token |
| `VIORKA_RELAY_PROBE_SOURCE` | 空 | 中转公网探测点：`panel`、Viorka HTTPS 外部探测程序或 TCP 专用 HTTPS CONNECT 代理地址 |
| `VIORKA_RELAY_PROBE_AUTH_FILE` | 空 | 外部探测点凭证文件（单行 `Basic ...` 或 `Bearer ...`） |

## 启动前端开发服务

```bash
cd web
pnpm install --frozen-lockfile
pnpm run dev
```

- Vite 默认监听 `https://127.0.0.1:8143`（可通过 `VITE_HOST`、`VITE_PORT`、`VITE_TLS_CERTIFICATE`、`VITE_TLS_PRIVATE_KEY` 覆盖；未配证书时由 `@vitejs/plugin-basic-ssl` 在 `.cert/` 生成自签证书）。
- `/api`（含 WebSocket）与 `/healthz` 自动代理到 `http://127.0.0.1:8080`。
- 若从 Vite 地址访问后端，需在 `.env` 中将 Vite 地址加入 `VIORKA_ALLOWED_ORIGINS`（如 `https://127.0.0.1:8143`）并重启后端。
- 生产环境使用 `pnpm --dir web run build` 构建静态文件到 `web/dist`，由 Go 进程直接托管，无需单独的静态文件服务器。

## PostgreSQL

默认使用 SQLite；切换到 PostgreSQL 16+ 时配置如下：

```dotenv
VIORKA_DATABASE_DRIVER=postgres
VIORKA_DATABASE_URL=postgresql://viorka:password@db.example.com:5432/viorka?sslmode=verify-full
VIORKA_DATABASE=data/viorka.db
```

- 服务端要求 PostgreSQL 版本 `>= 16`，未指定 `sslmode` 时默认使用 `verify-full`。
- 仍为**单 Panel 进程**模型，写池为 1 个连接，独立的主库只读池最多 4 个连接。配置历史遥测副本时另建最多 4 个连接的只读池。
- `VIORKA_DATABASE` 在 PostgreSQL 模式下仍用于定位本地私有文件：`<prefix>.engine-key`、`<prefix>.backups/`、`<prefix>.initial-password-*` 与恢复前副本，部署时须持久化对应目录。

## 批量自动注册与节点改名

### 通用安装与卸载命令

单节点、批量注册和换钥重注册都可直接点击「复制安装命令」，无需选择操作系统。长命令会自动分行，请保留换行，一次粘贴全部内容后按回车。脚本自动识别系统和架构。

- Linux、FreeBSD、macOS 使用 root 的 `sh`、`ash`、`bash` 或 `zsh`，执行 `install.sh`。Linux 后台安装要求 `HOME=/root`。如果 OpenWrt 或 NWRT 的 BusyBox `ash` 在回车后仍停在 `>`，按 `Ctrl+C` 取消输入，重新复制完整命令。
- Windows 使用管理员权限的 64 位 Windows PowerShell 5.1 或 PowerShell 7，执行 `install.ps1`。请勿直接在 `cmd.exe`、`fish` 或 `csh` 中粘贴。

安装命令和注册令牌默认隐藏，可点击「查看命令与令牌」核对。令牌通过标准输入传给安装器，完整命令仍可能保存在剪贴板和终端历史中，请勿分享。脚本从 GitHub 的 `vioira/viorka-agent` 仓库 `main` 分支下载。安装和卸载均可在「高级选项」选择可信的 GitHub 下载代理，Agent 仍直连 Panel。使用前请确认配套脚本和发行文件已发布。

管理员在「节点详情 → 设置 → Agent 与运行」复制通用卸载命令，在目标节点执行。命令无需令牌，只移除受管 Agent 服务和程序，保留本地配置、身份、账本、代理服务和 Panel 节点记录。

### 单节点注册

管理员在控制台「节点 → 添加节点」创建预建节点，Panel 生成有效期 15 分钟的单节点一次性注册令牌（64 字符十六进制）。在目标主机通过标准输入向 `viorka-agent` 安装脚本或 `viorka-agent register --token-stdin` 传入令牌，调用 `POST /api/v1/agents/register`（兼容 `POST /api/v1/agents/enroll`）绑定节点与 Ed25519 公钥。

生成令牌前可填写节点域名、选择一个分组和多个标签，也可在搜索框中输入名称并新建分类。新分类默认不公开，随节点一起保存。域名留空时，新建服务和中转线路使用节点公网 IP。

展开「费用与续期」可填写每期总价、货币、计费周期和到期日期。费用和到期日期可分别设置。到期日期留空表示永不过期，填写后按浏览器所在时区当天 23:59:59 记录。租期到期不会自动续费或停用节点。

「流量与配额」可设置每周期额度和计费方向。展开「账期与网卡」可修改每月重置日期、时间、时区和统计网卡。默认双向计费，每月 1 日 00:00 UTC 重置，网卡留空使用默认过滤规则。额度为 0 表示不限额，非零额度用于用量提示。Agent 首次连接后接收配置，可在节点设置中查看应用状态。

### 选择运行模式

安装时默认自动适配。FreeBSD、macOS 和 Windows 仅支持 amd64 和 arm64 纯探针，分别使用 rc.d、launchd 和 Windows 服务。

支持托管引擎的 Linux amd64 或 arm64 主机全新安装时，可在「高级选项 → 运行模式」指定单引擎。命令会附加 `--engine=sing-box`、`--engine=xray` 或 `--engine=realm` 之一，与 `--probe-only` 互斥。此选项只限制后续部署范围，安装 Agent 时不会自动安装引擎。若已有配置，请在节点本地调整并重新连接。参见[引擎版本与能力边界](ENGINE_SERVICES.md#引擎版本与能力边界)。

Linux 新装时可在「高级选项 → 运行模式」选择「仅运行探针」，命令会附加 `--probe-only`。使用 procd 的 OpenWrt 系列路由器（含 NWRT）后台新装会自动启用。Linux ARMv6、ARMv7、MIPS 32/64 位大端和小端，以及群晖 DSM 只运行探针，前台与后台安装均自动开启。该选项需要配套版本的安装器和 Agent。已有配置需在节点本地设置 `"probe_only": true` 并移除 `engine` 和 `engine_session_limits`，更新后继续使用已有身份。

Panel 依据管理连接握手结果展示引擎管理能力。在线且已握手的节点返回布尔字段 `engine_capable`，离线或尚未协商时省略。能力不可用时保留引擎历史，禁止部署。主机监控和网络探测沿用原有设置。

在路由器上建议在流量设置中精确选择出口网卡，避免把同一笔流量在物理口、网桥和拨号口上重复计入。纯探针常规写盘合并至约每 5 分钟一次，日流量对账可能稍迟显示。设备断电且网卡计数器清零时，最后一次保存后的流量可能缺失。

使用 procd 的 OpenWrt / NWRT ARM64、AMD64 节点可在纯探针模式下使用面板升级。旧版直启服务（包括 v0.5.1 和 v0.6.0）可直接迁移到支持 procd 签名更新的发行版。下载并核验配套的新版官方安装器后，在节点上以 root 执行一次 `sh install.sh install`。沿用原配置和身份，无需注册令牌。下载需要代理时，可附加 `--github-proxy=<HTTPS 前缀>`。

无 init 容器和 PRoot 节点若使用 v0.6.4、v0.6.5 等直启版本，也需要用 v0.6.6 或更高版本的官方安装器和签名版 Agent 原地更新一次。运行环境需能识别为容器并支持 pidfd 和 POSIX 文件锁。容器整体重启后需显式启动服务。

重连后在「Agent 健康」确认支持签名升级，再到「设置 → Agent 与运行」开启自动更新。自动更新默认关闭，已是最新版时也可开启。手动升级需要节点在线、有更高的可用稳定版且没有在途更新任务。FreeBSD、macOS、Windows、ARM32、MIPS、DSM 和前台运行的探针继续使用安装器更新。设备和空间要求见 [Agent 安装说明](https://github.com/vioira/viorka-agent/blob/main/packaging/README.md)。

### 批量自动注册

管理员可在「节点 → 更多 → 批量注册令牌 → 创建令牌」创建共享批量令牌，对应接口为 `POST /api/v1/node-registration-tokens`。

- 有效期 `1–720` 小时，配额 `1–10000` 次，令牌明文使用 `.engine-key` 静态加密保存。
- 创建时可选一个分组和多个标签，也可直接新建私有分类。每台新节点首次注册时自动加入这些分类。重试注册会保留手动调整过的分组和标签。
- 分类改名会同步到令牌。删除分类会一并移除令牌上的关联。未配置分类的令牌和升级前创建的令牌仍按原有方式注册。
- 有效期内未撤销的令牌可通过「查看命令」再次读取（`GET /api/v1/node-registration-tokens/{id}/secret`，响应头 `Cache-Control: no-store`）。有剩余配额时可把同一条安装命令粘贴到多台不同系统的新节点。
- 节点调用 `POST /api/v1/agents/register` 使用批量令牌注册时，Panel 自动创建节点记录并绑定该节点的 Ed25519 公钥，扣减配额并记录 `node_registrations`。
- 撤销令牌仅阻止后续新节点注册，不影响已注册节点。

### 节点改名与重注册

- **节点改名**：`PATCH /api/v1/nodes/{id}` 使用 `expected_name` 做乐观并发校验，防止覆盖他人并发修改。
- **换钥重注册**：`POST /api/v1/nodes/{id}/reenrollment` 仅允许在节点离线且无未完成任务时触发（否则返回 `409 reenrollment_conflict`），签发 15 分钟换钥令牌并清理旧遥测状态。
- **身份吊销**：`POST /api/v1/nodes/{id}/revoke` 禁用节点、吊销凭证、删除会话与挑战、取消活动任务并断开在线 WSS。

### 移除不再使用的离线节点

管理员可以在节点详情的「设置 → 凭据与安全」中选择「移除节点」，或在节点列表勾选离线、已禁用的节点后选择「删除节点」。勾选「一并清理服务依赖和未完成任务」，核对节点名称后点击「移除节点及服务」。普通批量删除被任务或配置依赖阻止时，也可在结果弹窗中选择「处理离线节点」，再勾选清理选项并确认。

此操作只清理面板记录。节点的 Agent 凭据失效，关联服务、以该节点为入口的中转线路及未完成任务被移除，审计记录保留。面板会自动从个人订阅中移除这些服务和中转入口，原订阅链接不变。面板无法停止失联主机上的进程或撤销主机上的代理凭据。若其他入口仍引用该节点作为落地，请先在入口侧更换落地并确认发布，或撤除后删除相关线路。入口节点也已弃用时，可将入口和落地一起勾选。互为中转落地的节点请放在同一批次。

单台和批量离线移除均使用 `POST /api/v1/nodes/batch-delete`，请求体为 `{"node_ids":["<节点 ID>"],"retire_offline":true}`。面板逐台检查管理连接和节点状态，拒绝已连接、正在握手、在线或待注册的节点（`node_not_offline`），以及被其他入口引用的落地节点（`node_relay_landing`）。每批最多 256 台。面板会在同一事务中复查本批因中转依赖被阻止的落地节点。若仍有外部入口引用，或复查时组内节点状态发生变化（`node_group_changed`），这组节点均保留。请按 `deleted_ids` 和 `failed` 核对各节点结果。省略 `retire_offline` 时沿用普通删除的依赖和任务检查。

## 快速验收

```bash
./scripts/validate.sh
go test -race ./...
pnpm --dir web run typecheck
pnpm --dir web run test
pnpm --dir web run build
```

本地 Agent 联调使用真实 Agent CLI 和 Panel 的 Go 进程测试。构建二进制、设置 `VIORKA_TEST_AGENT_BINARY` 并运行注册、Origin 迁移与 Telemetry 测试的命令见[双进程 Agent 联调](DEVELOPMENT.md#4-双进程-agent-联调可选)。
