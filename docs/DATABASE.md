# 数据模型与存储

Viorka 持久层集中在 `internal/storage/`，同时支持 **SQLite（默认）** 与 **PostgreSQL 16+**，两者共用一套业务语义，且均按单 Panel 进程模型运行。

## 双存储配置与运行约束

### SQLite（默认）

- 驱动：`modernc.org/sqlite`（纯 Go，无需 CGO）。
- 文件权限要求：数据目录 `0700`，数据库文件须为 `0600` 普通文件。
- 连接参数：`foreign_keys(1)`、`busy_timeout(5000)`、`journal_mode(WAL)`，`SetMaxOpenConns(1)`。
- 不得将运行中的 SQLite 文件放在 NFS/SMB 或多实例之间共享。
- 启动发现新迁移时，自动通过 `VACUUM INTO` 在同目录生成 `<path>.before-<timestamp>.bak` 后再执行迁移；拒绝已废弃的 `metric_rollups` 历史库。

### PostgreSQL 16+

- 驱动：`github.com/jackc/pgx/v5/stdlib`，要求 `server_version_num >= 160000`，默认 `sslmode=verify-full`。
- 会话超时：`ConnectTimeout=5s`、`timezone=UTC`、`statement_timeout=30000`、`lock_timeout=5000`、`idle_in_transaction_session_timeout=30000`，使用 `QueryExecModeSimpleProtocol`。
- 连接池固定为 `SetMaxOpenConns(1)` / `SetMaxIdleConns(1)`，沿用单写者事务模型；迁移通过 `pg_advisory_xact_lock(763491120)` 串行化。
- `postgresConnector` 自动将 SQLite 风格 `?` 占位符改写为 `$1..$N` 并适配布尔与动态分区表 DDL；`migrations/postgres/0000_functions.up.sql` 补齐 `json_*` 等 SQLite 兼容函数。

## 嵌入式迁移

数据库结构以[嵌入的 SQLite 与 PostgreSQL 迁移](../migrations/)为准。启动与快照校验会核对已执行迁移的 SHA-256 摘要。

## 静态加密密钥（`.engine-key`）

实现位于 `internal/storage/engine_crypto.go`：

- 路径固定为 `<VIORKA_DATABASE>.engine-key`（`0600` 普通文件，32 字节 AES-256-GCM 密钥，AAD 按用途绑定 `"engine-v1:<resource_id>"` 或 `"cert-v1:<certificate_id>:v<version>"`）。
- 缺少密钥文件时，两种驱动均在发现 `alert_channels` 有加密凭据、`certificate_versions` 有私钥密文或 `engine_operations` 有记录时拒绝启动。PostgreSQL 还检查 `engine_credentials`、`engine_targets`、`outbound_configs`、`engine_recovery_metadata` 是否有记录，以及 `backup_policy`、`subscription_restore_engines` 是否有密文。未触发这些检查时会自动生成密钥。
- 随库备份并恢复匹配的 `.engine-key`。批量注册令牌、订阅令牌和托管恢复快照等其他密文也依赖该密钥，启动检查通过仅表示未触发上述条件。

## 监控历史分区与保留

- `metrics_history` / `metrics_history_old` 与 `tcp_probe_history` / `tcp_probe_history_old` 采用**双周表轮换**（每分区 604,800 秒，按 UTC 周对齐），元数据存于 `metric_history_partitions`。
- TCP 历史每个分钟桶原子保存最新一轮的最多 30 项结果。原有三组列保留，后续目标保存在同一行的 `extra_targets` 数组中，两张周表使用相同约束。
- 实际保留时长为 **7 至 14 天**；轮换时检测时钟回退（`ErrPartitionClockRollback`）。
- `node_daily_traffic` 按节点与本地计费日持久累计，不随周表裁剪，支持最多 366 天区间查询。

## 事务与一致性快照

- 所有 SQL 均使用参数化查询，网络 I/O（WSS 派发、外部告警、S3 上传、公网探测）一律在数据库事务外执行。
- 备份快照统一导出为 SQLite 文件：SQLite 使用 `VACUUM INTO`，PostgreSQL 在 `REPEATABLE READ READ ONLY` 只读事务中全表导出至带完整迁移的 SQLite 文件。
- 恢复前通过 `ValidateSnapshot` 检查 `PRAGMA quick_check`、`PRAGMA foreign_key_check`、`schema_migrations` 摘要及关键表结构，并经 `PrepareRestoredSnapshot` 清理会话、吊销令牌、清空告警/S3 密钥与隔离托管引擎后再接管运行。
- 恢复时，证书部署进入 `restore_pending`，清除旧的执行租约关联、握手观测和重试记录。节点重连后重新上报证书能力。
