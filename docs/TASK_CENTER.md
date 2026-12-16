# 任务中心与 Agent 更新

控制台「运维 → 任务中心」（`/operations/tasks`）集中展示所有持久化节点任务与近 24 小时统计，并通过浏览器统一 WebSocket 实时增量更新。

## 任务创建入口与权限边界

所有远程任务均在提交时持久化到 `tasks` 表（`UNIQUE(node_id, idempotency_key)`，同键不同载荷返回 `409`），接口返回 `202` 仅表示任务已入队，不代表已执行成功：

| 任务操作 | 创建入口 | 最低角色 / 授权 | 默认超时与最大尝试 |
| --- | --- | --- | --- |
| `node.inspect` | `POST /api/v1/nodes/{id}/tasks`（通用入口仅接受此操作） | `operator` | 5 分钟 / 3 次 |
| `traffic.calibrate` | `POST /api/v1/nodes/{id}/traffic-calibrations` | `admin` | 5 分钟 / 3 次 |
| `engine.{install,upgrade,uninstall}` | `POST /api/v1/nodes/{id}/engines`（安装）、`POST /api/v1/engines/{id}/actions` | `admin` | 5 分钟 / 10 次 |
| `engine.{start,stop,apply,inspect}` | `POST /api/v1/engines/{id}/actions`、中转发布/撤除/探测 | `operator` + 节点 `can_manage`，中转另按操作校验落地权限 | 5 分钟 / 10 次 |
| `engine.recover`（只读） | `POST /api/v1/nodes/{id}/engine-recovery` | `admin` | 5 分钟 / 3 次 |
| `agent.update` | `POST /api/v1/nodes/{id}/agent-update` 或后台自动更新调度 | `admin` | 10 分钟 / 1 次 |

查询接口（`viewer+`）：`GET /api/v1/tasks`（按 `pageIndex`（从 1 起）和 `pageSize` 分页，返回匹配记录总数 `total`，可按状态、节点 ID、操作及创建时间筛选，`q` 可检索任务 ID、节点 ID、节点名称和操作）、`GET /api/v1/tasks/summary`、`GET /api/v1/tasks/{id}`、`GET /api/v1/nodes/{id}/tasks`。前端通过 `/api/v1/ws` 订阅 `task_page`（每秒最多合并一次）与 `task_summary`（每 5 秒最多计算一次）。相对时间筛选按服务端当前时间计算。开启自动更新时，即使没有新任务，窗口内最早的记录到期后也会重算当前页和总数。关闭自动更新时，手动刷新或重新订阅会重新计算窗口。

任务中心进入页面时不读取节点目录。链接中的 `?node=` 直接按节点 ID 筛选任务，用任务中的节点名或 ID 回显。打开节点选择器后，浏览器通过 `listNodeOptions`（对应 `GET /api/v1/node-options`，`viewer+`）按需读取候选项。服务端按名称或 ID 子串匹配 `q`，按 ID 排序后分页，`pageIndex` 从 1 开始，`pageSize` 默认及上限为 20，仅返回名称、ID 和匹配总数。滚动到列表末尾时追加下一页，查询失败可原页重试。选择节点或清除节点条件会回到任务第一页，保留当前时间窗口。

网关在节点上线、任务或引擎变更提交后检查可派发工作。空闲节点每分钟通过只读预检对账，有待处理的任务、目标、额度或证书状态时才进入写事务复核。活动租约、任务截止和证书重试可以提前唤醒检查。证书、引擎和节点任务继续按此顺序领取。会话替换和身份吊销会唤醒或关闭旧连接。

具有节点 `can_manage` 权限的 `operator` 可通过 `POST /api/v1/engines/{id}/sync` 请求重试目标调和，接口返回 `204`。

## 任务状态机、租约与过期恢复

Panel 在创建引擎任务前检查当前握手的引擎范围。相同幂等键和请求内容仍可读回原任务。排队期间若切换模式，任务会显示 `engine_profile_mismatch`（单引擎限制）或 `engine_unavailable`（当前会话缺少管理或恢复能力）。阻塞不增加尝试次数。重新连接后按新能力重新检查，派发时再核对一次。一直未派发的任务到期时保留具体阻塞原因。

