# 数据模型与存储

Viorka 持久层集中在 `internal/storage/`，同时支持 **SQLite（默认）** 与 **PostgreSQL 16+**，两者共用一套业务语义，且均按单 Panel 进程模型运行。

## 双存储配置与运行约束

### SQLite（默认）

- 驱动：`modernc.org/sqlite`（纯 Go，无需 CGO）。
- 文件权限要求：数据目录 `0700`，数据库文件须为 `0600` 普通文件。
- 连接参数：`foreign_keys(1)`、`busy_timeout(5000)`、`journal_mode(WAL)`、`synchronous(NORMAL)`、`temp_store(MEMORY)`、`cache_size(-16384)`（16 MiB 页缓存），`SetMaxOpenConns(1)`。
- WAL 使用 `NORMAL` 时主要在检查点同步磁盘。主机断电可能丢失最近已提交但尚未同步的事务，数据库仍保持一致。
- 不得将运行中的 SQLite 文件放在 NFS/SMB 或多实例之间共享。
- 启动发现新迁移时，自动通过 `VACUUM INTO` 在同目录生成 `<path>.before-<timestamp>.bak` 后再执行迁移。

### PostgreSQL 16+

- 驱动：`github.com/jackc/pgx/v5/stdlib`，要求 `server_version_num >= 160000`，默认 `sslmode=verify-full`。
- 会话超时：`ConnectTimeout=5s`、`timezone=UTC`、`statement_timeout=30000`、`lock_timeout=5000`、`idle_in_transaction_session_timeout=30000`。
- 写池固定为 1 个连接，兼容多语句迁移并沿用简单查询协议。迁移通过 `pg_advisory_xact_lock(763491120)` 串行化。
- 主库另设最多 4 个连接的只读池，支持任务分页、订阅下载、服务列表与总览等查询。只读连接默认事务只读，每连接最多缓存 128 条预处理语句。
- 可选 `VIORKA_DATABASE_READ_URL` 接入同一数据库和 schema 的只读副本，额外使用最多 4 个连接。仅历史遥测桶及 TCP 探测历史使用此池，展示延迟取决于复制进度。授权判断、当前业务状态和恢复操作始终使用主库。
- `postgresConnector` 自动将 SQLite 风格 `?` 占位符改写为 `$1..$N` 并适配布尔与动态分区表 DDL；`migrations/postgres/0000_functions.up.sql` 补齐 `json_*` 等 SQLite 兼容函数。

## 嵌入式迁移

建库与迁移 SQL 通过 `embed.FS` 编译进二进制（见 `migrations/`）：

- **SQLite**：`migrations/*.up.sql`，由 `0001_accounts` 开始按文件名顺序执行。
- **PostgreSQL**：`migrations/postgres/*.up.sql`，由 `0000_functions` 开始按文件名顺序执行。
- 两套 SQL 按相同的表组和依赖顺序定义建库基线。主键非空、外键、索引和种子数据随表定义。计量视图在依赖的订阅和共享授权表之后创建。
- 新库从空 SQLite 文件或空 PostgreSQL schema 初始化。已有数据库和备份快照的迁移记录须与当前迁移序列的前缀一致。基线不兼容时，应用拒绝加载并保留原数据。
- 已执行迁移的 SHA-256 校验和记录在 `schema_migrations(version, sha256)`，每次启动与快照校验均核对摘要，防止漂移。
- 成员列表读取公开服务状态与发布凭据的指纹。升级时，Panel 在开始接收请求前按每批最多 16 个引擎补齐当前目标、活跃发布和最近已应用发布的指纹，并补齐已确认的恢复端点。中断后会跳过已提交记录。
- 建库基线要求订阅用户的 `users.password_hash` 为 `NULL`，控制台角色必须有密码哈希。

## 静态加密密钥（`.engine-key`）

实现位于 `internal/storage/engine_crypto.go`：

- 路径固定为 `<VIORKA_DATABASE>.engine-key`（`0600` 普通文件，32 字节 AES-256-GCM 密钥，AAD 按用途绑定 `"engine-v1:<resource_id>"` 或 `"cert-v1:<certificate_id>:v<version>"`）。
- SQLite 与 PostgreSQL 启动时使用同一清单检查密钥所保护的非空密文，覆盖注册与订阅令牌、引擎配置与恢复记录、任务回报、用户授权及其修订、证书和外部服务凭据。存在这些数据时，必须恢复匹配的 `.engine-key` 才能打开数据库。

