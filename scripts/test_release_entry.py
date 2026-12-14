#!/usr/bin/env python3
"""Exercise the real Make targets with local Git and recorded build commands."""
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]


class ReleaseEntryTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        root = Path(temp.name)
        self.repo = root / "repo"
        self.repo.mkdir()
        self.trace = root / "trace"
        self.env = {k: v for k, v in os.environ.items() if not k.startswith("GIT_")}
        self.env.update(GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=os.devnull, GIT_ALLOW_PROTOCOL="file",
                        TMPDIR=str(root), TRACE=str(self.trace), PATH=str(root) + os.pathsep + os.environ["PATH"])
        for tool in ("go", "gofmt", "pnpm"):
            path = root / tool
            path.write_text(f'#!/bin/sh\necho "{tool} $*" >> "$TRACE"\n'
                            'test "$MODE" != quick-fail\n')
            path.chmod(0o755)

        (self.repo / "scripts").mkdir()
        for name in ("Makefile", "scripts/release.py"):
            shutil.copyfile(ROOT / name, self.repo / name)
        version = self.repo / "internal/httpapi/router.go"
        version.parent.mkdir(parents=True)
        version.write_text('package version\n\nconst Version = "0.1.0"\n')
        (self.repo / "web").mkdir()
        (self.repo / "web/package.json").write_text('{\n  "version": "0.1.0"\n}\n')
        (self.repo / "api/openapi").mkdir(parents=True)
        (self.repo / "api/openapi/openapi.yaml").write_text("info:\n  version: 0.1.0\n")
        for stage in ("prepare_release_python", "check_release_web"):
            (self.repo / f"scripts/{stage}.sh").write_text(f'echo {stage} >> "$TRACE"\n')
        # Stop at the validation boundary to avoid recursively running this suite.
        (self.repo / "scripts/validate.sh").write_text("""
echo validate >> "$TRACE"
case "$MODE" in
    fail) exit 17 ;;
    interrupt) kill -INT "$PPID" || exit 0 ;;
esac
""")
        self.git("init", "-b", "main")
        self.git("config", "user.name", "Release Test")
        self.git("config", "user.email", "test@example.invalid")
        self.git("add", ".")
        self.git("commit", "-m", "initial")
        self.head = self.git("rev-parse", "HEAD")
        self.git("clone", "--bare", ".", str(root / "remote.git"))
        self.git("remote", "add", "origin", str(root / "remote.git"))

    def git(self, *args):
        return subprocess.run(["git", *args], cwd=self.repo, env=self.env, check=True,
                              capture_output=True, text=True).stdout.strip()

    def run_make(self, target, answers, mode):
        return subprocess.run(["make", target], cwd=self.repo, env=dict(self.env, MODE=mode),
                              input=answers, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                              text=True, timeout=30)

    def exercise(self, target, mode="cancel"):
        result = self.run_make(target, "1\nn\n", mode)
        self.assertEqual(result.returncode == 0, mode == "cancel", result.stdout)
        self.assertEqual("[y/N]" in result.stdout, mode == "cancel", result.stdout)
        self.assertEqual(self.git("status", "--porcelain"), "", result.stdout)
        self.assertEqual(self.git("rev-parse", "HEAD"), self.head)
        self.assertEqual(self.git("tag"), "")
        self.assertEqual(self.git("ls-remote", "--refs", "origin"), f"{self.head}\trefs/heads/main")
        return self.trace.read_text().splitlines()

    def test_release_messages_before_confirmation_and_after_local_push(self):
        for patch, target in enumerate(("release", "release-full"), start=1):
            for prerelease in (True, False):
                version = f"0.1.{patch}" + ("-rc.1" if prerelease else "") + "+build-a"
                with self.subTest(target=target, version=version):
                    result = self.run_make(target, f"4\n{version}\ny\n", "push")
                    self.assertEqual(result.returncode, 0, result.stdout)
                    self.assertIn(f"refs/tags/v{version}", self.git("ls-remote", "--tags", "origin"))
                    before, after = result.stdout.split("[y/N]")
                    self.assertIn("全量检查，通过后先推送 GHCR 版本镜像", before)
                    self.assertIn(f"已推送 v{version}", after)
                    if prerelease:
                        self.assertIn("仅创建预发布草稿，不更新 GitHub Latest 或 GHCR latest", before)
                        self.assertIn("预发布草稿", after)
                        self.assertIn("GHCR latest 保持不变", after)
                        self.assertNotIn("自动公开", result.stdout)
                    else:
                        self.assertIn("发布资产就绪后自动公开 GitHub Release", before)
                        self.assertIn("GitHub Latest 后，才按本次构建的镜像摘要更新 GHCR latest", before)
                        self.assertIn("正式版自动公开和 GHCR latest", after)
                        self.assertNotIn("草稿", result.stdout)

    def test_default_only_runs_fast_checks(self):
        calls = self.exercise("release")
        self.assertTrue(any(call.startswith("gofmt -l") for call in calls))
        self.assertEqual([call for call in calls if not call.startswith("gofmt -l")],
                         ["go build ./protocol/v1"])

    def test_fast_failure_rolls_back(self):
        calls = self.exercise("release", "quick-fail")
        self.assertNotIn("validate", calls)

    def test_full_validation_and_cancel(self):
        calls = self.exercise("release-full")
        self.assertIn("validate", calls)
        self.assertIn("prepare_release_python", calls)
        self.assertIn("check_release_web", calls)
        self.assertIn("pnpm --dir web run build", calls)
        self.assertEqual(sum(call.endswith(" ./cmd/server") for call in calls), 2)

    def test_full_failure_rolls_back(self):
        self.assertIn("validate", self.exercise("release-full", "fail"))

    def test_full_sigint_rolls_back(self):
        self.assertIn("validate", self.exercise("release-full", "interrupt"))


if __name__ == "__main__":
    unittest.main()
