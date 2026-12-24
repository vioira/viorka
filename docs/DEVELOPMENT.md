# 开发、验证与发布

本文件说明 `viorka` 仓库的本地开发流程、代码生成与跨仓同步、测试校验矩阵、CI 检查项及版本发布流程。

## 常用 Makefile 目标

```bash
make run               # 启动 Go 后端（go run ./cmd/server）
make web-dev           # 启动 Vite 前端开发服务
make web-build         # 构建前端生产静态文件至 web/dist
make test              # 运行 go test ./...
make fmt-check         # 检查所有 Go 文件 gofmt 格式
make build             # 静态构建 bin/viorka-server（CGO_ENABLED=0 -trimpath）
make generate-openapi  # 生成 api/openapi/openapi.yaml
make check-openapi     # 校验 api/openapi/openapi.yaml 无漂移
make release           # 快速预检后交互确认发布
make release-full      # 本地全量验证后交互确认发布
```

## 协议、OpenAPI 与 Geo 目录生成

禁止手动修改生成产物，所有生成文件须通过对应脚本更新并在提交前校验无漂移：

| 生成目标 | 权威来源 | 生成与校验命令 |
| --- | --- | --- |
| `protocol/v1/models.gen.go` | `api/agent/v1/envelope.schema.json` | `python3 scripts/generate_protocol.py` / `--check` |
| `api/openapi/openapi.yaml` | `internal/httpapi/` 路由元数据 | `make generate-openapi` / `make check-openapi` |
| 相邻 `viorka-agent` 协议同步 | `api/agent/v1/` 与 `protocol/v1/*.go` | `python3 scripts/sync_engine_protocol.py`（默认目标 `../viorka-agent`，可用 `--agent` 指定，支持 `--check`） |
| `internal/proxy/geo/` | 固定 Commit SHA 的 SagerNet Geo 仓库 | `python3 scripts/generate_geo_catalog.py` |

Python 脚本依赖位于 `scripts/requirements-dev.txt`（`jsonschema==4.23.0`、`PyYAML==6.0.2`），可用 `scripts/prepare_release_python.sh` 在 `cache/release-python` 初始化虚拟环境。

## 分层验证矩阵

### 1. Go 与契约一键校验

```bash
./scripts/validate.sh
```

脚本先执行版本号一致性校验（`release.py --check-version`）、`test_release.py`（含 Make 入口回归）、`test_release_workflow.py` 和 `test_publish_release.py`（临时 Git 仓库和模拟的 `gh`、`docker`）。随后执行 `gofmt`、`go test ./...`、`go vet ./...`、`go build`、示例 JSON 语法检查、`check_schema.py`（SQLite 内存建库与禁表校验）、`check_protocol.py`（Draft 2020-12 Schema 与 34 份示例）、`test_telemetry_contract.py`、`generate_protocol.py --check`、`cmd/openapi -check` 与 `check_openapi.py`。

该脚本也检查 race 分片与发布构建脚本的 Bash 语法，执行 Go 测试汇总和分片清单回归。离线发布回归 `test_publish_release.py` 与普通 Go 测试并行，二者都成功后继续 vet 和构建。CI 的 race、专用 PostgreSQL 与前端验证命令见下文。

### 2. 并发与 PostgreSQL 测试

在仓库根目录对专用 PostgreSQL 16+ 测试实例执行与 CI 相同的三组测试。本机可依次运行，CI 使用三个隔离的 PostgreSQL 实例。

```bash
export VIORKA_TEST_POSTGRES='postgresql://user:pass@127.0.0.1:5432/viorka_test?sslmode=disable'
VIORKA_TEST_POSTGRES_TEMPLATE=1 scripts/run_go_tests.sh general-shard
VIORKA_TEST_POSTGRES_TEMPLATE=1 scripts/run_go_tests.sh storage-shard
VIORKA_TEST_POSTGRES_TEMPLATE=1 scripts/run_go_tests.sh postgres
python3 scripts/test_go_test_summary.py
```

