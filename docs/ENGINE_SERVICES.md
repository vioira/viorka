# 引擎、服务与协议预设

Viorka 在 Linux `amd64`/`arm64` 节点上通过 `engine.manage.v9` 托管代理引擎，实现位于 `internal/proxy/`、`internal/storage/engine_*.go` 与 `protocol/v1/engine*.go`。

## 引擎版本与能力边界

在线管理连接完成握手后，节点详情返回 `engine_capable`。值为 `true` 且有 `engine_profile` 时，仅允许部署指定引擎。目录优先展示该引擎，其他引擎保留限制原因和历史状态。已安装的其他引擎仍可按实际能力停止、卸载或读取恢复快照。纯探针不允许管理引擎。管理连接断开后省略这两个字段，下一次握手重新确定范围。

单引擎模式下，发布确认页按当前 Agent 版本估算用量。上限为 8 个启用服务、4 个出站、16 条路由规则和 128 个共享授权。sing-box 还要求授权数乘以（规则数 + 1）不超过 512，授权数乘以（出站数 + 1）不超过 256。估算包含待确认授权，最终以节点实际配置、授权和 Agent 版本检查为准。

内置安装包及其 SHA-256 见 [`api/agent/v1/engine-releases.json`](../api/agent/v1/engine-releases.json)（并嵌入 `protocol/v1/engine-releases.json`）：

| 引擎 | 新装与升级范围 | 适用平台 | 当前托管入站能力 |
| --- | --- | --- | --- |
| `sing-box` | `>= 1.14.5, < 2.0.0` | `linux/amd64`、`linux/arm64` | Hysteria2、TUIC v5、SOCKS5、HTTP 代理、Shadowsocks TCP、VLESS + TCP + REALITY + `xtls-rprx-vision`（`fp=chrome`）+ 共享出口与分流规则 |
| `xray` | `>= 26.10.31, < 27.0.0` | `linux/amd64`、`linux/arm64` | Hysteria2、SOCKS5、HTTP 代理、Shadowsocks TCP、VLESS + TCP + REALITY + `xtls-rprx-vision`（`fp=chrome`） |
| `realm` | `>= 2.9.6, < 3.0.0` | `linux/amd64`、`linux/arm64` | TCP/UDP 端口转发与单跳托管中转（不直接导出代理协议节点） |

Panel 启动时及每小时检查三个官方 GitHub Releases 仓库，按 Linux 架构和节点上报的 musl 能力筛选有 SHA-256 的稳定版。musl 节点的 sing-box 版本目录只列出提供对应 `-musl` 包的版本。Xray 使用该架构的 Linux 静态包，Realm 使用静态 musl 包。管理员可在节点引擎页手动检查更新。各仓库独立刷新，失败仓库保留上次成功结果，首次离线启动可使用内置版本。缓存位于 `<db>.engine-releases.json`。

Panel 查询 Agent 和引擎发行信息共用带 ETag 的 GitHub API 客户端。可为 Panel 设置 `VIORKA_GITHUB_TOKEN` 提高 API 配额，可通过 `VIORKA_GITHUB_API_PROXY` 设置仅用于此 API 的 HTTP(S) 正向代理。留空时沿用进程的 `HTTPS_PROXY` / `NO_PROXY`。发生限流时，客户端遵循 GitHub 的重试时间。

节点设置的 GitHub 下载代理同时用于 Agent 更新与引擎安装、升级。引擎代理需要 Agent 声明 `engine.download.proxy.v1`。任务提交时锁定代理前缀、版本和 SHA-256，已排队任务沿用原值。非内置版本的官方 GitHub 元数据仍由 Agent 独立核对。


托管节点默认安装范围内的最新版本，也可在安装时选择具体版本。确认后，任务锁定版本与摘要。更新目录不会触发节点升级。管理员手动升级时只能选择同一大版本内的更高版本，正在运行的引擎在校验配置后重启，健康检查失败时尝试回滚。已启用共享计量的 sing-box 可以直接升级，升级和成功回滚都会保留个人授权和计量计数器。

Panel 与 Agent 须使用同一代引擎协议。普通服务操作使用已安装版本，具体入站、计量和中转能力仍需 Agent 协商。

