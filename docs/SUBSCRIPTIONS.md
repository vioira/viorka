# 客户端订阅

Viorka 订阅系统将用户明确选中的已发布托管服务（及已验证的 Realm 中转入口）聚合输出为 **Mihomo YAML**、**sing-box JSON** 或 **Loon 远程配置**。实现位于 `internal/subscription/`、`internal/storage/subscription_*.go` 与 `internal/httpapi/subscription*.go`。

## 支持范围与兼容性边界

- **输出格式**：仅支持 `mihomo`（`application/yaml`）、`sing-box`（`application/json`）、`loon`（`text/plain`，用于 Loon **远程配置**导入，非远程节点列表）。当前不提供 Base64 批量 `vless://` 链接、Shadowrocket、Surge 或 Quantumult X 格式。
- **导出协议**。仅导出已发布的 **VLESS + TCP + REALITY + `xtls-rprx-vision`（`fp=chrome`）** 服务及其符合分发条件的 Realm 中转入口。中转节点使用入口公网地址和端口，以及落地服务的 REALITY 参数。中转首次进入订阅时，Realm 须已确认应用且运行，落地配置和公网端口映射须仍匹配，且公网 TCP 探测已通过。入口内部周期探测可在此后首次调度。
- **Xray 版本兼容过滤**（`internal/subscription/render.go`）：
  - `mihomo` 排除 `xray >= 26.7.11`（及未知版本）；
  - `sing-box` 排除 `xray >= 26.9.8`（及未知版本）；
  - 因当前固定 Xray 版本为 `26.10.31`，其服务仅可导出至 `loon`，其余客户端兼容性仍需按实际版本验证。
- **规模上限**：每名所有者最多 **500** 份订阅；单份订阅最多 **100** 个服务与 **100** 条应用规则；全局最多 **100** 条规则与 **100** 份模板。

## 令牌、权限与访问记录

- **公开拉取入口**：`GET /api/v1/subscription-links/{token}`（可选 `?format=mihomo|sing-box|loon`），无须会话 Cookie，全局限流 **600 req/min**，响应头强制 `Cache-Control: private, no-store`、`Referrer-Policy: no-referrer`、`X-Content-Type-Options: nosniff`。
- **凭证保管**：64 位十六进制随机 Bearer 令牌，数据库同时保存 SHA-256 哈希（用于拉取鉴权）与 `.engine-key` 密文（用于 `GET /api/v1/subscriptions/{id}/link` 再次复制链接）。支持立即轮换（`rotate`）或吊销（`revoke`），但不撤回客户端已下载的节点凭据。
- **实时权限复核**：管理员可管理全部订阅，`operator` 管理自己创建的订阅，`viewer` 仅读取自己名下订阅。每次拉取都会重新校验订阅所有者的账号状态、角色以及对**所有仍存在的所选节点**的 `can_export` 权限；任一权限不足或无可用服务时整份拉取失败，绝不返回伪造空配置。
- **访问日志**：每份订阅最多保留最近 **20 条**记录（`GET/DELETE /api/v1/subscriptions/{id}/access`），记录时间、脱敏 User-Agent（剔除 URL、令牌、64 位十六进制串与 UUID，上限 1024 字节）、命中规则、格式与结果（`ok|forbidden|unrecognized|no_services|unavailable`），不记录访客 IP。

## 为普通用户分配订阅与中转

管理员在用户管理页选择「创建普通用户」，填写用户名和初始密码。管理员可以从已有用户的「管理分配」调整资源。每个账号可关联最多 100 份订阅及 100 条中转线路。普通用户登录后在 `/member` 查看两个额度的用量、已分配的隧道入口，并复制自己的订阅链接。
已被订阅使用的 Realm 中转入口需先从订阅移除，才能分配给普通用户。独享中转入口不会出现在订阅的可选服务中。