- **状态流转**：`queued` → `dispatched` → `accepted` → `running` → 终态（`succeeded` / `failed` / `rolled_back` / `cancelled`）。引擎任务收到有效的 `task.ack` 后，事务提交时通知任务订阅者。重复确认不重复通知，配置是否生效仍以执行结果为准。
- **单节点串行执行**：同一节点任意时刻仅允许 1 个活跃任务在途；引擎任务优先于普通节点任务派发，任意在途 `agent.update` 会阻塞后续引擎派发。
- **租约与回报校验**：节点任务租约 30 秒，引擎任务租约 45 秒；Agent 回报 `task.result` 必须精确匹配 `node_id`、`resource_id`、`task_id` 与 `attempt`，避免迟到消息回退状态。
- **后台过期处理（`Store.Expire`，按最近任务截止或证书租约唤醒）**：
  - 超时普通任务标为 `failed`（`deadline_exceeded`），仅已派发且可能修改节点的引擎操作将状态置为 `unknown`；
  - 已派发但失联的 `agent.update` 在截止时间后 24 小时仍无结果时标为 `update_result_unknown`；
  - 延迟中转撤除任务（`deferredRelayRemoval`）不因节点离线提前过期；
  - 过期托管恢复记录自动擦除 `managed_engine_recoveries.snapshot_encrypted`。
- **启动恢复（`Store.Recover`）**：Panel 重启时重置 `agent_management_connected=0` 并执行离线检查，保留未终结任务供节点重连后继续或按截止时间收敛。

节点详情与任务中心均可打开任务详情。任务中心的「按 ID 打开」接受完整任务 ID，确认后通过 `?task=` 打开详情抽屉，关闭时保留列表筛选与页码。输入任务 ID 不触发模糊搜索，普通搜索框仍使用 `q` 检索。在集中证书暂存完成前，任务保留在队列并显示「等待证书暂存」，同节点其他可执行任务继续派发。

`POST /api/v1/tasks/{id}/cancel` 接受 `{"force":false}`。管理员可以取消尚未投递的队列任务，操作员可以取消待派发的 `node.inspect`。已派发的 Agent 更新超过执行截止时间且管理连接断开时，管理员可显式提交 `{"force":true}` 结束等待。该任务记录为失败并标记结果未知，后续仍可按原任务核对受支持的更新收据。

取消尚未派发的引擎启动或停止任务时，如果较新的配置目标继承了该任务的运行意图，面板会在同一事务内追加修订，恢复已确认的运行意图，保留独立的配置更改和同步错误。使用相同幂等键重试引擎检查时，面板按原始检查请求匹配任务，后续草稿变化不影响匹配。

失败的节点检查可以从任务详情重新提交，生成独立的只读任务。引擎配置重试沿用目标调和。

## 任务历史与审计日志清理

管理员可分别在任务中心和审计日志的「清理设置」中配置实例级策略，两套策略默认开启。

| 策略 | 初始范围 | 保留期限 | 初始执行时间 |
| --- | --- | --- | --- |
| 任务历史 | 节点检查、流量校准、Agent 更新历史的全部终态 | 最后更新时间早于 90 天前 | 每小时整点 |
| 审计日志 | 系统事件，可另选用户操作 | 创建时间早于 180 天前 | 每天 03:00 UTC |

「至少保留条数」可选，默认关闭。开启后，在所选范围合计保留最近的指定条数，未超期的记录也计入该数。例如，有 520 条符合范围的记录且全部超期，设置至少保留 512 条后可清理最旧的 8 条。活动任务、每个节点最新的更新、结果未知的更新以及引擎修订和资源关联任务均受保护，也不参与条数计算。

