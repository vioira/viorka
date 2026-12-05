# 开发、验证与发布

## 生成与同步

| 输入 | 更新命令 | 校验命令 |
| --- | --- | --- |
| `api/agent/v1/envelope.schema.json` | `python3 scripts/generate_protocol.py` | 同命令加 `--check` |
| REST 路由元数据 | `make generate-openapi` | `make check-openapi` |
| Panel 与 Agent 共享协议 | `python3 scripts/sync_engine_protocol.py` | 同命令加 `--check` |
| 固定版本的 GeoIP / GeoSite 目录 | `python3 scripts/generate_geo_catalog.py` | `go test ./internal/proxy/geo/...` |

跨仓同步默认使用 `../viorka-agent`，可用 `--agent` 指定。Python 依赖由 `scripts/requirements-dev.txt` 固定。

## 本地验证

```bash
./scripts/validate.sh
go test -race ./...
```

[CI](../.github/workflows/ci.yml) 使用临时 PostgreSQL 16 服务运行存储测试。本地复现时，将测试库 DSN 传给 `VIORKA_TEST_POSTGRES` 后运行 `go test -race ./internal/storage/...`。

## 前端验证

在 `web/` 中运行：

```bash
pnpm install --frozen-lockfile
pnpm exec biome check src
pnpm run typecheck
pnpm run test
pnpm run build
```

## 双进程 Agent 联调

下列命令用相邻仓库的 Agent 二进制与临时 Panel 测试服务验证真实进程通信。

```bash
agent_binary_dir=$(mktemp -d)
(cd ../viorka-agent && go build -o "$agent_binary_dir/viorka-agent" ./cmd/viorka-agent) &&
  VIORKA_TEST_AGENT_BINARY="$agent_binary_dir/viorka-agent" \
  go test -race ./internal/httpapi -run '^(TestRegistrationAgentProcess|TestExistingAgentOriginMigration|TestTelemetryAgentProcess)$' -count=1 -v
```

用 `'^TestTelemetryAgentProcess'` 可加测断线、丢失 HTTP 响应与 WSS 收据。长稳测试使用 `VIORKA_TEST_SOAK_DURATION` 与 `VIORKA_TEST_SOAK_OUTPUT`。

## 发布

`make release` 会更新版本、创建提交和标签并推送。标签触发[发布流水线](../.github/workflows/release.yml)，产物经 GitHub Release 草稿交付。
