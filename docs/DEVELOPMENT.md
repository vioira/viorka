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

> 注意：`scripts/validate.sh` **不包含** `-race`、PostgreSQL 集成测试与前端校验，涉及并发、存储或前端改动时须额外执行下方命令。

### 2. 并发与 PostgreSQL 测试

```bash
go test -race ./...
# 如需在本地跑 PostgreSQL 16+ 存储测试：
VIORKA_TEST_POSTGRES="postgresql://user:pass@127.0.0.1:5432/viorka_test?sslmode=disable" go test -race ./internal/storage/...
```

同时设置 `VIORKA_TEST_POSTGRES_REPLICA` 为该测试库物理流复制副本的 URL，可验证主库连接全部占用时仍能从副本读取已回放的遥测数据。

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
  go test -race ./internal/httpapi -run '^(TestRegistrationAgentProcess|TestExistingAgentOriginMigration|TestTelemetryAgentProcess)$' -count=1 -v
```

- 将 `-run` 的表达式改为 `'^TestTelemetryAgentProcess'` 可运行管理连接中断、HTTP 响应丢失与 WSS 收据丢失等故障场景。
- `VIORKA_TEST_AGENT_BINARY` 必须是二进制的绝对路径。未设置时 Go 会跳过这些进程测试。
- 长稳测试还需显式设置 `VIORKA_TEST_SOAK_DURATION` 与 `VIORKA_TEST_SOAK_OUTPUT`。

## CI 与发布流水线

### CI（`.github/workflows/ci.yml`）

每次 `push main` 与 `pull_request` 自动运行两个 Job：

- **`go`（含 `postgres:16` 服务容器与 `VIORKA_TEST_POSTGRES`）**：`gofmt`、版本一致性、`test_release.py`、`go test -race -json ./...`（经 `go_test_summary.py` 输出耗时汇总）、`go vet ./...`、`check_protocol.py`、OpenAPI 校验、`generate_protocol.py --check`、`CGO_ENABLED=0 go build`。
- **`web`（Node 22 + pnpm 11.18.0）**：`pnpm install --frozen-lockfile`、`pnpm exec biome check src`、`pnpm run test`、`pnpm run typecheck`、`pnpm run build`。

### 发布（`make release` + `.github/workflows/release.yml`）

1. 产品版本号以 `internal/httpapi/router.go` 的 `Version` 常量为权威源，`scripts/release.py` 交互式递增并同步 `web/package.json` 与 `api/openapi/openapi.yaml`，创建提交、打 `v*` 标签并推送。
2. 推送 `v*` 标签触发 `release.yml`：校验标签与三处版本号一致 → 执行 `scripts/validate.sh` 与 `scripts/check_release_web.sh` → 构建 `web/dist`（打包 `viorka-web.tar.gz`）与 `linux/amd64`、`linux/arm64` 静态二进制及 `SHA256SUMS` → 基于 `deploy/Dockerfile.release` 推送多架构镜像至 `ghcr.io/<repo>` → 创建草稿 GitHub Release（含 `-` 的预发布标签自动标记 `--prerelease --latest=false`）。

普通开发任务不得擅自执行发布、打标签或推送远端。
