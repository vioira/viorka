# 节点主机监控

Viorka 监控系统仅运行 **Telemetry v3**（能力 `node.telemetry.v3`），已完全移除历史 v1/v2 协议。完整线协议与字段 Schema 见 [`api/agent/v1/TELEMETRY_V3.md`](../api/agent/v1/TELEMETRY_V3.md)。

FreeBSD、macOS 和 Windows 纯探针沿用同一套主机遥测、TCP/ICMP 探测和网卡流量账本。FreeBSD 和 macOS 报告根文件系统容量，Windows 报告系统卷容量，Windows 网卡使用 `if` 加接口索引（如 `if12`）。这些平台不提供 Linux cgroup 资源和整盘 I/O，Windows 也不提供 Unix 负载均值。缺失指标按不可用显示，不计为零。

## 采集与传输架构

实现位于 `internal/monitoring/` 与 `internal/gateway/telemetry*.go`。

- **管理 WSS 接入**。普通和实时采样通过同一条连接发送 `node.metrics.v3`，单帧上限 64 KiB。断线期间 Agent 在有限缓存内保留待确认样本，重连并激活后补传。
- **实时订阅**。控制台或公开状态页有观看者时，网关通过 `node.metrics.demand` 授予 90 秒租约，每 30 秒续租。最后一位观看者离开后保留 15 秒宽限期。Agent 按配置的 1–5 秒间隔发送实时数据。
- **限流与去重**。
  - 每节点最多 16 次接入/秒，突发 32 次及 2 MiB。全局最多 8 路并发 JSON 解析，网关最多承载 1024 条 Agent 连接。
  - 按 `run_id`（10 分钟内最多 4 个）与分组单调序号（`fast`、`full`、`public_ip`）去重，位点持久化于 `metric_ingest_checkpoints`。
  - 批上限：单批最多 `300` 条 `fast`、`8` 条 `full`、`2` 条 `public_ip`、`16` 条 `daily_traffic`。

### 监控设置下发与激活

- 节点建连且同时协商 `node.telemetry.v3` 和 `node.telemetry.wss.v1` 后，Panel 立即下发 `node.telemetry.ready`（携带 `session_generation`、监控设置、TCP 探测目标、日流量配置、激活确认与慢速运行时长标志），等待最多 30 秒接收 `node.settings.v3_result`；协商 `node.telemetry.activation.v1` 时回复 `node.telemetry.activated`。
- `GET /api/v1/nodes` 的每个节点通过可选的 `metrics` 返回列表指标摘要，列表订阅使用相同结构。摘要包含资源用量、账期流量和选中的 TCP 探测结果。只需节点资料时可传 `metrics=false`，服务端会跳过指标读取。遥测设置、设备明细及完整监控快照可通过 `GET /api/v1/nodes/{id}/metrics` 获取。
- 管理员通过 `PUT /api/v1/nodes/{id}/telemetry-settings` 调整上报周期、WSS 间隔、网卡过滤及账期流量配置；状态通过 `GET /api/v1/nodes/{id}/telemetry-settings/status` 观测。

## 实时缓存、趋势与历史留存

- **实时内存缓存（`telemetryLiveCache`）**：全局预算 **32 MiB**，每节点保留至多最近 **10 分钟**、600 个样本。批次通过历史接入后才更新实时缓存，更新期间会定期回收过期点，包括已经断连的节点。容量不足时优先保留最新快照，按各节点可回收样本数缩短实时窗口。快照也无法容纳时，该批仍按历史接入结果确认，实时读者继续看到上次可用数据及其原有采样时间。管理端与公开状态页提供 8 组趋势曲线（`cpu`、`memory`、`network`、`connections`、`load`、`disk`、`disk_io`、`processes`，每图上限 120 点，缺失区间保留显式断线，不补零）。
- **30 秒权威聚合桶（`TelemetryRecorder`）**：
  - `CPU`、`Memory`、`Swap` 取均值（Mean）；网卡速率、TCP/UDP 连接数、进程数与磁盘 I/O 取峰值（Peak）；容量、负载、流量计数与运行时长取桶内最新快照。
  - 待刷盘内存上限 **32 MiB**（单节点 4 MiB、每节点最多 256 个 TCP 探测点）；后台每 5 秒批量事务落盘（按待写桶与探针点计费，每批上限 512 条 / 8 MiB，有积压时每轮最多 8 批，失败按 5s–60s 退避）。