约束边界：

- 每台节点每种引擎最多 **1 个**托管实例，三种引擎可共存；单个引擎实例最多 **32 个**服务（`MaxServices = 32`）。
- 仅支持 Linux `amd64`/`arm64` + root + systemd/OpenRC 节点；第三方同类进程/服务只读发现，检测到冲突时拒绝安装或接管。
- 合法引擎操作：`engine.install`、`engine.upgrade`、`engine.start`、`engine.stop`、`engine.uninstall`、`engine.apply`、`engine.inspect`、`engine.recover`。
- **尚未实现的入站协议**：`xhttp` / `ws` 传输、TLS 自签/ACME 证书、本地回落 REALITY 站点、非 `chrome` 指纹，以及 VMess / Trojan。

## 出站 IP 模式

在节点详情的「引擎与服务」中选择已安装的 sing-box 或 Xray，打开「更多操作」中的「出站 IP 模式」。选择模式后点击「更新草稿」，再通过底部的「保存并审查发布」核对变更并发布。每个引擎独立设置，作用于该引擎的全部代理服务。只保存草稿不会影响运行中的连接。发布可能重启引擎，请等节点确认修订后再验证连通性。

| 模式 | 本机出站行为 |
| --- | --- |
| IPv4 + IPv6（默认） | 沿用原有解析与连接策略，两种地址族均可使用，实际可达性取决于节点网络。 |
| 仅 IPv4 | 直连域名只使用 IPv4 地址。拒绝直接指定的 IPv6 目标，IPv4 连接失败时不回退到 IPv6。 |

