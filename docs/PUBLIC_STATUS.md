# 公开节点状态页

Viorka 内置可选的匿名访客状态页 `/`（以及单节点观测页 `/status/:nodeId`，`/status` 重定向至 `/`），默认关闭。实现位于 `internal/httpapi/public_status.go`、`status_{feed,metrics,stream,trends}.go`、`internal/inventory/public_status.go` 与 `internal/platform/exchange/rates.go`。

## 发布控制与节点分类

- **发布配置**（`GET/PUT /api/v1/settings/status-page`、`POST /api/v1/settings/status-page/preview`，仅管理员）：控制总开关与价格隐私。价格、租期、到期日和相关估值默认隐藏，管理员启用 `show_billing` 并发布后才对访客展示。最多发布 **128 个**节点，配置每个节点的公开别名与排序；修改使用乐观版本号防并发覆盖。关闭整页或撤下单个节点后，后续匿名访问返回 `404`，在线公开 SSE 收到 `withdrawn` 事件。
- **节点分组与标签**（`GET/PUT /api/v1/node-categories`、`PATCH /api/v1/node-categories/members`）：全局目录最多 **256 项**（`group` 单选、`tag` 多选），默认仅后台可见；显式勾选 `shared` 后才在公开节点卡片展示。

## 访客可见数据与脱敏边界

节点列表默认将离线节点排在最后，在线和离线节点各自按管理员设置的发布顺序展示。访客也可按名称、带宽或到期时间排序。

节点卡片沿用全局 TCP 展示设置，默认显示该节点前 3 条线路，手动选择最多 8 条。节点详情与历史查询展示全部已配置线路。

公开接口仅暴露受控脱敏视图，**不包含真实 IP 地址、原始 TCP 探测目标、网卡列表或私有分类**：

- **在线与实时带宽**：在线/总节点数、有效双向实时带宽总和（单位 `B/s`）；带宽有效性独立于管理 WSS 状态，参考快照 `fast.expires_at` / `full.expires_at`。
- **累计流量**：基于 `node_daily_traffic` 汇总出入站累计流量，并标注最早记录日与缺口标记。
- **资源与租用信息**：国家/省市（GeoIP）、节点类型、OS/架构、公网地址族、CPU/内存/Swap、文件系统容量、磁盘 I/O、负载、连接数、进程数、运行时长、TCP 线路延迟与失败率（仅展示配置名称或「线路 N」）。启用费用公开后可查看到期日、周期价格与剩余租期折算估值。
- **外币汇率折算（`internal/platform/exchange`）**：当已发布节点含非 CNY 价格时，按 UTC 日期拉取并持久化 `https://api.frankfurter.dev/v2/rates?base=USD`（3 秒超时、1 MiB 上限、失败 15 分钟重试），将剩余租期折算为人民币并在页面标注实际报价日期。

## 公开接口与实时流（SSE）

| 路径（相对于 `/api/v1`） | 鉴权 | 说明 |
| --- | --- | --- |
| `GET /status`（可选 `?node=<id>`） | 匿名 | 公开快照（含系统设置中的面板名称 `title`），5 秒缓存，受 32 路并发读取槽保护；未开启返回 404 |
| `GET /status/nodes` | 匿名 | 公开节点轻量目录（ID、别名、在线、类型、分组与地区） |
| `GET /status/nodes/{id}/history?range=1h\|6h\|24h\|2d\|7d` | 匿名 | 当前已公开节点的 8 组资源趋势（最多 120 桶）与 TCP 探测历史，受 4 路并发历史槽保护。相同节点、窗口、发布修订及探针配置共享最多 15 秒的缓存，每次响应前再核对发布状态 |
| `GET /status/events`（可选 `?node=<id>` 或 `?node=<id>&view=summary`） | 匿名 | 公开 SSE 实时流，受 64 路公开连接限流与共享 `statusBroadcast` 生产者保护 |

### 公开 SSE 广播机制

- 所有访客共享单个 `statusBroadcast` 生产者和一份 `DemandSubscription`。详情访客只为正在查看的已发布节点申请实时租约；总览访客订阅整个发布范围。访客加入、离开或发布范围变化后重新计算并集。生产者按 2 秒偶数秒边界合并增量（`delta`），每 15 秒发送心跳，拥塞或范围变更时自动下发新 `snapshot` 重置基线。
- 全量快照与每批变更节点各批量查询一次当日流量，状态卡片仅投影最近 20 个实时速率采样。详情连接沿用各自的趋势游标，当日流量来自共享广播。
- 最后一个访客断开后释放公开页的实时采样引用；页面连续隐藏 30 秒后前端主动断开 SSE 并保留当前展示，恢复可见后按新快照重新订阅。
- 单节点历史视图使用 `?node=<id>&view=summary` 跟踪在线状态，省去实时趋势点的投影。