- `general-shard` 运行全部其他包和第一片 `internal/storage`，`storage-shard` 运行第二片。Go 的 `-exec` 适配器只在 storage 目录对本次编译的 race 二进制执行 `-test.list`，保留顶层测试、Fuzz 种子与示例，以名称 SHA-256 首字节的第二个低位分片。子测试跟随父测试。每片比对实际终态与清单，检查必跑项，`go` 再核对两个分片的身份与完整分配摘要。新增测试自动纳入。
- 本机仍可用 `VIORKA_TEST_POSTGRES_TEMPLATE=1 scripts/run_go_tests.sh general` 代替上述两个常规分片。PostgreSQL 快照、从空 schema 完整迁移、连接取消、读写池和模板隔离均保留独立入口。设置 `VIORKA_TEST_POSTGRES_REPLICA` 为物理流复制副本 URL 后还会要求 `TestPostgresReplicaHistory` 通过。
- `postgres` 通过 `-run '^TestPostgresRepositories$'` 单独运行 `./internal/storage` 的完整业务契约。父测试通过 `testing.T.Attr` 声明注册的直属契约数。汇总核对实际通过数、父测试、关键子测试，并检查所有已运行的契约子测试是否通过。
- 各组均使用 `-race -count=1 -timeout=10m -json`。超时按 Go 包计算。每组的 JSONL 事件、Go stderr、Markdown 汇总和分片清单（如适用）默认位于 `artifacts/go-tests/<组名>/`，可用 `GO_TEST_ARTIFACT_DIR` 指定独立目录。每次运行覆盖该目录中的同名文件。汇总列出各类最慢 20 项、失败与未结束的项目，耗时达到 480 秒时标记预警。CI 将诊断文件保留 14 天。

#### PostgreSQL fixture

`VIORKA_TEST_POSTGRES_TEMPLATE=0` 或未设置时，每个业务 fixture 在专用测试库中创建随机 schema，执行完整迁移，结束时删除 schema。设置为 `1` 时，业务套件用随机库名从 `template0` 建库，经正常的 `OpenPostgres` 初始化并关闭模板连接。每个 fixture 使用 `CREATE DATABASE … TEMPLATE …` 克隆独立数据库，以自己的临时路径生成引擎密钥，并在打开时校验迁移收据。测试连接池关闭后先删除克隆，最后删除模板。该模式要求测试角色有 `CREATEDB` 权限。模板隔离测试使用独立模板，篡改一个克隆的业务记录与迁移收据，并验证另一克隆的数据与密钥隔离。

其他顶层 PostgreSQL 测试继续从空 schema 执行生产迁移。fixture 的 `create`、`init` 和 `drop` 分段耗时进入 Go JSON 的 `Output` 事件。复测使用同一测试实例，交替顺序串行运行，每次保留独立产物。

```bash
for sample in 1-schema 1-template 2-template 2-schema 3-schema 3-template; do
  case "$sample" in *-schema) mode=0 ;; *-template) mode=1 ;; esac
  VIORKA_TEST_POSTGRES_TEMPLATE="$mode" GO_TEST_ARTIFACT_DIR="artifacts/go-tests/ab/$sample" \
    scripts/run_go_tests.sh postgres || exit 1
done
```

本次测量结果和覆盖对比见 [Go CI 与存储测试验证记录](CI_TEST_PERFORMANCE.md)。

### 3. 前端验证（`web/`）

```bash
cd web
pnpm install --frozen-lockfile
pnpm exec biome check src      # 仅检查业务源码，biome.json 已排除 src/components/arc
pnpm run typecheck
pnpm run test
pnpm run build
```

UI 变更须额外对照 Arc 规范与视觉规则在浏览器检查浅/深主题、窄屏与宽屏（390/768/1024/1440px）、加载/空/错误状态与全局 Toast 行为。

### 4. 双进程 Agent 联调（可选）

在 Panel 仓库根目录运行以下命令。测试使用相邻仓库构建的 Agent CLI、临时 SQLite 库和本地 TLS 测试服务，覆盖单节点与批量注册、WSS 上线、Origin 迁移，以及 Telemetry 的 HTTP/WSS 切换。

```bash
agent_binary_dir=$(mktemp -d)
(cd ../viorka-agent && go build -o "$agent_binary_dir/viorka-agent" ./cmd/viorka-agent) &&
  VIORKA_TEST_AGENT_BINARY="$agent_binary_dir/viorka-agent" \
  go test -race ./internal/httpapi -run '^(TestRegistrationAgentProcess|TestExistingAgentOriginMigration|TestCalibrationAgentProcessReplay|TestSingboxMeteringCheckAgentProcess|TestTelemetryAgentProcess(ProbeOnly|SingleWebSocket)?)$' -count=1 -v
```

- 将 `-run` 的表达式改为 `'^TestTelemetryAgentProcess'` 可运行管理连接中断、HTTP 响应丢失与 WSS 收据丢失等故障场景。
- `VIORKA_TEST_AGENT_BINARY` 必须是二进制的绝对路径。未设置时 Go 会跳过这些进程测试。
- `TestCalibrationAgentProcessReplay` 丢弃一次真实校准成功回执，停止进程并等候租约自然到期。测试检查尝试次数、校准前后字节数和 `tasks.json` 内容。默认使用相同二进制重启。
  - 验证回退时，`VIORKA_TEST_AGENT_BINARY` 指向新版，`VIORKA_TEST_ROLLBACK_AGENT_BINARY` 指向旧版。两者均使用绝对路径。设置 `VIORKA_TEST_REQUIRE_DIAGNOSTICS=1` 还会检查新版首次执行返回的细分拒绝原因。
  - 验证升级时，交换两个二进制路径，取消设置 `VIORKA_TEST_REQUIRE_DIAGNOSTICS`，让旧版先写入任务日志。
