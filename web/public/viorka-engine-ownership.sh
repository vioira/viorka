#!/bin/sh
# Run as root on the affected Linux node. No network or Panel credentials required.
set -u
PATH=/usr/sbin:/usr/bin:/sbin:/bin
LC_ALL=C
export PATH LC_ALL
host_root=
owner_uid=0

say() { printf '%s\n' "$*"; }
exists() { [ -e "$1" ] || [ -L "$1" ]; }
valid_id() {
    case "$1" in ''|*[!A-Za-z0-9_-]*) return 1 ;; esac
    [ "${#1}" -le 64 ]
}

setup() {
    directory=$host_root/var/lib/viorka-engines/$engine
    systemd_dir=$host_root/etc/systemd/system
    openrc_dir=$host_root/etc/init.d
    service=viorka-engine-$engine
    if [ -d "$host_root/run/systemd/system" ] && command -v systemctl >/dev/null; then
        manager=systemd
        service=$service.service
        unit=$systemd_dir/$service
    elif [ -d "$host_root/run/openrc" ]; then
        manager=openrc
        unit=$openrc_dir/$service
    else
        manager=unknown
        unit=
    fi
}

trusted() {
    [ ! -L "$1" ] || return 1
    metadata=$(stat -c '%u %a %h %s' -- "$1") || return 1
    set -- $metadata "$2"
    [ "$1" = "$owner_uid" ] || return 1
    case "$2" in *[2367]|*[2367][0-7]) return 1 ;; esac
    case "$5" in
        private) case "$2" in *00) ;; *) return 1 ;; esac ;;
        state) case "$2" in *00) [ "$3" = 1 ] && [ "$4" -le 1048576 ] ;; *) return 1 ;; esac ;;
        unit) [ "$3" = 1 ] && [ "$4" -le 8192 ] ;;
    esac
}

read_record() {
    local_id=
    installed=false
    for path in "${directory%/*}" "$directory"; do
        exists "$path" || return 0
        [ -d "$path" ] && trusted "$path" private || return 1
    done
    state=$directory/state.json
    exists "$state" || return 0
    [ -f "$state" ] && trusted "$state" state || return 1
    # Extract only top-level ownership metadata. Skip quoted strings and nested config.
    record=$(awk '
        { data = data $0 }
        END {
            depth = 0
            for (i = 1; i <= length(data); i++) {
                ch = substr(data, i, 1)
                if (ch == "{") { depth++; continue }
                if (ch == "}") { depth--; continue }
                if (ch != "\"") continue
                start = i++
                for (; i <= length(data); i++) {
                    ch = substr(data, i, 1)
                    if (ch == "\\") i++
                    else if (ch == "\"") break
                }
                if (depth != 1) continue
                key = substr(data, start + 1, i - start - 1)
                if (key != "engine_id" && key != "installed") continue
                rest = substr(data, i + 1)
                if (!sub(/^[[:space:]]*:[[:space:]]*/, "", rest)) continue
                if (key == "engine_id" && match(rest, /^"[A-Za-z0-9_-]+"[[:space:]]*[,}]/)) {
                    split(rest, value, "\""); id = value[2]; ids++
                } else if (key == "installed" && match(rest, /^(true|false)[[:space:]]*[,}]/)) {
                    status = substr(rest, 1, RLENGTH - 1); installed_values++
                }
            }
            if (depth != 0 || ids != 1 || installed_values != 1) exit 1
            print id, status
        }
    ' "$state") || return 1
    set -- $record
    [ "$#" -eq 2 ] && valid_id "$1" || return 1
    local_id=$1 installed=$2
}

scan_external_paths() {
    for base in /usr/bin /usr/local/bin /bin /opt; do
        if [ -e "$host_root$base/$engine" ]; then say "$base/$engine"; fi
    done
    if exists "$openrc_dir/$engine"; then say "/etc/init.d/$engine"; fi
    for base in /etc/systemd/system /run/systemd/system /usr/lib/systemd/system /lib/systemd/system; do
        for file in "$engine.service" "$engine@.service"; do
            if exists "$host_root$base/$file"; then say "$base/$file"; fi
        done
    done
}

