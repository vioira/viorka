# NAT 与托管中转

本文件说明 Viorka 对 NAT 节点地址/端口映射的数据建模，以及基于 Realm 的**单跳托管中转线路**与双层探测机制。实现位于 `internal/proxy/relay.go`、`internal/storage/relay_*.go`、`internal/httpapi/relay_routes.go` 与 `internal/relayprobe/tcp.go`。

## NAT 节点与端口分配模型

NAT VPS 通常同时具备共享公网 IP、服务商分配的有限公私端口映射与受限 UDP。Viorka 通过以下数据表表达节点网络能力，而非仅依赖 `nodes.kind`（`vps` / `nat`）：

- `node_public_addresses` 记录 Agent 上报的公网 IPv4 和 IPv6 观测。
- `port_allocations`：记录 `(public_host, public_port) -> (private_host, private_port)` 的 `tcp`/`udp` 映射、归属（`provider` / `node` / `manual`）与状态（`assigned` / `active` / `inactive`）。
- 管理员在 NAT VPS 节点详情的「端口池」登记服务商已配置的映射。列表与创建使用 `GET/POST /api/v1/nodes/{nodeId}/port-allocations`，更新和删除使用 `PUT/DELETE .../port-allocations/{id}`。`POST .../port-allocations/import` 接受起始公网和节点端口及 `count`（1–256），任一端口冲突时整段回滚。停用或删除映射后，订阅导出会重新核对线路当前的公网授权。
- 服务和中转线路编辑器在节点或入口为 NAT VPS 时显示「从端口池填入映射」。具备节点管理权的操作员或管理员可通过 `GET /api/v1/nodes/{nodeId}/available-ports` 分页选择可用映射并填入公网端点和节点监听端点，草稿保存与发布仍会分别复核冲突。

### Hysteria2 跳跃端口映射

在 NAT 节点的端口池中，主端口和每一个跳跃端口都须登记同一公网地址、同一内网 IP 的有效 UDP 映射。每段内公私端口一一对应，按相同顺序连续递增，各段可有不同偏移。漏登、停用、跨节点或同一内网端口有其他公网别名时拒绝发布。

例如主端口 `10443 → 443`，公网范围 `20000-20003` 对应内网 `30000-30003`。订阅只包含公网范围，Agent 在本机把 `30000-30003` 转到 `443`。占用中的端口不能通过编辑或删除映射释放。配置只核对登记记录，服务商侧仍须实际开通 UDP 映射。

Realm 单跳线路始终使用固定的 UDP 入口和落地主端口。中转入口的公网端口和内网监听也必须避开已预留的跳跃范围。

## 托管 Realm 单跳线路

入口节点的托管 Realm 实例可将流量转发到 sing-box 或 Xray 上已发布、运行且可导出的落地服务。每条线路根据落地协议选择传输方式。

新建线路时，控制台在落地服务的完整名称后依次拼接 `→`、入口节点旗帜、入口节点名和「中转」，例如 `🇺🇸甲骨文ARM-hy2→🇨🇳广州联通中转`。入口地区未知时省略旗帜，已有的旗帜和「中转」后缀不重复添加。切换入口或落地服务会更新建议名称，手动改名后或编辑已有草稿时保留原输入。线路名称最多 128 个 UTF-8 字节。

| 落地协议 | Realm 转发 | 公网可达性检查 |
| --- | --- | --- |
| VLESS REALITY、Shadowsocks、SOCKS5、HTTP | TCP | TCP 建连 |
| Hysteria2、TUIC v5 | UDP，入口 Agent 须支持 `engine.relay.udp.v1` | 在独立网络验证 QUIC 版本协商响应。开启 Salamander 时由 Panel 验证 QUIC 握手 |

- **不支持多跳中转**：落地校验明确拒绝 `realm` 引擎，且禁止入口引擎与落地引擎为同一实例。
- **规则保护**：托管中转写入 Realm 的转发规则受 `protectRelayRules` 保护，禁止通过普通 Realm 草稿接口直接修改或删除。
- **权限分离**：分别校验操作人对入口节点的 `can_manage` 权限与对落地节点的 `can_export` 权限；入口管理员即使后续失去落地导出权，仍可停用并撤除已有规则。

### 生命周期与订阅联动

管理路由位于 `/api/v1/relays`（配合 `GET /api/v1/relay-entries`、`GET /api/v1/relay-landings`）：