## 应用表清单

| 基线文件 | 领域 | 表 |
| --- | --- | --- |
| `0001_accounts.up.sql` | 账号、成员标签、认证与审计 | `users`、`member_tags`、`member_tag_bindings`、`user_invitations`、`web_sessions`、`login_history`、`login_ips`、`passkeys`、`webauthn_challenges`、`audit_logs` |
| `0002_nodes.up.sql` | 节点与登记（节点、Agent 身份和会话、登记令牌及 NAT 端口映射） | `nodes`、`agent_credentials`、`agent_challenges`、`agent_sessions`、`node_registration_tokens`、`node_registrations`、`port_allocations` |
| `0003_tasks.up.sql` | 任务与更新（持久任务与 Agent Release 缓存） | `tasks`、`agent_release_assets` |
| `0004_engines.up.sql` | 引擎、预设与出口（加密目标、端口预留、操作、历史修订及共享出口） | `engines`、`engine_credentials`、`engine_drafts`、`engine_node_grants`、`engine_port_reservations`、`engine_operations`、`engine_targets`、`engine_recovery_metadata`、`config_revisions`、`managed_engine_recoveries`、`outbound_configs`、`protocol_presets` |
| `0005_monitoring.up.sql` | 监控与探测（采样周表、监控设置、入库位点、节点地址及日流量） | `metric_history_partitions`、`metrics_history`、`metrics_history_old`、`metric_ingest_checkpoints`、`tcp_probe_history`、`tcp_probe_history_old`、`node_daily_traffic`、`node_system_info`、`node_public_addresses`、`node_telemetry_settings` |
| `0006_settings.up.sql` | 系统设置与备份（全局设置与备份策略） | `system_settings`、`backup_policy` |
| `0007_public_status.up.sql` | 公开状态（发布、节点分类及汇率） | `status_publication`、`status_nodes`、`node_categories`、`node_category_members`、`status_exchange_rates` |
| `0008_notifications.up.sql` | 通知与告警（站内通知与外部告警的配置、状态和投递） | `notifications`、`notification_reads`、`alert_config`、`alert_channels`、`alert_states`、`alert_deliveries` |
| `0009_certificates.up.sql` | 集中证书（证书版本、节点授权、部署、扫描及告警） | `certificates`、`certificate_versions`、`certificate_node_grants`、`certificate_deployments`、`certificate_scan_settings`、`certificate_scan_runs`、`certificate_scan_items`、`certificate_alerts` |
| `0010_relays.up.sql` | 中转（Realm 线路、发布、公网绑定与探测） | `relay_routes`、`relay_publications`、`relay_public_bindings`、`relay_probe_tasks`、`relay_public_probes` |
| `0011_subscriptions.up.sql` | 客户端订阅（个人订阅、规则、模板、访问记录及恢复核对） | `subscription_templates`、`subscription_template_history`、`subscription_rules`、`subscriptions`、`subscription_rule_links`、`subscription_service_links`、`subscription_accesses`、`subscription_restore_engines`、`subscription_restore_endpoints` |
| `0012_member_quotas.up.sql` | 普通用户与额度（双额度、共享身份与任务、逐授权计量及恢复清单） | `user_quotas`、`service_quota_cursors`、`quota_service_masks`、`shared_user_services`、`shared_user_grants`、`shared_user_jobs`、`shared_grant_quota_cursors`、`shared_recovery_scans`、`shared_recovery_orphans`、`shared_recovery_jobs`、`singbox_user_jobs`、`singbox_grant_meters`、`singbox_meter_collection` |
| `0014_subscription_fetch_counts.up.sql` | 首页订阅拉取汇总及完整覆盖起点 | `subscription_fetch_counts`、`subscription_fetch_coverage` |
| `0015_engine_musl.up.sql` | 节点的 musl 能力与引擎任务的构建要求 | `nodes`、`engine_operations` |
| `0016_relay_probe_refresh.up.sql` | 公网中转定时复测计数及到期索引 | `relay_public_probes` |
| `0017_task_expiry_indexes.up.sql` | 活跃任务截止时间与终态历史清理的部分索引 | `tasks` |
| `0018_public_billing.up.sql` | 公开费用隐私开关，默认关闭 | `status_publication` |
| `0019_discoverable_login.up.sql` | 允许登录挑战不预绑定账号 | `webauthn_challenges` |
| `0020_account_retirement.up.sql` | 账号退役、会话 IP 裁剪和服务导出状态摘要 | `users`、`login_ips`、`engine_targets`、`engine_operations`、`subscription_restore_endpoints` |
| `0021_engine_download_proxy.up.sql` | 引擎下载代理能力与订阅围栏查询索引 | `nodes`、`engine_operations`、`relay_public_bindings`、`port_allocations` |
| `0022_relay_landing_confirmation.up.sql` | 中转落地凭据的独立确认记录 | `relay_publications` |
| `0023_subscription_routing_presets.up.sql` | 安装三份可选的自动测速分流模板 | `subscription_templates` |
| `0024_subscription_alerts.up.sql` | 通知角色与定向受众、维护静默、运维事件去重、订阅下载元数据与节点命名 | `notifications`、`alert_silences`、`operational_alert_states`、`system_settings`、`user_quotas`、订阅模板与历史 |
| `0025_turnstile.up.sql` | 登录人机验证的全局开关、登录开关、站点公钥和加密的服务端密钥 | `turnstile_settings` |
| `0026_scheduler_indexes.up.sql` | 任务分页与 24 小时汇总、在线节点过期预检、审计分页索引 | `tasks`、`nodes`、`audit_logs` |
| `0027_subscription_rule_order.up.sql` | 相同优先级的应用规则支持相邻换位 | `subscription_rules` |
| `0028_history_cleanup.up.sql` | 分别保存任务历史和审计日志的清理策略、下次执行时间与最近执行结果 | `history_cleanup_policies` |
| `0029_turnstile_access.up.sql` | 将原登录策略迁移为独立开关。首次访问默认关闭，登录沿用旧开关的实际效果，保留已保存密钥 | `turnstile_settings` |
| `0030_probe_delivery.up.sql` | 记录当前版本实际下发的探测范围，Agent 能力变化导致下发内容改变时递增版本 | `node_telemetry_settings` |
| `0031_probe_concurrency.up.sql` | 保存两档全局探测并发上限，记录当前版本是否下发自定义并发，保留旧版本及回执 | `system_settings`、`node_telemetry_settings` |
| `0032_engine_outbound_ip_mode.up.sql` | 记录节点出站模式能力、引擎已应用模式与草稿模式，以及目标和任务所需能力。已有记录默认双栈 | `nodes`、`engines`、`engine_drafts`、`engine_targets`、`engine_operations` |
| `0033_engine_profile.up.sql` | `engine_profile` 保存当前管理连接协商的单引擎范围，断线、启动恢复和快照恢复时清空 | `nodes` |
| `0034_agent_rollout.up.sql` | 持久化当前 Agent 升级计划、每个节点的版本与摘要、首批标记、关联任务及心跳和遥测恢复记录。恢复备份时清除计划 | `agent_rollout`、`agent_rollout_members` |
| `0035_task_attempt_events.up.sql` | 在状态事务内记录每次尝试首次进入派发、接收、执行状态的时间。删除任务时级联清理 | `task_attempt_events`、`tasks` 上的 `task_attempt_transition` 触发器 |
| `0036_singbox_admission.up.sql` | 协商在线保护能力、加密策略及确认版本、逐入口或授权的临时限制、撤销时的计费状态 | `nodes`、`singbox_admission`、`singbox_admission_blocks`、`singbox_grant_meters` |
| `0037_public_daily_traffic.up.sql` | 公开页每日流量查询范围，已有发布和新库默认关闭。只允许 0、7、30、90、180、366 | `status_publication.daily_traffic_days` |
| `0038_subscription_node_cleanup.up.sql` | 清除已删除节点遗留的服务关联，递增受影响的订阅版本并更新修改时间 | `subscriptions`、`subscription_service_links` |
| `0039_relay_probe_tasks.up.sql` | 记录中转探测来源，建立默认可见任务的分页索引 | `tasks` |
| `0040_member_traffic_hourly.up.sql` | 订阅用户流量启用时间和按额度划分的小时账本 | `member_traffic_coverage`、`member_traffic_hourly` |
| `0041_registration_categories.up.sql` | 批量令牌的初始分组与标签，按分类 ID 关联，单个令牌至多一个分组 | `node_registration_categories` |
| `0042_hysteria2_hopping.up.sql` | Hysteria2 端口跳跃能力、任务要求、公网和节点 UDP 区间预留，随父监听预留级联释放 | `engine_hopping_reservations`，扩展 `nodes`、`engine_targets`、`engine_operations` |
| `0043_agent_user_agent.up.sql` | 节点 UA 的全局策略及按当前凭据记录的最近一次握手和下发状态 | `agent_user_agent_settings`、`agent_user_agent_nodes` |
| `0044_hysteria2_options.up.sql` | Hysteria2 伪装和混淆能力及目标和任务要求，既有记录默认关闭。混淆密码随凭据加密保存 | 扩展 `nodes`、`engine_targets`、`engine_operations` |
| `0045_memory_percentages.up.sql` | 独立保留内存与 Swap 的使用率之和、有效样本数，旧记录保留空值和零计数 | 扩展 `metrics_history`、`metrics_history_old` |