- 新版 Agent 可同时设置 `VIORKA_TEST_REQUIRE_DIAGNOSTICS=1` 运行 `TestTelemetryAgentProcessRefusalsAndTasks`。测试核对连续三次遥测拒绝期间的任务执行、心跳诊断中的积压与退避，以及恢复后的诊断状态。
- 使用配套新版 Agent 时可再设 `VIORKA_TEST_REQUIRE_PROBE_STATUS=1`，运行 `go test -timeout 40m ./internal/httpapi -run '^TestTelemetryAgentProcessProbePolicy$' -count=1 -v`。在支持托管的 Linux 上对照普通、纯探针及三个单引擎模式，使用回环目标核对实际来源、数量和后续完整采样。运行全部进程测试时也应为整个包预留足够时间，例如设置 `GOFLAGS=-timeout=40m`。
- Linux 联调通过该二进制的 `version --engine-mode` 识别运行环境。支持托管时测试 REALITY 往返和 Realm 配置，纯探针环境验证 REALITY 不可用、引擎管理关闭和管理连接重连。Linux 资源检查仍按系统执行。FreeBSD、macOS 和 Windows 使用纯探针配置。
- 长稳测试还需显式设置 `VIORKA_TEST_SOAK_DURATION` 与 `VIORKA_TEST_SOAK_OUTPUT`。

在 Panel 根目录运行 `./scripts/test_container_update.sh` 可验证无 init 容器更新。需要 Go、Python 3、OpenSSL 3、Docker 和相邻的 Agent 仓库（可通过 `VIORKA_AGENT_DIR` 指定）。脚本使用临时 Ed25519 密钥构建测试版本，在无外网的临时 Linux 容器中以回环 HTTPS 服务提供测试发行包。真实 Panel 和 Agent 通过 WSS 完成任务交接，核验签名和摘要错误、自动升级、启动失败回滚、回滚后的手动升级及节点身份保留。测试不需要发布密钥或生产节点。

## CI 与发布流水线

### CI（`.github/workflows/ci.yml`）

PR 和发布标签始终在事件提交上运行完整 CI。推送 `main` 时，`tag-ci` 先只读核对版本对应的远端标签和同仓库 `release.yml` 的 push 运行。原子推送时 GitHub 仍会创建两条运行记录，main 只等待对应的 `ci / gate`，不等待镜像发布。仅当 gate 成功、运行与提交匹配且复查标签仍指向该提交时，main 记录来源链接并省去重复套件，不输出发布用的 `tested-sha`。等待 gate 最多约 10 分钟。找不到唯一运行、读取错误、超时或 gate 未通过时，main 继续完整验证。

- `go-general`、`go-storage`、`go-postgres` 并行执行上文三组 race 检查。三个任务共享按系统、架构、工具链与依赖文件区分的 race 缓存，只有 main 的 `go-general` 在未精确命中时写入。普通构建使用单独的 setup-go 缓存。race 每次都执行测试。
- `go-static` 执行 `scripts/validate.sh`，包含普通 Go 测试、构建、vet、发布回归、Schema、协议、遥测和 OpenAPI 检查，另以 `CGO_ENABLED=0` 构建服务端。仅在标签上调用 `scripts/build_release_servers.sh`，预编译 Linux amd64 与 arm64，核对平台、CGO、VCS 提交和工作区状态，分别输出 SHA-256 并上传二进制。
- `go` 保留原状态名，完整 CI 要求以上四个任务都成功，分片身份和分配摘要核验通过。
- `web` 使用 Node 22 和 pnpm 11.18.0，按锁文件安装，执行 Biome、Vitest 及包含 TypeScript 检查的生产构建。标签运行保存此次构建的 Web 产物。
- `windows-installer` 在 Windows PowerShell 5.1 和 PowerShell 7 验证复制出的安装命令。

### 发布（`make release` + `.github/workflows/release.yml`）

两个入口都会在最终确认后提交、打标签并推送。日常验证请单独执行 `scripts/validate.sh`。