1. **保存草稿**。通过 `POST /api/v1/relays` 创建，通过 `PUT /api/v1/relays/{id}` 更新。保存时校验入口、落地、监听与公网端口冲突（含 `relay_public_bindings` 与跨引擎公网端点查重，PostgreSQL 下辅以 Advisory Lock）及 `port_allocations` 映射。
2. **发布（`POST /api/v1/relays/{id}/publish`，返回 `202`）**：请求须携带草稿版本、幂等键与详情返回的 `publish_base`（经 `review` 传回），提交 Realm `engine.apply` 任务并登记待检公网端点。
3. **确认落地凭据**。落地服务身份、协议、拨号与监听端点均匹配已应用的线路时，线路诊断提供「确认落地凭据」。`POST /api/v1/relays/{id}/confirm-credentials` 接收详情返回的 `credential_review`，在事务内复核入口管理权、落地导出权及双方版本。确认后沿用该 Realm 修订的公网探测结果，保留单独编辑中的线路草稿。升级前的共享 Shadowsocks 2022 线路沿用已核对的落地修订。落地修订首次变化时需确认一次，以记录包含服务端密钥的新凭据指纹。
4. **停用与删除（`withdraw` / `DELETE`）**。在节点详情的 Realm「托管中转线路」中，未发布的草稿可直接选择「删除线路」。已发布的线路先选择「撤除规则」，确认后立即停止订阅分发。入口离线时，撤除任务会排队等待。待状态变为「已撤除规则」后，再选择「删除线路」并确认。撤除失败或取消时可选择「重试撤除」。线路「诊断」中的「更多操作」也提供相应操作。

| 线路状态变化 | 订阅下次拉取行为 |
| --- | --- |
| 新建草稿或仅修改草稿 | 新线路不可选；已有线路继续输出上次确认的发布版本 |
| 发布新修订 | 暂停该线路分发，直到 Realm 确认运行且对应传输协议的公网探测通过 |
| 已确认运行且公网探测通过 | 输出入口公网地址和端口，保留落地协议、凭据以及该协议使用的 TLS 或 REALITY 参数 |
| 入口单次周期拨号超时或管理连接离线 | 若配置指纹仍匹配，保留已确认版本并标记观测状态（公网记录超 24 小时标记过期） |
| 手动发起公网重测 / 停用 / 落地拨号变更 / 初次探测失败 | 立即从订阅输出中排除，直至新检测通过或问题解除 |
| 仅轮换落地凭据或 TLS / REALITY 客户端参数 | 暂停该线路分发；确认凭据后，下次拉取使用最新凭据，仍须满足原有公网、运行及配额条件 |
| 同端口切换落地但发布失败 | 仅当入口确认保留或回滚至旧配置，且映射、监听、规则、落地指纹与旧验证全部一致时恢复旧版输出 |
| 备份恢复 | 隔离并吊销旧订阅，待入口与落地完成恢复核对并取得恢复后的新公网探测成功结果后恢复资格 |

### 个人线路的归属、用量与准入

管理员可将一条 Realm 入口显式分配给一位普通用户。分配要求 Linux 入口 Agent 已协商 `engine.relay.admission.v1` 并具有对应的防火墙权限。给个人订阅关联一个落地服务后，只有同时分配给该用户、匹配该落地且已通过公网验证的中转入口才会随订阅导出。也可以只给用户分配独享中转线路。

