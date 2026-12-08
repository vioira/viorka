# 通知规则与外部告警

Viorka 提供**站内通知中心**与**外部告警引擎**两套联动能力。管理员在控制台「通知与告警」（`/notification-settings`）配置规则、外部渠道、消息模板与通知时区；规则评估基于 Panel 持久接收的 Telemetry v3 数据，关闭浏览器后持续运行。实现位于 `internal/alerts/`、`internal/storage/alert_*.go` 与 `internal/httpapi/alert_settings.go`。

## 站内通知中心

- 所有登录用户（`viewer+`）可通过 `GET /api/v1/notifications` 查看最近 100 条站内通知，已读状态按用户独立保存在 `notification_reads`（`PUT /api/v1/notifications/read`、`PUT /api/v1/notifications/{id}/read`）。
- 站内事件与外部待发记录在**同一数据库事务**内提交，确保外部渠道故障或队列满时不丢失站内告警。

## 证书告警

「证书管理」显示目录导入失败、节点部署失败及已发布服务引用证书的到期告警（14 天）。同一问题持续期间只触发一次。目录恢复正常、部署核对成功或续期后，Panel 记录恢复事件。节点部署记录根据查看者的节点授权过滤。触发和恢复会在同一事务中写入证书告警记录，并为已配置的 Telegram / Bark 渠道排队。

## 告警规则与评估窗口

规模上限：最多 **64 条规则**、**24 个渠道**、**32 份模板**（含内置必留的 `node-offline` 离线规则与 `default` / `node-offline-notice` 模板），全局配置通过 `revision` 乐观锁防并发覆盖。

| 监控项 | 单位 | 判断方式 |
| --- | --- | --- |
| `cpu`、`memory`、`disk` | `%` | 滚动窗口（1–60 分钟）内平均值或全部样本严格大于阈值；文件系统按 `已用 / (已用 + 可用)` |
| `upload`、`download` | `MB/s`（1 MB = 1024 KB） | 对节点计费统计网卡的有效速率求和后按滚动窗口评估 |
| `offline` | 分钟（1–1440） | 从 Panel 判定节点离线起计时，重新上线恢复；Agent 发送 `4001` 正常停机免告警 |
| `monthly` | `GB` 或周期额度 `%` | 达到或超过阈值立即触发，沿用节点已应用的计费方向、账期与额度 |

CPU、内存、磁盘和速率规则在对应窗口读数降至阈值的 95% 时恢复。删除规则的最后一个指定节点会停用该规则。

控制台按 1024 进位填写速率和累计流量阈值，保存相关阈值时提交 `threshold_base: 1024`。省略 `threshold_base` 的旧规则和 API 请求沿用十进制阈值，控制台按等价字节数显示。

滚动窗口评估语义（`internal/alerts/evaluate.go`）：

- 窗口状态保存在内存按节点与 `RunID` 隔离（单节点最多保留 1 小时 / 3602 点，不读取历史聚合桶）；已触发告警与上次提醒时间持久化在 `alert_states`。
- 完整窗口要求有效样本覆盖窗口起点且至少包含 2 个样本；采样间隔超过 `1.5 * 采样周期 + 1s`、指标无效、网卡过滤版本变化或会话重建时重新积累窗口。
- 重复提醒间隔支持 `0–43200` 分钟（`0` 表示每次异常仅提醒一次）；可选启用恢复通知。
- 通过 `GET /api/v1/settings/notifications/rules/{id}/status`（游标分页，每页 50 台）可实时查看规则下各节点处于告警中、数据不足、部分超阈值、正常或未设置额度状态。

## 外部渠道、模板与持久投递队列

### 支持渠道

当前仅支持 **Telegram** 与 **Bark**（不支持通用 Webhook、Email/SMTP、Slack、Discord 等）：

- **Telegram**：Bot Token + `chat_id`（支持频道用户名），可填 Topic ID 投递到群组话题，可选择 HTTPS 正向代理。Panel 在连接时验证代理的全部 DNS 地址并连接经验证的公网 IP。
- **Bark**：HTTPS 服务地址 + `device_key`，支持自建服务子路径，经 JSON POST 发送至服务地址下的 `/push`（设备 Key 不进入 URL 查询串）。
- 渠道凭据使用 `.engine-key`（AAD `engine-v1:notification/<channelID>`）静态加密保存，读取接口不返回明文；更换接收目标自动取消该渠道未发消息；备份恢复后清空渠道密钥与待发队列，须重新配置。

### 消息模板

- 每份模板可分别定制首次触发、重复提醒、恢复三阶段的标题与正文，支持变量：`{rule}`、`{node}`、`{metric}`、`{basis}`、`{value}`、`{threshold}`、`{window}`、`{time}`、`{duration}`、`{duration_zh}`、`{state}`。
- 通知时区默认为 `UTC`，支持任意 IANA 时区（仅用于消息展示格式化，不影响数据库 UTC 存储与节点计费时区）。
- 支持 `POST /api/v1/settings/notifications/preview` 预览渲染效果与 `POST /api/v1/settings/notifications/channels/{id}/test`（返回 `202`）排入渠道测试消息。

### 持久投递队列（`alert_deliveries`）

- 按渠道 FIFO 顺序投递，单渠道待发上限 **1,000 条**，单渠道阻塞不影响其他渠道。
- 不同渠道最多四路并发，每个渠道按队列顺序发送。单次 HTTP 请求超时 **8 秒**、禁止重定向；遇到网络错误、HTTP `429` 或 `5xx` 自动指数退避重试（`5s * 2^attempt`，优先遵循 Telegram `retry_after`），最多 **5 次**。

## 管理接口

| 接口（均为 `admin`） | 用途 |
| --- | --- |
| `GET /api/v1/settings/notifications` | 获取规则/渠道/模板配置、凭据状态与渠道最近投递状态 |
| `PUT /api/v1/settings/notifications` | 按 `revision` 保存配置及可选更新的渠道凭据 |
| `GET /api/v1/settings/notifications/rules/{id}/status` | 分页查看规则覆盖节点及当前评估状态 |
| `POST /api/v1/settings/notifications/preview` | 按指定时区预览触发/重复/恢复三阶段消息 |
| `POST /api/v1/settings/notifications/channels/{id}/test` | 向已保存渠道排入测试消息（`202`） |
