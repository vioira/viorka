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
- **Xray 的 VLESS REALITY 版本兼容**（`internal/subscription/compatibility.go`）。当前托管 Xray 版本为 `26.10.31`。
  - Mihomo 可导出 Xray `26.9.8` 及以上的节点。YAML 使用 `client-fingerprint: chrome` 和 `reality-opts.support-x25519mlkem768: true`，客户端内核须支持该选项。Xray `26.7.11` 至 `26.9.7` 的默认 REALITY 客户端版本限制仍按原规则过滤。
  - Xray `26.9.8` 及以上的节点只导出给 sing-box 内核 `1.14.5` 及以上的请求。Panel 优先使用 User-Agent 里的 sing-box 内核版本。请求未带内核版本时，可用 `?format=sing-box&client_version=1.14.5` 声明实际内核版本。旧版或版本未知的请求仍可拉取其中兼容的其他服务。如果所有可导出的节点都受此版本限制，下载返回 HTTP 409（`subscription_no_services`），并提示所需内核版本与补充参数的方法。Mihomo 和 sing-box 都会跳过 Xray 版本未知的 VLESS REALITY 节点。
  - Stash 配置和分享链接继续为较新的 Xray 节点标记 `support-x25519mlkem768=true`。通用分享链接的连通性取决于导入端的握手支持。
- **规模上限**：每名所有者最多 **500** 份订阅；单份订阅最多 **100** 个服务与 **100** 条应用规则；全局规则或模板达到 **100** 项后无法新建。空库初始化八种格式的内置模板及规则。

## 服务导出与公网连通性

默认情况下，直连节点使用已生效的代理服务名（如 `🇯🇵甲骨文AMD-VLESS+REALITY+8443`），中转节点使用当前生效且通过验证的托管中转线路名（如 `🇺🇸甲骨文ARM-hy2→🇨🇳广州联通中转`）。订阅不会额外拼接节点名，也不会追加 `（直连）` 或 `（中转）`。管理员和成员获取的单节点链接及二维码也使用相应的服务名或线路名。

导出时仍会按客户端格式处理特殊字符。名称重复或与 `DIRECT` 等保留名冲突时，系统会添加稳定的短后缀以区分节点。已有订阅可使用原链接刷新。若自定义模板、替换规则或脚本依赖旧的节点名前缀或线路后缀，请同步调整匹配条件。

「添加服务」中的 `selectable` 表示当前入口是否允许选择，提交时还会复核权限和归属。共享服务可以先关联、再等待节点开户。成员工作台和个人门户用 `status` 表示该成员的导出状态，`available` 显示为「可导出」。下载时还要按客户端格式和版本筛选。

| 服务 | 导出依据 | 公网连通性 |
| --- | --- | --- |
| 服务级凭据代理 | 最近一次确认应用的配置已启用入口，有完整的服务凭据和已发布的公网地址、端口。有限额度还需本次分配的有效计量。仅设置本地监听的 SOCKS5、HTTP 不进入订阅。 | 直连入口显示「公网连通性未验证」。引擎已停止或 Agent 离线会单独提示，已确认且仍符合额度和计量条件的配置可以导出。 |
| 共享代理 | 节点在线、具备相应能力，引擎运行且发布与确认版本一致。个人授权、凭据和适用的计量读数均需有效。 | 节点回执确认的是运行配置和个人授权，直连公网入口仍显示未验证。 |
| Realm 中转 | 当前生效规则、落地参数和公网映射匹配，并有对应的公网验证记录。独享线路还需要成员关联可导出的落地服务，且中转额度和计量符合要求。 | 显示 TCP 建连或 QUIC 响应结果及最近成功时间。超过 24 小时标记结果过期。复测重试期间可能保留上次成功结果。这些检查不验证用户凭据或端到端代理请求。 |

`external_connectivity` 单独记录公网检测状态。未验证、检测中、检测通过、结果过期、检测失败和探测点不可用分别对应 `unverified`、`pending`、`passed`、`stale`、`failed`、`unavailable`。查看订阅不会触发公网探测。即使公网检测通过，成员仍可能因缺少落地授权或额度不足无法导出。