scan_external_processes() {
    [ -r "$host_root/proc" ] || return 1
    for proc in "$host_root"/proc/[0-9]*; do
        [ -r "$proc/comm" ] || continue
        IFS= read -r comm < "$proc/comm" 2>/dev/null || continue
        [ "$comm" = "$engine" ] || continue
        if [ "$installed" = true ] && [ "$(readlink "$proc/exe" 2>/dev/null)" = "$directory/$engine" ]; then
            continue
        fi
        say "PID ${proc##*/}"
    done
}

canonical_unit() {
    executable=$directory/$engine
    arguments="run -c $directory/config.json"
    before_start=
    case "$engine:$1" in
        sing-box:wrapped) executable=$directory/restore-users; arguments=singbox-start ;;
        sing-box:*) arguments="run -C $directory/conf.d" ;;
        realm:*) arguments="-c $directory/config.toml"; before_start="$directory/restore-admission realm-admission" ;;
    esac
    if [ "$manager" = openrc ]; then say '#!/sbin/openrc-run'; fi
    say '# Managed exclusively by Viorka Agent'
    if [ "$manager" = openrc ]; then
        if [ -n "$before_start" ]; then say "start_pre() { $before_start; }"; fi
        say "description=\"Viorka managed $engine\""
        say 'supervisor=supervise-daemon'
        say "command=$executable"
        say "command_args=\"$arguments\""
        say "pidfile=/run/viorka-engine-$engine.pid"
        cat <<'EOF'
umask=0077
respawn_delay=10
respawn_max=3
respawn_period=120
retry="TERM/10/KILL/5"
output_log=/dev/null
error_log=/dev/null
depend() {
    use net
}
EOF
    else
        cat <<EOF
[Unit]
Description=Viorka managed $engine
After=network-online.target
Wants=network-online.target
StartLimitIntervalSec=120
StartLimitBurst=3
[Service]
Type=simple
EOF
        if [ -n "$before_start" ]; then say "ExecStartPre=$before_start"; fi
        say "ExecStart=$executable $arguments"
        cat <<'EOF'
Restart=on-failure
RestartSec=10
TimeoutStopSec=15
UMask=0077
NoNewPrivileges=true
LimitNOFILE=65536
StandardOutput=null
StandardError=null
[Install]
WantedBy=multi-user.target
EOF
    fi
}

unit_matches() {
    [ -n "$unit" ] && [ -f "$unit" ] && trusted "$unit" unit || return 1
    if canonical_unit plain | cmp -s "$unit" -; then return 0; fi
    [ "$engine" = sing-box ] && canonical_unit wrapped | cmp -s "$unit" -
}

systemd_state() {
    properties=$(systemctl show --all -p LoadState -p ActiveState -p FragmentPath -p DropInPaths \
        -p NeedDaemonReload -p Names "$service" 2>/dev/null) || return 1
    load_state=$(printf '%s\n' "$properties" | sed -n 's/^LoadState=//p')
    active_state=$(printf '%s\n' "$properties" | sed -n 's/^ActiveState=//p')
    fragment=$(printf '%s\n' "$properties" | sed -n 's/^FragmentPath=//p')
    drops=$(printf '%s\n' "$properties" | sed -n 's/^DropInPaths=/present/p')
    names=$(printf '%s\n' "$properties" | sed -n 's/^Names=//p')
    reload=$(printf '%s\n' "$properties" | sed -n 's/^NeedDaemonReload=//p')
    case "$drops:$names:$reload" in
        present:"$service":no|present:"$service":yes|present::no|present::yes) ;;
        *) return 1 ;;
    esac
    if [ "$load_state" = not-found ] && [ -z "$fragment" ]; then
        reload=yes
    else
        [ "$load_state" = loaded ] && [ "$fragment" = "$unit" ] && [ "$names" = "$service" ]
    fi
}