遇到 `relay_admission_unavailable` 时，在入口节点的[「Agent 健康」](MONITORING.md#agent-健康)中查看「能力信息 → 中转逐线路准入」。Agent 在握手时检查 `/proc/sys/net/netfilter/nf_conntrack_count` 是否存在，并通过 Netlink 枚举 nftables 的 inet 表。无需启动额外的守护进程。请在宿主机检查内核连接跟踪和 Agent 所在网络命名空间的 `CAP_NET_ADMIN` 权限，修复后重启 Agent，确认「已协商」再分配。

新建默认托管或 Realm 配置时，Linux 后台安装器会在 systemd 或 OpenRC 宿主机上按需加载 `nf_conntrack`，并为可加载模块设置开机加载。手动安装时可用 `--skip-conntrack` 跳过。已有配置的升级和容器内安装不会代为修改宿主机。

中转额度按入口监听地址、传输协议和端口的实测字节归给线路所有者。共享落地的订阅额度按引擎认证凭据归给凭据所属账户。Bob 使用 Alice 的入口并以自己的有效凭据通过落地认证时，入口字节计入 Alice 的中转额度，落地字节计入 Bob 的订阅额度。下载订阅和更换客户端格式均不消耗这两项额度。

中转额度耗尽、过期或有限额度超过十分钟缺少有效计量时，Panel 立即暂停分发该用户的相应入口。共享落地的订阅额度耗尽时，还会暂停该授权及其所属用户的依赖入口。Agent 按线路限制新 TCP 连接和新 UDP 流，保持 Realm 监听及同进程其他线路运行。已建立的流可以自然结束，后续实测字节仍计入原来的额度。节点离线期间，线路详情显示待确认，用户应以节点回报为准。恢复额度后还要等待准入规则恢复及该线路的新一轮公网验证。

解除分配后，专用入口从该用户的线路和订阅中移除，节点拒绝新连接，已有流量继续计入原所有者，直至线路重新分配。此时 Realm 仍保留转发规则，删除线路前仍须撤除规则。管理员重新分配时，如果前次节点变更仍在执行或结果待核对，页面会提示稍后重试。新所有者从自己的测量基线开始计量，原账户的已用额度归原账户保留。

## 双层探测机制

### 1. TCP 线路的入口节点内部探测（`engine.relay.probe.v1`）

- 手动触发：`POST /api/v1/relays/{id}/probe`（返回 `202`，同线路冷却 60 秒）。
- 定时触发：后台每分钟执行 `ScheduleRelayProbes`，至多选取 8 条距离上次探测或发布超过 30 分钟的线路。
- 网关派发携带 `relay_probe` 的 `engine.inspect` 任务至入口节点（不创建新配置修订）；Agent 对照本机托管配置分别回报 `listen`（`passed|timeout|refused|unreachable`）与上游 `dial`（`passed|dns|timeout|refused|unreachable`）。

[任务中心](TASK_CENTER.md#中转线路探测)默认只展示异常的自动探测。按操作筛选「中转线路探测」可查看全部探测记录。

### 2. Panel 侧公网探测（`internal/relayprobe`）

- 后台 `RunRelayPublicProbes` 在引擎、任务、权限或恢复状态提交后重算可执行探测的最早到期时间。对应 Realm 成功应用并运行后，调度器按到期时间领取工作，使用 30 秒持久租约处理中断恢复。管理员也可通过 `POST /api/v1/relays/{id}/public-probe` 手动重测。
- 运行中的线路每 24 小时自动复测一次。周期复测期间保留前次通过结果；网络或探测点异常时隔 15 分钟重试，连续 3 次失败后暂停订阅分发。授权撤销或映射变化立即阻断分发。暂停后仍按日复测。
- **目标防 SSRF 授权**：公网端点须存在 `relay_public_bindings` 记录，且满足：
  - `port_allocations` 存在与线路传输协议匹配的公私端口映射；或
  - VPS 节点直连同端口，或由管理员在发布时显式授权探测节点上报公网 IP 上的指定端口（既有分配记录优先）。
- 开启 Salamander 的 Hysteria2 落地需要独立网络上的 Panel 探测。Panel 在本机使用该服务的混淆密码向已授权的中转 IP 发起 QUIC 握手，校验落地服务的 SNI 和证书。检测不发送应用请求或用户凭据，也不将混淆密码传给外部探测点或 Realm。使用外部探测点时此类检查返回 `obfs_requires_panel`，未通过验证的线路不会分发。
- 部署配置（`VIORKA_RELAY_PROBE_SOURCE`、`VIORKA_RELAY_PROBE_AUTH_FILE`）详见 [中转线路公网探测点](DEPLOYMENT.md#中转线路公网探测点)。

## 验收与回退

- 生产上线或版本验收时，应在真实 VPS / NAT 节点核对入口监听、上游拨号、外网公网探测与对应协议的客户端实际连接，覆盖正常发布、错误映射、落地拒绝、同端口切换回滚与离线撤除场景。
- 数据库回退应使用发布前的一致性备份，重启恢复后按 [客户端订阅](SUBSCRIPTIONS.md#从备份恢复) 完成入口与落地核对并等待自动重测通过。

### 线路列表与诊断

控制台通过浏览器 WS 的 `listRelays`、`getRelay` 和 `listProxyServices` 调用同一组鉴权处理器。首次连接先订阅再发送排队的请求。重新连接或权限重置后重新读取列表和打开的诊断。

- `GET /api/v1/relays` 每页最多 50 条摘要。`entry_engine`、`landing_engine` 与 `service` 限定读取范围。全局 `counts`、`entries`、`landings` 只覆盖该范围内有权查看的线路。服务端在同一读快照内处理 `entry_node`、`landing=引擎ID/服务ID`、`status`、`q`，先筛选再排序分页，`total` 为筛选后的条数。
- 默认按需处理、待发布或验证、可供订阅、其他的顺序排列，同组再按中文名称和 ID 排序。`sort=name` 只按名称和 ID 排序。常用汉字的顺序由 `scripts/generate_relay_collation.mjs` 按浏览器的简体中文规则生成。更换 ICU 版本时复核混排夹具。
- `GET /api/v1/proxy/services` 对当前页和页外 `selected` 服务只返回 `relay_summary` 数量和单条关联的角色。打开关联面板再按该引擎及服务分页读取。落地筛选下只有通过验证、入口在线且验证未过期的实际生效路径计为可用。
- 打开诊断通过 `GET /api/v1/relays/{id}` 获取详情，包含发布基准、同实例影响与探测记录。仅凭列表摘要无法提交发布。

### 引擎发布前的线路审查

服务用引擎 ID 和服务 ID 共同定位。线路详情的 `landings` 按两者合并，每组可能同时包含 `serving`（验证通过的实际路径）、`target`（已发布目标）和 `draft`（已保存草稿）。按落地筛选的列表只计一次线路。只改草稿不会转移生效路径的分发资格。撤权后仅入口管理者可在未按落地筛选的列表中清理脱敏记录。

保存草稿后通过 `GET /api/v1/engines/{id}/relay-impacts` 审查所有可见关联。更换凭据传 `rotate_service_id`，恢复配置传 `restore_previous=true`。将返回的 `snapshot` 作为 `engine.apply` 的 `impact_snapshot` 提交，同时传原草稿版本。读取失败时禁止提交。收到 409 后刷新并重新确认。相同操作重试沿用幂等键。受理后仍需等待执行结果和路径验证。
