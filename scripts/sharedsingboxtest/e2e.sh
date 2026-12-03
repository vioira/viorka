#!/bin/sh
set -eu

if [ "$#" -ne 3 ]; then
    echo 'Usage: e2e.sh /absolute/panel.test /absolute/viorka-agent /absolute/sing-box' >&2
    exit 2
fi
for executable in "$@"; do
    case "$executable" in
        /*) [ -f "$executable" ] || exit 2 ;;
        *) exit 2 ;;
    esac
done
fixture=$(CDPATH='' cd "$(dirname "$0")" && pwd -P)

exec docker run --rm --init --pull=never --network=none --cap-drop=ALL --cap-add=NET_ADMIN \
    --security-opt=no-new-privileges \
    --mount "type=bind,src=$1,dst=/panel.test,readonly" \
    --mount "type=bind,src=$2,dst=/viorka-agent,readonly" \
    --mount "type=bind,src=$3,dst=/official-sing-box,readonly" \
    --mount "type=bind,src=$fixture/e2e-systemctl.py,dst=/usr/bin/systemctl,readonly" \
    -e VIORKA_TEST_SINGBOX_E2E=1 -e VIORKA_TEST_AGENT_BINARY=/viorka-agent \
    -e VIORKA_TEST_SINGBOX=/official-sing-box \
    viorka-sing-box-validation:bookworm sh -c '
        mkdir -p /run/systemd/system /run/viorka-test-supervisor /etc/systemd/system
        touch /run/viorka-test-supervisor/isolated
        exec /panel.test -test.run "^TestSingboxSharedAcrossRepositories$" -test.v -test.timeout=4m
    '
