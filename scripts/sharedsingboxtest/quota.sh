#!/bin/sh
# Every run owns its network namespace, test credentials and certificates.
set -eu

if [ "$#" -ne 3 ] && [ "$#" -ne 4 ]; then
    echo 'Usage: quota.sh /absolute/panel.test /absolute/viorka-agent /absolute/sing-box [/absolute/realm]' >&2
    exit 2
fi
for executable in "$@"; do
    case "$executable" in
        *,*) exit 2 ;;
        /*) [ -f "$executable" ] && [ -x "$executable" ] || exit 2 ;;
        *) exit 2 ;;
    esac
done

panel=$1 agent=$2 singbox=$3 realm=${4:-}
set --
protocols='vless http shadowsocks hysteria2 tuic'
if [ -n "$realm" ]; then
    protocols='http vless'
    set -- --mount "type=bind,source=$realm,target=/realm,readonly" -e VIORKA_TEST_QUOTA_REALM=/realm
fi
for protocol in $protocols; do
    for shared in 0 1; do
        # Dedicated VLESS is already covered by the Alpine fixture.
        if [ "$protocol" = vless ] && [ "$shared" = 0 ]; then continue; fi
        echo "Testing quota protocol=$protocol shared=$shared"
        docker run --rm --init --pull=never "$@" --network=none --read-only --cap-drop=ALL --cap-add=NET_ADMIN \
            --security-opt=no-new-privileges:true --pids-limit=160 --memory=640m \
            --tmpfs /tmp:rw,exec,nodev,nosuid,size=196m \
            --tmpfs /var/lib:rw,exec,nodev,nosuid,mode=0755,size=196m \
            --tmpfs /etc/viorka-agent:rw,noexec,nodev,nosuid,size=4m,mode=0700 \
            --mount "type=bind,source=$panel,target=/panel.test,readonly" \
            --mount "type=bind,source=$agent,target=/viorka-agent,readonly" \
            --mount "type=bind,source=$singbox,target=/sing-box,readonly" \
            -e VIORKA_TEST_AGENT_BINARY=/viorka-agent -e VIORKA_TEST_SINGBOX=/sing-box \
            -e VIORKA_TEST_SERVICE_METER=ready -e VIORKA_TEST_QUOTA_PROTOCOL="$protocol" \
            -e VIORKA_TEST_QUOTA_SHARED="$shared" -e VIORKA_TEST_QUOTA_DRIFT="${VIORKA_TEST_QUOTA_DRIFT:-0}" \
            viorka-sing-box-validation:bookworm /panel.test -test.run '^TestDedicatedServiceMeterDocker$' -test.v -test.timeout=195s
    done
done