safe_reload_paths() {
    for parent in "$systemd_dir" "$host_root/etc/systemd" "$host_root/etc"; do
        [ -d "$parent" ] && trusted "$parent" public || return 1
    done
    paths=$(systemctl show --value -p UnitPath 2>/dev/null) || return 1
    found_unit_dir=false
    set -f
    set -- $paths
    set +f
    for base do
        case "$base" in /*) ;; *) return 1 ;; esac
        if [ "$base" = "$systemd_dir" ]; then
            found_unit_dir=true
        elif exists "$base/$service"; then
            return 1
        fi
        for name in "$service.d" service.d viorka-.service.d viorka-engine-.service.d; do
            if exists "$base/$name"; then return 1; fi
        done
        if [ "$engine" = sing-box ] && exists "$base/viorka-engine-sing-.service.d"; then
            return 1
        fi
    done
    [ "$found_unit_dir" = true ]
}

reload_managed() {
    read_record && [ "$installed" = true ] && [ "$manager" = systemd ] && unit_matches &&
        systemd_state && [ "$reload" = yes ] && safe_reload_paths || {
        say '当前未确认可安全刷新的托管 systemd 定义。请核对服务来源和覆写。'
        return 1
    }
    systemctl daemon-reload && systemd_state && [ "$reload" = no ] && unit_matches || {
        say '刷新 systemd 失败，或刷新后服务定义仍未通过核对。'
        return 1
    }
    say '已刷新 systemd 托管服务定义。'
    diagnose
}

retired_engine_ready() {
    [ "$manager" = systemd ] && [ -n "$panel_id" ] && read_record &&
        [ "$installed" = false ] && [ -n "$local_id" ] && [ "$local_id" != "$panel_id" ] &&
        [ "$(readlink -f "$directory")" = "$directory" ] &&
        ! exists "$unit" && ! exists "$openrc_dir/viorka-engine-$engine" &&
        ! exists "$directory/$engine" || return 1
    paths=$(scan_external_paths) && processes=$(scan_external_processes) &&
        [ -z "$paths" ] && [ -z "$processes" ] &&
        systemd_state && [ "$load_state:$active_state" = not-found:inactive ] && safe_reload_paths
}

standard_agent_unit() {
    # Matches the Agent installer's plain systemd unit and update-supervisor variant.
    cat <<'EOF'
[Unit]
Description=Viorka Agent
After=network-online.target
Wants=network-online.target
StartLimitIntervalSec=60
StartLimitBurst=5

[Service]
Type=exec
WorkingDirectory=/root/.viorka-agent
EOF
    if [ "$1" = supervisor ]; then
        say 'ExecStartPre=/root/.viorka-agent/viorka-agent-supervisor version'
        say 'ExecStart=/root/.viorka-agent/viorka-agent-supervisor update-supervisor'
    else
        say 'ExecStartPre=/root/.viorka-agent/viorka-agent config-check --config /root/.viorka-agent/agent.json'
        say 'ExecStart=/root/.viorka-agent/viorka-agent run --config /root/.viorka-agent/agent.json'
    fi
    cat <<'EOF'
Restart=on-failure
RestartSec=5
TimeoutStartSec=30
TimeoutStopSec=20
UMask=0077
StandardOutput=journal
StandardError=journal

[Install]
WantedBy=multi-user.target
EOF
}

agent_state_for_backup() {
    agent_unit=$systemd_dir/viorka-agent.service
    [ -f "$agent_unit" ] && trusted "$agent_unit" unit || return 1
    if ! standard_agent_unit plain | cmp -s "$agent_unit" -; then
        standard_agent_unit supervisor | cmp -s "$agent_unit" - || return 1
    fi
    props=$(timeout 15 systemctl show --all -p LoadState -p ActiveState -p FragmentPath -p Names \
        -p DropInPaths -p NeedDaemonReload -p ConsistsOf -p BoundBy -p PropagatesStopTo \
        -p RequiredBy viorka-agent.service 2>/dev/null) || return 1
    for property in 'LoadState=loaded' "FragmentPath=$agent_unit" 'Names=viorka-agent.service' \
        'DropInPaths=' 'NeedDaemonReload=no' 'ConsistsOf=' 'BoundBy=' 'PropagatesStopTo=' 'RequiredBy='; do
        printf '%s\n' "$props" | grep -Fqx "$property" || return 1
    done
    agent_state=$(printf '%s\n' "$props" | sed -n 's/^ActiveState=//p')
    case "$agent_state" in active|inactive|failed) ;; *) return 1 ;; esac

    agent_home=$host_root/root/.viorka-agent
    agent_lock=$agent_home/state/agent.lock
    for path in "$host_root/root" "$agent_home"; do
        [ -d "$path" ] && trusted "$path" public || return 1
    done
    [ -d "$agent_home/state" ] && trusted "$agent_home/state" private &&
        [ -f "$agent_home/agent.json" ] && trusted "$agent_home/agent.json" state &&
        grep -Eq '"state_dir"[[:space:]]*:[[:space:]]*"/root/\.viorka-agent/state"[[:space:]]*[,}]' "$agent_home/agent.json" &&
        [ -f "$agent_lock" ] && trusted "$agent_lock" state
}

agent_lock_identity() {
    [ -f "$agent_lock" ] && [ "$(readlink -f "$agent_lock")" = "$agent_lock" ] &&
        trusted "${agent_lock%/*}" private && trusted "$agent_lock" state &&
        stat -c '%d:%i' -- "$agent_lock"
}

running_agent_lock() {
    agent_process=
    agent_lock=
    [ -r "$host_root/proc" ] && [ -x "$host_root/proc" ] || return 1
    for proc in "$host_root"/proc/[0-9]*; do
        [ -r "$proc/comm" ] && IFS= read -r comm < "$proc/comm" 2>/dev/null || continue
        [ "$comm" = viorka-agent ] || continue
        [ -z "$agent_process" ] && [ "$(stat -c '%u' -- "$proc")" = "$owner_uid" ] || return 1
        agent_process=$proc
        executable=$(readlink "$proc/exe") || return 1
        case "$executable" in /*/viorka-agent) ;; *) return 1 ;; esac
        [ -f "$executable" ] && trusted "$executable" public || return 1
        agent_home=${executable%/*}
        for fd in "$proc"/fd/[0-9]*; do
            target=$(readlink "$fd" 2>/dev/null) || continue
            case "$target" in /*/agent.lock) ;; *) continue ;; esac
            [ -r "$proc/fdinfo/${fd##*/}" ] || continue
            awk -v pid="${proc##*/}" '
                $1 == "lock:" && $3 == "FLOCK" && $4 == "ADVISORY" && $5 == "WRITE" && $6 == pid { held = 1 }
                END { exit !held }
            ' "$proc/fdinfo/${fd##*/}" || continue
            [ -z "$agent_lock" ] || return 1
            agent_lock=$target
            lock_id=$(agent_lock_identity) && [ "$(stat -L -c '%d:%i' -- "$fd")" = "$lock_id" ] || return 1
        done
    done
    [ -n "$agent_lock" ] || return 1
    agent_terminal=$(readlink "$agent_process/fd/1" 2>/dev/null) || agent_terminal=
    case "$agent_terminal" in /dev/pts/[0-9]*) ;; *) agent_terminal= ;; esac
    return 0
}