「预览影响」按当前表单计算截止时间、超期总数和应用数量限制后可清理的条数。保存策略后从下个计划时间生效。每次执行最多删除最旧的 512 条，剩余记录留待下一次执行。支持每小时或每天指定 UTC 整点，页面显示下次执行的本地时间。重启后对错过的计划最多补跑一个批次。关闭自动清理后任务租约与超时处理继续运行。

策略变更与实际删除均写入审计日志。配置面板展示上次执行时间、结果和实际删除条数。管理员通过 `GET` 或 `PUT /api/v1/settings/cleanup/{id}` 读取或保存策略，通过 `POST /api/v1/settings/cleanup/{id}/preview` 预览草稿。`id` 为 `tasks` 或 `audit-logs`，保存时使用各自的 `revision` 判断并发冲突。

## Agent 版本轮询与签名自更新（`agent.update.v1`）

实现位于 `internal/agentupdate/releases.go`、`internal/storage/agent_updates.go` 与 `internal/httpapi/agent_updates.go`：

- **Release 轮询**：后台每 1 小时拉取 `https://api.github.com/repos/vioira/viorka-agent/releases/latest`（失败 5 分钟重试，20 秒超时、禁止重定向、响应上限 2 MiB），拒绝草稿与预发布版本，仅入库同时具备 `sha256:` 摘要与配套 `.sig` Ed25519 签名文件的 `linux/amd64`、`linux/arm64` 资产至 `agent_release_assets`。ARM32 和 MIPS 探针发行包即使附带签名也不进入此目录。群晖 DSM 和 procd 服务不声明自更新能力，这些节点请使用安装器升级。
- **资格校验**：目标节点须运行于 Linux `amd64`/`arm64` 并在 `system.hello` 中宣告 `agent.update.v1`；目标版本须为严格更新的正式 SemVer 且最近一次检查在 2 小时内。
- **自动与手动更新**：
  - `GET /api/v1/nodes/{id}/agent-update`（viewer+）查看当前版本、目标版本、节点下载代理、代理能力、在途任务以及最近一次已结束的更新。
  - `PUT /api/v1/nodes/{id}/agent-update`（admin）使用 `proxy` 设置节点的 HTTPS 下载前缀（空字符串表示直连），使用 `auto_update` 开关单节点自动更新（关闭时取消尚未启动的 `auto-*` 队列任务）；后台每 15 秒通过 `ScheduleAgentUpdate` 为已启用且在线的节点排入更新（每个目标版本自动触发一次）。
  - `POST /api/v1/nodes/{id}/agent-update`（admin，返回 `202`）立即手动排入更新（若节点有其他在途任务则拒绝）。
- **结果核验**：回报 `succeeded` 时要求上报的 `agent_version` 与目标版本一致；失败错误码限定为 `update_failed`、`update_rolled_back`、`update_rollback_failed`、`deadline_exceeded`。


节点详情、总览统计和自动调度均按操作系统与架构匹配发行包。FreeBSD、macOS 和 Windows 探针不返回 Linux 目标版本、摘要或检查时间。节点详情显示当前版本和本地升级命令。请下载并核验官方安装脚本，FreeBSD 和 macOS 在 root 终端运行 `sh install.sh install`，Windows 在管理员权限的 64 位 PowerShell 中运行 `.\install.ps1 install`。升级复用已有身份，无需注册令牌。

Linux 节点详情的「Agent 版本与更新」提供直连 GitHub、注册页同款内置代理和自定义公网 HTTPS 前缀。手动和自动更新均在创建任务时固定下载方式。签名和二进制通过同一路径下载，仍以官方版本摘要与内置 Ed25519 公钥验证。配置代理需要执行更新的监管程序支持 `agent.update.delivery.v1`。旧节点可先用官方安装器带 `--github-proxy` 参数原地升级一次。

支持该能力的 Agent 会持久化失败阶段、原因码及可选的 HTTP 状态码，并通过管理连接回报。重连时面板请求尚待确认的任务收据，按原任务、执行次数和目标版本核对结果。已标为结果未知的任务也可据此补全终态。任务详情和节点更新记录显示原因；已开启实时推送的控制台收到在线结果提醒。旧节点仍可回报原有的通用错误码。
