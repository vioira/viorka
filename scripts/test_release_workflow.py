#!/usr/bin/env python3
"""Run the workflow gates offline, including re-runs against a moved Git tag."""
import hashlib
import io
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import yaml

import check_tag_ci


WORKFLOWS = Path(__file__).resolve().parents[1] / ".github/workflows"
# Preserve GitHub's "on" key and expression strings under PyYAML's YAML 1.1 rules.
CI = yaml.load((WORKFLOWS / "ci.yml").read_text(), Loader=yaml.BaseLoader)
RELEASE = yaml.load((WORKFLOWS / "release.yml").read_text(), Loader=yaml.BaseLoader)
PUBLISH = RELEASE["jobs"]["release"]
STEPS = PUBLISH["steps"]
TAG_CHECKS = [i for i, step in enumerate(STEPS) if "FETCH_HEAD" in step.get("run", "")]


@patch("sys.stdout", new=io.StringIO())
class MainTagDedupTests(unittest.TestCase):
    repo = "owner/panel"
    sha = "a" * 40
    tag = "v1.2.3"
    ref = f"{'b' * 40}\trefs/tags/{tag}\n{sha}\trefs/tags/{tag}^{{}}\n"
    release_run = dict(id=42, event="push", repository={"full_name": repo}, path=".github/workflows/release.yml",
                       head_sha=sha, head_branch=tag)
    gate = dict(name="ci / gate", run_id=42, head_sha=sha, status="completed", conclusion="success")

    def verify(self, responses):
        with patch.object(check_tag_ci, "read", side_effect=responses), patch.object(check_tag_ci.time, "sleep"):
            return check_tag_ci.verified_run(self.repo, self.tag, self.sha)

    def test_remote_tag_gate_must_finish_and_still_match(self):
        runs = json.dumps({"workflow_runs": [self.release_run]})
        jobs = json.dumps({"jobs": [self.gate]})
        waiting = json.dumps({"jobs": [dict(self.gate, status="queued", conclusion=None)]})
        self.assertEqual(self.verify([self.ref, '{"workflow_runs":[]}', runs, waiting, jobs, self.ref]), 42)
        for ref in ("", self.ref.replace(self.sha, "f" * 40)):
            self.assertIsNone(self.verify([ref]))
            self.assertIsNone(self.verify([self.ref, runs, jobs, ref]))
        for mismatch in (dict(event="pull_request"), dict(head_sha="b" * 40), dict(head_branch="main"),
                         dict(repository={"full_name": "fork/panel"}), dict(path=".github/workflows/ci.yml")):
            wrong = json.dumps({"workflow_runs": [dict(self.release_run, **mismatch)]})
            self.assertIsNone(self.verify([self.ref] + [wrong] * 4))
        for mismatch in (dict(conclusion="skipped"), dict(conclusion="cancelled"), dict(conclusion="failure"),
                         dict(run_id=43), dict(head_sha="b" * 40)):
            wrong = json.dumps({"jobs": [dict(self.gate, **mismatch)]})
            self.assertIsNone(self.verify([self.ref, runs, wrong]))
        with patch.object(check_tag_ci.time, "monotonic", side_effect=[0, 0, 601]):
            self.assertIsNone(self.verify([self.ref, runs, waiting]))

    def test_reuse_has_no_output_on_api_failure_and_never_runs_on_tags_or_prs(self):
        with tempfile.TemporaryDirectory() as tmp:
            output = Path(tmp) / "output"
            env = dict(GITHUB_REF="refs/heads/main", GITHUB_EVENT_NAME="push", GITHUB_SHA=self.sha,
                       GITHUB_REPOSITORY=self.repo, GITHUB_OUTPUT=str(output), GITHUB_STEP_SUMMARY=tmp + "/step",
                       GITHUB_SERVER_URL="https://github.com")
            with patch.dict(os.environ, env), patch.object(check_tag_ci, "verified_run") as lookup:
                lookup.side_effect = [subprocess.TimeoutExpired("gh", 15), ValueError(), None, 42]
                for _ in range(3):
                    check_tag_ci.main()
                    self.assertFalse(output.exists())
                check_tag_ci.main()
                self.assertEqual(output.read_text(), f"verified={self.sha}\n")
                for change in (dict(GITHUB_REF="refs/tags/v1.2.3"), dict(GITHUB_EVENT_NAME="pull_request")):
                    with patch.dict(os.environ, change), self.assertRaises(SystemExit):
                        check_tag_ci.main()


