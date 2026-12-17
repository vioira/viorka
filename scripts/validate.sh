#!/usr/bin/env sh
set -eu
cd "$(dirname "$0")/.."
python3 scripts/release.py --check-version
python3 scripts/test_release.py
python3 scripts/test_release_workflow.py
python3 scripts/test_go_test_summary.py
bash -n scripts/run_go_tests.sh
bash -n scripts/build_release_servers.sh
unformatted=$(gofmt -l .)
if [ -n "$unformatted" ]; then
  echo 'Go files need formatting (gofmt).' >&2
  exit 1
fi
# The publisher suite works entirely in temporary repositories. Overlap its
# offline CLI simulations with Go tests and always collect both results.
python3 scripts/test_publish_release.py &
publisher=$!
go_status=0
go test ./... || go_status=$?
wait "$publisher"
if [ "$go_status" -ne 0 ]; then exit "$go_status"; fi
go vet ./...
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
go build -o "$work/viorka-server" ./cmd/server
python3 -m json.tool api/agent/v1/envelope.schema.json >/dev/null
python3 -m json.tool api/agent/v1/examples/task.dispatch.json >/dev/null
python3 -m json.tool api/agent/v1/examples/config.observed.json >/dev/null
python3 scripts/check_schema.py
python3 scripts/check_protocol.py
python3 scripts/test_telemetry_contract.py
python3 scripts/generate_protocol.py --check
go run ./cmd/openapi -check
python3 scripts/check_openapi.py
echo 'Viorka M0 checks OK (Web and race checks run separately)'
