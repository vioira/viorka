# 客户端订阅

Viorka 订阅系统将用户明确选中的已发布托管服务（及已验证的 Realm 中转入口）按客户端格式输出为配置文件或节点列表。实现位于 `internal/subscription/`、`internal/storage/subscription_*.go` 与 `internal/httpapi/subscription*.go`。

## 支持范围与兼容性边界

在订阅中选中需要的应用规则并保存，即可复制自动识别链接或对应格式的专用链接。已有订阅需手动选中新规则。各格式的导入位置如下。

| 客户端 | `format` | 导入方式 |
| --- | --- | --- |
| Shadowrocket | `shadowrocket` | 添加「Subscribe / 订阅」节点，填入链接。响应为 Base64 编码的节点分享链接列表。 |
| Quantumult X | `quantumult-x` | 将链接添加至节点资源（`[server_remote]`），使用原生节点行。 |
| Surge | `surge` | 在策略组中将链接设为外部策略列表（`policy-path`）。原生 VLESS 需要 Surge iOS 6.0.0 或 Mac 6.12.0 及以上版本。 |
| Stash | `stash` | 导入远程 YAML 配置，内含节点、选择组和分流规则。 |
| 通用 | `generic` | 在客户端中添加 Base64 订阅。解码后每行一条对应协议的分享链接。 |
| Mihomo | `mihomo` | 导入远程 YAML 配置。 |
| sing-box | `sing-box` | 导入远程 JSON 配置。 |
| Loon | `loon` | 导入远程配置。 |

