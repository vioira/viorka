#!/bin/sh
set -eu

if [ "$#" -ne 3 ]; then
    echo 'Usage: dedicated.sh /absolute/panel.test /absolute/viorka-agent /absolute/sing-box' >&2
    exit 2
fi
for executable in "$@"; do
    case "$executable" in
        *,*) exit 2 ;;
        /*) [ -f "$executable" ] && [ -x "$executable" ] || exit 2 ;;
        *) exit 2 ;;
    esac
done

panel=$1 agent=$2 singbox=$3
for expected in permission_denied ready; do
    set --
    if [ "$expected" = ready ]; then
        set -- --cap-drop=ALL --cap-add=NET_ADMIN
    fi
    for reality in 0 1; do
        echo "Testing service_meter=$expected REALITY=$reality"
        docker run --rm --init --pull=never --network=none --read-only "$@" \
            --security-opt=no-new-privileges:true --pids-limit=140 --memory=640m \
            --tmpfs /tmp:rw,exec,nodev,nosuid,size=168m \
            --tmpfs /var/lib:rw,exec,nodev,nosuid,mode=0755,size=168m \
            --mount "type=bind,source=$panel,target=/panel.test,readonly" \
            --mount "type=bind,source=$agent,target=/viorka-agent,readonly" \
            --mount "type=bind,source=$singbox,target=/sing-box,readonly" \
            -e VIORKA_TEST_AGENT_BINARY=/viorka-agent -e VIORKA_TEST_SINGBOX=/sing-box \
            -e VIORKA_TEST_SERVICE_METER="$expected" -e VIORKA_TEST_REALITY="$reality" \
            alpine:3.24 /panel.test -test.run '^TestDedicatedServiceMeterDocker$' -test.v -test.timeout=175s
    done
done