class ReleaseWorkflowTests(unittest.TestCase):
    def test_tag_calls_ci_at_event_commit(self):
        self.assertEqual(CI["on"]["push"], {"branches": ["main"]})
        self.assertIn("pull_request", CI["on"])
        self.assertEqual(RELEASE["on"], {"push": {"tags": ["v*"]}})
        self.assertEqual(CI["permissions"], {"contents": "read"})
        self.assertEqual(RELEASE["permissions"], {"contents": "read"})
        self.assertEqual(set(RELEASE["jobs"]), {"ci", "release"})
        self.assertEqual(RELEASE["jobs"]["ci"], {
            "permissions": {"contents": "read", "actions": "read"},
            "if": "github.event.deleted == false", "uses": "./.github/workflows/ci.yml"})
        for job in [PUBLISH, *CI["jobs"].values()]:
            self.assertNotIn("continue-on-error", job)
        self.assertEqual(PUBLISH["needs"], "ci")
        self.assertEqual(PUBLISH["permissions"], {"contents": "write", "packages": "write"})
        self.assertEqual(PUBLISH["concurrency"], {
            "group": "viorka-panel-release", "cancel-in-progress": "false"})
        self.assertEqual(PUBLISH["if"],
                         "needs.ci.result == 'success' && needs.ci.outputs.tested-sha == github.sha")
        self.assertEqual(CI["on"]["workflow_call"]["outputs"]["tested-sha"]["value"],
                         "${{ jobs.gate.outputs.tested-sha }}")
        self.assertEqual(CI["jobs"]["gate"]["outputs"]["tested-sha"],
                         "${{ steps.require.outputs.tested-sha }}")
        for job in [PUBLISH, *(CI["jobs"][name] for name in
                              ("tag-ci", "go-general", "go-storage", "go-static", "go-postgres",
                               "web", "windows-installer"))]:
            checkout = job["steps"][0]
            self.assertTrue(checkout["uses"].startswith("actions/checkout@"))
            self.assertEqual(checkout["with"]["ref"], "${{ github.sha }}")
            self.assertEqual(checkout["with"]["persist-credentials"], "false")
            for step in job["steps"]:
                self.assertNotIn("continue-on-error", step)

    def test_failed_cancelled_or_skipped_suite_cannot_export_commit(self):
        for name, dependencies in [("go", ["go-general", "go-storage", "go-postgres", "go-static"]),
                                   ("gate", ["go", "web", "windows-installer"])]:
            job = CI["jobs"][name]
            self.assertEqual(job["if"], "always() && needs.tag-ci.outputs.verified != github.sha")
            self.assertCountEqual(job["needs"], ["tag-ci", *dependencies])
            step, = job["steps"]
            checks = [key for key in step["env"] if not key.startswith("GROUP_")]
            self.assertCountEqual([step["env"][key] for key in checks],
                                  ["${{ needs." + dep + ".result }}" for dep in dependencies])
            with tempfile.TemporaryDirectory() as directory:
                output = Path(directory) / "output"
                env = dict.fromkeys(checks, "success")
                if name == "go":
                    self.assertEqual(step["env"]["GROUP_A"], "${{ needs.go-general.outputs.partition }}")
                    self.assertEqual(step["env"]["GROUP_B"], "${{ needs.go-storage.outputs.partition }}")
                    env.update(GROUP_A="general-shard:" + "0" * 64, GROUP_B="storage-shard:" + "0" * 64)
                env.update(GITHUB_SHA="a" * 40, GITHUB_OUTPUT=str(output), PATH=os.environ["PATH"])
                for variable in checks:
                    for result in ["success", "failure", "cancelled", "skipped", ""]:
                        with self.subTest(job=name, variable=variable, result=result):
                            output.write_text("")
                            run = subprocess.run(["bash", "-c", step["run"]], cwd=directory,
                                                 env={**env, variable: result})
                            self.assertEqual(run.returncode == 0, result == "success")
                            expected = ("tested-sha=" + env["GITHUB_SHA"] + "\n"
                                        if name == "gate" and result == "success" else "")
                            self.assertEqual(output.read_text(), expected)
                if name == "go":
                    for group in ("", env["GROUP_A"], "storage-shard:" + "1" * 64):
                        run = subprocess.run(["bash", "-c", step["run"]], cwd=directory,
                                             env={**env, "GROUP_B": group})
                        self.assertNotEqual(run.returncode, 0)

    def test_only_main_can_reuse_a_remote_gate(self):
        jobs = CI["jobs"]
        self.assertEqual(jobs["tag-ci"]["if"], "github.event_name == 'push' && "
                         "github.ref == 'refs/heads/main' && github.event.deleted == false")
        self.assertEqual(jobs["tag-ci"]["permissions"], {"contents": "read", "actions": "read"})
        self.assertEqual(jobs["tag-ci"]["steps"][-1]["run"], "python3 scripts/check_tag_ci.py")
        for name in ("go-general", "go-storage", "go-postgres", "go-static", "web", "windows-installer"):
            self.assertEqual(jobs[name]["needs"], "tag-ci")
            self.assertEqual(jobs[name]["if"], "!cancelled() && needs.tag-ci.outputs.verified != github.sha")

    def test_all_race_jobs_and_cache_ownership(self):
        for name, suite in (("go-general", "general-shard"), ("go-storage", "storage-shard"),
                            ("go-postgres", "postgres")):
            job = CI["jobs"][name]
            self.assertEqual(job["env"]["SUITE"], suite)
            self.assertEqual(job["services"]["postgres"]["image"], "postgres:16")
            _, setup, restore, test, upload, save = job["steps"]
            self.assertEqual(setup["with"]["cache"], "false")
            self.assertIn("viorka-race-", restore["with"]["key"])
            self.assertEqual(save["with"]["path"], restore["with"]["path"])
            self.assertIn("github.job == 'go-general'", save["if"])
            self.assertIn("refs/heads/main", save["if"])
            self.assertEqual(test["run"], 'scripts/run_go_tests.sh "$SUITE"')
            self.assertEqual(test["env"]["VIORKA_TEST_POSTGRES_TEMPLATE"], "1")
            self.assertIn("127.0.0.1", test["env"]["VIORKA_TEST_POSTGRES"])
            self.assertEqual(upload["if"], "always()")
            self.assertEqual(upload["with"]["retention-days"], "14")
            if name != "go-postgres":
                self.assertEqual(job["outputs"]["partition"], "${{ steps.tests.outputs.partition }}")

    def test_publication_uses_tested_web_and_rechecks_tag(self):
        scripts = json.loads((WORKFLOWS.parents[1] / "web/package.json").read_text())["scripts"]
        self.assertTrue(scripts["build"].startswith(scripts["typecheck"] + " && "))
        web = CI["jobs"]["web"]["steps"]
        self.assertIn("pnpm run build", [step.get("run") for step in web])
        upload, = [step for step in web if step.get("uses", "").startswith("actions/upload-artifact@")]
        download, servers = [step for step in STEPS if step.get("uses", "").startswith("actions/download-artifact@")]
        self.assertEqual(upload["with"]["name"], "viorka-web-${{ github.sha }}")
        self.assertEqual(download["with"], {"name": upload["with"]["name"], "path": "web/dist/"})
        static = CI["jobs"]["go-static"]
        compile_step, save = static["steps"][-2:]
        self.assertEqual(compile_step["if"], "github.ref_type == 'tag'")
        self.assertEqual(compile_step["run"], "bash scripts/build_release_servers.sh")
        self.assertEqual(save["if"], compile_step["if"])
        self.assertEqual(save["with"]["name"], "viorka-servers-${{ github.sha }}")
        self.assertEqual(servers["with"], {"name": save["with"]["name"], "path": save["with"]["path"]})
        self.assertEqual(servers["if"], "steps.plan.outputs.build == 'true'")
        push, = [i for i, step in enumerate(STEPS) if step.get("with", {}).get("push") == "true"]
        before_image, before_draft = TAG_CHECKS
        self.assertLess(before_image, push)
        self.assertLess(push, before_draft)
        self.assertEqual(STEPS[before_image]["run"], STEPS[before_draft]["run"])
        self.assertLess(before_draft, len(STEPS) - 1)
        self.assertEqual(STEPS[push]["with"]["build-contexts"], "webassets=./web/dist")
        self.assertEqual(STEPS[push]["with"]["context"], "./dist")
        self.assertLess(STEPS.index(download), before_image)
        build, = [step for step in STEPS if "sha256sum -c SHA256SUMS" in step.get("run", "")]
        self.assertLess(STEPS.index(download), STEPS.index(build))
        self.assertLess(STEPS.index(servers), STEPS.index(build))
        for arch in ("amd64", "arm64"):
            self.assertEqual(static["outputs"][arch], "${{ steps.servers.outputs." + arch + " }}")
            self.assertEqual(CI["on"]["workflow_call"]["outputs"][arch]["value"],
                             "${{ jobs.go-static.outputs." + arch + " }}")
            self.assertEqual(build["env"][arch.upper()], "${{ needs.ci.outputs." + arch + " }}")
        self.assertLess(STEPS.index(build), before_image)

    def test_server_digests_and_executable_mode_after_download(self):
        build, = [s for s in STEPS if "sha256sum -c SHA256SUMS" in s.get("run", "")]
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "web/dist").mkdir(parents=True)
            (root / "web/dist/index.html").write_text("tested")
            directory = root / "viorka-servers"
            directory.mkdir()
            env = dict(PATH=os.environ["PATH"], RUNNER_TEMP=tmp)
            for arch in ("amd64", "arm64"):
                asset = directory / f"viorka-server-linux-{arch}"
                asset.write_bytes(arch.encode())
                asset.chmod(0o644)
                env[arch.upper()] = hashlib.sha256(asset.read_bytes()).hexdigest()

            def package(**changes):
                return subprocess.run(["bash", "-c", build["run"]], env={**env, **changes},
                                      cwd=tmp, capture_output=True, text=True)

            result = package()
            self.assertEqual(result.returncode, 0, result.stderr)
            for binary in directory.iterdir():
                self.assertTrue(os.access(root / "dist" / binary.name, os.X_OK))
            self.assertNotEqual(package(ARM64="").returncode, 0)
            self.assertNotEqual(package(AMD64=env["ARM64"]).returncode, 0)
            asset.write_bytes(b"changed")
            self.assertNotEqual(package().returncode, 0)
            asset.unlink()
            self.assertNotEqual(package().returncode, 0)

    def test_prebuild_rejects_mismatched_metadata(self):
        script = Path(__file__).resolve().with_name("build_release_servers.sh")
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "git").write_text('#!/bin/sh\necho "$HEAD_SHA"\n')
            (root / "go").write_text("""#!/bin/sh
set -eu
if [ "$1" = build ]; then
    test "$CGO_ENABLED:$GOOS" = 0:linux
    test "$2 $3 $4" = "-buildvcs=true -trimpath -o"
    echo "$GOARCH" > "$5"
else
    test "$1 $2" = "version -m"
    arch=$(cat "$3")
    for field in "GOARCH=$arch" GOOS=linux CGO_ENABLED=0 "vcs.revision=$HEAD_SHA" vcs.modified=false; do
        if [ "${field%%=*}" = "$WRONG" ]; then field="${field}x"; fi
        printf '\\tbuild\\t%s\\n' "$field"
    done
fi
""")
            for name in ("git", "go"):
                (root / name).chmod(0o755)
            env = dict(PATH=tmp + os.pathsep + os.environ["PATH"], HEAD_SHA="a" * 40,
                       GITHUB_SHA="a" * 40, RUNNER_TEMP=tmp, GITHUB_OUTPUT=tmp + "/out")
            for wrong in ("", "HEAD", "GOARCH", "GOOS", "CGO_ENABLED", "vcs.revision", "vcs.modified"):
                with self.subTest(wrong=wrong):
                    (root / "out").write_text("")
                    result = subprocess.run(["bash", script], cwd=tmp, text=True, capture_output=True,
                                            env=dict(env, WRONG=wrong, HEAD_SHA="b" * 40 if wrong == "HEAD"
                                                     else env["GITHUB_SHA"]))
                    self.assertEqual(result.returncode == 0, not wrong, result.stderr)
                    self.assertEqual(len((root / "out").read_text().splitlines()), 0 if wrong else 2)

    def test_only_version_tags_are_pushed_before_digest_promotion(self):
        steps = {s["id"]: s for s in STEPS if "id" in s}
        plan, meta, image = (steps[name] for name in ("plan", "docker-meta", "image"))
        self.assertEqual(plan["run"], "python3 scripts/publish_release.py plan")
        self.assertLess(STEPS.index(plan), STEPS.index(meta))
        self.assertLess(STEPS.index(meta), STEPS.index(image))
        self.assertTrue(meta["uses"].startswith("docker/metadata-action@"))
        self.assertEqual(meta["with"]["flavor"], "latest=false")
        self.assertEqual(meta["with"]["tags"].splitlines(),
                         ["type=ref,event=tag", "type=semver,pattern={{version}}"])
        self.assertTrue(image["uses"].startswith("docker/build-push-action@"))
        self.assertEqual(image["if"], "steps.plan.outputs.build == 'true'")
        self.assertEqual(image["with"]["platforms"], "linux/amd64,linux/arm64")
        self.assertEqual(image["with"]["tags"], "${{ steps.docker-meta.outputs.tags }}")
        finish = STEPS[-1]
        self.assertEqual(finish["run"], "python3 scripts/publish_release.py finish")
        self.assertNotIn("if", finish)
        self.assertEqual(finish["env"]["BUILD_IMAGE"], "${{ steps.plan.outputs.build }}")
        self.assertEqual(finish["env"]["IMAGE_DIGEST"], "${{ steps.image.outputs.digest }}")

    def test_repeated_run_rejects_changed_or_deleted_remote_tag(self):
        guard = STEPS[TAG_CHECKS[0]]["run"]
        with tempfile.TemporaryDirectory() as directory:
            remote = Path(directory) / "origin"
            checkout = Path(directory) / "checkout"
            env = dict(PATH=os.environ["PATH"], GIT_CONFIG_GLOBAL=os.devnull,
                       GIT_CONFIG_NOSYSTEM="1", GIT_ALLOW_PROTOCOL="file", RELEASE_TAG="v1.0.0")

            def git(*args):
                return subprocess.run(["git", "-c", "user.name=Test", "-c", "user.email=test@example.invalid",
                                       *args], env=env, cwd=remote, check=True, text=True,
                                      capture_output=True).stdout.strip()

            def verify(expected):
                result = subprocess.run(["bash", "-c", guard], cwd=checkout, env=env, capture_output=True)
                self.assertEqual(result.returncode == 0, expected, result.stderr)

            remote.mkdir()
            git("init", "-b", "main")
            git("commit", "--allow-empty", "-m", "tested")
            env["GITHUB_SHA"] = git("rev-parse", "HEAD")
            git("tag", "-a", env["RELEASE_TAG"], "-m", "release")
            git("clone", "--no-tags", ".", str(checkout))
            verify(True)
            git("commit", "--allow-empty", "-m", "newer main")
            verify(True)
            git("tag", "-f", env["RELEASE_TAG"])
            verify(False)
            git("tag", "-d", env["RELEASE_TAG"])
            verify(False)


if __name__ == "__main__":
    unittest.main()
