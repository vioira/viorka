#!/usr/bin/python3
"""Local supervisor substitute for the disposable dual-repository test only."""

import os
import shlex
import signal
import socket
import subprocess
import sys
import time
from pathlib import Path

STATE = Path("/run/viorka-test-supervisor")
UNIT = Path("/etc/systemd/system/viorka-engine-sing-box.service")
PID = STATE / "pid"
ROOT = Path("/var/lib/viorka-engines/sing-box")


def current_pid():
    try:
        pid = int(PID.read_text())
        status = Path(f"/proc/{pid}/stat").read_text().rsplit(")", 1)[1].split()[0]
        if pid > 1 and status not in {"Z", "X"}:
            return pid
    except (FileNotFoundError, ValueError):
        pass
    return None


def stop():
    pid = current_pid()
    if pid is not None:
        os.kill(pid, signal.SIGTERM)
        deadline = time.monotonic() + 4
        while current_pid() is not None and time.monotonic() < deadline:
            time.sleep(0.03)
        if current_pid() is not None:
            os.kill(pid, signal.SIGKILL)
    PID.unlink(missing_ok=True)


def start():
    if current_pid() is not None:
        return 0
    command = next(shlex.split(line.partition("=")[2]) for line in UNIT.read_text().splitlines()
                   if line.startswith("ExecStart="))
    allowed = [[str(ROOT / "restore-users"), "singbox-start"],
               [str(ROOT / "sing-box"), "run", "-C", str(ROOT / "conf.d")]]
    if command not in allowed:
        raise RuntimeError("unexpected test unit command")
    child = subprocess.Popen(command, stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL,
                             stderr=subprocess.DEVNULL, start_new_session=True)
    PID.write_text(str(child.pid))
    time.sleep(0.15)
    return 0 if current_pid() == child.pid else 1


def main():
    if not (STATE / "isolated").is_file() or {name for _, name in socket.if_nameindex()} != {"lo"}:
        raise RuntimeError("the fake supervisor is only allowed in the isolated test")
    command = sys.argv[1]
    if command == "daemon-reload":
        return 0
    if command == "show":
        active = "active" if current_pid() else "inactive"
        print(f"ActiveState={active}\nFragmentPath={UNIT}\nDropInPaths=\nNeedDaemonReload=no")
        return 0
    if sys.argv[2:] != [UNIT.name]:
        return 1
    if command == "is-active":
        return 0 if current_pid() else 3
    if command in {"enable", "disable"}:
        return 0
    if command == "start":
        return start()
    if command in {"restart", "stop"}:
        stop()
        if command == "stop":
            return 0
        with (STATE / "restarts").open("a") as history:
            history.write("restart\n")
        fault = STATE / "fail-next-restart"
        if fault.exists():
            fault.unlink()
            return 1
        fault = STATE / "lose-next-restart-result"
        if fault.exists():
            fault.unlink()
            start()
            return 1
        return start()
    return 1


if __name__ == "__main__":
    sys.exit(main())
