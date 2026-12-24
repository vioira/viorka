#!/bin/sh
# Exercise the real HTTPS Panel, WSS session and signed Linux Agent in an
# isolated container. Only test keys and compiled fixtures enter the container.
set -eu
cd "$(dirname "$0")/.."
agent=$(cd "${VIORKA_AGENT_DIR:-../viorka-agent}" && pwd -P)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
umask 077
export CGO_ENABLED=0 GOOS=linux
export GOARCH=${GOARCH:-$(go env GOARCH)}
case "$GOARCH" in amd64|arm64) ;; *) echo "requires amd64 or arm64" >&2; exit 1 ;; esac
openssl genpkey -algorithm ED25519 -outform DER -out "$work/signing.der"
public=$(openssl pkey -in "$work/signing.der" -inform DER -pubout -outform DER | openssl base64 -A)
test -n "$public"
mkdir "$work/trust"
openssl req -x509 -newkey ed25519 -nodes -days 1 -subj /CN=github.com -addext subjectAltName=DNS:github.com \
    -keyout "$work/release.key" -out "$work/trust/release.crt"
cp "$agent/install.sh" "$work/install.sh"
# Build test releases without editing or tagging either repository.
python3 -c 'import json,sys; print(json.dumps({"Replace":{sys.argv[1]:sys.argv[2]}}))' \
    "$agent/internal/version/version.go" "$work/version.go" > "$work/overlay.json"
(
    cd "$agent"
    flags="-X github.com/vioira/viorka-agent/internal/updater.releasePublicKey=$public"
    go build -ldflags "$flags" -o "$work/agent" ./cmd/viorka-agent
    for version in 99.1.0 99.3.0; do
        printf 'package version\nconst Version = "%s"\n' "$version" > "$work/version.go"
        go build -overlay "$work/overlay.json" -ldflags "$flags" -o "$work/$version" ./cmd/viorka-agent
    done
)
go test -c -o "$work/panel.test" ./internal/httpapi
docker run --rm --network none --platform "linux/$GOARCH" --add-host github.com:127.0.0.1 \
    -e VIORKA_DISPOSABLE_CONTAINER_TEST=yes -v "$work:/fixture:ro" -v "$work/trust:/etc/ssl/certs:ro" \
    debian:bookworm-slim /fixture/panel.test -test.run '^TestContainerAgentProcessUpdate$' -test.v -test.timeout 150s