prepare_backup_agent() {
    command -v flock >/dev/null || return 1
    if agent_state_for_backup && { [ "$agent_state" = active ] || no_agent_or_engine_process; }; then
        agent_mode=systemd
        lock_id=$(agent_lock_identity)
    elif running_agent_lock; then
        agent_mode=manual
    else
        return 1
    fi
}

no_agent_or_engine_process() {
    [ -r "$host_root/proc" ] && [ -x "$host_root/proc" ] || return 1
    for proc in "$host_root"/proc/[0-9]*; do
        [ -r "$proc/comm" ] || continue
        IFS= read -r comm < "$proc/comm" 2>/dev/null || continue
        case "$comm" in viorka-agent|viorka-agent-su|"$engine") return 1 ;; esac
        executable=$(readlink "$proc/exe" 2>/dev/null) || continue
        case "$executable" in "$agent_home"/*|"$directory"/*) return 1 ;; esac
    done
}

finish_retired_backup() {
    result=$?
    trap - 0 HUP INT TERM
    if [ "$resume_agent" = true ]; then
        if timeout 45 systemctl start viorka-agent.service && timeout 15 systemctl is-active --quiet viorka-agent.service; then
            say 'Agent 服务已重新启动。'
        else
            say 'Agent 服务未能恢复。请运行 systemctl start viorka-agent.service 并核对服务状态。'
            result=1
        fi
    fi
    if [ "$agent_mode" = manual ]; then
        if [ "$result" -eq 0 ] || ! exists "$agent_process"; then
            say '请回到原终端，按原启动方式恢复 Agent。'
        fi
    fi
    if [ "$result" -eq 0 ]; then
        if [ "$agent_mode" = systemd ] && [ "$resume_agent" = false ]; then
            say 'Agent 原先未运行。请启动 Agent 服务。'
        fi
        say '等待 Agent 连接后，回到 Panel 点击「核对引擎」。状态为「未安装」后再点击「安装引擎」。'
    fi
    exit "$result"
}

backup_retired_engine() (
    if ! retired_engine_ready || ! prepare_backup_agent; then
        say '无法核实已卸载的引擎或 Agent 持有的状态锁。未移动托管记录。'
        exit 1
    fi
    old_id=$local_id
    old_lock=$agent_lock
    old_lock_id=$lock_id
    say "将备份已卸载的 $engine 目录及旧引擎 ID $old_id。"
    if [ "$agent_mode" = systemd ] && [ "$agent_state" = active ]; then
        say '此操作会短暂停止 Agent 管理服务。'
    fi
    say "等待节点任务结束后，输入 backup $engine 确认，按回车取消。"
    if ! IFS= read -r answer || [ "$answer" != "backup $engine" ]; then
        say '已取消备份。'
        exit 0
    fi
    if ! retired_engine_ready || [ "$local_id" != "$old_id" ]; then
        say '引擎归属在确认期间发生变化。未移动托管记录。'
        exit 1
    fi
    resume_agent=false
    trap finish_retired_backup 0
    trap 'exit 129' HUP
    trap 'exit 130' INT
    trap 'exit 143' TERM
    if [ "$agent_mode" = manual ]; then
        say "请按原方式停止 Agent${agent_terminal:+（终端 $agent_terminal）}，然后回到此处按回车。输入 q 取消。"
        while :; do
            if ! IFS= read -r answer || [ -n "$answer" ]; then
                say '已取消备份。'
                exit 1
            fi
            if no_agent_or_engine_process; then break; fi
            say 'Agent 或引擎仍在运行。停止后回到此处按回车，输入 q 取消。'
        done
    elif ! agent_state_for_backup || [ "$agent_lock" != "$old_lock" ] ||
        [ "$(agent_lock_identity)" != "$old_lock_id" ]; then
        say 'Agent 服务或状态锁在确认期间发生变化。未移动托管记录。'
        exit 1
    elif [ "$agent_state" = active ]; then
        resume_agent=true
        if ! timeout 45 systemctl stop viorka-agent.service; then
            say '停止 Agent 服务失败。未移动托管记录。'
            exit 1
        fi
    fi
    (
        flock -n 9 && [ "$(stat -L -c '%d:%i' /proc/self/fd/9)" = "$old_lock_id" ] &&
            [ "$(agent_lock_identity)" = "$old_lock_id" ] && no_agent_or_engine_process &&
            retired_engine_ready && [ "$local_id" = "$old_id" ] || {
            say 'Agent 未完全停止，或引擎状态已有变化。未移动托管记录。'
            exit 1
        }
        if [ "$agent_mode" = systemd ] && { ! agent_state_for_backup || [ "$agent_state" = active ]; }; then
            say 'Agent 服务尚未停止。未移动托管记录。'
            exit 1
        fi
        parent=${directory%/*}
        backup=$(mktemp -d "$parent/.retired-$engine.XXXXXX") || exit 1
        if ! { old_device=$(stat -c '%d' -- "$directory") && backup_device=$(stat -c '%d' -- "$backup") &&
            [ "$old_device" = "$backup_device" ] && mv -T -- "$directory" "$backup/$engine"; }; then
            rmdir "$backup" 2>/dev/null || :
            say '无法移动托管目录。请核对文件系统和备份位置。'
            exit 1
        fi
        say "已将旧托管目录备份到 $backup/$engine。"
    ) 9<"$agent_lock"
)

package_match() {
    # Compare on-disk conflicts to the package manifest, including usr-merged aliases.
    [ -n "$conflict_paths" ] || return 1
    manifest=$(printf '%s\n' "$1" | awk '
        tolower($0) ~ /viorka/ { forbidden = 1 }
        /\// { path = $0; sub(/^\.?\//, "", path); print "/" path }
        END { if (forbidden) exit 1 }
    ') || return 1
    printf '%s\n' "$conflict_paths" | while IFS= read -r candidate; do
        package_path "$candidate" || exit 1
    done || return 1
    if [ "$manager" = systemd ]; then
        package_service_safe
    fi
}

package_path() {
    resolved=$(readlink -f "$host_root$1") && [ -f "$resolved" ] || return 1
    resolved=${resolved#"$host_root"}
    case "$resolved" in *viorka*) return 1 ;; esac
    printf '%s\n' "$manifest" | grep -Fqx -e "$1" -e "$resolved" || return 1
    case "$1" in
        */etc/init.d/sing-box|*.service) grep -qi viorka "$host_root$1"; [ "$?" -eq 1 ] ;;
    esac
}