- **中转额度**累计分配给该用户的 Realm 入口流量。每条中转线路只可分配给一名用户。
- **订阅额度**累计关联订阅中独享直连服务的流量，同一账号多份订阅引用相同服务时只计一次。分配前请检查引用这些服务的所有订阅，将它们一起分配给同一账号。作为中转落地的服务和 Realm 入口无法同时作为用户的订阅计费服务。
- 两类额度分别设置流量上限、每月重置日和到期日。流量上限为 0 表示不限量。重置日可选 1 至 31 日，短月按月末当天 UTC 00:00 重置。到期日包含填写的当天，留空表示长期有效。修改重置日会保留本期已用流量。
- 达到流量上限或超过到期日，Panel 会暂停相应资源。订阅额度耗尽时，用户链接和该订阅原有的分发链接均停止提供配置。月度重置后，仍在有效期内的资源会自动恢复。已到期的额度需由管理员续期。节点侧变更需要 Agent 接收并成功应用任务。
- 用户收到独立订阅链接。取消关联会立即撤销该用户的链接。轮换、吊销订阅或从备份恢复时，用户链接随该订阅一起轮换或吊销。移除用户会终止登录和订阅访问，管理员可重新分配其资源。
- 客户端已下载的入站凭据独立于订阅令牌。将已有直连服务交给另一名用户前，请更新服务凭据并发布，或分配带有新凭据的专用服务。监听端口上的计量和在线记录按当前分配的用户归属。

## 应用规则与配置模板

### 应用规则（`/api/v1/subscription-rules`）

- 管理员维护按 `position` 排序的全局规则，每条规则含最多 32 个忽略大小写的 `contains` 或 `regex` User-Agent 条件，并绑定 `template_id`（输出格式由模板决定）。
- 初始内置 3 条规则：`mihomo`（`clash.meta`、`clash-verge`，启用）、`sing-box`（`sing-box`，启用）与 `loon`（空条件，默认停用）。
- 支持通过 `POST /api/v1/subscription-rules/test` 测试 UA 匹配；显式 `?format=` 仅在订阅已选中且启用的对应格式规则存在时生效。

### 模板渲染与 Goja 沙箱（`/api/v1/subscription-templates`）

系统内置 `mihomo`、`sing-box`、`loon` 三份受保护默认模板（格式创建后固定，默认模板不可删除），支持复制为自定义模板并保留最近 **10 个历史版本**（`/history`、`/restore`）。

单次渲染流水线：

1. **单遍变量替换**（模板正文上限 128 KiB，节点名不会被二次展开）：
   - `{{proxies}}`：Mihomo JSON 节点数组 / sing-box 逗号分隔出口对象 / Loon 节点行
   - `{{proxy_names}}`：节点名称列表（不含直连）
   - `{{proxy_choices}}`：节点名称 + `DIRECT` / `direct`
   - `{{default_proxy}}`：首个可用节点名
   - `{{port}}`：Mihomo 本机 mixed 端口
2. **条件正则替换**（最多 32 条 Go RE2 规则，支持按精确查询参数触发，最多 16 个查询参数）。内置 Loon 模板默认包含 `support-x25519mlkem768=true` 时将 `chrome` 替换为 `chrome147` 的规则。
3. **沙箱 JavaScript（Goja）**（脚本上限 16 KiB）：以严格模式函数体 `(function(config, context) { ... })` 执行，传入纯数据 `context = {userAgent, params}`（不含路由 token 与 `format`），无文件系统/网络/宿主 API，强制 **100 ms 超时**与 **128 层调用栈上限**，必须返回字符串。
4. **输出语法校验**（输出上限 2 MiB）：验证 Mihomo 单文档 YAML、sing-box JSON 对象或 Loon 必要区块（`[General]`、`[Proxy]`、`[Proxy Group]`、`[Rule]`）。

管理员修改共享模板前可使用 `preview`（示例节点预览）、`impact`（受影响订阅分页）与 `compare`（脱敏真实对比，节点地址/端口/UUID/REALITY 参数在脚本执行前替换为示例值，差异单侧限 16 KiB）。

## 从备份恢复

数据库从备份恢复时，`PrepareRestoredSnapshot` 自动执行以下隔离措施：

1. 原子吊销全部现有订阅链接，并把所有托管引擎列入待恢复核对表（`subscription_restore_engines`），Panel 不会自动把备份中的旧目标推送到节点。
2. 管理者在「订阅 → 恢复核对」（`/api/v1/subscription-recovery`）发起 `check`（派发带 `recovery_check: true` 的只读 `engine.inspect`，要求 `engine.manage.v8` Agent）。
3. 若节点现状与面板最后成功发布一致则自动通过；存在差异时展示脱敏字段对比，由同时拥有 `can_manage` 与 `can_export` 权限的管理者确认 `adopt`（只更新 Panel 记录，不修改节点）。
4. 确认公网入口（`POST .../endpoint`）并在管理端重新签发订阅链接后恢复导出；若关联托管中转线路，还需待自动公网探测通过后恢复分发（见 [NAT 与托管中转](NAT_AND_RELAY.md#托管-realm-单跳线路)）。
