# 共享出口与 sing-box 分流

Viorka 支持集中管理共享出口配置，并在 `sing-box` 托管引擎中按顺序配置出站分流规则与内置 GeoIP/GeoSite 规则集。实现位于 `internal/proxy/outbounds.go`、`routing.go`、`geo_catalog.go`、`internal/storage/outbounds.go` 与 `protocol/v1/engine_routing.go`。

## 共享出口模型

共享出口存于 `outbound_configs`，所有密码与 UUID 均通过 `.engine-key` 静态加密；读取接口自动脱敏并仅返回 `has_password` / `has_uuid` 标志。

当前支持 4 种出口协议：

| 协议类型 | 认证与传输参数 | 约束 |
| --- | --- | --- |
| `vless` | 纯 TCP（`tls: false`）或 REALITY（`tls: true`、`public_key` 32B rawurl base64、`short_id` ≤8B hex、`server_name`、可选 `xtls-rprx-vision`、`fingerprint` ∈ `chrome`/`firefox`/`safari`/`edge`/`randomized`） | 可作为普通或 `final` 出口 |
| `socks` | SOCKS5 无 TLS，可选 `username` + `password` | 可作为普通或 `final` 出口 |
| `http` | HTTP CONNECT，可选 TLS + `server_name`，可选 `username` + `password` | **禁止作为 `final` 出口**，且仅允许绑定显式 `network: ["tcp"]` 的启用规则 |
| `shadowsocks` | `aes-128-gcm`、`aes-256-gcm`、`chacha20-ietf-poly1305`（口令）及 `2022-blake3-aes-128-gcm`（16B std b64）、`2022-blake3-aes-256-gcm` / `2022-blake3-chacha20-poly1305`（32B std b64） | 不支持插件；目标节点必须协商 `engine.outbound.shadowsocks.v1` 能力 |

### 分享链接解析（`POST /api/v1/outbounds/parse`）

- 支持 `socks5://`、`http://` 与 `https://` 代理地址。默认端口分别为 1080、80、443，HTTPS 启用到代理的 TLS。可携带百分号编码的用户名与密码、IPv6 方括号地址和 `#名称`。代理地址允许根路径，拒绝其他路径和查询参数。
- 支持 `vless://`（`tcp`/`raw`、`none`/`reality`，兼容 3x-ui 的 `spx` 与 `support-x25519mlkem768` 查询参数）与 `ss://`（明文或 base64url userinfo，拒绝插件与未知查询参数）。
- **绝不发起任何外部网络请求**；解析结果回填至编辑器由用户复核后保存。

### 管理接口与并发安全

- `GET /api/v1/outbounds`（viewer+）、`POST /api/v1/outbounds`、`PUT/DELETE /api/v1/outbounds/{id}`、`POST /api/v1/outbounds/{id}/copy`、`POST /api/v1/outbounds/{id}/preview`（operator+）。
- 列表和浏览器 WS 的 `listOutbounds` 支持组合筛选。`q`（最多 256 个 UTF-8 字节）仅按名称、服务器地址与端口、协议标签做不区分大小写的子串匹配。`protocol` 可选 `vless`、`socks`、`http`、`shadowsocks`。筛选时服务端逐条解密，凭据不参与匹配。按 ID 升序分页，`total` 为匹配总数，节点引用数只统计当前页的出口。
- 更新已有出口须先调用 `preview`，再提交预览返回的 `confirmation` 与当前版本。服务端复核影响范围及操作人对全部关联节点的管理权限。
- 删除时提交当前版本。草稿、在途操作或最后一次成功应用的配置仍引用该出口时，服务端返回 `409`。解除引用并应用相关配置后可重试删除。

## sing-box 分流规则

选择[仅 IPv4 出站](ENGINE_SERVICES.md#出站-ip-模式)后，sing-box 在自定义规则之前拒绝 IPv6 目标地址。引用的共享出口服务器须填写 IPv4 地址或能解析到 IPv4 的域名。草稿或发布目标仍在仅 IPv4 模式下引用该出口时，也不能将服务器改为 IPv6 地址。若由上游代理解析目标域名，远端使用的地址族取决于其自身配置。

分流配置仅适用于 `sing-box` 引擎（`xray` 与 `realm` 拒绝分流字段）：

- **规模上限**：单个 `sing-box` 实例最多引用 **32 个**共享出口、配置 **128 条**有序规则，全部启用规则累计最多引用 **128 个**去重 Geo 规则集。
- **全局项**：`final` 指定默认出口（`direct`、`reject` 或已选共享出口 ID）；`sniff` 控制协议嗅探开关。
- **匹配条件**（按规则顺序优先匹配）：
  - `inbound`（最多 32 个已启用入站服务 ID）
  - `domain`、`domain_suffix`、`ip_cidr`、`geoip`、`geosite`、`port`、`port_range`（`a:b` 格式）每项最多 64 个值
  - `network`（`tcp` / `udp`）
  - 独占兜底开关 `match_all`

## 内嵌 GeoIP / GeoSite 目录

目录文件编译内嵌于 `internal/proxy/geo/`，通过 `GET /api/v1/routing/geo-catalog` 提供给前端检索与校验：

- **GeoIP（`geoip.txt`）**：固定上游修订 `66c864fcfe1535549e0658569cb514dbd35756ba`，共 238 个代码及内置 `private`。
- **GeoSite（`geosite.txt`）**：固定上游修订 `d5d86605baca4b3941a4a4b3403aca36df2f4adf`，共 2,002 个代码。
- 目录可通过 `python3 scripts/generate_geo_catalog.py` 按固定上游 Commit SHA 重新生成；运行期 Panel 不从外网拉取目录。
