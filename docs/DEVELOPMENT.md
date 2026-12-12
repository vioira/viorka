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
make release           # 运行 scripts/release.py 交互式发布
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

该脚本依次执行：版本号一致性校验（`release.py --check-version`）、`test_release.py`、`gofmt`、`go test ./...`、`go vet ./...`、`go build`、示例 JSON 语法检查、`check_schema.py`（SQLite 内存建库与禁表校验）、`check_protocol.py`（Draft 2020-12 Schema 与 34 份示例）、`test_telemetry_contract.py`、`generate_protocol.py --check`、`cmd/openapi -check` 与 `check_openapi.py`。

该脚本默认使用本地 Go 测试环境。CI 的 race、专用 PostgreSQL 与前端验证命令见下文。

### 2. 并发与 PostgreSQL 测试

在仓库根目录对专用 PostgreSQL 16+ 测试实例执行与 CI 相同的两组测试。

```bash
export VIORKA_TEST_POSTGRES='postgresql://user:pass@127.0.0.1:5432/viorka_test?sslmode=disable'
VIORKA_TEST_POSTGRES_TEMPLATE=1 scripts/run_go_tests.sh general
VIORKA_TEST_POSTGRES_TEMPLATE=1 scripts/run_go_tests.sh postgres
python3 scripts/test_go_test_summary.py
```

- `general` 运行 `./...`，仅以 `-skip '^TestPostgresRepositories$'` 排除业务契约父测试。PostgreSQL 快照、从空 schema 完整迁移、连接取消、读写池和模板隔离均有独立入口。
- `postgres` 通过 `-run '^TestPostgresRepositories$'` 运行 `./internal/storage`。父测试通过 `testing.T.Attr` 声明注册的直属契约数。汇总核对实际通过数、父测试、关键子测试，并检查所有已运行的契约子测试是否通过。设置 `VIORKA_TEST_POSTGRES_REPLICA` 为物理流复制副本的 URL 后，`general` 还会要求 `TestPostgresReplicaHistory` 通过。
- 两组均使用 `-race -count=1 -timeout=10m -json`。超时按 Go 包计算。每组的 JSONL 事件、Go stderr 和 Markdown 汇总默认位于 `artifacts/go-tests/{general,postgres}/`，可用 `GO_TEST_ARTIFACT_DIR` 指定独立目录。每次运行覆盖该目录中的同名文件。汇总列出各类最慢 20 项、失败与未结束的项目，耗时达到 480 秒时标记预警。CI 将诊断文件保留 14 天。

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
  go test -race ./internal/httpapi -run '^(TestRegistrationAgentProcess|TestExistingAgentOriginMigration|TestSingboxMeteringCheckAgentProcess|TestTelemetryAgentProcess(ProbeOnly|SingleWebSocket)?)$' -count=1 -v
```

- 将 `-run` 的表达式改为 `'^TestTelemetryAgentProcess'` 可运行管理连接中断、HTTP 响应丢失与 WSS 收据丢失等故障场景。
- `VIORKA_TEST_AGENT_BINARY` 必须是二进制的绝对路径。未设置时 Go 会跳过这些进程测试。
- Linux 联调通过该二进制的 `version --engine-mode` 识别运行环境。支持托管时测试 REALITY 往返和 Realm 配置，纯探针环境验证 REALITY 不可用、引擎管理关闭和管理连接重连。Linux 资源检查仍按系统执行。FreeBSD、macOS 和 Windows 使用纯探针配置。
- 长稳测试还需显式设置 `VIORKA_TEST_SOAK_DURATION` 与 `VIORKA_TEST_SOAK_OUTPUT`。

## CI 与发布流水线

### CI（`.github/workflows/ci.yml`）

每次 `push main` 与 `pull_request` 运行以下检查。

- **`go-general`** 使用独立 Runner 和 PostgreSQL 16。执行格式、版本、发布脚本和汇总脚本回归、常规 race 套件、vet、协议与 OpenAPI 校验及 `CGO_ENABLED=0` 服务端构建。
- **`go-postgres`** 使用另一台 Runner 和独立 PostgreSQL 16，执行完整业务契约。
- **`go`** 为分支保护保留原状态名。聚合 Job 使用 `always()` 检查两个依赖的实际结果，两者均为 `success` 才通过。
- **`web`（Node 22 + pnpm 11.18.0）**：`pnpm install --frozen-lockfile`、`pnpm exec biome check src`、`pnpm run test`、`pnpm run typecheck`、`pnpm run build`。

### 发布（`make release` + `.github/workflows/release.yml`）

1. 产品版本号以 `internal/httpapi/router.go` 的 `Version` 常量为权威源，`scripts/release.py` 交互式递增并同步 `web/package.json` 与 `api/openapi/openapi.yaml`，创建提交、打 `v*` 标签并推送。
2. 推送 `v*` 标签触发 `release.yml`：校验标签与三处版本号一致 → 执行 `scripts/validate.sh` 与 `scripts/check_release_web.sh` → 构建 `web/dist`（打包 `viorka-web.tar.gz`）与 `linux/amd64`、`linux/arm64` 静态二进制及 `SHA256SUMS` → 基于 `deploy/Dockerfile.release` 推送多架构镜像至 `ghcr.io/<repo>` → 创建草稿 GitHub Release（含 `-` 的预发布标签自动标记 `--prerelease --latest=false`）。

普通开发任务不得擅自执行发布、打标签或推送远端。