package_service_safe() {
    properties=$(systemctl show --all -p FragmentPath -p DropInPaths -p Names sing-box.service 2>/dev/null) || return 1
    fragment=$(printf '%s\n' "$properties" | sed -n 's/^FragmentPath=//p')
    drops=$(printf '%s\n' "$properties" | sed -n 's/^DropInPaths=/present/p')
    names=$(printf '%s\n' "$properties" | sed -n 's/^Names=//p')
    [ "$drops" = present ] || return 1
    case "$names" in ''|sing-box.service) ;; *) return 1 ;; esac
    if [ -n "$fragment" ]; then
        package_path "${fragment#"$host_root"}"
    fi
}

detect_package() {
    package_tool=
    [ "$engine" = sing-box ] || return 1
    conflict_paths=$(scan_external_paths) || return 1
    if command -v dpkg >/dev/null && command -v dpkg-query >/dev/null &&
        [ "$(dpkg-query -W -f='${db:Status-Status}' sing-box 2>/dev/null)" = installed ] &&
        files=$(dpkg-query -L sing-box 2>/dev/null) && package_match "$files"; then
        package_tool=dpkg
    elif command -v apk >/dev/null && apk info -e sing-box >/dev/null 2>&1 &&
        files=$(apk info -L sing-box 2>/dev/null) && package_match "$files"; then
        package_tool=apk
    elif command -v rpm >/dev/null && rpm -q sing-box >/dev/null 2>&1 &&
        files=$(rpm -ql sing-box 2>/dev/null) && package_match "$files"; then
        package_tool=rpm
    else
        return 1
    fi
}