中转探测的 `tasks.relay_probe_source` 由 Panel 在创建任务的事务中写入，值为 `manual` 或 `auto`。升级时按 `relay_probe_tasks` 关联历史记录。请求键符合旧调度器的 64 位小写十六进制格式、请求者为发布人、距发布和上次探测均已满 30 分钟时标为 `legacy_auto`。其余历史探测标为 `legacy`，普通任务留空。历史推断仅影响默认列表展示，完整回执和任务状态保持不变。

安装和升级任务根据节点架构与 musl 能力选包，将具体版本与安装包 SHA-256 保存在 `engine_operations.command_encrypted` 中。节点确认成功后更新 `engines.version`。

## 个人订阅与共享服务

- `subscriptions.user_id` 唯一定位接收人，`owner_id` 是负责维护订阅和导出节点的管理者。未开通个人订阅的成员没有订阅行。下载令牌的哈希和密文成对创建、轮换和清除。
- `subscription_service_links.assigned_at` 记录服务关联建立的时间。轮换下载链接、编辑规则或调整顺序时，既有服务关联的计量基线继续有效。
- 节点删除与解除该节点的全部订阅关联在同一事务中完成。每份受影响的订阅在事务内只递增一次版本。旧备份升级时清理节点已不存在的关联，当前版本的快照校验会拒绝此类残留。
- `shared_user_services` 记录引擎内服务的共享身份模式。`shared_user_grants` 对用户、引擎与服务组合施加唯一约束，保存稳定授权 ID、递增的授权意图版本和节点最近确认的状态。独立的 `credential_version` 在创建凭据时从 1 开始，仅在凭据替换时推进。个人 UUID 用 `.engine-key` 加密，AAD 为 `engine-v1:shared-grant:<grant_id>`。
- 共享服务的期望变更与 `shared_user_jobs` 和任务在事务中提交。领取任务时绑定目标引擎修订，结果按节点、引擎、授权、尝试次数及修订核对。恢复快照会隔离授权，手工轮换后由节点报告当前版本，再应用新的凭据。
- `shared_recovery_scans` 保存恢复清单的引擎修订和分页游标。`shared_recovery_orphans` 记录节点上仍然有效或等待修复、且快照中没有的授权。`shared_recovery_jobs` 将逐项撤销和只读清单任务绑定到核对批次、版本及引擎修订。恢复备份时会丢弃上次核对的结果。
- Xray 的 `shared_grant_quota_cursors` 按授权、意图版本和计数代次记录上下行累计值、用户及采样时间。游标和账户用量同时提交。`quota_subscription_services` 视图仅包含采用端口计量的独享服务，避免对同一共享流量重复扣量。
- sing-box 的 `singbox_user_jobs` 保存加密批次及核对游标。`singbox_grant_meters` 保存各凭据的计数代次、累计值、已计费增量及尾量结算状态。代次丢失会记录缺测，尾量和额度在同一事务提交。`singbox_meter_collection` 维护尾量轮询时间。
- `singbox_admission` 每个引擎保存一份单调递增的加密策略、基准修订和最后确认的序号。`singbox_admission_blocks` 在回执前同时保留请求和已确认的限制，旧回执不得覆盖新任务。`held_at_retirement` 保留共享身份退出时的暂停状态，避免迟到尾量重复收费。快照恢复清除节点能力并要求只读核对。