- **历史保留与查询**：
  - 采用双 UTC 周表轮换（`metrics_history` / `metrics_history_old` 与 `tcp_probe_history` / `tcp_probe_history_old`），保留 **7–14 天**。
  - `GET /api/v1/nodes/{id}/metrics/history` 支持 `10m` / `1h` / `6h` / `24h` / `2d` / `7d`，默认粒度分别为 30、30、180、720、1440、3600 秒。仅 `range=10m` 支持显式指定 `period_seconds=60`。

## 流量账本与校准

内存、Swap、磁盘容量、流量与额度按字节传输和存储，流量也按字节累计。网络和磁盘 I/O 速率按字节/秒。界面按 1024 进位显示 B、KB、MB、GB、TB，速率附加 `/s`。例如 1024 MB = 1 GB，2,048,000 MB = 1.953125 TB，显示时舍入为 2 TB。流量额度与校准表单按同一进位换算成整数字节，已有额度按原字节值回填。

- **月度账期设置**：在节点监控设置中配置 `reset_day`、`reset_hour`、`reset_minute`、`timezone`（IANA 时区）、`billing_mode`（`both` / `outbound` / `inbound`）、`quota_bytes` 与网卡白名单；Agent 在本地 `traffic.dat` 持久累计并上报账期用量。
- **日流量账本（`node.traffic.daily.v1`）**：Agent 上报按本地计费日切分的出入站流量；Panel 持久化至 `node_daily_traffic` 后才在 `node.metrics.receipt` 中返回 `daily_traffic_acks`。通过 `GET /api/v1/nodes/{id}/traffic/daily` 查询（单次范围上限 366 天），并用于总览与公开状态页累计流量展示。
- **日流量对账**。协商 `node.traffic.daily.reconcile.v1` 后，某一天累计回退时，Panel 对该日的接收、发送字节分别取较大值并随回执下发。Agent 立即保存校准后的日账本，其他采样照常接收。旧 Agent 仍使用原有的严格确认规则。
- **手动校准**：管理员通过 `POST /api/v1/nodes/{id}/traffic-calibrations`（返回 `202`）下发 `traffic.calibrate` 任务（5 分钟超时、最多 3 次尝试），对齐当期 `rx_bytes` 与 `tx_bytes`。

## 线路延迟探测

管理员可在「系统设置 → 通用 → 探测并发上限」调整每个节点同时探测的目标数。普通模式默认 **8**，低资源模式默认 **2**，两项均可设为 1 至 30 的整数。纯探针和本地指定单个引擎的 Agent 使用低资源模式。两档上限同时适用于继承和独立配置的目标，修改后自动下发，无须重启。旧 Agent 仍使用原有调度方式，升级支持 `node.tcp_probe.concurrency.v1` 后才会应用自定义上限。

Agent 按目标数和所选上限分配并发。一路完成后立即领取下一目标，结果仍按目标原顺序上报。单轮达到 12 秒上限时只记录已完成的目标，下一轮从未完成的位置继续。并发数较低、慢目标较多时，同一目标可能需要多轮才能采样一次。

每个节点在「监控与探测」中统一选择 TCP（默认）或 ICMP，适用于该节点继承的全局目标和独立目标。TCP 使用目标指定的端口，省略时使用 443。升级后，未指定探测方式的节点改用 TCP，已明确选择 TCP 或 ICMP 的节点保持原设置。探测目标以 `icmp:主机` 标识 ICMP，以 `主机:端口` 标识 TCP。两种方式独立累计历史。Panel 仅向声明 `node.icmp_probe.v1` 的 Agent 下发 ICMP 目标，旧 Agent 可继续执行 TCP 目标。

