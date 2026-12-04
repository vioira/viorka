#!/usr/bin/env python3
"""Test the shell script against temporary node files and simulated system tools."""

import errno
import fcntl
import json
import os
from pathlib import Path
import pty
import select
import shlex
import shutil
import subprocess
import sys
import tempfile
import time
import unittest


SCRIPT = Path(__file__).resolve().parents[1] / "web/public/viorka-engine-ownership.sh"
FAKE_TOOL = r"""
import fcntl
import json
import os
from pathlib import Path
import sys

host = Path(os.environ["TEST_NODE"])
name = Path(sys.argv[0]).name
args = sys.argv[1:]
with (host / "calls").open("a") as log:
    log.write(json.dumps([name, *args]) + "\n")

if name == "stat":
    path = Path(args[-1])
    if path.parts[-3:] == ("self", "fd", "9"):
        mode = os.fstat(9)
    else:
        mode = (os.stat if "-L" in args else os.lstat)(args[-1])
    out = args[args.index("-c") + 1]
    for field, value in (("%u", mode.st_uid), ("%a", oct(mode.st_mode & 0o7777)[2:]),
                         ("%h", mode.st_nlink), ("%s", mode.st_size), ("%d", mode.st_dev),
                         ("%i", mode.st_ino)):
        out = out.replace(field, str(value))
    print(out)
elif name == "systemctl":
    definitions = host / "etc/systemd/system"
    vendor = host / "usr/lib/systemd/system"
    if "UnitPath" in args:
        print(f"{definitions} {vendor}")
    elif args[0] == "show":
        if "viorka-agent.service" in args:
            record = "agent-supervisor"
        elif any(arg.startswith("viorka-engine-") for arg in args):
            record = "supervisor"
        else:
            record = "vendor-supervisor"
        text = (host / record).read_text()
        props = dict(line.split("=", 1) for line in text.splitlines())
        fields = [args[index + 1] for index, arg in enumerate(args[:-1]) if arg == "-p"]
        if not fields:
            print(text, end="")
        for field in fields:
            if field in props:
                print(props[field] if "--value" in args else f"{field}={props[field]}")
    elif args == ["daemon-reload"]:
        if not (host / "reload-still-stale").exists():
            props = host / "supervisor"
            props.write_text(props.read_text().replace("NeedDaemonReload=yes", "NeedDaemonReload=no"))
    elif args in (["start", "viorka-agent.service"], ["stop", "viorka-agent.service"]):
        if args[0] == "start":
            if (host / "agent-restart-fails").exists():
                sys.exit(1)
            with (host / "root/.viorka-agent/state/agent.lock").open() as lock:
                fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        props = host / "agent-supervisor"
        next_state = "active" if args[0] == "start" else "inactive"
        previous_state = "inactive" if next_state == "active" else "active"
        props.write_text(props.read_text().replace(f"ActiveState={previous_state}\n", f"ActiveState={next_state}\n"))
    elif args[0] in ("is-active", "is-failed") and "viorka-agent.service" in args:
        props = (host / "agent-supervisor").read_text().splitlines()
        state = next(line.split("=", 1)[1] for line in props if line.startswith("ActiveState="))
        if "--quiet" not in args:
            print(state)
        sys.exit(0 if args[0] == f"is-{state}" else 3)
    else:
        sys.exit("unexpected systemctl command")
elif name == "timeout":
    while args[0] != "systemctl":
        args.pop(0)
    os.execvp(args[0], args)
elif name == "flock":
    configured_lock = host / "fixture-agent-lock"
    lock_path = configured_lock if configured_lock.exists() else host / "root/.viorka-agent/state/agent.lock"
    if args != ["-n", "9"] or not os.path.samestat(os.fstat(9), lock_path.stat()):
        sys.exit("unexpected Agent lock")
    if (host / "agent-lock-occupied").exists():
        sys.exit(1)
    fcntl.flock(9, fcntl.LOCK_EX | fcntl.LOCK_NB)
    if (host / "replace-retired-record-during-lock").exists():
        state = host / "var/lib/viorka-engines/sing-box/state.json"
        state.write_text(state.read_text().replace("original-engine-id", "unexpected-engine-id"))
elif name == "mv":
    source, destination = map(Path, args[-2:])
    source.resolve().relative_to(host)
    destination.resolve().relative_to(host)
    if "-T" not in args and destination.is_dir():
        destination /= source.name
    source.rename(destination)
elif name == "dpkg-query":
    if not (host / "package-installed").exists() or args[-1] != "sing-box":
        sys.exit(1)
    if args[0] == "-W":
        print("installed")
    elif args[0] == "-L":
        print("/usr/bin/sing-box\n/usr/lib/systemd/system/sing-box.service")
    else:
        sys.exit("unexpected dpkg-query command")
elif (name == "rpm" and args[0] in ("-q", "-ql")) or (name == "apk" and args[0] == "info"):
    if not (host / "package-installed").exists() or args[-1] != "sing-box":
        sys.exit(1)
    if "-L" in args or "-ql" in args:
        print("/usr/bin/sing-box\n/usr/lib/systemd/system/sing-box.service")
elif name in ("apk", "dpkg", "rpm"):
    expected = {"apk": ["--interactive", "del"], "dpkg": ["--remove"], "rpm": ["-e"]}
    if args != expected[name] + ["sing-box"]:
        sys.exit(f"unexpected {name} removal command")
    if (host / "package-removal-fails").exists():
        sys.exit(1)
    (host / "package-installed").unlink()
    for file in ("usr/bin/sing-box", "usr/lib/systemd/system/sing-box.service"):
        (host / file).unlink(missing_ok=True)
elif name == "uname" and args == ["-s"]:
    print("Linux")
elif name == "id" and args == ["-u"]:
    print("0")
else:
    sys.exit(f"unexpected system tool {name}")
"""


class EngineOwnershipTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name).resolve()
        self.managed = self.root / "var/lib/viorka-engines"
        self.engine = self.managed / "sing-box"
        self.systemd = self.root / "etc/systemd/system"
        self.vendor = self.root / "usr/lib/systemd/system"
        self.proc = self.root / "proc"
        self.bin = self.root / "mock-tools"
        for path in (self.engine, self.systemd, self.vendor, self.proc, self.bin,
                     self.root / "run/systemd/system", self.root / "usr/bin"):
            path.mkdir(parents=True, mode=0o700)
        self.managed.chmod(0o700)
        self.unit = self.systemd / "viorka-engine-sing-box.service"
        self.state = self.engine / "state.json"
        self.log = self.root / "calls"
        self.tool = self.bin / "fixture-tool"
        self.tool.write_text(f"#!{sys.executable}\n" + FAKE_TOOL)
        self.tool.chmod(0o700)
        for name in ("stat", "systemctl", "timeout", "flock", "mv", "dpkg-query", "dpkg", "uname", "id"):
            (self.bin / name).symlink_to(self.tool)
        for name in ("awk", "cat", "cmp", "grep", "mktemp", "readlink", "rmdir", "sed"):
            (self.bin / name).symlink_to(shutil.which(name))
        (self.root / "usr/bin/systemctl").symlink_to(self.tool)
        self.supervisor = self.root / "supervisor"
        self.supervisor.write_text(
            f"LoadState=loaded\nFragmentPath={self.unit}\nDropInPaths=\n"
            f"NeedDaemonReload=yes\nNames={self.unit.name}\n"
        )
        (self.root / "vendor-supervisor").write_text(
            f"LoadState=loaded\nFragmentPath={self.vendor / 'sing-box.service'}\nDropInPaths=\n"
            "NeedDaemonReload=no\nNames=sing-box.service\n"
        )
        source = SCRIPT.read_text().rstrip()
        prelude, _, entry = source.rpartition("\n")
        self.assertEqual(entry, 'main "$@"')
        self.library = self.root / "ownership-functions.sh"
        self.library.write_text(prelude + "\n")

    def call(self, expression, user_input="", panel_id="original-engine-id", tty=False,
             prompt_actions=()):
        setup = f"""
. {shlex.quote(str(self.library))}
host_root={shlex.quote(str(self.root))}
owner_uid={os.getuid()}
PATH={shlex.quote(str(self.bin))}
export PATH
engine=sing-box
panel_id={shlex.quote(panel_id)}
setup
"""
        command = ["/bin/sh", "-c", setup + expression]
        env = {"TEST_NODE": str(self.root), "PATH": "/usr/bin:/bin", "LANG": "C"}
        if tty:
            result = self.call_with_terminal(command, env, user_input, prompt_actions)
        else:
            result = subprocess.run(
                command, input=user_input, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                text=True, env=env, timeout=15,
            )
        self.assertNotIn("fixture-private-password", result.stdout)
        return result

    def call_with_terminal(self, command, env, user_input, prompt_actions):
        leader, follower = pty.openpty()
        try:
            child = subprocess.Popen(command, stdin=follower, stdout=follower, stderr=follower, env=env)
        finally:
            os.close(follower)
        try:
            os.write(leader, user_input.encode())
            output = bytearray()
            prompt_actions = iter(prompt_actions)
            pending = next(prompt_actions, None)
            prompt_offset = 0
            deadline = time.monotonic() + 15
            while select.select([leader], [], [], max(0, deadline - time.monotonic()))[0]:
                try:
                    data = os.read(leader, 4096)
                except OSError as error:
                    if error.errno != errno.EIO:
                        raise
                    break
                if not data:
                    break
                output.extend(data)
                while pending is not None:
                    marker, act = pending
                    marker = marker.encode()
                    found = output.find(marker, prompt_offset)
                    if found == -1:
                        break
                    prompt_offset = found + len(marker)
                    reply = act()
                    os.write(leader, b"\n" if reply is None else reply)
                    pending = next(prompt_actions, None)
            return subprocess.CompletedProcess(command, child.wait(1), output.decode(), None)
        finally:
            os.close(leader)
            if child.poll() is None:
                child.kill()
                child.wait()

    def calls(self, name):
        calls = (json.loads(line) for line in self.log.read_text().splitlines()) if self.log.exists() else ()
        return [args for tool, *args in calls if tool == name]

    def write_state(self, installed=True):
        self.state.write_text(json.dumps({
            "engine_id": "original-engine-id",
            "installed": installed,
            "command": {
                "name": "sing-box", "engine_id": "nested-id", "installed": not installed,
                "services": [{"password": "fixture-private-password"}],
            },
        }))
        self.state.chmod(0o600)

    def write_unit(self):
        directory = self.engine
        self.unit.write_text(
            "# Managed exclusively by Viorka Agent\n[Unit]\nDescription=Viorka managed sing-box\n"
            "After=network-online.target\nWants=network-online.target\n"
            "StartLimitIntervalSec=120\nStartLimitBurst=3\n[Service]\nType=simple\n"
            f"ExecStart={directory}/sing-box run -C {directory}/conf.d\n"
            "Restart=on-failure\nRestartSec=10\nTimeoutStopSec=15\nUMask=0077\nNoNewPrivileges=true\n"
            "LimitNOFILE=65536\nStandardOutput=null\nStandardError=null\n"
            "[Install]\nWantedBy=multi-user.target\n"
        )
        self.unit.chmod(0o644)

    def install_fixture_package(self):
        (self.root / "package-installed").touch()
        (self.root / "usr/bin/sing-box").touch()
        (self.vendor / "sing-box.service").touch()

    def write_retired_engine(self, *, agent_active=True):
        self.write_state(installed=False)
        (self.engine / "shared-users.json").write_text('{"engine_id":"original-engine-id"}')
        generation = self.engine / ".conf-old"
        generation.mkdir(mode=0o700)
        (generation / "old-config.json").write_text('{"password":"fixture-private-password"}')
        (self.engine / "conf.d").symlink_to(generation.name, target_is_directory=True)
        self.supervisor.write_text(
            f"LoadState=not-found\nActiveState=inactive\nSubState=dead\nFragmentPath=\nDropInPaths=\n"
            f"NeedDaemonReload=no\nNames={self.unit.name}\nUnitFileState=\nMainPID=0\nControlPID=0\n"
        )
        agent = self.root / "root/.viorka-agent"
        state_dir = agent / "state"
        state_dir.mkdir(parents=True, mode=0o700)
        agent.chmod(0o700)
        (self.root / "root").chmod(0o700)
        lock = state_dir / "agent.lock"
        lock.touch(mode=0o600)
        (state_dir / "engine-tasks.json").write_text('{"tasks":[]}')
        (agent / "agent.json").write_text('{"state_dir":"/root/.viorka-agent/state"}')
        (agent / "agent.json").chmod(0o600)
        (agent / "viorka-agent").touch(mode=0o700)
        service = self.systemd / "viorka-agent.service"
        service.write_text(
            "[Unit]\nDescription=Viorka Agent\nAfter=network-online.target\nWants=network-online.target\n"
            "StartLimitIntervalSec=60\nStartLimitBurst=5\n\n"
            "[Service]\nType=exec\nWorkingDirectory=/root/.viorka-agent\n"
            "ExecStartPre=/root/.viorka-agent/viorka-agent config-check --config /root/.viorka-agent/agent.json\n"
            "ExecStart=/root/.viorka-agent/viorka-agent run --config /root/.viorka-agent/agent.json\n"
            "Restart=on-failure\nRestartSec=5\nTimeoutStartSec=30\nTimeoutStopSec=20\nUMask=0077\n"
            "StandardOutput=journal\nStandardError=journal\n\n[Install]\nWantedBy=multi-user.target\n"
        )
        service.chmod(0o644)
        executable = '/root/.viorka-agent/viorka-agent'
        config = '/root/.viorka-agent/agent.json'
        self.agent_supervisor = self.root / "agent-supervisor"
        self.agent_supervisor.write_text(
            f"LoadState=loaded\nActiveState={'active' if agent_active else 'inactive'}\n"
            f"SubState={'running' if agent_active else 'dead'}\nFragmentPath={service}\nDropInPaths=\n"
            "NeedDaemonReload=no\nNames=viorka-agent.service\nUnitFileState=enabled\n"
            f"ExecStart={{ path={executable} ; argv[]={executable} run --config {config} ; ignore_errors=no }}\n"
            f"ExecStartPre={{ path={executable} ; argv[]={executable} config-check --config {config} ; ignore_errors=no }}\n"
            "PartOf=\nConsistsOf=\nBoundBy=\nPropagatesStopTo=\nStopPropagatedFrom=\nRequires=\nRequiredBy=\n"
        )
        return state_dir

    def write_foreground_agent(self, *, pid=160574, trusted_lock=True):
        self.write_retired_engine()
        (self.systemd / "viorka-agent.service").unlink()
        self.agent_supervisor.write_text(
            "LoadState=not-found\nActiveState=inactive\nMainPID=0\nFragmentPath=\n"
        )
        workspace = self.root / "root/.viorka-agent-test"
        node = workspace / "node-example"
        state = node / "state"
        state.mkdir(parents=True, exist_ok=True, mode=0o700)
        for directory in (workspace, node, state):
            directory.chmod(0o700)
        executable = workspace / "viorka-agent"
        executable.touch(mode=0o700)
        lock_path = state / "agent.lock"
        lock_path.touch(mode=0o600)
        ledger = state / "engine-tasks.json"
        ledger.write_text('{"tasks":[]}')
        (self.root / "fixture-agent-lock").symlink_to(lock_path)

        process = self.proc / str(pid)
        (process / "fd").mkdir(parents=True, mode=0o700)
        (process / "fdinfo").mkdir(mode=0o700)
        (process / "comm").write_text("viorka-agent\n")
        (process / "exe").symlink_to(executable)
        (process / "fd/9").symlink_to(lock_path)
        (process / "fd/1").symlink_to("/dev/pts/0")
        lock = lock_path.open("rb")
        self.addCleanup(lock.close)
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        descriptor = f"pos:\t0\nflags:\t02100002\nino:\t{lock_path.stat().st_ino}\n"
        if trusted_lock:
            descriptor += f"lock:\t1: FLOCK  ADVISORY  WRITE {pid} 08:01:{lock_path.stat().st_ino} 0 EOF\n"
        (process / "fdinfo/9").write_text(descriptor)
        return process, lock, lock_path

    def retired_menu(self, user_input, *, panel_id="replacement-engine-id", tty=True, prompt_actions=()):
        return self.call(f"main sing-box --panel-id={shlex.quote(panel_id)}", user_input=user_input,
                         tty=tty, prompt_actions=prompt_actions)

    def agent_changes(self):
        return [args for args in self.calls("systemctl") if args[0] in ("start", "stop", "restart")]

    def retired_backups(self):
        return list(self.managed.glob(".retired-*"))

    def test_diagnosis_lists_third_party_without_modifying_it(self):
        self.install_fixture_package()
        process = self.proc / "145"
        process.mkdir()
        (process / "comm").write_text("sing-box\n")
        (process / "exe").symlink_to("/usr/bin/sing-box")

        result = self.call("diagnose")

        self.assertIn("/usr/bin/sing-box", result.stdout)
        self.assertIn("145", result.stdout)
        self.assertFalse(self.calls("dpkg"))
        self.assertTrue((self.root / "usr/bin/sing-box").is_file())

    def test_package_uninstall_requires_exact_confirmation(self):
        self.install_fixture_package()
        self.write_state()
        self.write_unit()
        self.supervisor.write_text(self.supervisor.read_text().replace("NeedDaemonReload=yes", "NeedDaemonReload=no"))
        preserved = self.state.read_bytes(), self.unit.read_bytes()
        for response in ("", "yes\n", "uninstall xray\n"):
            with self.subTest(response=response):
                self.call("uninstall_external", user_input=response)
        self.assertFalse(self.calls("dpkg"))
        self.assertTrue((self.root / "package-installed").exists())

        result = self.call("main sing-box", user_input="3\nuninstall sing-box\n", tty=True)

        self.assertEqual(result.returncode, 0, result.stdout)
        self.assertEqual(self.calls("dpkg"), [["--remove", "sing-box"]])
        self.assertFalse((self.root / "package-installed").exists())
        self.assertEqual((self.state.read_bytes(), self.unit.read_bytes()), preserved)

    def test_piped_input_cannot_select_uninstall(self):
        self.install_fixture_package()

        result = self.call("main sing-box", user_input="3\nuninstall sing-box\n")

        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertNotIn("选择操作", result.stdout)
        self.assertFalse(self.calls("dpkg"))

    def test_custom_instance_does_not_enable_package_removal(self):
        binary = self.root / "usr/bin/sing-box"
        binary.touch()

        result = self.call("uninstall_external", user_input="uninstall sing-box\n")

        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertFalse(self.calls("dpkg"))
        self.assertTrue(binary.exists())

    def test_package_manager_failure_is_not_reported_as_success(self):
        self.install_fixture_package()
        (self.root / "package-removal-fails").touch()

        result = self.call("uninstall_external", user_input="uninstall sing-box\n")

        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertEqual(self.calls("dpkg"), [["--remove", "sing-box"]])
        self.assertTrue((self.root / "package-installed").exists())

    def test_unrelated_conflict_blocks_package_removal(self):
        self.install_fixture_package()
        custom_unit = self.systemd / "sing-box@.service"
        custom_unit.touch()

        result = self.call("uninstall_external", user_input="uninstall sing-box\n")

        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertFalse(self.calls("dpkg"))
        self.assertTrue(custom_unit.is_file())

    def test_package_removal_accepts_usr_merge_aliases(self):
        self.install_fixture_package()
        (self.root / "bin").symlink_to("usr/bin")
        (self.root / "lib").symlink_to("usr/lib")

        result = self.call("uninstall_external", user_input="uninstall sing-box\n")

        self.assertEqual(result.returncode, 0, result.stdout)
        self.assertEqual(self.calls("dpkg"), [["--remove", "sing-box"]])

    def test_package_removal_supports_rpm_and_apk(self):
        for tool, operation in (("rpm", ["-e"]), ("apk", ["--interactive", "del"])):
            with self.subTest(tool=tool):
                self.install_fixture_package()
                (self.bin / "dpkg").unlink(missing_ok=True)
                (self.bin / tool).symlink_to(self.tool)

                result = self.call("uninstall_external", user_input="uninstall sing-box\n")

                self.assertEqual(result.returncode, 0, result.stdout)
                self.assertEqual(self.calls(tool)[-1], operation + ["sing-box"])
                self.assertFalse((self.root / "package-installed").exists())
                (self.bin / tool).unlink()

    def test_package_removal_rejects_a_loaded_systemd_override(self):
        self.install_fixture_package()
        supervisor = self.root / "vendor-supervisor"
        supervisor.write_text(supervisor.read_text().replace("DropInPaths=\n", "DropInPaths=/etc/custom.conf\n"))

        result = self.call("uninstall_external", user_input="uninstall sing-box\n")

        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertFalse(self.calls("dpkg"))

    def test_package_removal_rejects_a_path_resolving_into_viorka(self):
        self.install_fixture_package()
        binary = self.root / "usr/bin/sing-box"
        managed_binary = self.engine / "sing-box"
        managed_binary.touch()
        binary.unlink()
        binary.symlink_to(managed_binary)

        result = self.call("uninstall_external", user_input="uninstall sing-box\n")

        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertFalse(self.calls("dpkg"))
        self.assertTrue(managed_binary.is_file())

    def test_managed_id_mismatch_points_to_recovery_without_writing_state(self):
        self.write_state()
        self.write_unit()
        self.supervisor.write_text(self.supervisor.read_text().replace("NeedDaemonReload=yes", "NeedDaemonReload=no"))
        original = self.state.read_bytes(), self.unit.read_bytes()

        result = self.call("diagnose", panel_id="replacement-engine-id")

        self.assertIn("original-engine-id", result.stdout)
        self.assertIn("恢复托管引擎", result.stdout)
        self.assertEqual((self.state.read_bytes(), self.unit.read_bytes()), original)
        self.assertNotIn(["daemon-reload"], self.calls("systemctl"))

    def test_managed_reload_skips_service_start_and_rechecks(self):
        self.write_state()
        self.write_unit()

        result = self.call("reload_managed")

        self.assertEqual(result.returncode, 0, result.stdout)
        calls = self.calls("systemctl")
        self.assertEqual(calls.count(["daemon-reload"]), 1)
        self.assertTrue(all(args[0] in ("show", "daemon-reload") for args in calls))
        self.assertEqual(calls[-1][0], "show")
        self.assertIn("NeedDaemonReload=no", self.supervisor.read_text())

    def test_disk_override_prevents_managed_reload(self):
        self.write_state()
        self.write_unit()
        override = self.vendor / "viorka-engine-.service.d"
        override.mkdir()
        (override / "override.conf").write_text("[Service]\n")

        result = self.call("reload_managed")

        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertNotIn(["daemon-reload"], self.calls("systemctl"))

    def test_failed_postcondition_does_not_report_managed_reload_success(self):
        self.write_state()
        self.write_unit()
        (self.root / "reload-still-stale").touch()

        result = self.call("reload_managed")

        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertIn(["daemon-reload"], self.calls("systemctl"))

    def test_retired_menu_offers_backup_instead_of_reload(self):
        self.write_retired_engine()

        result = self.retired_menu("1\n")

        self.assertIn("4) 备份并清理已卸载记录", result.stdout)
        self.assertNotIn("2) 刷新 Viorka 托管服务定义", result.stdout)
        self.assertFalse(self.agent_changes())
        self.assertFalse(self.retired_backups())

    def test_retired_confirmation_preserves_entire_directory_and_restores_agent(self):
        agent_state = self.write_retired_engine()
        original_inode = self.engine.stat().st_ino
        old_state = self.state.read_bytes()
        preserved = (agent_state / "engine-tasks.json").read_bytes()
        other = self.managed / "xray"
        other.mkdir(mode=0o700)
        (other / "state.json").write_text('{"installed":true}')

        result = self.retired_menu("4\nbackup sing-box\n")

        self.assertEqual(result.returncode, 0, result.stdout)
        self.assertEqual(self.agent_changes(), [["stop", "viorka-agent.service"], ["start", "viorka-agent.service"]])
        self.assertTrue(self.calls("flock"))
        self.assertFalse(self.engine.exists())
        backup, = self.retired_backups()
        self.assertEqual(backup.stat().st_mode & 0o077, 0)
        self.assertEqual((backup / "sing-box").stat().st_ino, original_inode)
        self.assertEqual((backup / "sing-box/state.json").read_bytes(), old_state)
        self.assertTrue((backup / "sing-box/conf.d").is_symlink())
        self.assertTrue((backup / "sing-box/conf.d/old-config.json").is_file())
        self.assertTrue((backup / "sing-box/shared-users.json").is_file())
        self.assertEqual((agent_state / "engine-tasks.json").read_bytes(), preserved)
        self.assertTrue((other / "state.json").is_file())
        self.assertIn("核对引擎", result.stdout)
        self.assertIn("安装引擎", result.stdout)
        checked = self.call("diagnose", panel_id="replacement-engine-id")
        self.assertEqual(checked.returncode, 0, checked.stdout)
        self.assertIn("未发现本机托管安装", checked.stdout)

    def test_retired_requires_interactive_exact_confirmation(self):
        self.write_retired_engine()

        for tty, answer in ((True, "backup xray"), (False, "backup sing-box")):
            with self.subTest(tty=tty):
                self.retired_menu(f"4\n{answer}\n", tty=tty)
                self.assertFalse(self.agent_changes())
                self.assertFalse(self.retired_backups())
                self.assertTrue(self.state.is_file())

    def test_retired_preserves_inactive_agent_state(self):
        self.write_retired_engine(agent_active=False)

        result = self.retired_menu("4\nbackup sing-box\n")

        self.assertEqual(result.returncode, 0, result.stdout)
        self.assertFalse(self.agent_changes())
        self.assertTrue(self.retired_backups())

    def test_retired_cannot_be_selected_when_engine_id_matches(self):
        self.write_retired_engine()

        result = self.retired_menu("4\nbackup sing-box\n", panel_id="original-engine-id")

        self.assertNotIn("4) 备份并清理已卸载记录", result.stdout)
        self.assertFalse(self.agent_changes())
        self.assertFalse(self.retired_backups())

    def test_retired_cannot_be_selected_when_service_or_process_remains(self):
        self.write_retired_engine()
        process = self.proc / "145"
        process.mkdir()
        comm = process / "comm"
        openrc = self.root / "etc/init.d"
        openrc.mkdir()
        leftovers = (self.unit, self.engine / "sing-box", comm, self.vendor / "sing-box.service",
                     openrc / "viorka-engine-sing-box")
        for leftover in leftovers:
            with self.subTest(leftover=leftover):
                leftover.write_text("sing-box\n")

                result = self.retired_menu("4\nbackup sing-box\n")

                self.assertNotIn("4) 备份并清理已卸载记录", result.stdout)
                self.assertFalse(self.agent_changes())
                self.assertFalse(self.retired_backups())
                self.assertTrue(self.state.is_file())
                leftover.unlink()
        self.supervisor.write_text(self.supervisor.read_text().replace("LoadState=not-found", "LoadState=masked"))
        result = self.retired_menu("4\nbackup sing-box\n")
        self.assertNotIn("4) 备份并清理已卸载记录", result.stdout)
        self.assertFalse(self.agent_changes())
        self.assertFalse(self.retired_backups())

    def test_retired_refuses_agent_override(self):
        self.write_retired_engine()
        self.agent_supervisor.write_text(
            self.agent_supervisor.read_text().replace("DropInPaths=\n", "DropInPaths=/etc/custom.conf\n")
        )

        result = self.retired_menu("4\nbackup sing-box\n")

        self.assertNotIn("4) 备份并清理已卸载记录", result.stdout)
        self.assertFalse(self.agent_changes())
        self.assertFalse(self.retired_backups())

    def test_retired_rechecks_state_under_agent_lock(self):
        self.write_retired_engine()
        (self.root / "replace-retired-record-during-lock").touch()

        result = self.retired_menu("4\nbackup sing-box\n")

        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertTrue(self.calls("flock"))
        self.assertEqual(self.agent_changes(), [["stop", "viorka-agent.service"], ["start", "viorka-agent.service"]])
        self.assertFalse(self.retired_backups())
        self.assertEqual(json.loads(self.state.read_text())["engine_id"], "unexpected-engine-id")

    def test_retired_does_not_move_busy_agent_state(self):
        self.write_retired_engine()
        (self.root / "agent-lock-occupied").touch()

        result = self.retired_menu("4\nbackup sing-box\n")

        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertTrue(self.calls("flock"))
        self.assertEqual(self.agent_changes(), [["stop", "viorka-agent.service"], ["start", "viorka-agent.service"]])
        self.assertFalse(self.retired_backups())
        self.assertTrue(self.state.is_file())

    def test_retired_failed_restart_preserves_backup_and_reports_failure(self):
        self.write_retired_engine()
        (self.root / "agent-restart-fails").touch()

        result = self.retired_menu("4\nbackup sing-box\n")

        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertEqual(self.agent_changes(), [["stop", "viorka-agent.service"], ["start", "viorka-agent.service"]])
        self.assertFalse(self.engine.exists())
        backup, = self.retired_backups()
        self.assertTrue((backup / "sing-box/state.json").is_file())
        self.assertIn("systemctl start viorka-agent", result.stdout)

    def test_foreground_agent_resumes_backup_after_manual_stop(self):
        process, lock, lock_path = self.write_foreground_agent()
        original_inode = self.engine.stat().st_ino
        ledger = lock_path.with_name("engine-tasks.json").read_bytes()

        def stop_agent():
            self.assertTrue(self.state.is_file())
            self.assertFalse(self.retired_backups())
            shutil.rmtree(process)
            lock.close()

        result = self.retired_menu(
            "4\nbackup sing-box\n", prompt_actions=(("回到此处按回车", stop_agent),),
        )

        self.assertEqual(result.returncode, 0, result.stdout)
        self.assertIn("4) 备份并清理已卸载记录", result.stdout)
        self.assertIn("/dev/pts/0", result.stdout)
        self.assertIn("按原", result.stdout)
        self.assertTrue(self.calls("flock"))
        self.assertFalse(self.agent_changes())
        self.assertFalse(self.engine.exists())
        backup, = self.retired_backups()
        self.assertEqual((backup / "sing-box").stat().st_ino, original_inode)
        self.assertEqual(lock_path.with_name("engine-tasks.json").read_bytes(), ledger)

    def test_foreground_agent_waits_until_running_process_exits(self):
        process, lock, _ = self.write_foreground_agent()

        def stop_after_first_retry():
            self.assertTrue(self.state.is_file())
            self.assertFalse(self.retired_backups())
            self.assertFalse(self.calls("mv"))
            shutil.rmtree(process)
            lock.close()

        result = self.retired_menu(
            "4\nbackup sing-box\n",
            prompt_actions=(("回到此处按回车", lambda: None),
                            ("回到此处按回车", stop_after_first_retry)),
        )

        self.assertEqual(result.returncode, 0, result.stdout)
        self.assertFalse(self.agent_changes())
        self.assertEqual(len(self.calls("mv")), 1)

    def test_foreground_agent_rejects_unverified_fdinfo(self):
        self.write_foreground_agent(trusted_lock=False)

        result = self.retired_menu("4\nbackup sing-box\n")

        self.assertNotIn("4) 备份并清理已卸载记录", result.stdout)
        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertFalse(self.agent_changes())
        self.assertFalse(self.calls("mv"))

    def test_foreground_agent_refuses_two_running_agents(self):
        process, _, lock_path = self.write_foreground_agent()
        other = self.proc / "160575"
        shutil.copytree(process, other, symlinks=True)
        other_state = lock_path.parent.parent.parent / "node-other/state"
        other_state.mkdir(parents=True, mode=0o700)
        other_state.parent.chmod(0o700)
        other_lock = other_state / "agent.lock"
        other_lock.touch(mode=0o600)
        with other_lock.open("rb") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            (other / "fd/9").unlink()
            (other / "fd/9").symlink_to(other_lock)
            (other / "fdinfo/9").write_text(
                f"lock:\t1: FLOCK  ADVISORY  WRITE 160575 08:01:{other_lock.stat().st_ino} 0 EOF\n"
            )
            result = self.retired_menu("4\nbackup sing-box\n")

        self.assertNotIn("4) 备份并清理已卸载记录", result.stdout)
        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertFalse(self.agent_changes())
        self.assertFalse(self.calls("mv"))

    def test_foreground_agent_refuses_replaced_lock(self):
        process, lock, lock_path = self.write_foreground_agent()

        def stop_and_replace_lock():
            shutil.rmtree(process)
            lock.close()
            lock_path.rename(lock_path.with_suffix(".old"))
            lock_path.touch(mode=0o600)

        result = self.retired_menu(
            "4\nbackup sing-box\n", prompt_actions=(("回到此处按回车", stop_and_replace_lock),),
        )

        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertTrue(self.state.is_file())
        self.assertFalse(self.agent_changes())
        self.assertFalse(self.calls("mv"))

    def test_foreground_agent_does_not_backup_after_terminal_eof(self):
        process, lock, _ = self.write_foreground_agent()

        def stop_and_close_input():
            shutil.rmtree(process)
            lock.close()
            return b"\x04"

        result = self.retired_menu(
            "4\nbackup sing-box\n", prompt_actions=(("回到此处按回车", stop_and_close_input),),
        )

        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertTrue(self.state.is_file())
        self.assertFalse(self.agent_changes())
        self.assertFalse(self.calls("mv"))


if __name__ == "__main__":
    unittest.main()