模式不修改入站监听、公网端点或系统网络设置。Realm 不提供此选项。sing-box 使用[共享出口](OUTBOUNDS.md#sing-box-分流规则)时，连接上游代理也受此设置约束，上游对目标域名的解析和出站策略由上游决定。

升级时先更新 Panel，再更新 Agent。节点重新连接并声明 `engine.outbound.ip_mode.v1` 后才能设置仅 IPv4。原有双栈配置可继续使用旧 Agent。若已应用仅 IPv4 后降级 Agent，请先升级并等待同步，再启动、升级引擎或变更个人授权。

## 草稿、期望目标与观测状态

引擎配置生命周期严格区分四类状态：

1. **草稿（`engine_drafts`）**：通过 `PUT /api/v1/engines/{id}/draft` 保存（请求体上限 8 MiB），使用 `version` 乐观锁防并发覆盖，不含私密密钥。保存时即做静态校验与端口占用登记（`engine_port_reservations`），不向节点下发任务。
2. **发布目标与修订（`engine_targets` / `config_revisions`）**：通过 `POST /api/v1/engines/{id}/actions` 触发 `engine.apply`（返回 `202`），生成使用 `.engine-key` AES-256-GCM 加密的 `engine_targets` 与不可变 `config_revisions`，递增 `desired_revision` 并排入任务。若仅修改公网展示端点且规范化命令未变，且观测版本匹配目标，则原位更新 `public_snapshot` 不派发节点任务。
3. **运行意愿与同步状态**：`run_intent`（`running` / `stopped`）独立于配置应用；`sync_state` 区分 `unpublished` / `pending` / `syncing` / `synced` / `failed` / `unverified`。当在线节点具备能力且 `engine_targets.revision > observed_revision` 且无阻塞错误时，`reconcileEngineTargets` 自动补发 `engine.apply`（最多 10 次尝试、5 分钟超时），亦可经 `POST /api/v1/engines/{id}/sync` 手动重试。
4. **观测状态（Observed）**：仅在 Agent 返回匹配 `node_id`、`resource_id`、`task_id`、`attempt` 与 `revision` 的成功健康检查回报后推进 `observed_revision` 与 `status`（`not_installed` / `installed` / `running` / `stopped` / `degraded` / `unknown`）。

### 端口冲突与凭证保护

- `PortsConflict` 对通配监听保守判冲突（`::` 与同端口全部监听冲突，`0.0.0.0` 与全部 IPv4 冲突），检查覆盖本草稿内服务、在途/已发布快照（停用与待删除服务在确认应用前保留端口占用）、节点级 `engine_port_reservations` 以及 `relay_public_bindings`。
- 凭据轮换（`RotateServiceID`）为 VLESS 生成新 UUID 与 X25519 密钥，为 Shadowsocks 生成新密码或定长密钥，为 SOCKS5 和 HTTP 代理更新所选服务的密码；通过 `RestorePrevious` 回退上次成功快照时，**不会复活已删除服务或已轮换失效的旧凭据**。
- 在线读取节点运行配置使用脱敏的 `engine.inspect`（`include_config: true`）并通过 `GET /api/v1/engines/{id}/configuration/{task}` 返回（原文上限 32 KiB），不进入普通任务列表与通知。使用个人凭据的引擎可刷新运行状态，原生配置读取返回 `engine_config_shared_users`。

### 共享入口与个人凭据

具备 `engine.user.xray.v1` 的节点可为新建的 Xray VLESS REALITY 服务选择「个人凭据」。发布时服务可保持空客户列表。申请、轮换、撤销某个用户的凭据独立运行，Agent 通过仅本机可访问的 Unix 套接字操作指定入站，并核对持久状态。编辑监听地址、REALITY 参数或引擎启停仍属于管理员发布操作。

节点服务列表显示分配给个人订阅的已确认及待核对身份数，订阅详情显示单个授权的状态和计量时间。管理员在订阅详情中轮换某人某个服务的凭据。撤销生效后新认证会被拒绝，先前已认证的长连接可自然结束。同一 Xray 进程中的共享入口和依赖整引擎配置发布来执行个人配额的独享入口不能混用；分配或保存时会校验冲突。[个人订阅与共享代理服务](USER_SUBSCRIPTION_SERVICES_DESIGN.md)

sing-box 的共享开户与按用户计量默认关闭。节点具备 `engine.user.singbox.v1` 时，管理员可在安装时启用，也可在安装后通过「更多操作」中的「共享开户与按用户计量」查看状态和修改设置。启用会检查打标权限、连接跟踪和 nftables 计数器映射。启用后，管理员添加支持个人凭据的服务时，「使用个人凭据共享入口」默认勾选，可在创建前取消。凭据模式随入口创建确定。VLESS REALITY、Hysteria2、TUIC v5、SOCKS5、HTTP、传统 Shadowsocks TCP 和 SS2022 两种 AES 方法支持个人凭据。SS2022 ChaCha20 使用服务级凭据。SOCKS5、HTTP 和 Shadowsocks 共享入口在零授权时保留端口预留并暂停监听。

关联订阅用户会登记该入口的授权。引擎处于管理员停止状态时，可为已启用的共享入口关联用户，随后由管理员启动引擎。运行中实例的认证名单变更合批应用，每批实际变更重启一次，该实例上的现有代理连接会断开。Panel 在确认授权和计量基线后提供个人凭据，撤销提交后即停止分发。计量使用出口 IP 报文字节。关闭前需撤销现有授权并等待尾量结算，再停用已发布共享入口。若 Agent 报告 nftables 计量计数器残留，核对并处理残留后，在 Panel 重试同步。 [双仓实测复现](../scripts/sharedsingboxtest/README.md)

### 删除共享服务与卸载引擎

停用或删除已启用的 sing-box 共享入口前，管理员先在「节点 → 引擎与服务 → 客户授权」撤销该入口的个人授权。等节点确认撤销并结清尾量后，再标记删除、保存并发布。已保存为「待删除」的入口仍可打开「客户授权」。撤销只移除该服务与用户的关联，保留个人订阅和其他服务。

管理员在「更多操作 → 卸载引擎」提交卸载。sing-box 已开启按用户计量时，节点仍须具备共享开户能力，且整个实例的授权变更、撤销和尾量结算均须完成。满足条件后可直接卸载，无需先关闭计量。卸载期间不能为共享入口新增订阅授权。仅在节点确认卸载成功后清除发布目标并按选择保留或删除服务配置，原订阅中的对应服务失效。

## 协议预设

在「添加服务」中选择协议配置后，控制台用节点旗帜、节点名、`-` 和下拉框中的完整配置名生成服务名称，例如 `🇯🇵甲骨文AMD-VLESS+REALITY+8443`。地区未知时省略旗帜，节点名开头已有旗帜时沿用原旗帜。切换配置会更新建议名称，手动改名后或编辑已有服务时保留原输入。服务名称最多 128 个 UTF-8 字节。

实现位于 `internal/proxy/presets.go`、`internal/storage/protocol_presets.go` 与 `internal/httpapi/protocol_presets.go`：

- `GET /api/v1/protocol-presets` 列出共享 SOCKS5、HTTP、VLESS、Shadowsocks（SS）、Hysteria2 和 TUIC v5 协议预设，`GET /api/v1/protocol-presets/{id}` 读取详情。管理员或 `operator` 可通过 `POST /api/v1/protocol-presets` 创建。SS 预设保存 TCP 端口与加密方式，可在协商了 `engine.inbound.shadowsocks.v1` 的 sing-box 和 Xray 节点直接部署。Panel 单独生成服务密码或 SS 2022 定长密钥，通过加密目标下发；应用确认后可导出 `ss://` 直连链接。协议类型在创建时确定。服务引用兼容的 VLESS 预设后继承 `port`、`server_name`、`target` 与 `short_ids`，监听端口可独立覆盖。修改握手目标或选择其他证书域名时，服务草稿成对保存 `target_override` 与 `sni_override`。恢复协议配置会清除这两个覆盖值。旧草稿的独立 SNI 仍按原规则解析。

  外部 REALITY 握手目标填写主机和端口。点击「检测目标」读取证书可用域名，切换 SNI 时再用该名称验证握手。「域名优选」列出 sb-install 全部内置域名，并发 1–4，每个域名在 443 端口测试三次，按成功次数、成功轮次平均耗时和域名排序。服务从所属节点测，协议配置默认从 Panel 测，也可选择授权的在线节点。上游版本固定在 `scripts/sync_reality_catalog.py`，更新后用 `--check` 核对清单，再同步 Agent 协议。
- 列表和浏览器 WS 的 `listProtocolPresets` 支持组合筛选。`q`（最多 256 个 UTF-8 字节）按名称、协议、端口、参数摘要、传输、安全类型和指纹做不区分大小写的子串匹配。`compat=referenceable` 或 `compat=archived` 按实际可引用状态筛选。服务端按 ID 升序返回匹配项的指定页，`total` 为匹配总数。
- 预设校验器允许记录完整字段，但 `PresetReferenceIssue` 在引擎引用阶段严格阻断未落地的组合，VLESS 仅允许引用 `protocol=vless`、`transport=tcp`、`security=reality`、`site=external`、`fingerprint=chrome`。
- 管理员或 `operator` 可通过 `POST /api/v1/protocol-presets/{id}/copy` 提交新名称复制配置。复制操作保留来源预设的参数。使用 `DELETE /api/v1/protocol-presets/{id}` 删除时，服务端检查草稿、已发布目标与执行中操作的引用。
- 预览显示监听端口、SNI 与握手目标的独立覆盖。已发布服务的命令、共享入口模式或集中证书校验失败时，预览在对应引擎显示阻塞原因，保存前须修正。
- 管理员或 `operator` 更新预设时，先将详情返回的 `base_digest` 与修改后的配置提交到 `POST /api/v1/protocol-presets/{id}/preview`，再携带同一配置、`base_digest` 和预览返回的 `confirmation` 调用 `PUT /api/v1/protocol-presets/{id}`。服务端复核影响范围及操作人对全部关联节点的引擎管理权。

## 托管引擎恢复（`engine.recovery.v1`）

当节点换钥重注册、数据库重建或需核对节点实际托管配置时：

- 管理员通过 `POST /api/v1/nodes/{id}/engine-recovery` 下发只读 `engine.recover` 任务（帧上限 128 KiB），Agent 核对本机受管状态后回传加密保存的只读快照。
- 节点详情仅在 Agent 支持恢复、对应引擎在面板无登记或现有记录允许替换时显示恢复入口。已有草稿、发布配置或未完成的引擎操作会阻止替换。
- 通过 `GET/POST /api/v1/nodes/{id}/engine-recovery/{task}` 审查并决定采用恢复结果；任务过期后后台自动清理 `managed_engine_recoveries.snapshot_encrypted`。
- 新面板从 Agent 恢复直连 VPS 时，若两个启用的 TCP 服务备份了相同的公网 IP 和端口，且只有一个监听该端口，面板会在草稿中为另一项填写可用的监听端口。已有映射及已发布入口保留，草稿变更需审查后发布。
- 备份恢复后的订阅核对流程另见 [客户端订阅](SUBSCRIPTIONS.md#从备份恢复)。

### 排查引擎归属冲突

节点详情的「引擎与服务」显示「归属冲突」时，管理员可打开「排查归属冲突」，将命令复制到发生冲突的 Linux 节点终端。命令用 `curl` 从面板的 HTTPS 公开地址下载脚本，以 root 权限运行，并在退出时清理临时文件。脚本先只读排查，再显示处理选项。面板复制的命令带有 `--panel-id`，用于比对当前引擎 ID。[脚本源码](../web/public/viorka-engine-ownership.sh)

节点无法访问面板 HTTPS 时，可在弹窗下载脚本并传到节点，在脚本所在目录执行。需要比对归属时，使用弹窗命令中显示的 `--panel-id` 值。

```sh
sudo sh ./viorka-engine-ownership.sh sing-box
```

- 如果节点仍有可恢复的 Viorka 托管实例，使用「恢复托管引擎」，核对原引擎 ID、版本和服务后确认。已有草稿或发布记录、原引擎 ID 仍登记在其他节点时，需要管理员先核对原归属。
- 在 systemd 节点上，如果脚本确认本机只保留了已经卸载的旧引擎记录，且 ID 与 Panel 不同，可选择「备份并清理已卸载记录」。以 sing-box 为例，输入 `backup sing-box` 确认。脚本持有 Agent 状态锁时会将完整旧引擎目录移到同一托管根目录下的私有备份位置。操作期间节点管理连接会短暂离线。
  - 使用 Viorka 标准 systemd 服务时，脚本会短暂停止原本运行的 Agent，备份后恢复服务。
  - 使用前台测试 Agent 或其他方式启动 Agent 时，请先保持 Agent 运行，让脚本识别它当前持有的状态锁。按提示回到启动 Agent 的终端停止进程，再回到排查终端按回车，完成后按原命令启动 Agent。
  - 节点重新上线后，先点击「核对引擎」，待状态变为「未安装」后再点击「安装引擎」。
- 如果脚本确认 systemd 缓存过期，可选择重新加载服务定义。脚本会先核对本机原版托管服务文件及 systemd 覆盖情况，重新加载后复查。随后回到 Panel 点击「核对引擎」。
- 对已确认由 dpkg、APK 或 RPM 管理的第三方 sing-box，节点管理员可选择「卸载冲突的第三方 sing-box 软件包」，输入 `uninstall sing-box` 确认。卸载可能中断该实例上的连接，继续前先迁移相关业务。卸载后回到 Panel 核对引擎。
- 手工安装的第三方实例、旧版 sing-box 单文件服务和自定义服务，可根据脚本列出的路径或进程核对原安装方式和备份，再在维护窗口处理。

## 权限、汇总视图与验收边界

- 节点引擎管理/导出权限按 `engine_node_grants` 精细控制（`PUT /api/v1/nodes/{id}/engine-access`，仅管理员可分配）；`GET /api/v1/proxy/services` 以单次分页查询展示当前用户已授权的服务与关联中转状态，实际创建与发布仍在对应节点详情页完成。
- 本地单元测试覆盖模型、端口冲突、加密、任务状态机与配置校验；真实 Linux `amd64`/`arm64` 主机上的 systemd/OpenRC 启停、回滚与外部客户端连通性须另行实机验收。

### 独享服务的配额暂停与恢复

节点引擎页按已发布且启用的入口显示暂停原因。引擎详情及摘要中的 `quota_pauses` 按服务 ID 给出原因，`quota_paused` 表示全部启用入口受保护，`quota_sync_pending` 表示保护状态尚待同步。未保存的草稿不改变判断。进程意外停止时可执行「核对引擎」。管理员主动停止的引擎在额度或计量恢复后保持停止。

当所有启用入口均被屏蔽，`engine.start` 返回 HTTP 409 和 `engine_quota_paused`。管理员可选「保持停止」取消自动恢复。若仍设为运行，额度、有效期和读数恢复后，Panel 会按启用设置同步。只有部分入口暂停时，其他入口仍可建立新连接。成功取得首次读数的正常关联无需停机。

### sing-box 按用户在线暂停

当节点协商 `engine.singbox.admission.v1` 时，超额、到期、禁用用户或有限额度计量失效会触发独立的限制任务。加额或跨月后，Panel 复核资格和本次分配的读数，Agent 先读取恢复基线再解除限制。任务不改发布修订、管理员启停意图或用户凭据。原本运行的引擎即使所有入口都暂停也保持运行。已被关闭的连接需重新拨号，其他用户的原连接保持。

| 应用范围 | 限制与清理 |
| --- | --- |
| 独享 TCP | 在本机监听地址和端口双向拒绝，定向清理受管进程的连接。公网映射地址及客户来源 IP 不参与筛选。 |
| 共享入口 | 复用单个授权的出口标记和连接跟踪回包标记。共享端口仍可监听、认证，受限身份不能继续转发业务数据。 |
| Hysteria2、TUIC v5 | 共享入口用授权标记，独享入口另配服务标记。Agent 使用鉴权的本机连接接口，按入站、用户和出口定向清理子流。 |

引擎摘要中的 `singbox_admission_capable` 表示当前协商能力。`quota_shared_paused` 是已确认暂停的共享授权数。`quota_admission_state` 区分暂停中、已阻断、核对中、恢复中、清理待确认、计量待核对、旧版待发布和保护异常。操作失败时查看 `quota_admission_error`、任务记录和计量健康。Agent 每 15 秒检查已保存的内核策略。Panel 在节点重连和存在限制时的定期核对中请求只读回查。

**升级与故障边界**

- 首次为 QUIC 准备出口标记和回环接口需要一次正常配置发布，请在维护时段进行。旧版独享 QUIC 可双向封锁 UDP，缺少定向清理条件时保持限制并提示待处理。启用新策略前已经被旧版配置移除的监听需要在条件恢复后手动发布。新模式不会因额度变化自动重建旧监听。
- 未协商能力时保留原有独享配置屏蔽或共享撤权保护。已协商的节点若安装失败且连续两次只读核实目标拦截确实缺失，Panel 会记录 `quota.admission.fallback` 并启用兼容保护。兼容路径、永久撤权、开户、凭据轮换、手动发布或升级可能重启引擎并中断连接。单次超时、丢回执、读数或清理异常不触发此降级。
- 计量和策略传播存在延迟。Panel 离线期间本地继续执行已知限制，尚未送达的新决定要等恢复连接。规则被外部删除到恢复期间也可能多用流量。

部署时先升级 Panel，再升级启用了遥测的 Agent。在「节点详情 → Agent 健康 → 流量计量健康」查看独享服务计量。Linux 内核需支持 nf_tables，Agent 与受管进程应在同一网络命名空间，且 Agent 需有 `CAP_NET_ADMIN`。对于独立网络命名空间的容器，在确认授权和持久化目录后，可在创建配置中加入 `--cap-add=NET_ADMIN` 或 Compose 的 `cap_add: [NET_ADMIN]`。无需启用特权容器。共享入口还需 nft 命令、可用的连接跟踪和无冲突的出口标记。变更已有容器能力涉及重建，须提前安排维护窗口。若环境无法提供计量，请选用能获取有效读数的节点并保留原限额。

### 服务连接与来源 IP

管理员可在运行中或降级且已确认当前发布修订的托管引擎中打开连接视图，查看各服务采样时已建立的 TCP 连接数、来源 IP 和管理员分配的普通用户。多个连接可能来自同一地址。来源可能是 NAT 网关或上游中转。用户名反映专用服务的分配关系，共享凭据无法识别具体使用者。

Linux Agent 通过 `engine.service.activity.v1` 与 Panel 协商采集，随完整指标上报。未协商、运行版本尚未核对、协议不提供 TCP 连接观测或数据过期时，界面显示未知或过期。成功采集的零值表示在该次采样时未发现已建立的 TCP 连接。

管理员接口 `GET /api/v1/engines/{id}/presence` 与浏览器 RPC `getEnginePresence` 返回相同视图。每项服务的最近记录最多展示 24 小时内的 16 个来源 IP 与最后观测时间，保存在 Panel 内存中。服务修订变化、重新注册及 Panel 重启会清除对应历史。重新分配服务后仅展示新分配期间的记录。

## SOCKS5 与 HTTP 代理

在协议配置中选择 SOCKS5 或 HTTP 代理并设置 TCP 端口。在节点的 sing-box 或 Xray 服务中引用该预设。两种入口都使用明文传输和每个服务独立的用户名、密码，适合受信任内网或供其他程序调用。新建明文代理服务默认监听 `127.0.0.1`，供节点本机程序连接。要供其他内网设备使用，请将监听地址改为节点的内网 IP。

SOCKS5 提供 TCP CONNECT。HTTP 代理支持普通 HTTP 请求，也支持通过 CONNECT 访问 HTTPS 站点。成功应用后，有导出权限的用户可复制带认证信息的 `socks5://` 或 `http://` 直连地址。导出优先使用服务配置的公网端点。内网使用时也可直接指定监听 IP 和端口。使用通配监听时，需填写客户端能访问的入口地址和端口才能生成链接。

## Hysteria2 与 TUIC v5

在协议配置中填写默认 UDP 端口，可选一张面板证书作为「默认域名证书」。模板不保存 SNI。未绑定默认证书时，各服务从所在节点已获授权的有效面板证书中选择。绑定后，所有引用该模板的服务都使用这张证书，管理员须先向使用它的节点授权。节点须具备对应的 UDP 入站能力和 `engine.certificate.v1` 能力。

服务的「证书域名（SNI）」取自证书的 DNS SAN，保存为服务的 `server_name`。

- 只有一个具体域名时自动填入，只读显示。
- 证书覆盖 `*.example.com` 时，只填写一级前缀，例如 `osaka`。固定后缀为 `.example.com`，最终域名是 `osaka.example.com`。
- 覆盖多个域名时先选择其中一项。只有证书另行覆盖 `example.com` 时，才能直接选择这个根域。

绑定证书时，Panel 从证书目标版本读取并保存允许的域名范围。已绑定的配置不能清空证书。更换证书时，新范围须等于或小于原范围，还须覆盖所有引用服务的实际域名，包括草稿和已发布服务。证书续期、目录导入和版本回滚同样受范围约束。换证保留各服务的域名和凭据，需要同步的节点先暂存证书再应用目标。

接口 `GET /api/v1/certificates?status=preset` 返回可供模板选择的有效目标证书。`GET /api/v1/certificates?status=available&node_id=<节点 ID>` 按节点获授权的实际目标版本返回证书，可用 `sni` 进一步筛选。尚未部署的续期版本不会改变候选域名。保存草稿和应用时，Panel 会再次核验证书授权、有效性和域名覆盖范围。

管理员可在「证书管理」上传证书链和私钥，也可配置 `VIORKA_CERTIFICATES_DIR`，按一级子目录导入。手动续期先预览已发布服务的影响范围，再选择保存或部署。相同内容跳过重复轮换。离线节点在重连后核对目标，停止的引擎维持停止。部署结果按服务展示握手指纹和版本；握手失败时，Agent 尝试恢复仍有效且未撤销的旧版本。

管理员可在版本历史中永久吊销指定版本。Panel 停止分发该版本，后续同步携带已吊销版本列表。已下发的任务和正在运行的服务需通过部署有效替代版本完成轮换。此操作仅作用于 Panel 的分发策略，证书颁发机构的撤销需另行办理。

目录导入接受证书子目录中的相对链接。使用 Certbot 时将扫描根指定为 `live`，支持指向同名 `../../archive/<lineage>/fullchainN.pem` 和 `privkeyN.pem` 的链接。扫描令牌可用于续期钩子，权限限于触发固定目录扫描，结果详情由管理员在扫描历史中查看。

NAT 节点登记实际的公网 UDP 映射。公网入口和证书域名独立设置，连接地址可以是 IP。直连链接和订阅使用服务生效的 SNI 验证证书。Hysteria2 由 sing-box 或 Xray 承载，TUIC v5 使用 sing-box。成功应用后有导出权限的用户可获得直连链接。每个服务独立生成密码，TUIC 另带 UUID。公网 UDP 可达性需要从节点外验证。两种协议均可直连，也可通过具备 `engine.relay.udp.v1` 能力的 Realm 入口中转。中转须通过公网 QUIC 探测后才可加入[客户端订阅](SUBSCRIPTIONS.md)。

### Hysteria2 网站伪装与流量混淆

在节点详情的「添加服务」或「编辑服务」中选择 Hysteria2。sing-box 和 Xray 都支持下列选项。每个服务单独设置，默认均关闭。切换到其他协议时清除设置。启用前先升级 Agent，等待节点上报 `engine.inbound.hysteria2.options.v1`。

- **网站伪装**。对未认证的 HTTP/3 请求返回网页。选择「静态页面」可填公开标题（最多 80 个字符）和正文（最多 400 个字符），留空使用默认文案。输入按纯文本转义，正文支持换行。不要填写凭据或其他私密信息。
- **HTTPS 反向代理**。在「网站伪装」中选择此方式，填入自己信任且有权使用的公网 HTTPS 站点，例如 `https://www.example.com`。只接受域名和 443 端口，可带末尾的 `/`，不接受 IP、用户信息、路径、查询参数或片段。引擎向上游转发请求并重写 Host。Agent 在应用、启动和升级前检查 DNS，拒绝混合内外网解析及指向本机的地址。运行时引擎会重新解析域名，请确保域名和 DNS 始终可信，并在节点侧限制对敏感网络的出站访问。
- **流量混淆**。使用 Salamander，由 Panel 生成独立的服务级密码。共享入口的每位用户仍使用自己的认证凭据。普通编辑保留混淆密码，关闭后重新开启会生成新密码。配置生效后请刷新订阅或重新导入连接链接。

网站伪装仅使用已有的 QUIC 入口，不增加 TCP 监听，也不自动发布 HTTP/1.1、HTTP/2 或 Alt-Svc。普通浏览器不会自动发现所有 HTTP/3 站点。两个开关可以同时启用，此时未使用混淆的浏览器无法通过 HTTP/3 访问该入口。若需要普通 HTTP/3 客户端访问网页，请关闭流量混淆。

### Hysteria2 端口跳跃

在节点详情的「添加服务」或「编辑服务」里选择 Hysteria2，在「公网入口」填写地址和主端口，再勾选「启用端口跳跃」。默认关闭。每个服务独立设置，切换到其他协议时清除跳跃参数。

- `hopping_ports` 填公网 UDP 端口，例如 `20000-30000,40000-45000` 或 `20000-20100,21000`。端点包含在范围内，端口号为 1 至 65535，至少两个不同端口，最多 16 段。使用英文逗号分隔，范围不可重叠。主端口始终保留，可以包含在范围内。
- `hop_interval` 为客户端跳跃间隔，单位为秒。控制台默认 30，允许 5 至 86400 的整数。关闭时两个字段一起省略。只改间隔仍需发布，已确认的相同引擎配置可直接更新导出元数据，客户端刷新订阅后生效。
- 先确认节点有相应 UDP 端口的使用权，放行云防火墙和安全组。Linux Agent 须具备网络管理权限、nftables 与连接跟踪支持。VPS 上跳跃端口按原端口号到达节点。NAT 节点需先登记[端口映射](NAT_AND_RELAY.md#hysteria2-跳跃端口映射)。
- 发布后由 Agent 把这些端口的入站 UDP 转到同一个主监听。密码、证书、SNI 和用户计量仍属于原服务。已有的单端口客户端可以继续使用主端口。检查「已应用连接信息」时，可切换跳跃和单端口链接及二维码。公网能否到达跳跃端口需从外部网络验证。

关闭跳跃后再次发布，等 Agent 确认移除规则再回收端口或修改映射。停用和待删除服务仍保留端口，直到相应范围从草稿及需要保护的修订中移除。
