# 浏览器统一 WebSocket

已登录控制台（`AuthenticatedLayout` 下的 `RealtimeProvider`）统一复用单条 `GET /api/v1/ws` 连接（子协议 `viorka.browser.v1`），在同连接上承载允许列表内的 JSON RPC 与多路实时订阅。Agent 管理通道仍独立使用 `/api/v1/agents/ws`。公开状态页独立使用 `/api/v1/status/events`。

## 握手、限流与配额

实现位于 `internal/httpapi/browser_socket.go`、`browser_commands.go` 与 `web/src/api/browser-socket.ts`：

- **鉴权握手**：建立连接时校验会话 Cookie、可信 Origin 及空查询串；5 秒内必须发送 `{"type":"hello","csrf":"<会话CSRF>","enabled":true}`（恒定时间校验 CSRF），成功后下发通知 `snapshot` 与 `ready`。
- **帧与速率约束**：JSON 严格解码（拒绝未知字段）；hello 阶段入站帧上限 **64 KiB**，鉴权通过后放宽至 **8 MiB + 64 KiB**（满足引擎草稿保存）。每连接每 10 秒最多处理 **120 条消息**，超额暂停读取至下一窗口而不断开。
- **并发与心跳**：客户端同时在途请求上限 64 个；服务端命令队列与响应队列各 16 个，命令串行执行，单命令超时 10 秒（证书目录扫描为 30 秒，引擎版本目录刷新为 40 秒），写帧超时 5 秒，每 15 秒执行心跳与会话有效性复查。单连接可在 3 秒内复用会话校验，过期时间和账号权限变更立即使该结果失效。RPC 经过原处理器鉴权。连接计入全局 128 路流连接信号量。

## JSON RPC（`request` / `response`）

浏览器 WS 操作白名单见 `internal/httpapi/browser_commands.go`，前端按 `web/src/api/browser-operations.ts` 将匹配的请求路由至 WS，其余 REST 调用继续走 Ky HTTP：

```json
// 请求
{"type":"request","id":"r1","method":"saveEngineDraft","params":{"id":"engine-id","body":{"version":7,"services":[]}}}

// 响应
{"type":"response","id":"r1","status":200,"data":{"version":8,"services":[]}}
```

- `method` 必须在服务端 `browserOperations` 白名单内；服务端进程内直接调用对应的已注册处理器，完整复用角色检查、节点引擎授权、字段校验、审计来源 IP、并发版本冲突与幂等语义。
- 证书列表、详情、授权、目标版本、版本吊销、节点核对和扫描器均有对应的白名单操作。上传、预览及提交 PEM 经 REST。分发和核对的进度通过 `certificate.updated` 刷新，扫描及到期告警通过 `certificate.scan.completed`、`certificate.alerts.updated` 刷新。
- 命令面板使用 `searchEntities`（REST 对应 `GET /api/v1/search?q=…`）检索可见节点、服务、中转及成员，每类最多八项。成员检索限管理员。
- 任务中心和告警规则的服务器选择器使用 `listNodeOptions`（REST 对应 `GET /api/v1/node-options`）按名称或 ID 分页检索节点。参数 `query` 支持 `q`、`pageIndex`、`pageSize`，每页最多 20 项，仅返回节点名称、ID 和匹配总数。
- 管理员可用 `checkAlertSampling` 检查告警窗口与节点采样周期。该操作只读，与 `POST /api/v1/settings/notifications/sampling` 共用校验和分页。
- 管理员订阅 `{"kind":"alert.delivery","all":true}` 接收渠道投递状态失效事件。通知页也监听可能引起入队的证书变更、扫描完成和证书告警事件，重新读取通知设置中的投递和队列状态。
- 失败响应的 `data` 为标准 `{"code","message"}` 错误对象；任务响应中的 `202` 表示已受理。无服务引用的证书可以设置目标版本，此时响应中下发节点数为零。
- 断线、超时或取消不会撤销服务端已提交事务；客户端**不自动重发**在途请求，须通过任务状态或幂等键核对结果。
- 收到关闭码 `1008` 后停止重连，会话重新建立前立即拒绝新请求。临时断线仍按退避策略重连。

## 多路订阅（`subscribe`）

客户端通过发送 `subscribe` 帧声明当前页面所需订阅，省略对应字段即取消订阅，不重建连接：

```json
{
  "type": "subscribe",
  "node": "node-id",
  "engine": "engine-id",
  "enabled": true,
  "scope": "node=node-id&view=live",
  "generation": 3,
  "overview": {"generation": 1, "traffic_generation": 2, "range": "week", "timezone": "Asia/Shanghai"},
  "views": {
    "task_page": {"generation": 1, "state": "all", "pageIndex": 1, "pageSize": 50},
    "metric_trends": {"generation": 2, "node": "node-id", "range": "1h"}
  }
}
```

### 订阅域说明

| 订阅项 | 推送事件 | 合并与刷新策略 |
| --- | --- | --- |
| 业务变更（`node`/`engine`/`changes`） | `event`（`change` / `ready`） | 经 `internal/realtime.Hub` 过滤合并；选中引擎附带配置摘要，恢复核对页按 `changes: [{"kind":"recovery","all":true}]` 增量更新；队列溢出（>256）发送 `ready` 触发全量重同步 |
| 实时指标（`scope` + `generation`） | `metrics` | 节点列表按视口内的卡片以重复的 `id` 参数订阅摘要，节点详情使用 `node` 和 `view`；列表增量仅包含有变化的节点及移除 ID；`live` 视图 2 秒合批，其余视图 5 秒合批；客户端丢弃旧 `generation` 帧；页面隐藏时暂停 |
| 线路探测历史（`tcp_history`） | `tcp_history`、`tcp_history_error` | 以 `node`、`range` 和 `generation` 指定当前订阅。首帧、重连和目标变更时发送完整窗口。后续按已提交的分钟数据增量合并，必要时重读受影响的展示桶并发送完整窗口 |
| 首页总览（`overview`） | `overview`、`overview_traffic` | 业务统计按账号共享，在变更或到期后合并刷新，间隔至少 5 秒，空闲时每分钟校准。实时吞吐和节点配额提醒使用最长 5 秒的共享数据，普通遥测更新不重查业务统计。日流量趋势（`day`/`week`/`month`）在日流量或节点监控设置变更、采样过期及跨日时刷新，排名里的实时配额独立更新，两者分别最多每 60 秒查询一次。单项失败发 `*_error` |
| 命名视图（`views`） | 同名事件 / `*_error` | 每连接每类至多 1 项，携带独立 `generation` |