客户端语法参考见 [Quantumult X 示例配置](https://github.com/crossutility/Quantumult-X/blob/master/sample.conf)、[Loon 单节点配置](https://nsloon.app/docs/Node/)、[Surge 策略文档](https://manual.nssurge.com/policies/overview.html) 和 [Stash 代理协议文档](https://stash.wiki/en/proxy-protocols/proxy-types)。

- **导出协议**。直连订阅支持已应用、已启用且配置了公网端点的 VLESS REALITY、Shadowsocks TCP（含 SS 2022）、SOCKS5、HTTP、Hysteria2 和 TUIC v5。SOCKS5、HTTP 仅填写本地监听地址时可用作节点本机直连。
- **中转入口**。上述六种协议均可作为托管 Realm 线路的落地。订阅使用 Realm 的公网地址和端口，并保留落地协议的认证和加密参数。Realm 确认运行后，落地配置和公网映射仍须匹配。TCP 线路需通过公网建连检查，Hysteria2 和 TUIC 线路需通过公网 QUIC 响应检查。
- **按客户端导出**。Quantumult X 跳过 Hysteria2 和 TUIC，Loon 跳过 TUIC。SS 2022 的 `2022-blake3-chacha20-poly1305` 仅在 Mihomo、sing-box 与通用格式中导出。混合订阅保留兼容服务的相对顺序，某格式没有可用服务时返回无可用服务错误。
- **Xray 的 VLESS REALITY 版本兼容过滤**（`internal/subscription/render.go`）：
  - `mihomo` 排除 `xray >= 26.7.11`（及未知版本）；
  - `sing-box` 排除 `xray >= 26.9.8`（及未知版本）；
  - 当前固定 Xray 版本为 `26.10.31`。导入时客户端还需支持服务端所要求的 REALITY TLS 握手；Stash 配置和分享链接会为较新的 Xray 节点标记 `support-x25519mlkem768=true`。通用订阅能否连接，取决于实际导入链接的客户端是否支持相应握手。
- **规模上限**：每名所有者最多 **500** 份订阅；单份订阅最多 **100** 个服务与 **100** 条应用规则；全局规则或模板达到 **100** 项后无法新建。升级时会保留已有条目，并补齐五种格式的内置项。

## 令牌、权限与访问记录

- **公开拉取入口**：`GET /api/v1/subscription-links/{token}`（可选 `?format=<上表格式标识>`），无须会话 Cookie，全局限流 **600 req/min**，响应头强制 `Cache-Control: private, no-store`、`Referrer-Policy: no-referrer`、`X-Content-Type-Options: nosniff`。
- **凭证保管**：64 位十六进制随机 Bearer 令牌，数据库同时保存 SHA-256 哈希（用于拉取鉴权）与 `.engine-key` 密文（用于 `GET /api/v1/subscriptions/{id}/link` 再次复制链接）。支持立即轮换（`rotate`）或吊销（`revoke`），但不撤回客户端已下载的节点凭据。
- **实时权限复核**：管理员可管理全部订阅，`operator` 管理自己创建的订阅，`viewer` 仅读取自己名下订阅。每次拉取都会重新校验订阅所有者的账号状态、角色以及对**所有仍存在的所选节点**的 `can_export` 权限；任一权限不足或无可用服务时整份拉取失败，绝不返回伪造空配置。
- **访问日志**：每份订阅最多保留最近 **20 条**记录（`GET/DELETE /api/v1/subscriptions/{id}/access`），记录时间、脱敏 User-Agent（剔除 URL、令牌、64 位十六进制串与 UUID，上限 1024 字节）、命中规则、格式与结果（`ok|forbidden|unrecognized|no_services|unavailable`），不记录访客 IP。

## 为普通用户分配订阅与中转

管理员在用户管理页选择「创建普通用户」，填写用户名和初始密码。管理员可以从已有用户的「管理分配」调整资源。每个账号可关联最多 100 份订阅及 100 条中转线路。普通用户登录后在 `/member` 查看两个额度的用量、已分配的隧道入口，并复制自己的订阅链接。
已被订阅使用的 Realm 中转入口需先从订阅移除，才能分配给普通用户。独享中转入口不会出现在订阅的可选服务中。

- **中转额度**累计分配给该用户的 Realm 入口流量。每条中转线路只可分配给一名用户。
- **订阅额度**累计关联订阅中独享直连服务的流量，同一账号多份订阅引用相同服务时只计一次。分配前请检查引用这些服务的所有订阅，将它们一起分配给同一账号。已分配的服务也可作为 Realm 落地，入口自动归属同一用户。直连只消耗订阅额度；经中转连接时，入口和落地分别按实测流量消耗中转额度和订阅额度。订阅自动包含有导出权限、通过公网验证且匹配所选落地的入口。中转额度耗尽时保留直连；订阅额度耗尽时两条路径均暂停。
- 两类额度分别设置流量上限、每月重置日和到期日。流量上限为 0 表示不限量。重置日可选 1 至 31 日，短月按月末当天 UTC 00:00 重置。到期日包含填写的当天，留空表示长期有效。修改重置日会保留本期已用流量。
- 达到流量上限或超过到期日，Panel 会暂停相应资源。订阅额度耗尽时，用户链接和该订阅原有的分发链接均停止提供配置。月度重置后，仍在有效期内的资源会自动恢复。已到期的额度需由管理员续期。节点侧变更需要 Agent 接收并成功应用任务。
- 用户收到独立订阅链接。取消关联会立即撤销该用户的链接。轮换、吊销订阅或从备份恢复时，用户链接随该订阅一起轮换或吊销。移除用户会终止登录和订阅访问，管理员可重新分配其资源。
- 客户端已下载的入站凭据独立于订阅令牌。将已有直连服务交给另一名用户前，请更新服务凭据并发布，或分配带有新凭据的专用服务。监听端口上的计量和在线记录按当前分配的用户归属。

## 应用规则与配置模板

### 应用规则（`/api/v1/subscription-rules`）

- 管理员维护按 `position` 排序的全局规则，每条规则含最多 32 个忽略大小写的 `contains` 或 `regex` User-Agent 条件，并绑定 `template_id`（输出格式由模板决定）。
- 内置规则按客户端 UA 匹配。Loon 初始停用；Shadowrocket、Quantumult X、Surge、Stash 初始启用。「通用」规则初始位于优先级末尾，选中后会接收未命中其他已选规则的请求。
- 支持通过 `POST /api/v1/subscription-rules/test` 测试 UA 匹配；显式 `?format=` 仅在订阅已选中且启用的对应格式规则存在时生效。

### 模板渲染与 Goja 沙箱（`/api/v1/subscription-templates`）

每种格式各有一份受保护的默认模板（格式创建后固定，默认模板不可删除），支持复制为自定义模板并保留最近 **10 个历史版本**（`/history`、`/restore`）。

单次渲染流水线：

1. **单遍变量替换**（模板正文上限 128 KiB，节点名不会被二次展开）：
   - `{{proxies}}`：Mihomo 或 Stash 的节点数组、sing-box 逗号分隔的出口对象、Loon / Surge / Quantumult X 原生节点行，或 Shadowrocket / 通用的逐行分享链接
   - `{{proxy_names}}`：节点名称列表（不含直连）
   - `{{proxy_choices}}`：节点名称 + `DIRECT` / `direct`
   - `{{default_proxy}}`：首个可用节点名
   - `{{port}}`：Mihomo 本机 mixed 端口
2. **条件正则替换**（最多 32 条 Go RE2 规则，支持按精确查询参数触发，最多 16 个查询参数）。内置 Loon 模板默认包含 `support-x25519mlkem768=true` 时将 `chrome` 替换为 `chrome147` 的规则。
3. **沙箱 JavaScript（Goja）**（脚本上限 16 KiB）：以严格模式函数体 `(function(config, context) { ... })` 执行，传入纯数据 `context = {userAgent, params}`（不含路由 token 与 `format`），无文件系统/网络/宿主 API，强制 **100 ms 超时**与 **128 层调用栈上限**，必须返回字符串。
4. **输出语法校验**（输出上限 2 MiB）：按格式检查单文档 YAML、JSON 对象、Loon 配置区块、原生节点行或对应协议的分享链接。Shadowrocket 与通用格式在替换、脚本和校验完成后，对整份链接列表做一次 Base64 编码。

管理员修改共享模板前可使用 `preview`（示例节点预览）、`impact`（受影响订阅分页）与 `compare`（脱敏真实对比，节点地址/端口/UUID/REALITY 参数在脚本执行前替换为示例值，差异单侧限 16 KiB）。

## 从备份恢复

数据库从备份恢复时，`PrepareRestoredSnapshot` 自动执行以下隔离措施：

1. 原子吊销全部现有订阅链接，并把所有托管引擎列入待恢复核对表（`subscription_restore_engines`），Panel 不会自动把备份中的旧目标推送到节点。
2. 管理者在「订阅 → 恢复核对」（`/api/v1/subscription-recovery`）发起 `check`（派发带 `recovery_check: true` 的只读 `engine.inspect`，要求 `engine.manage.v8` Agent）。
3. 若节点现状与面板最后成功发布一致则自动通过；存在差异时展示脱敏字段对比，由同时拥有 `can_manage` 与 `can_export` 权限的管理者确认 `adopt`（只更新 Panel 记录，不修改节点）。
4. 确认公网入口（`POST .../endpoint`）并在管理端重新签发订阅链接后恢复导出；若关联托管中转线路，还需待自动公网探测通过后恢复分发（见 [NAT 与托管中转](NAT_AND_RELAY.md#托管-realm-单跳线路)）。