- 管理员在全局设置或节点设置中配置最多 **30 个**探测目标及展示名称（`ValidateTCPProbeTargets` 允许域名与单播 IP，含回环、私网、CGNAT 等受限地址，仅过滤 `0.0.0.0`、`::` 等未指定地址及多播地址；Agent 解析后按同一规则筛选可用地址并正常执行探测）。
- 新面板内置电信、联通、移动三个目标。全局或节点独立配置均可拖拽排序。节点列表与公开状态页默认按节点顺序显示前 3 个，可在全局设置按地址选取最多 8 个；独立节点仅显示与所选地址匹配的目标，详情显示全部。
- Panel 在发送前记录实际下发的探测范围。Agent 升降级后，如果下发内容改变（例如从前 3 个目标恢复为全部目标），Panel 递增监控设置版本并清除旧回执。普通重连沿用原版本。旧版已连接的节点若缺少回执、只应用了部分目标、已发生版本冲突，或继承了空的全局目标且无法确定旧版下发内容，首次重新下发时会递增一次版本。
- Agent 停用探测、更换目标或更改生效的并发上限时会取消旧轮次，忽略旧结果。本机文件描述符、内存或网络缓冲区耗尽时，受影响目标跳过本次采样，保留窗口内已有样本。拒绝连接和目标超时仍计入失败率。
- 比较探测目标时忽略域名大小写和末尾的根标签，按 IP 地址及端口数值匹配等价写法。不同探测方式或不同 TCP 端口分别统计。切换到 ICMP 后，同一主机的多个端口合并为一个目标，沿用第一项的名称与位置。仅修改等价写法不会中断该目标的历史展示。
- Agent 随 `full` 分组上报延迟与失败率，Panel 聚合成 1 分钟 `tcp_probe_history` 桶（保留 7–14 天），通过 `GET /api/v1/nodes/{id}/tcp-probes/history` 按 `1h` / `6h` / `24h` / `2d` / `7d` 查询，对应默认粒度为 60、300、900、900、3600 秒（最多 240 桶）。展示桶保留最近一次完整窗口快照，同时按目标给出区间 `min_ping`、`max_ping`、`max_loss`。全丢包的区间省略延迟极值。
- 控制台节点卡片通过实时指标摘要更新探针。Agent 重启后，Panel 仍可展示当前目标最近一轮有效实测，直到更新结果送达或该轮过期。过期时间按探测时间和首次接收时间中较早者起算，为上报间隔的三倍，至少 90 秒。

## 主机运行时长与在线状态

- **运行时长**：协商 `node.uptime.slow.v1` 时由 `public_ip` 慢速分组持久化上报（保留 16 分钟新鲜度）；兼容旧版时从 `fast` 分组每 10 分钟节流写入。
- **在线判定与区分**：节点管理连接在线、指标新鲜度、设置已应用与实时需求租约彼此独立。后台每秒执行 `ExpireOffline`（按 `heartbeat_timeout_seconds` 判定离线并触发离线告警）；Agent 发送 `4001` 正常停机关闭码时标记离线但不触发异常离线告警。


### Linux 容器与服务额度

节点概览显示系统可见内存，以及协商 `node.resources.v1` 后的 Agent RSS 和 cgroup v2 用量。内存单位为字节，PID 用量按 Linux 任务计数，包含线程。Agent 在完整采样周期内查找可见祖先中最小的内存和 PID 上限，并在限制所在组读取对应的当前用量。节点额度和更严格的 Agent 服务额度可分别显示。cgroup 命名空间外的上限可能不可见。控制器缺失或读取失败时省略该项；所有可见层级均为 `max` 时显示无限额。历史内存曲线仍按 procfs 的系统可见内存统计。

## 普通用户的服务流量

流量来自 Linux nftables 在托管监听地址、传输协议和端口上统计的上下行字节之和，包含网络报文开销。计数需要内核支持 nftables，并需要 Agent 具备 `CAP_NET_ADMIN`。普通用户的中转及订阅均独立于节点网卡账期。有限流量服务在获得有效计量前暂停；首次采样建立基线，后续增量计入该账户。跨越月重置边界的采样间隔无法精确拆分，系统以新账期的第一次读数重新建立基线。Panel 按月重置并通过 Agent 调整对应监听服务，保留管理员的启停意图。节点断线时维持最后已应用的配置，重连后执行待生效的暂停或恢复。采样与执行均有延迟，达到上限时可能有少量额外用量。

在线连接和来源 IP 的采样与保留规则见[引擎服务](ENGINE_SERVICES.md)。
