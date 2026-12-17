#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
storage=github.com/vioira/viorka/internal/storage
api=github.com/vioira/viorka/internal/httpapi
suite="$storage/TestPostgresRepositories"
dir="${GO_TEST_ARTIFACT_DIR:-artifacts/go-tests/${1:-}}"
case "${1:-}" in
  general|general-shard|storage-shard)
    # Start the two longest packages first; Go deduplicates the ./... expansion.
    args=(-skip '^TestPostgresRepositories$' ./internal/storage ./internal/httpapi ./...)
    required=(--require "$storage/TestPostgresSnapshotAndSchema"
              --require "$storage/TestPostgresReadPoolDuringWrite"
              --require "$storage/TestPostgresConnectionCancellation"
              --require "$storage/TestSQLiteMigrationBackupRestore"
              --require "$storage/TestRealmAdmissionIsolation"
              --require "$storage/TestTurnstileSettings" --require "$storage/TestTurnstileRestoreGuards")
    if [[ $1 != storage-shard ]]; then
      required+=(--require "$api/TestTurnstileLoginPolicy" --require "$api/TestTurnstileSettingsAdminAPI")
    fi
    if [[ $1 != general ]]; then
      mkdir -p "$dir"
      export STORAGE_LIST="$(cd "$dir" && pwd)/storage-tests.txt"
      export STORAGE_SHARD="$1"
      : >"$STORAGE_LIST"
      required+=(--storage-shard "$1" --storage-list "$STORAGE_LIST")
      args=(-exec "python3 '$PWD/scripts/storage_shard.py'" ./internal/storage)
      if [[ $1 == general-shard ]]; then
        args+=(./internal/httpapi ./...)
      fi
    fi
    if [[ ${VIORKA_TEST_POSTGRES_TEMPLATE:-0} == 1 ]]; then
      required+=(--require "$storage/TestPostgresTemplateIsolation")
    fi
    if [[ -n ${VIORKA_TEST_POSTGRES_REPLICA:-} ]]; then
      required+=(--require "$storage/TestPostgresReplicaHistory")
    fi
    ;;
  postgres)
    args=(-run '^TestPostgresRepositories$' ./internal/storage)
    required=(--require-suite "$suite" --require "$suite/turnstile_settings"
              --require "$suite/turnstile_restore" --require "$suite/relay_admission_isolation"
              --require "$suite/overview_subscription_fetch_migration_and_snapshot")
    ;;
  *) echo 'Usage: scripts/run_go_tests.sh general|general-shard|storage-shard|postgres' >&2; exit 2 ;;
esac

mkdir -p "$dir"
started=$(python3 -c 'import time; print(time.monotonic_ns())')
set +e
go test -race -count=1 -timeout=10m -json "${args[@]}" 2>"$dir/stderr.log" |
  tee "$dir/events.jsonl" |
  python3 scripts/go_test_summary.py "${required[@]}" >"$dir/summary.md"
status=("${PIPESTATUS[@]}")
set -e
finished=$(python3 -c 'import time; print(time.monotonic_ns())')
printf '\nTest pipeline wall time (including build and summary): %d ms\n' "$(( (finished - started) / 1000000 ))" >>"$dir/summary.md"
cat "$dir/stderr.log" >&2
printf '\nExit codes: go test=%d, tee=%d, summary=%d\n' "${status[@]}" >>"$dir/summary.md"
cat "$dir/summary.md"
if [[ -n ${GITHUB_STEP_SUMMARY:-} ]]; then
  cat "$dir/summary.md" >>"$GITHUB_STEP_SUMMARY"
fi
for rc in "${status[@]}"; do
  if (( rc != 0 )); then exit "$rc"; fi
done
