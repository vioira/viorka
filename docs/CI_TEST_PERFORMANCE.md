# Go CI 与存储测试验证记录

## 2026-12-17 发布流水线与 race 分片

基线为 [v0.7.0 标签运行](https://github.com/vioira/viorka/actions/runs/50009854196) 和[同一提交的 main 运行](https://github.com/vioira/viorka/actions/runs/50009853764)。标签运行共 632 秒，`go-general` 426 秒，其中 storage 包 331.979 秒、并行的 httpapi 包 153.818 秒。发布任务 135 秒，其中双架构构建及资产校验 66 秒。通过真实的标签和 Actions 只读接口验证，`check_tag_ci.py` 能找到这次发布成功的 `ci / gate` 并返回相同提交号。

本次本机对照使用 macOS arm64、Go 1.26.4、临时 PostgreSQL 16.16，开启模板模式。三组共用同一个本地实例，各测试使用独立数据库或 schema。未分片的 `go test -race -count=1 -timeout=10m -json ./...` 也使用这套配置。两边都包含此次节点删除测试的 SQLite 模板改动。

| 本机运行 | storage 包耗时（秒） | 覆盖 |
| --- | ---: | --- |
| 全仓未分片 | 513.145 | 常规测试及 PostgreSQL 业务契约 |
| general-shard | 180.805 | 196 个 storage 顶层条目，另含其他所有包 |
| storage-shard | 188.129 | 186 个 storage 顶层条目 |
| postgres | 237.317 | 208/208 个直属契约通过 |

按包、测试全名和终态逐个核对。仅将 `TestHTTPResponsesMatchGeneratedContract` 三个请求路径中的随机节点 ID 替换成 `{id}`。两边都是 28 个包、826 个顶层条目，计入子测试后通过 1,822 项、跳过 21 项，差集与重复数均为 0。可选 Agent 进程、负载、长稳和物理副本等仍按原环境条件执行。测试结束后临时实例残留测试库、模板库和测试 schema 均为 0。

三组用时来自同机重叠运行，期间还有本地构建负载。未分片基线包含 PostgreSQL 业务契约，旧版托管 `go-general` 已经把该契约单独跑，二者口径不同。实际提速应在部署新工作流后分别比较 main 和标签的端到端时间、排队时间、缓存命中、最慢分片及累计 runner 秒数。复现入口见[开发说明](DEVELOPMENT.md#2-并发与-postgresql-测试)。

## 2026-12-10 首次拆分 PostgreSQL 契约

2026-12-10 在 macOS arm64、Go 1.26.4、本机 Docker PostgreSQL 16.16 上测试。测量开始时的工作区基线为 `d117afa`，包含失败提交 `ebb7e6a` 之后的三个本地提交。所有计时样本使用 `-race -count=1 -timeout=10m`。耗时取自 Go JSON 终态事件。父测试包含子测试耗时。

## 故障与拆分

GitHub 成功基准中，`internal/storage` 用时 580.967 秒，其中 PostgreSQL 业务契约占 207.09 秒。失败运行中，两者分别为 600.090 秒和 218.56 秒。从 `TestRealmAdmissionIsolation` 开始到包超时仅 0.412 秒。[成功日志](https://github.com/vioira/viorka/actions/runs/48306956858/job/148313745684)，[失败日志](https://github.com/vioira/viorka/actions/runs/48320628396/job/148361845827)。

本机旧入口合跑存储包用时 527.101 秒，PostgreSQL 业务父测试占 249.02 秒。拆分后，两台 CI Runner 分别拥有自己的 600 秒包预算和 PostgreSQL 服务。下列数据来自本机运行。GitHub 托管 Runner 的新耗时须待人工审核、推送后获取。

## Fixture 对照

同一测试主库串行执行三对完整套件，顺序为 schema/模板、模板/schema、schema/模板。实例的 `fsync`、`synchronous_commit` 和 `full_page_writes` 均为 `on`。两种模式使用相同的生产打开路径、迁移校验、连接池和测试数据。每轮记录各 fixture 建立、初始化和销毁的分段耗时。复测命令见[开发说明](DEVELOPMENT.md#postgresql-fixture)。

| 组别 | schema 父测试，秒 | 模板父测试，秒 | 节省，秒 |
| --- | ---: | ---: | ---: |
| 1 | 262.91 | 157.77 | 105.14 |
| 2 | 232.44 | 139.10 | 93.34 |
| 3 | 245.90 | 145.99 | 99.91 |
| 中位数 | **245.90** | **145.99** | **99.91** |

每轮均通过 154 个直属契约，计入嵌套后有 198 个通过的子测试事件，零跳过。每轮创建并清理 175 个业务 fixture。模板模式每轮另建一次模板，三个阶段合计分别为 0.704、0.618、0.675 秒。业务父测试中位数减少 40.6%，CI 已为 `go-postgres` 默认设置 `VIORKA_TEST_POSTGRES_TEMPLATE=1`。

| 175 个业务 fixture 的分段合计，秒 | schema 第 1 / 2 / 3 组 | 克隆第 1 / 2 / 3 组 |
| --- | --- | --- |
| 创建 schema 或克隆库 | 3.272 / 3.291 / 3.254 | 9.963 / 8.622 / 10.122 |
| 打开连接、迁移或校验、初始化 | 94.864 / 72.681 / 87.245 | 9.796 / 9.182 / 9.467 |
| 删除 schema 或克隆库 | 36.700 / 31.308 / 32.570 | 9.852 / 6.075 / 8.861 |

拆分后的首轮 `go-general` 使用单主库，存储包为 286.994 秒，距离包超时还有 313.006 秒。新 PostgreSQL 分片三个模板样本的包级耗时分别为 158.843、140.183、147.061 秒。单机基线与首轮常规测试有部分并行负载，以上分片耗时用于观察包预算，不能据此推算托管 CI 的总墙钟时间。

## Realm 准入与计费 SQL

在两个后端分别采集 `TestRealmAdmissionIsolation` 的 CPU、block 和 mutex profile。另外以有归属成员的真实 relay fixture，在同一事务中调用 `validateRelayBilling` 256 次并独立采样。PostgreSQL 的 Go CPU profile 仅统计客户端进程。数据库端另以 `EXPLAIN (ANALYZE, BUFFERS)` 检查，SQLite 使用 `EXPLAIN QUERY PLAN`。

| 指标 | SQLite | PostgreSQL |
| --- | ---: | ---: |
| Realm 准入测试，秒 | 3.53 | 1.78 |
| Realm 测试 mutex 累计等待，毫秒 | 0.624 | 2.499 |
| 专项计费采样中该函数累计 CPU，秒 | 2.69 | 0.08 |
| 专项计费采样全进程 mutex 累计等待，毫秒 | 0.313 | 1.175 |

两个后端的 block 样本主要位于通道等待和 `select`，包含测试运行器和数据库连接管理 goroutine。SQLite 的 Realm 测试 CPU 样本中，计费函数累计占 0.08 秒。两次准入测试均完成。

候选 SQL 保留每条 owner 行，以每个路由的 `min(owner) != max(owner)` 判断修订归属冲突，保留空串参与分组。候选查询按 owner 预先统计已分配且未删除的路由数。两种查询均保留原来的结果排序。SQLite 原计划对 publication 和 task 使用索引，并通过 `relay_quota_owner` 按归属查询。候选计划额外物化 owner 范围和计数。PostgreSQL 原计划的计数子计划使用 `relay_quota_owner`，候选计划引入分组聚合。现有订阅关联索引的首列为 `node_id`，本次小 fixture 的 shared 检查存在扫描。

在单路由、有计费 owner、无冲突的相同事务中按“原、候选、候选、原”分别执行 128 次查询。表中为每批次的平均毫秒数，含数据库往返。

| 后端 | 原查询 1 | 聚合 1 | 聚合 2 | 原查询 2 |
| --- | ---: | ---: | ---: | ---: |
| SQLite | 12.766 | 10.802 | 10.689 | 12.526 |
| PostgreSQL | 2.283 | 2.103 | 2.013 | 1.894 |

另在两个数据库上逐项比对无冲突、owner、revision（包括空 owner）、shared、作废关联、100/101 条计费绑定，以及 owner/revision、revision/shared、shared/limit 同时成立时的优先级。10 个场景的路由 ID 和原因均符合预期。PostgreSQL 第二批原查询快于聚合写法，当前证据支持保留生产 SQL 与现有索引。该微测的规模仅覆盖测试 fixture。

```bash
dir="$PWD/artifacts/go-tests/profiles/realm"
mkdir -p "$dir"
go test -race -count=1 -timeout=10m -run '^TestRealmAdmissionIsolation$' \
  -o "$dir/storage.test" -cpuprofile "$dir/cpu.prof" \
  -blockprofile "$dir/block.prof" -mutexprofile "$dir/mutex.prof" ./internal/storage
go tool pprof -top -cum "$dir/storage.test" "$dir/cpu.prof"
```

设置 `VIORKA_STORAGE_TEST_DRIVER=postgres` 和 `VIORKA_TEST_POSTGRES` 可对 PostgreSQL 重复上述单项剖析。两种后端的原始 profile、查询计划、候选查询与冲突矩阵代码保存在本次工作区的 `artifacts/go-tests/profiles/`。

## 覆盖对比

按存储包中完整的 Go 测试名逐项比对（含父测试和命名子测试）。基线通过 617 项，最终两个分片合计通过 620 项，覆盖全部原有 617 项。新增通过项为 fixture URL 回归、模板隔离，以及此次配置真实物理副本后执行的历史回放测试。六轮 PostgreSQL 业务套件的通过名称集合完全一致。

最终 `go-general` 在配置主库与物理副本后通过 692 个顶层测试和 566 个子测试，存储包 254.768 秒，最慢包 HTTP API 为 279.924 秒。共 22 个包通过，6 个包无测试文件。16 个顶层 skip 包含可选进程、负载、长稳测试与子进程辅助入口。Go、日志写入与汇总程序均返回 0。

## 验证与边界

- 两个真实反例验证了 CI 的必跑门槛。移除 `VIORKA_TEST_POSTGRES` 时，Go 将父测试记为 skip 并返回 0，汇总返回 1。将子测试过滤为不存在的名字时，Go 将父测试记为 pass 并返回 0，汇总因 0/154 个直属契约通过而返回 1。七个 Python 回归测试覆盖计时、失败、未结束、跳过、部分过滤、截断、非法 JSON、构建错误，以及流水线退出码和产物保留。
- 已执行全仓 gofmt 检查、`go vet ./...`、`scripts/validate.sh`、协议示例与生成一致性检查、OpenAPI 生成与引用校验、`CGO_ENABLED=0` 服务端构建。SQLite 与 PostgreSQL 均通过迁移、快照和 Turnstile 存储回归。HTTP 登录策略与管理端设置回归通过。
- 验证了克隆间业务行、迁移收据和加密密钥隔离。篡改收据后，原克隆的生产校验报错。含 `dbname` 参数的连接串也通过隔离复验。六轮 A/B 后查询系统目录，残留测试 schema 和数据库均为 0。
- 另用本地构建的相邻仓库 Agent 执行进程验证。首次将多个长场景放入同一个 HTTP 包运行，到 600.079 秒触及包超时，已有 7 项通过。对剩余场景和 sing-box 计量检查沿用 10 分钟上限运行，4 项通过。两份日志合计有 11 个不同进程用例通过。50 节点负载与长稳 soak 使用独立环境开关，本次未启用。
- 对比确认工作流中 `web` Job 逐字节一致。本地通过 frozen-lockfile 安装、Biome、92 个 Vitest 文件共 758 项测试、typecheck 和构建，使用 Node 22.23.2 和 pnpm 11.24.0。CI 仍固定 pnpm 11.18.0。
- 聚合检查已对两个子 Job 的 success、failure、cancelled、skipped 共 16 种组合执行实际判断命令，仅双 success 返回 0。新工作流的托管调度与 14 天 Artifact 上传由推送后的 GitHub Actions 验证。