uninstall_external() {
    if ! detect_package; then
        say '没有确认来源的第三方 sing-box 软件包。请根据排查结果，使用原安装方式处理。'
        return 1
    fi
    confirmed_tool=$package_tool
    say "将通过 $confirmed_tool 卸载第三方软件包 sing-box。此操作可能停止该实例并断开连接。"
    say '输入 uninstall sing-box 确认，按回车取消。'
    if ! IFS= read -r answer || [ "$answer" != 'uninstall sing-box' ]; then
        say '已取消卸载。'
        return 0
    fi
    detect_package && [ "$package_tool" = "$confirmed_tool" ] || {
        say '软件包或冲突路径发生变化，未执行卸载。'
        return 1
    }
    case "$package_tool" in
        dpkg) dpkg --remove sing-box ;;
        apk) apk --interactive del sing-box ;;
        rpm) rpm -e sing-box ;;
    esac || { say '软件包管理器未完成卸载，请查看上面的输出。'; return 1; }
    diagnose
}

diagnose() {
    record_ok=true
    if ! read_record; then
        record_ok=false
        say "无法读取可信的托管记录。请核对 $directory/state.json。"
    fi
    external=$(scan_external_paths)
    proc_known=true
    if processes=$(scan_external_processes); then
        if [ -n "$processes" ]; then external=$(printf '%s\n%s' "$external" "$processes"); fi
    else
        proc_known=false
        say '无法读取 /proc，进程排查结果未知。'
    fi
    if [ -n "$external" ]; then
        say '发现同名二进制、服务或进程：'
        say "$external"
    fi
    [ "$record_ok" = true ] || return 1
    mismatch=false
    if [ -n "$panel_id" ] && [ -n "$local_id" ] && [ "$panel_id" != "$local_id" ]; then
        mismatch=true
        say "本机引擎 ID $local_id 与 Panel 记录 $panel_id 不一致。"
    fi
    if [ "$installed" != true ]; then
        if { [ -n "$unit" ] && exists "$unit"; } || exists "$directory/$engine"; then
            say "本机没有有效安装记录，但有托管路径残留。请核对 $directory。"
        elif [ "$mismatch" = true ]; then
            say '本机保留了已卸载引擎的旧记录，阻止面板用新 ID 重新安装。'
        elif [ -z "$external" ] && [ "$proc_known" = true ]; then
            say '未发现本机托管安装或同名实例。请回到 Panel 核对引擎。'
            return 0
        fi
        return 1
    fi
    if ! unit_matches; then
        if [ "$engine" = sing-box ] && [ -n "$unit" ] && [ -f "$unit" ] && trusted "$unit" unit &&
            grep -q '^# Managed exclusively by Viorka Agent$' "$unit" && grep -q 'run -c ' "$unit"; then
            say "服务 $unit 使用旧版 sing-box 单文件配置。请从原部署备份后安排迁移。"
        else
            say "本机有托管记录，但服务定义缺失、权限异常或与 Viorka 模板不符。请核对 ${unit:-服务管理器}。"
        fi
        return 1
    fi
    if [ "$manager" = systemd ]; then
        if ! systemd_state; then
            say 'systemd 服务来源、覆写或加载状态异常。请核对托管服务定义。'
            return 1
        elif [ "$reload" = yes ]; then
            say 'systemd 尚未加载最新定义，可选择刷新托管服务。'
            return 1
        fi
    fi
    if [ "$mismatch" = true ]; then
        say '请使用 Panel 的「恢复托管引擎」，核对预览中的原引擎 ID 后确认。'
        return 1
    fi
    [ -z "$external" ] && [ "$proc_known" = true ] || return 1
    say '本机托管记录与服务定义已通过排查。请回到 Panel 核对引擎。'
}