### 成员小时流量

- `member_traffic_coverage` 只有 `id=1` 一行，保存迁移启用时间 `enabled_at_ms`（Unix 毫秒），随业务快照恢复。首次建基线、重新分配或账期重建基线不会写入历史。跨启用时刻的首笔已确认增量按补记处理。
- `member_traffic_hourly` 的主键为 `(user_id, kind, hour_start)`。`kind` 只允许 `subscription` 和 `relay`，`hour_start` 为 UTC 整点的 Unix 秒。已知上传、下载、未区分方向为非负整数，三者之和为已记录流量。估算与补记是合计中互斥的部分。`has_estimate` 能保留跨整点分摊舍入到 0 B 的标记。`has_observation` 区分缺报和有效零值，`has_gap` 记录已知缺口。`preceding_gap_hours` 在缺口末端保存向前覆盖的小时数，其他来源迟到时仍能识别部分记录，无需为整段断联逐小时建行。
- 独享服务与 Realm 入口、Xray 共享授权、sing-box 活动计量及退役尾量在通过原有校验后，按账期归零和整数上限截断后的实际增量写入。额度、小时记录、游标或尾量回执同事务提交。相同小时使用原子 UPSERT 累加，重复空闲读数无需持续改写。限额和新鲜度判断继续读取 `user_quotas` 及原有计量游标。
- 查询在同一主库只读事务中复核权限、确定成员和日历边界。单类按主键范围读取最多 744 行，按 UTC 或固定 UTC+8 分组，用大整数汇总。读路径始终限定最近 2,160 小时（含当前小时）。保留任务按 `member_traffic_expiry` 时间索引每轮最多清理 1,000 行，时钟回退时跳过清理。
- 两张表均属于业务数据，排除节点监控历史的备份也保留。永久删除成员和恢复前合并已删除成员清单时显式清理对应记录，迟到的计量结算不会重建已删除成员的历史。凭据和个人链接轮换不改变历史归属。
- [备份](DEPLOYMENT.md#备份s3-副本与重启恢复)的 V2 格式在压缩前检查 256 MiB 的单快照上限。测试库含 200 名成员，成员 ID 为 64 个字符，两类额度均连续记录 2,160 小时。SQLite 和 PostgreSQL 导出的明文快照均因这 864,000 行记录及索引增加约 189 MiB。实际大小取决于有读数的小时数、计数值和索引占用，还需为其他业务数据和监控记录预留空间。
- V3 在同一主库读事务内导出。SQLite 在 WAL 模式额外打开一个只读连接，PostgreSQL 使用主库读池的可重复读事务，逻辑导出事务内单条 SQL 超时为 120 秒，锁与空闲超时保持不变。按成员、额度、UTC 小时顺序读取全部实际行，每页 4,096 条。私有快照暂用 `v3_hours` 存储每组至多 128 行、负载不超过 1,888 字节的无符号变长整数。每行保存 UTC 小时号、五个计数、三标志位、记录时刻相对该小时的秒差和前置缺口小时数。`v3_meta` 保存覆盖起点、行数、组数与原始 13 列的逐行 SHA-256 摘要。组表和清单均不写入线上数据库。
- 创建时在发布前回读密文、核对清单，在私有 SQLite 事务内按原键还原全部行并删除归档辅助表，再检查迁移、完整性、外键和业务约束。恢复执行同样的展开与校验。未展开的文件不能作为普通快照。V3 的 1 GiB 限制作用于紧凑文件，展开时另限 8 GiB、2,400 万行，成员 ID 上限为 1,024 字节。还需为排序临时文件、日志、原库和恢复副本留出空间。
- 展开 V3 和导出普通逻辑快照时，只在私有 SQLite 文件的事务内暂时移除 `member_traffic_expiry`，批量写完后按迁移 0040 的定义重建。定义不符会中止，事务失败会回滚。主键、外键和 CHECK 约束保留，线上索引不变。普通逻辑导出在重建索引前释放源库读事务。

## 线路探测设置与下发

- 从 v0.6.0 升级时，在 `0029_turnstile_access.up.sql` 之后依次执行探测下发与并发迁移。缺少节点设置行或 `probe_method` 为 `NULL` 时继续使用 ICMP，保留已选方式、原始地址和端口。默认方式不触发版本递增或回执清除。
- `system_settings` 的 `tcp_probe_concurrency` 和 `tcp_probe_low_resource_concurrency` 分别默认为 8 和 2，均允许 1 至 30 的整数。所有节点共用这两项设置，包括使用独立目标的节点。任一上限变动时，事务内为每个节点递增一次监控配置版本，清空回执和下发记录。仅修改全局目标或名称时，只更新继承全局目标的节点。
- `node_telemetry_settings.probe_delivery` 记录下发的目标范围，`probe_concurrency_delivered` 记录是否实际发送了自定义并发。默认值按字段省略。相同版本重连时，只有实际下发内容改变才递增版本。

## 监控历史分区与保留

- `metrics_history` / `metrics_history_old` 与 `tcp_probe_history` / `tcp_probe_history_old` 采用**双周表轮换**（每分区 604,800 秒，按 UTC 周对齐），元数据存于 `metric_history_partitions`。
- TCP 历史每个分钟桶原子保存最新一轮的最多 30 项结果。每轮的全部结果保存在同一行的 `targets_json` 数组中，两张周表使用相同约束。
- 实际保留时长为 **7 至 14 天**；轮换时检测时钟回退（`ErrPartitionClockRollback`）。
- `node_daily_traffic` 以节点、注册时间和区间起点标识一条日累计。上下行字节独立保存，重复上报同一版本不重复累加。发生重新注册时，查询将重叠时段归给较新的注册。记录不随周表裁剪。控制台的原始区间查询单次最多 366 天，按月可逐月回看。公开范围仅限制访客查询，不改变保留时间。

## 事务与一致性快照

- 所有 SQL 均使用参数化查询，网络 I/O（WSS 派发、外部告警、S3 上传、公网探测）一律在数据库事务外执行。
- 普通快照统一导出为 SQLite 文件，V3 的中间格式见上文。V2 的完整 SQLite 备份及 SQLite 迁移保护副本使用 `VACUUM INTO`，排除监控历史时使用独立的 SQLite 只读连接逐表复制选定数据。PostgreSQL 在 `REPEATABLE READ READ ONLY` 只读事务中全表导出至带完整迁移的 SQLite 文件。
- PostgreSQL 启动恢复先导出普通 SQLite 保护副本。在同一主库写连接和事务内清空目标表、按表流式 `COPY` 并校正序列。每批最多 16,384 行，累计文本达到 8 MiB 后也会换批。仅在提交成功后清除运行时缓存，失败保留恢复计划。
- 恢复快照时，已配置过 Turnstile 的实例保留本机的验证策略和密钥，以免回滚管理员之后的修改。新实例使用快照中的策略与密钥。
- 恢复前通过 `ValidateSnapshot` 检查 `PRAGMA quick_check`、`PRAGMA foreign_key_check`、`schema_migrations` 摘要及关键表结构，并经 `PrepareRestoredSnapshot` 清理会话、吊销令牌、清空告警/S3 密钥与隔离托管引擎后再接管运行。
- 恢复旧快照会按用户 ID 保留现库的永久删除记录，清除旧密码、通行密钥、成员订阅和共享授权凭据。同名新用户保留独立身份。原控制台账号拥有的其他成员订阅保留内容和原属主，管理员可在对应成员的「订阅链接与安全」中接管该条订阅，再另行签发链接。若合并删除记录后没有可用管理员，恢复会终止。现库已丢失时，仅能依据备份自身的删除记录。
- 恢复时，证书部署进入 `restore_pending`，清除旧的执行租约关联、握手观测和重试记录。节点重连后重新上报证书能力。
