#!/usr/bin/env python3
"""Run the workflow gates offline, including re-runs against a moved Git tag."""
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

import yaml


WORKFLOWS = Path(__file__).resolve().parents[1] / ".github/workflows"
# Preserve GitHub's "on" key and expression strings under PyYAML's YAML 1.1 rules.
CI = yaml.load((WORKFLOWS / "ci.yml").read_text(), Loader=yaml.BaseLoader)
RELEASE = yaml.load((WORKFLOWS / "release.yml").read_text(), Loader=yaml.BaseLoader)
PUBLISH = RELEASE["jobs"]["release"]
STEPS = PUBLISH["steps"]
TAG_CHECKS = [i for i, step in enumerate(STEPS) if "FETCH_HEAD" in step.get("run", "")]


class ReleaseWorkflowTests(unittest.TestCase):
    def test_tag_calls_ci_at_event_commit(self):
        self.assertEqual(CI["on"]["push"], {"branches": ["main"]})
        self.assertIn("pull_request", CI["on"])
        self.assertEqual(RELEASE["on"], {"push": {"tags": ["v*"]}})
        self.assertEqual(CI["permissions"], {"contents": "read"})
        self.assertEqual(RELEASE["permissions"], {"contents": "read"})
        self.assertEqual(set(RELEASE["jobs"]), {"ci", "release"})
        self.assertEqual(RELEASE["jobs"]["ci"], {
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
                              ("go-general", "go-static", "go-postgres", "web", "windows-installer"))]:
            checkout = job["steps"][0]
            self.assertTrue(checkout["uses"].startswith("actions/checkout@"))
            self.assertEqual(checkout["with"]["ref"], "${{ github.sha }}")
            self.assertEqual(checkout["with"]["persist-credentials"], "false")
            for step in job["steps"]:
                self.assertNotIn("continue-on-error", step)

    def test_failed_cancelled_or_skipped_suite_cannot_export_commit(self):
        for name, dependencies in [("go", ["go-general", "go-postgres", "go-static"]),
                                   ("gate", ["go", "web", "windows-installer"])]:
            job = CI["jobs"][name]
            self.assertEqual(job["if"], "always()")
            self.assertCountEqual(job["needs"], dependencies)
            step, = job["steps"]
            self.assertCountEqual(step["env"].values(),
                                  ["${{ needs." + dep + ".result }}" for dep in dependencies])
            with tempfile.TemporaryDirectory() as directory:
                output = Path(directory) / "output"
                env = dict.fromkeys(step["env"], "success")
                env.update(GITHUB_SHA="a" * 40, GITHUB_OUTPUT=str(output), PATH=os.environ["PATH"])
                for variable in step["env"]:
                    for result in ["success", "failure", "cancelled", "skipped", ""]:
                        with self.subTest(job=name, variable=variable, result=result):
                            output.write_text("")
                            run = subprocess.run(["bash", "-c", step["run"]], cwd=directory,
                                                 env={**env, variable: result})
                            self.assertEqual(run.returncode == 0, result == "success")
                            expected = ("tested-sha=" + env["GITHUB_SHA"] + "\n"
                                        if name == "gate" and result == "success" else "")
                            self.assertEqual(output.read_text(), expected)

    def test_publication_uses_tested_web_and_rechecks_tag(self):
        scripts = json.loads((WORKFLOWS.parents[1] / "web/package.json").read_text())["scripts"]
        self.assertTrue(scripts["build"].startswith(scripts["typecheck"] + " && "))
        web = CI["jobs"]["web"]["steps"]
        self.assertIn("pnpm run build", [step.get("run") for step in web])
        upload, = [step for step in web if step.get("uses", "").startswith("actions/upload-artifact@")]
        download, = [step for step in STEPS if step.get("uses", "").startswith("actions/download-artifact@")]
        self.assertEqual(upload["with"]["name"], "viorka-web-${{ github.sha }}")
        self.assertEqual(download["with"], {"name": upload["with"]["name"], "path": "web/dist/"})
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
        self.assertLess(STEPS.index(build), before_image)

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