1. 在干净的 `main` 上运行 `make release`（`python3 scripts/release.py`）。脚本核对推送和抓取地址、远端分支和标签，拒绝落后、分叉、重复标签和版本倒退。旧版脚本遗留的三份完整、未暂存的纯版本改动可继续确认，其他改动须先处理。
2. 版本以 `internal/httpapi/router.go` 为准。快速预检检查全部受跟踪 Go 文件的格式和语法、发布相关 Shell 语法，编译 `./protocol/v1`，核对后端、Web、OpenAPI 与候选标签。发布脚本只同步生成文档的 `info.version`。路由或模型变化仍须先执行 `make generate-openapi`。
3. 如需在本机跑全量，先在 `web/` 用 pnpm 11 执行 `pnpm install --frozen-lockfile`，再到仓库根目录执行 `make release-full`（`python3 scripts/release.py --full`）。它准备 Python 校验环境，执行 `scripts/validate.sh`（含 OpenAPI 全文重生成比对）、Web 类型检查、测试及构建，交叉构建 Linux amd64 和 arm64。两种模式都要通过远端全量检查。
4. 检查失败、取消或在提交前按 Ctrl-C 时，脚本只还原自己写入且未被其他进程改动的版本预览。确认后再次核对远端、分支、HEAD、标签和工作区。版本有变化才提交，附注标签和 `main` 通过 `git push --atomic` 一同推送。推送失败会保留本地提交和标签，重试前请先核实远端状态。
5. 推送 `v*` 标签后，`release.yml` 调用同一提交的 `ci.yml`。`go`、`web` 和 `windows-installer` 全部成功才输出提交 SHA。只有 CI 成功且 SHA 等于事件 SHA 时，发布任务才取得 `contents: write` 和 `packages: write` 权限。推送成功后请在 GitHub Actions 查看该标签的运行结果。

#### 版本镜像和发布顺序

1. 首次构建取回同一次标签运行的 Web 和双架构服务端产物。恢复二进制的可执行权限并核对 CI 输出的两个 SHA-256，再生成并校验 Web 压缩包和 `SHA256SUMS`。产物缺失、摘要为空或不一致会阻断镜像推送。GHCR 先收到版本标签（例如 `v1.2.3` 和 `1.2.3`），此时 Release 可能尚未公开。工作流关闭自动生成 `latest`，按构建输出的 SHA-256 摘要检查多架构索引。
2. 工作流按 Release ID 核对草稿并上传资产。新建草稿直接使用创建响应中的 ID，避免发布列表同步延迟导致误判。最后上传 `viorka-image.json`，记录标签、提交、工作流运行 ID、镜像名、索引摘要及四份资产的 SHA-256。核对 GitHub 返回的上传状态和摘要后，按版本类型继续。
3. **正式版**自动公开，无需手动点击 Publish release。所有标签共用串行发布任务。已公开更高的正式版时，较旧版本仍可公开，但不会接管 GitHub Latest 或 GHCR `latest`。比较遵循 SemVer，构建元数据不改变优先级。
4. 只有 GitHub `/releases/latest` 确认本次 Release 的 ID、标签、正式公开状态且资产一致，同一任务才把 `ghcr.io/vioira/viorka@sha256:…` 原样标为 `latest` 并回读验证。全程不依赖另一次 Release 事件，不从版本标签解析摘要，也不重新构建镜像。
5. **预发布**（如 `v1.2.3-rc.1`）只推送版本镜像并保留标记为预发布的草稿，不自动公开，始终不更新两个 Latest。

#### 失败与重跑

- 镜像推送前后、公开前和提升前都会重新核对远端标签指向。标签移动或删除会中止任务。建议为 `v*` 配置禁止更新和删除的标签规则，并避免在发布期间手工改动草稿或镜像。
- 两个版本同时完成 CI 时，一个发布任务执行，另一个等待。GitHub 默认只保留一个等待任务，更多标签可能替换等待中的任务。若发生这种情况，请在队列空闲时重跑被取消的任务。
- 公开前失败可能留下版本镜像和未完成的草稿。重跑原工作流时，缺少完整构建记录的旧草稿会重新准备候选版本，只补传缺失或替换不匹配的已知草稿资产。遇到额外资产、类型冲突或无法按 SemVer 排序的正式版本，先查明冲突原因。
- 若公开成功后提升失败，或公开请求的结果不明，请按日志中的标签、Release ID 和镜像摘要核对状态，在原 Actions 运行中选择 **Re-run failed jobs**。任务核验原运行上传的构建记录及全部资产，复用原索引摘要，不覆盖公开资产或重推版本镜像。已公开版本缺少可信记录、摘要不符或 GitHub Latest 校验失败时，任务会停止。

普通开发任务不得擅自执行发布、打标签或推送远端。