usage() { say '用法：sudo sh ./viorka-engine-ownership.sh {sing-box|xray|realm} [--panel-id=引擎ID]'; }

main() {
    case "${1:-}" in
        --help|-h) usage; return 0 ;;
        sing-box|xray|realm) engine=$1; shift ;;
        *) usage >&2; return 2 ;;
    esac
    panel_id=
    case "${1:-}" in --panel-id=*) panel_id=${1#*=}; valid_id "$panel_id" || { usage >&2; return 2; }; shift ;; esac
    [ "$#" -eq 0 ] || { usage >&2; return 2; }
    if [ "$(uname -s)" != Linux ] || [ "$(id -u)" != 0 ]; then
        say '请在受影响的 Linux 节点上使用 root 执行。' >&2
        return 2
    fi
    setup
    diagnostic_status=0
    diagnose || diagnostic_status=$?
    [ -t 0 ] && [ -t 1 ] || return "$diagnostic_status"
    say ''
    say '1) 结束排查'
    if [ "$manager" = systemd ] && [ "$installed" = true ] && unit_matches &&
        systemd_state && [ "$reload" = yes ]; then
        say '2) 刷新 Viorka 托管服务定义'
    fi
    if [ "$engine" = sing-box ]; then
        if detect_package; then
            say '3) 卸载冲突的第三方 sing-box 软件包'
        elif [ -n "$external" ]; then
            say '无法确认同名实例由同一个软件包管理。请按原安装方式处理。'
        fi
    fi
    if retired_engine_ready; then
        if prepare_backup_agent; then
            say '4) 备份并清理已卸载记录'
        else
            say '无法核实 Agent 服务或正在运行的 Agent 所持有的状态锁。请保持 Agent 运行后重试。'
        fi
    elif [ "${mismatch:-false}" = true ] && [ "$installed" = false ]; then
        say '无法确认旧引擎的服务、文件和进程已全部退出，暂不能移动托管目录。'
    fi
    printf '选择操作 [1]：'
    IFS= read -r choice || return "$diagnostic_status"
    case "$choice" in
        ''|1) return "$diagnostic_status" ;;
        2) reload_managed ;;
        3) uninstall_external ;;
        4) backup_retired_engine ;;
        *) say '无效选项。'; return 2 ;;
    esac
}

main "$@"