总览流量排行的 `overview_traffic.top_nodes[].quota_quality` 沿用 Agent 的 `traffic.quality`，仅在本周期用量已知且存在采样质量标记时返回。为兼容旧客户端，同时返回 `quota_estimated: true`。用量仍是已记录的字节数。读数过期时，`quota_used_bytes` 与质量标记一并移除。

节点详情的 `node=<id>&view=health` 订阅返回带 `agent_health` 的指标快照。管理会话变化、心跳和遥测分别触发刷新，订阅本身不请求实时采样租约。会话重置时即使采样时间回退，也采用新代次的快照。管理员可通过 `getNodeMeterHealth` 分页读取该节点的[用户计量健康](MONITORING.md#用户计量健康)。

相同提交版本的总览、任务汇总及指标读取合并生成快照，最多复用 1 秒。总览按账号隔离。控制台 REST 与 WS 共享指标列表、详情和探测历史读取。列表按已核对的节点集合共享，详情按节点、回放游标和摘要模式共享。探测历史按节点、有效目标、窗口和粒度共享，指定起止时间的查询与滚动窗口分开缓存。每条连接保留自己的订阅代次和增量基线。

更新探测配置后会清除对应的设置缓存并刷新投影。列表按当前配置的名称、顺序和展示选择显示线路。详情和历史只返回当前目标的实测数据。样本过期或历史窗口最早一分钟移出时，快照可提前失效。实时样本到达不会让已提交的探测历史重复读库。

命名视图明细：

| 视图键 | 参数 | 更新节奏与语义 |
| --- | --- | --- |
| `task_page` | `state`（`all` 或任务状态）、`pageIndex`（从 1 起）、`pageSize`（默认 50，最多 100），结果包含 `items` 与 `total`，可选 `node`、`operation`、`query`。时间筛选可用绝对时间 `since`、`until`，或单独使用滚动窗口 `range`（`1h`、`24h`、`7d`、`30d`） | 服务端按查询时刻计算窗口。按任务变更、节点改名和匹配记录到期合并，最多每秒查询一次。筛选条件无效时向当前代次发送 `task_page_error`，同一连接的其他视图可继续使用 |
| `task_summary` | 无 | 最多每 5 秒计算一次（含 24 小时滚动窗口） |
| `metric_trends` | `node`、`range`（`1h`/`6h`/`24h`/`2d`/`7d`） | 历史桶提交后最多每 30 秒刷新一次 |
| `minute_history` | `node`、`range: "10m"` | 最多每 60 秒更新；首帧 `reset: true`，后续增量推送 `points` 与移出的 `removed` |

- 系统设置的 `realtime_updates` 控制 WS 后台推送和公开状态页实时更新。关闭后释放采样需求，控制台首读快照、翻页、手动刷新与配置 RPC 继续可用。
- 业务 Hub 非持久化且不承诺事件回放；重连后客户端重新握手、恢复订阅并按最新快照校准状态，不覆盖表单未保存输入。

节点列表只处理当前连接和订阅代次的指标。收到零时间且无任何观测的空摘要时清空对应的旧指标和会话快照中的指标，在列表快照有效期内保留清空前的采样时间，返回列表或切换节点时，迟到的读取和旧采样不能将其恢复。订阅移出视口或临时断开时保留最后一次有效观测，缺失数据不补零。

控制台的[会话内页面快照](../web/README.md#会话内页面快照)与服务端的快照合并各自独立。总览、流量、任务页和任务汇总在进入时按新代次请求，即使命中摘要也会校准。退出或隐藏时移除这些视图及列表变更订阅，恢复可见后重新订阅并读取。迟到帧须匹配当前连接和视图代次，异步读取还要匹配查询条件与缓存版本。关闭实时更新时仍可首读、切换筛选和手动刷新，不启动轮询。未收到权限变动通知时，客户端只能在后续请求或连接校准时获知变化，服务端始终独立鉴权。

管理员可通过 `getAgentRollout`、`startAgentRollout`、`controlAgentRollout` 查询、创建和控制分批升级。订阅 `{"kind":"agent.rollout","all":true}` 后，计划和恢复观测变化触发重新读取，任务阶段由相应的 `tasks` 订阅提供。

管理员在备份页通过 `changes` 订阅 `{"kind":"backup.updated","all":true}`。启用实时更新后，首次安装订阅、重新启用和备份记录变化会触发 `change` 事件，数据仅含 `{"kind":"backup.updated"}`。控制台收到事件或重连 `ready` 后，用 `GET /api/v1/backups` 重新读取当前页，保留未保存的配置。手动备份仍通过 REST 提交，`202` 表示已受理。关闭实时更新后使用手动刷新，不轮询。

订阅 `{"kind":"agent_update_result","all":true}` 后，控制台收到 Agent 更新终态对应的 `tasks` 变更帧，含已提交的任务结果。重连及刷新时可用 `getAgentUpdate` 读取该节点最近一次更新记录。