无法导出时，`reason` 区分入口已停用、监听未启用、缺少公网端点、凭据不完整、授权待确认、落地变更等原因。页面保留有权限查看的服务名称和已发布入口。没有可信记录时显示服务类型和短标识，已删除的引用不能借用同 ID 新服务的信息。详情与门户均不返回代理凭据或探测原始错误。

删除节点后，面板自动从所有个人订阅中移除该节点的服务和中转入口，保留订阅链接、其他服务的相对顺序和计量起点。升级时会自动清理旧版本中已删除节点留下的关联。节点仍在时，单独删除的服务保留失效记录，管理员可移除或重新选择。

### Hysteria2 流量混淆

网站伪装只在服务端生效。启用 Salamander 后，Panel 将混淆密码和认证凭据一起写入已授权的连接链接、二维码和订阅。变更混淆设置后，客户端须重新导入或更新订阅。请使用支持该参数的客户端版本。

| 格式 | 导出字段 |
| --- | --- |
| 通用 Base64、Shadowrocket、直连链接 | [Hysteria2 URI](https://v2.hysteria.network/docs/developers/URI-Scheme/) 的 `obfs=salamander` 与 `obfs-password` |
| [Mihomo](https://wiki.metacubex.one/config/proxies/hysteria2/)、[Stash](https://stash.wiki/en/proxy-protocols/proxy-types) | `obfs: salamander` 与 `obfs-password` |
| sing-box | `obfs` 对象中的 `type` 和 `password` |
| [Loon](https://nsloon.app/en/docs/Node/)、[Surge](https://manual.nssurge.com/policies/hysteria2.html) | `salamander-password` |
| Quantumult X | 跳过 Hysteria2 |

未启用时省略以上字段。跳跃链接保留同一组凭据，Realm 线路保留落地服务的混淆参数并使用中转入口地址。

### Hysteria2 直连端口跳跃

直连只使用确认生效的公网端口。端口跳跃沿用当前凭据，Realm 中转只导出该线路的固定入口。

| 客户端或格式 | 导出方式 |
| --- | --- |
| Mihomo、Stash | `ports`、`hop-interval`，同时保留主端口 |
| sing-box | `server_ports` 使用 `起始:结束`，`hop_interval` 带秒单位，省略 `server_port` |
| Loon | `server-ports`、`hop-interval` |
| Surge | `port-hopping` 使用分号分隔，`port-hopping-interval` 使用秒数 |
| 通用 Base64、跳跃链接和二维码 | Hysteria2 多端口 URI，使用客户端默认跳跃间隔 |
| Shadowrocket | 使用主端口的单端口 URI |
| Quantumult X | 跳过 Hysteria2 |

## 令牌、权限与访问记录

- **公开入口**。客户端用 `GET /api/v1/subscription-links/{token}` 拉取配置，可带 `?format=<上表格式标识>`。浏览器打开无查询参数的同一链接时跳转至 `/member#token=…`。门户经 `GET /api/v1/subscription-links/{token}/portal` 读取数据。下载、门户与单链导出按来源 IP 和有效令牌哈希分别限流，有效请求共用每分钟 600 次的全局额度，无须会话 Cookie，响应头为 `Cache-Control: private, no-store`、`Referrer-Policy: no-referrer`、`X-Content-Type-Options: nosniff`。
- **客户端元数据**。成功下载时，`Profile-Title` 为 `base64:` 加 UTF-8 订阅名，`Content-Disposition` 提供带对应扩展名的文件名，`Profile-Update-Interval` 为 24 小时。`Subscription-Userinfo` 的 `upload`、`download`、`total` 均以字节表示，额度不限量时 `total=0`。仅有合计的历史或独享服务用量计入 `download`，两方向之和始终为本期账本用量。有到期日时，`expire` 为到期日次日 UTC 零点的 Unix 秒数。元数据与导出权限在同一最终事务读取。
- **门户和一键导入**。管理员可在「系统设置 → 客户端订阅门户入口」开启 `Profile-Web-Page-Url`。默认关闭，开启后返回公开源下带令牌片段的门户链接。门户、签发弹窗和成员工作台都可以按选中格式打开客户端。自动识别和通用 Base64 使用复制链接。Surge 的一键安装使用 `?format=surge&viorka-profile=1` 获取完整配置，普通 Surge 链接仍可作为外部策略列表。[Surge 配置安装](https://manual.nssurge.com/tools/url-scheme.html)。
- **凭证保管**。64 位十六进制随机 Bearer 令牌以 SHA-256 哈希和 `.engine-key` 密文保存。管理员可通过 `GET /api/v1/members/{id}/subscription/link` 再次复制链接。轮换（`rotate`）或吊销（`revoke`）立即使旧链接失效。客户端已经保存的节点凭据需单独撤销。
- **实时权限复核**：管理员通过成员工作台管理个人订阅，成员通过自己的门户访问链接。每次拉取都会重新校验订阅所有者的账号状态、角色以及对**所有仍存在的所选节点**的 `can_export` 权限；任一权限不足或无可用服务时整份拉取失败，绝不返回伪造空配置。模板在事务外渲染，分发前复核该订阅的权限、选择、发布修订、计量和探活状态；渲染期间发生相关变更时，本次结果被丢弃。无脚本模板按本次已授权节点、凭据、模板版本与请求参数复用渲染结果。客户端可携带上次下载的 ETag 发送 `If-None-Match`，配置未变时返回 304 和当前配额头。
- **访问日志**：每份订阅最多保留最近 **20 条**记录（`GET/DELETE /api/v1/members/{id}/subscription/access`），记录时间、脱敏 User-Agent（剔除 URL、令牌、64 位十六进制串与 UUID，上限 1024 字节）、命中规则、格式与结果（`ok|forbidden|unrecognized|no_services|unavailable`），不记录访客 IP。门户复制连接链接或打开二维码时，单链请求按 `format=link` 留痕，未通过额度或服务校验的请求也会保留结果。单链访问不计入首页订阅下载次数。访问记录通过有界内存队列批量写入；读取、清理访问日志以及正常停机时提交待写记录。进程异常退出可能丢失尚未提交的批次。
- **首页拉取统计**按 UTC 秒和客户端格式汇总过去 24 小时的成功拉取，包含返回 304 的条件请求。汇总只存格式、时间和计数，清理单个成员的访问日志后仍保留汇总。升级会导入旧访问日志中尚存的成功记录。升级或恢复备份后的首个 24 小时窗口可能不完整，首页会标记覆盖缺口。

## 为普通用户分配订阅与中转

管理员通过 `POST /api/v1/members` 创建无密码的订阅用户，可同时开通个人订阅、设置额度并关联服务。稍后开通使用 `POST /api/v1/members/{id}/subscription`，更新额度和独享中转分配使用 `PUT /api/v1/members/{id}/allocation`。一个账号至多拥有一份个人订阅，每份订阅只属于该账号。成员列表使用 `q`、`status` 和 `after` 查询与翻页，按批读取服务状态元数据。管理员可用 `PATCH /api/v1/members/{id}` 编辑用户名和邮箱。停用后可用 `DELETE /api/v1/members/{id}` 删除成员及其个人订阅，两项操作均提交当前分配版本。共享授权按原流程撤销，独享中转保留阻断和计量关联。

持有有效订阅链接的用户可在 `/member` 查看服务状态、等待原因、最近计量时间和两类本期用量，并复制下载链接。额度耗尽、到期或暂无节点时，门户仍可打开。用户禁用或链接失效后，门户数据接口返回 `404`。没有可导出条目时，已识别客户端收到 `subscription_no_services`。其余服务正常时，某一条授权等待节点确认仅影响该条目。

在订阅详情的「已关联代理服务」或 `/member` 的「服务节点」中，点击「复制链接」可将单个服务粘贴到代理客户端，也可扫码导入同一链接。管理员在 `/proxy/services` 打开共享服务的「连接信息」后，可在对应的授权客户行点击「复制链接」或「查看二维码」。关闭二维码后仍停留在授权客户列表。共享服务使用该成员经节点确认的个人凭据，服务级凭据入口使用已应用的服务凭据。门户的「独享中转入口」也支持复制与扫码。订阅和中转额度均有效、落地服务已授权且中转公网入口验证通过时，导出的链接使用中转地址与该成员的落地凭据。

### 共享 Xray VLESS REALITY

- 管理员为受支持的 Xray 26.x 配置共享 VLESS REALITY 入口，节点须协商 `engine.user.xray.v1`。同一公网地址和端口可分配给多位用户，每个用户在每个服务有独立 UUID。共享服务本身没有可复制的服务级代理链接。
- 订阅可以选择已保存的共享入口。用户关联后，由管理员发布并启用的服务才具备节点在线开户条件。分发前，Panel 核对节点能力、运行与发布状态、当前授权及确认版本、账户额度、端点和客户端兼容性。
- **轮换下载链接**在订阅详情中操作。轮换同时使管理端和普通用户的旧链接失效，保留代理凭据和本期用量。**轮换服务凭据**按用户、服务和授权版本提交至 `POST /api/v1/members/{id}/grants/{engine_id}/{service_id}/rotate`。节点确认前，该条目暂停分发。
- 普通成员绑定个人订阅。控制台管理员在团队成员详情通过「移交订阅」将管理归属批量移交给其他启用的管理员（`POST /api/v1/users/{id}/subscription-ownership`，请求字段 `recipient_id`）。移除或降级管理员时，在同一事务中将其订阅移交给操作者；若操作者为本人，则选择最早创建的其他启用管理员。移交递增订阅版本并保留现有下载链接。
- 取消服务关联和禁用账号会撤销涉及的共享授权。撤销在运行时生效后，旧凭据无法发起新的认证，既有长连接可继续传输。离线节点的实际状态在重连后核对。

### 订阅额度与中转额度

- 共享落地按代理引擎识别的用户身份累计上行与下行。端口总量用于服务观察。采用服务级凭据的独享服务继续按监听器计量。用户可用不同设备和客户端导入同一份配置，一份计数增量只入账一次。
- 为限额用户新增或重新选择独享 sing-box、Xray 服务，以及把已绑定独享服务的订阅从不限量改为有限额度时，Panel 在保存前向节点请求即时读数。开户、开通订阅、添加服务、编辑订阅和修改额度共用这项检查。等待期间不发放新链接。节点离线、未协商计量、权限不足、内核或计数表异常、超时和修订变化均会拒绝本次写入，返回 HTTP 409 和 `service_meter_*` 原因，保留原有分配、额度和引擎配置。
- 新分配以即时累计值为起点，只计入之后的增量。现有不限量分配改为限额时，保留本期用量并按原计数规则结算到即时读数。服务关联和基线在同一事务内生效。正常关联无需停机等候下一次完整遥测。
- 缺少本次分配基线的限额入口显示「等待首次计量」(`listener_meter_waiting`)，跨账期或超过 10 分钟显示「计量已过期」(`listener_meter_stale`)。工作台、门户、单条链接及订阅下载均检查该条件，包含已有的渲染缓存。仅个别入口缺读数时，其他符合条件的入口继续导出。
- 为限额用户开通 Xray 共享服务时，Panel 收到初始计量基线后会立即安排授权复查。支持即时采集的 Agent 在发出授权任务成功回执后补采真实读数，多次授权可合并采集。当前版本的读数入库且满足额度条件后，控制台自动更新为「可导出」。旧 Agent 仍可通过周期采集完成确认。
- Realm 入口归属由管理员显式指定。已被订阅直接选择的入口须先移除，才能分配为普通用户的独享线路。只有属于该接收人、与其可用落地匹配、仍有导出权限且通过公网验证的线路才进入其个人订阅。共享落地在直连项和中转项中使用同一用户的凭据。
- 独享 Realm 线路要求入口节点协商 `engine.relay.admission.v1`。额度暂停时，Panel 立即停止分发该线路，并在节点确认前显示等待状态。节点按指定监听器拒绝新的 TCP 连接或 UDP 流，已建立的 TCP 连接和连接跟踪仍有效的双向 UDP 流可继续使用。其他监听器继续接受连接。
- Realm 中转额度累计该线路实际转发的字节，落地订阅额度累计实际代理凭据的字节。若 Bob 使用 Alice 的独享入口和自己的有效 UUID，入口用量归 Alice，落地用量归 Bob。
- 两类额度分别设置上限、月重置日和到期日。界面按 1024 进位，1 GB 为 1,073,741,824 字节，限额为 0 表示不限量。重置日为 1 至 31，短月取月末，UTC 00:00 重置。到期日包含填写的 UTC 当天。更改重置日保留当期已用量。
- 中转额度耗尽后暂停该用户的中转入口，直连仍可用。订阅额度耗尽后停止提供该用户配置，并暂停其独享入口、共享身份及依赖该身份的入口。有限额度要求同账期、10 分钟内的当前分配或凭据计量读数。共享身份缺少有效读数时显示「等待计量」，独享入口区分首次计量与读数过期。账号禁用、订阅额度耗尽或到期时显示「已暂停」。额度与到期条件恢复后，仅管理员允许且仍获授权的资源可重新生效。

- [sing-box 在线暂停](ENGINE_SERVICES.md#sing-box-按用户在线暂停)覆盖同一成员订阅额度下的所有受管入口和已确认共享授权。独享入口处于 `listener_quota_paused` 或共享身份处于 `grant_suspended` 时停止分发，恢复须等待节点回读。暂停不会轮换原凭据。永久解绑、撤销和轮换走原有授权流程。
- 计费以节点实际阻断时的累计读数结清尾量。在暂停和恢复确认前，暂缓推进本次变更对应的游标。确认阻断后只更新基线，恢复时先读新基线再开放，避免补扣暂停期间的控制报文。重新分配、跨月和计数代次变化仍受各自的基线条件约束。

### 查询流量历史

管理员在「订阅用户 → 用户详情 → 双额度与账期」中，点击对应额度下的「查看流量」。持有有效个人链接的成员在 `/member` 配额卡片中打开同一视图，初始额度跟随当前选项。已解绑全部入口的成员仍可查看保留期内的中转记录。两类额度分别统计，入口和落地可能计入同一笔传输的两个环节。

默认按 UTC 显示近 7 天，可切换近 30 天、按月或北京时间。选中一天后点击「查看小时明细」，可前后翻日。返回按天时保留原范围和选中日。时区只影响日历分组，月重置仍以 UTC 为准。可查范围从功能启用时刻与最近 2,160 小时的起点中取较晚者，含当前小时。升级前的当期余额保留在额度中，不会分摊到历史。

| 显示 | 含义 |
| --- | --- |
| 已记录合计 | 已确认计入该额度的增量。仅在有方向信息时拆分已知上传、已知下载，其他来源计入未区分方向。 |
| 无记录、0 B | 无有效读数时折线断开。0 B 表示收到有效的连续读数且区间没有增量。 |
| 统计中、部分记录 | 当前时段仍可增加。启用或保留边界截断、已过去的小时缺少读数、存在已知计量缺口时，只展示已记录部分。有读数的小时数不能证明所有来源都已完整采样。 |
| 跨小时估算 | 同一连续计数器跨整点且间隔不超过 10 分钟时，按各小时重叠时长拆分，各方向的整数字节余数归最后一段。恰好结束在整点的区间归前一小时。 |
| 含补记 | 长间隔跨小时、跨启用时间、新代次可收费增量或退役尾量无法精确定位时，记在读数或结算所在小时。补记量已包含在合计中，不能用于判断实时峰值。 |

例如 09:58 至 10:03 之间新增 100 MB，09 时与 10 时分别记录 40 MB、60 MB。若到 13:03 才收到同样的增长，100 MB 计入 13 时并标为补记，中间未采到的小时仍无记录。

#### 历史查询接口

| 请求 | 权限 |
| --- | --- |
| `GET /api/v1/members/{id}/traffic` | 仅管理员，可核对已禁用成员。永久删除后无法查询。 |
| `GET /api/v1/subscription-links/{token}/portal/traffic` | 沿用门户的令牌校验与限流，仅返回链接所属成员的历史。到期或用尽仍可查。链接轮换、撤销或账号禁用后旧链接返回 404。 |

- 查询参数为 `kind=subscription|relay`、`tz=UTC|Asia/Shanghai` 和 `granularity=day|hour`，默认值依次为 `subscription`、`UTC` 和 `day`。
- 按天可传 `range=7d|30d|month`，默认 `7d`。仅 `range=month` 可附带 `month=YYYY-MM`，省略时查当月。按小时必须传 `date=YYYY-MM-DD`，不能带 `range` 或 `month`。日期以服务器在所选时区的日历为准。未知、重复、互斥、空值或越界参数返回 400。
- 响应的 `start` 和 `end` 构成左闭右开区间，包含进行中的小时，未来时段不返回。`server_time`、`available_from` 和 `available_kinds` 用于确定可选范围。字节值为十进制字符串，完全无记录时为 `null`。日项的 `observed_hours` 包括已有读数的当前小时，`elapsed_hours` 仅统计完整过去的小时。
- 查询按需发起，响应使用 `Cache-Control: private, no-store`，不更新配置拉取记录，也不返回配置链接、节点或授权标识。令牌属于敏感信息，反向代理与访问日志应屏蔽路径中的令牌。

## 应用规则与配置模板

### 应用规则（`/api/v1/subscription-rules`）

- 管理员维护按 `position` 排序的全局规则，每条规则含最多 32 个忽略大小写的 `contains` 或 `regex` User-Agent 条件，并绑定 `template_id`（输出格式由模板决定）。
- 管理员可通过 `POST /api/v1/subscription-rules/swap` 交换两条相邻规则，含优先级相同的规则。请求按原顺序提供两条规则的 ID、版本和引用数。任一规则被多个订阅引用时，交换前需确认。
- 内置规则按客户端 UA 匹配。Loon、Shadowrocket、Quantumult X、Surge、Stash 在新建数据库时默认启用。Loon 匹配以 `Loon` 或 `Loon/<版本>` 为首个标识的 UA，覆盖 iOS 和 macOS 资源下载。[Loon 官方更新日志](https://nsloon.app/Loon4Mac/changelog.html)
- 「通用」规则初始位于优先级末尾，选中后会接收未命中其他已选规则的请求。
- 支持通过 `POST /api/v1/subscription-rules/test` 测试 UA 匹配；显式 `?format=` 仅在订阅已选中且启用的对应格式规则存在时生效。

### 模板渲染与 Goja 沙箱（`/api/v1/subscription-templates`）

每种格式各有一份受保护的默认模板（格式创建后固定，默认模板不可删除），支持复制为自定义模板并保留最近 **10 个历史版本**（`/history`、`/restore`）。

Mihomo、Stash 和 sing-box 另提供「自动测速分流」预设。在应用规则中选用预设，或从「新建模板」复制后调整。局域网域名与私有地址直连，其他流量走自动测速组。候选节点来自当前订阅导出的服务。测速由客户端执行，间隔 5 分钟。新安装或升级后，已有规则继续引用原模板。[Mihomo url-test](https://wiki.metacubex.one/en/config/proxy-groups/url-test/)、[Stash 策略组](https://stash.wiki/en/proxy-protocols/proxy-groups)、[sing-box URLTest](https://sing-box.sagernet.org/configuration/outbound/urltest/)

单次渲染流水线：

1. **单遍变量替换**（模板正文上限 128 KiB，节点名不会被二次展开）：
   - `{{proxies}}`：Mihomo 或 Stash 的节点数组、sing-box 逗号分隔的出口对象、Loon / Surge / Quantumult X 原生节点行，或 Shadowrocket / 通用的逐行分享链接
   - `{{proxy_names}}` 包含导出的直连和中转节点名称，不含客户端内置的 `DIRECT` 或 `direct` 策略。
   - `{{proxy_names|country=JP|relay=false}}` 按字段精确匹配，多个条件须同时满足。可用字段为 `country`、`region`、`group`、`protocol`、`relay`。值来自实际入口节点；匹配结果为空时输出空列表，Loon 输出逗号分隔的名称。
   - 可选的「节点命名模板」如 `{country} {name} {route}` 支持 `{name}`、`{country}`、`{region}`、`{group}`、`{protocol}`、`{route}`。直连的 `{name}` 为代理服务名，中转的 `{name}` 为托管中转线路名。中转使用入口地区和分组，`{route}` 显示直连或中转。最终名称统一去重，策略组与节点使用相同名称。
   - `{{proxy_choices}}`：节点名称 + `DIRECT` / `direct`
   - `{{default_proxy}}`：首个可用节点名
   - `{{port}}`：Mihomo 本机 mixed 端口
2. **条件正则替换**（最多 32 条 Go RE2 规则，支持按精确查询参数触发，最多 16 个查询参数）。内置 Loon 模板默认包含 `support-x25519mlkem768=true` 时将 `chrome` 替换为 `chrome147` 的规则。
3. **沙箱 JavaScript（Goja）**（脚本上限 16 KiB）：以严格模式函数体 `(function(config, context) { ... })` 执行，传入纯数据 `context = {userAgent, params, nodes}`（不含路由 token 与 `format`），无文件系统/网络/宿主 API，强制 **100 ms 超时**与 **128 层调用栈上限**，必须返回字符串。
   `context.nodes` 每项仅有 `name`、`country`、`region`、`group`、`protocol` 和布尔值 `relay`。缺失的地理信息或分组为空字符串。
4. **输出语法校验**（输出上限 2 MiB）：按格式检查单文档 YAML、JSON 对象、Loon 配置区块、原生节点行或对应协议的分享链接。Shadowrocket 与通用格式在替换、脚本和校验完成后，对整份链接列表做一次 Base64 编码。

管理员修改共享模板前可使用 `preview`（示例节点预览）、`impact`（受影响订阅分页）与 `compare`（脱敏真实对比，节点地址/端口/UUID/REALITY 参数在脚本执行前替换为示例值，差异单侧限 16 KiB）。

## 从备份恢复

数据库从备份恢复时，`PrepareRestoredSnapshot` 自动执行以下隔离措施：

1. 原子吊销全部现有订阅链接，并把所有托管引擎列入待恢复核对表（`subscription_restore_engines`），Panel 不会自动把备份中的旧目标推送到节点。
2. 管理者在「订阅 → 恢复核对」（`/api/v1/subscription-recovery`）发起 `check`（派发带 `recovery_check: true` 的只读 `engine.inspect`，要求 `engine.manage.v9` Agent）。
3. 若节点现状与面板最后成功发布一致则自动通过；存在差异时展示脱敏字段对比，由同时拥有 `can_manage` 与 `can_export` 权限的管理者确认 `adopt`（只更新 Panel 记录，不修改节点）。
4. 确认公网入口（`POST .../endpoint`）并在管理端重新签发订阅链接后恢复导出；若关联托管中转线路，还需待自动公网探测通过后恢复分发（见 [NAT 与托管中转](NAT_AND_RELAY.md#托管-realm-单跳线路)）。表单优先带入已保存的公网入口，地址缺省时依次使用节点域名、公网 IPv4、公网 IPv6，端口缺省时使用服务监听端口。

恢复后，仍归属用户的共享授权进入隔离。管理者可轮换一项用户服务凭据，也可解除该项授权。Panel 先向节点核对该身份的最高持久版本，再在更高版本上应用新 UUID 或撤销。备份中已经解除的授权也按此流程核对撤销结果。轮换的凭据须待节点确认后才会出现在订阅中。

恢复核对还会分页读取节点的共享授权清单。恢复详情仅在清单完整时显示快照中找不到的授权 ID、服务 ID 和版本，节点凭据保持在本地。管理员或同时具有节点管理和导出权限的操作员可以在详情中选中一项，确认后通过 `POST /api/v1/subscription-recovery/{id}/revoke-orphan` 提交 `grant_id`、`version` 和 `confirm: true`。该操作只限制指定身份的新连接。执行结果未知时，Panel 重新核对节点清单，再由管理者决定仍然存在的授权如何处理。
