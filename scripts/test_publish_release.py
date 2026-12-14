#!/usr/bin/env python3
"""Run the release CLI against a file-only Git origin and stateful fake gh/docker."""
from copy import deepcopy
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


PUBLISH = Path(__file__).resolve().with_name("publish_release.py")
IMAGE = "ghcr.io/vioira/viorka"
DIGEST = "sha256:" + "a" * 64
PROOF = "viorka-image.json"
FILES = ("viorka-server-linux-amd64", "viorka-server-linux-arm64", "viorka-web.tar.gz")


def sha256(data):
    return "sha256:" + hashlib.sha256(data).hexdigest()


def release(tag, number=1, draft=True, prerelease=False):
    return dict(tag_name=tag, id=number, draft=draft, prerelease=prerelease, assets=[])


def fake(state, tool, args):
    tag, fault = os.environ["RELEASE_TAG"], os.environ["FAULT"]
    releases, log = state["releases"], state["log"]
    current = next((r for r in releases if r["tag_name"] == tag), None)
    if tool == "docker":
        assert args[:2] == ["buildx", "imagetools"]
        if args[2] == "create":
            log.append("promote")
            assert args[3:] == ["-t", IMAGE + ":latest", IMAGE + "@" + DIGEST]
            if fault == "promotion":
                sys.exit("registry unavailable")
            state["image"] = DIGEST
            return
        assert args[2] == "inspect" and "--format" in args
        # No mutable version tag may serve as the source.
        if IMAGE + ":latest" in args:
            digest = state["image"]
        else:
            assert IMAGE + "@" + DIGEST in args
            log.append("inspect")
            digest = DIGEST
        platforms = ["amd64"] if fault == "single-arch" else ["amd64", "arm64"]
        return dict(digest=digest, manifests=[dict(platform=dict(os="linux", architecture=arch))
                                              for arch in platforms])

    assert args[0] == "api"
    api = "repos/vioira/viorka/releases"
    if args[1] == api:
        log.append("draft")
        assert current is None and args[2:4] == ["-X", "POST"]
        assert {f"tag_name={tag}", "draft=true", "generate_release_notes=true", "make_latest=false"} <= set(args)
        assert "prerelease=true" in args or "prerelease=false" in args
        current = release(tag, number=42, prerelease="prerelease=true" in args)
        releases.append(current)
        return current
    if args[1].startswith("https://uploads.github.com/"):
        path = Path(args[args.index("--input") + 1])
        assert current["draft"] and args[2:4] == ["-X", "POST"]
        assert args[1] == f"https://uploads.github.com/{api}/{current['id']}/assets?name={path.name}"
        assert "Content-Type: application/octet-stream" in args
        log.append("upload " + path.name)
        if fault == "upload" and path.name == PROOF:
            sys.exit("interrupted upload")
        assert all(a["name"] != path.name for a in current["assets"])
        current["assets"].append(dict(id=100 + len(log), name=path.name, state="uploaded",
                                      digest=sha256(path.read_bytes()),
                                      uploader=dict(login="github-actions[bot]")))
        if path.name == PROOF:
            state["proof"] = path.read_text()
        if fault == "manual-publication":
            current["draft"] = False
        if fault == "moved-tag" and "upload " + PROOF in log:
            origin = Path.home() / "origin"
            subprocess.run(["git", "-C", origin, "-c", "user.name=Test", "-c", "user.email=test@example.invalid",
                            "commit", "--quiet", "--allow-empty", "-m", "other"], check=True)
            subprocess.run(["git", "-C", origin, "tag", "-f", tag], check=True, stdout=subprocess.DEVNULL)
        return

    endpoint = args[1].removeprefix(api)
    if endpoint == "?per_page=100":
        assert {"--paginate", "--slurp"} <= set(args)
        if fault == "lookup":
            sys.exit("release listing unavailable")
        if fault == "delayed-list" and current:
            return [[r for r in releases if r != current]]
        if fault == "conflicting-list" and current:
            return [[dict(current, id=999)]]
        return [releases[:1], releases[1:]]
    if endpoint == "/latest":
        log.append("latest")
        latest = next(r for r in releases if r["id"] == state["latest"])
        changes = {"wrong-id": {"id": 999}, "wrong-tag": {"tag_name": "v1.9.1"},
                   "draft": {"draft": True}, "prerelease": {"prerelease": True}}
        return dict(latest, **changes.get(fault, {}))
    if endpoint.startswith("/assets/"):
        asset = next(a for a in current["assets"] if a["id"] == int(endpoint.split("/")[-1]))
        if "DELETE" in args:
            log.append("delete")
            assert current["draft"]
            current["assets"].remove(asset)
        else:
            assert asset["name"] == PROOF and "Accept: application/octet-stream" in args
            sys.stdout.write(state["proof"])
        return
    assert endpoint == f"/{current['id']}"
    if fault == "missing-draft":
        sys.exit("HTTP 404")
    if fault == "retagged-draft":
        return dict(current, tag_name="v1.9.1")
    if "PATCH" in args:
        log.append("publish")
        assert args[args.index("-f") + 1] in ("make_latest=true", "make_latest=false")
        assert current["draft"] and {"draft=false", "prerelease=false"} <= set(args)
        if fault == "publish":
            sys.exit("rejected publication")
        current.update(draft=False, prerelease=False)
        if "make_latest=true" in args:
            state["latest"] = current["id"]
        else:
            assert "make_latest=false" in args
        if fault == "lost-reply":
            sys.exit("connection lost after publication")
        if fault == "deleted-tag":
            subprocess.run(["git", "-C", Path.home() / "origin", "tag", "-d", tag], check=True,
                           stdout=subprocess.DEVNULL)
    return current


class PublishReleaseTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        root = Path(temp.name)
        self.checkout = root / "checkout"
        self.state_file = root / "state.json"
        self.state = dict(releases=[], log=[], latest=None, image=None)
        self.tag = "v1.9.0+build-a"
        self.output = root / "output"
        self.env = dict(PATH=str(root) + os.pathsep + os.environ["PATH"], HOME=str(root),
                        PYTHON=sys.executable, FAKE=str(Path(__file__).resolve()),
                        GIT_ALLOW_PROTOCOL="file", GIT_CONFIG_NOSYSTEM="1",
                        GITHUB_REPOSITORY="vioira/viorka", FAKE_STATE=str(self.state_file),
                        GITHUB_OUTPUT=str(self.output), GH_TOKEN="offline")
        for tool in ("gh", "docker"):
            path = root / tool
            path.write_text(f'#!/bin/sh\nexec "$PYTHON" -S "$FAKE" {tool} "$@"\n')
            path.chmod(0o755)

        def git(*args):
            return subprocess.run(["git", "-c", "user.name=Test", "-c", "user.email=test@example.invalid",
                                   *args], cwd=root, env=self.env, check=True, capture_output=True,
                                  text=True).stdout.strip()

        git("init", "-b", "main", "origin")
        git("-C", "origin", "commit", "--allow-empty", "-m", "tested")
        self.env["GITHUB_SHA"] = git("-C", "origin", "rev-parse", "HEAD")
        for tag in (self.tag, "v1.10.0-rc.1+build-a"):
            git("-C", "origin", "tag", "-a", tag, "-m", "test")
        git("clone", "--no-tags", "origin", "checkout")
        dist = self.checkout / "dist"
        dist.mkdir()
        for name in FILES:
            (dist / name).write_text(name)
        (dist / "SHA256SUMS").write_text("".join(f"{sha256(n.encode())[7:]}  {n}\n" for n in FILES))

    def invoke(self, phase, *, success=True, fault="", digest=DIGEST, build="true", run_id="123"):
        self.state_file.write_text(json.dumps(self.state))
        self.output.write_text("")
        result = subprocess.run([sys.executable, "-B", PUBLISH, phase], cwd=self.checkout,
                                env=dict(self.env, RELEASE_TAG=self.tag, FAULT=fault,
                                         BUILD_IMAGE=build, IMAGE_DIGEST=digest, GITHUB_RUN_ID=run_id),
                                timeout=30, capture_output=True, text=True)
        self.state = json.loads(self.state_file.read_text())
        output = result.stdout + result.stderr
        self.assertNotIn("Traceback (most recent call last)", output)
        self.assertEqual(result.returncode == 0, success, output)
        if phase == "plan" and success:
            self.assertIn(f"build={build}", self.output.read_text().splitlines())
        return output

    def resume(self):
        # A rerun starts on a fresh runner without the original build directory.
        dist = self.checkout / "dist"
        previous = dist.rename(self.checkout / "previous")
        try:
            self.invoke("plan", build="false")
            self.invoke("finish", build="false", digest="")
        finally:
            previous.rename(dist)

    def test_stable_release_orders_assets_publication_and_promotion(self):
        self.invoke("plan")
        self.invoke("finish")
        log = self.state["log"]
        self.assertLess(log.index("inspect"), log.index("draft"))
        uploads = [s.removeprefix("upload ") for s in log if s.startswith("upload ")]
        self.assertCountEqual(uploads, (*FILES, "SHA256SUMS", PROOF))
        self.assertEqual(uploads[-1], PROOF)
        self.assertLess(log.index("upload " + PROOF), log.index("publish"))
        self.assertLess(log.index("publish"), log.index("latest"))
        self.assertLess(log.index("latest"), log.index("promote"))
        self.assertEqual(self.state["image"], DIGEST)

    def test_new_draft_missing_from_release_list(self):
        self.invoke("finish", fault="delayed-list")
        self.assertEqual(self.state["log"].count("draft"), 1)
        self.assertEqual(self.state["image"], DIGEST)

    def test_missing_or_retagged_draft_blocks_upload(self):
        for fault in ("missing-draft", "retagged-draft"):
            with self.subTest(fault=fault):
                self.state = dict(releases=[], log=[], latest=None, image=None)
                self.invoke("finish", fault=fault, success=False)
                self.assertEqual(self.state["log"], ["inspect", "draft"])

    def test_conflicting_list_blocks_publication(self):
        self.invoke("finish", fault="conflicting-list", success=False)
        self.assertNotIn("publish", self.state["log"])
        self.assertNotIn("promote", self.state["log"])

    def test_prerelease_remains_draft(self):
        self.tag = "v1.10.0-rc.1+build-a"
        self.invoke("plan")
        self.invoke("finish")
        item, = self.state["releases"]
        self.assertTrue(item["draft"] and item["prerelease"])
        self.assertNotIn("promote", self.state["log"])
        self.assertIsNone(self.state["latest"])

    def test_repair_legacy_draft_and_interrupted_upload(self):
        draft = release(self.tag)
        draft["assets"].append(dict(id=5, name="SHA256SUMS", digest=sha256(b"stale"), state="uploaded"))
        self.state["releases"].append(draft)
        self.invoke("plan")
        self.invoke("finish", fault="upload", success=False)
        self.assertNotIn("publish", self.state["log"])
        self.assertNotIn("promote", self.state["log"])
        self.invoke("plan")
        self.invoke("finish")
        self.assertNotIn("draft", self.state["log"])
        self.assertIn("delete", self.state["log"])
        self.assertEqual(self.state["image"], DIGEST)

    def test_draft_published_during_upload_blocks_further_writes(self):
        self.invoke("finish", fault="manual-publication", success=False)
        self.assertFalse(self.state["releases"][0]["draft"])
        self.assertNotIn("upload " + PROOF, self.state["log"])
        self.assertNotIn("promote", self.state["log"])

    def test_moved_tag_during_upload_blocks_publication(self):
        self.invoke("finish", fault="moved-tag", success=False)
        self.assertIn("upload " + PROOF, self.state["log"])
        self.assertNotIn("publish", self.state["log"])
        self.assertNotIn("promote", self.state["log"])

    def test_rejected_publish_reuses_ready_draft(self):
        self.invoke("finish", fault="publish", success=False)
        self.assertTrue(self.state["releases"][0]["draft"])
        self.assertNotIn("promote", self.state["log"])
        self.resume()
        self.assertEqual(self.state["image"], DIGEST)

    def test_public_retry_uses_recorded_digest_and_never_edits_assets(self):
        for fault in ("lost-reply", "promotion"):
            with self.subTest(fault=fault):
                self.state = dict(releases=[], log=[], latest=None, image=None)
                output = self.invoke("finish", fault=fault, success=False)
                self.assertFalse(self.state["releases"][0]["draft"])
                self.assertIsNone(self.state["image"])
                if fault == "lost-reply":
                    self.assertNotIn("promote", self.state["log"])
                else:
                    self.assertIn(IMAGE + "@" + DIGEST, output)
                    self.assertIn("re-run", output)
                original = self.state["releases"]
                self.state["log"] = []
                self.resume()
                self.assertEqual(self.state["releases"], original)
                self.assertEqual(self.state["image"], DIGEST)

    def test_failed_lookup_or_unrecorded_public_release_stops_before_build(self):
        self.invoke("plan", success=False, fault="lookup")
        self.state["releases"] = [release(self.tag, draft=False)]
        self.invoke("plan", success=False)
        self.assertEqual(self.state["log"], [])

    def test_recovery_rejects_untrusted_records_and_changed_assets(self):
        self.invoke("finish", fault="publish", success=False)
        saved = self.state
        for fault in ("different-run", "untrusted-uploader", "replaced-file", "changed-proof"):
            with self.subTest(fault=fault):
                self.state = deepcopy(saved)
                self.state["log"] = []
                assets = self.state["releases"][0]["assets"]
                if fault == "untrusted-uploader":
                    assets[-1]["uploader"]["login"] = "another-user"
                elif fault == "replaced-file":
                    assets[0]["digest"] = sha256(b"changed")
                elif fault == "changed-proof":
                    self.state["proof"] += " "
                self.invoke("finish", build="false", digest="", success=False,
                            run_id="124" if fault == "different-run" else "123")
                self.assertNotIn("publish", self.state["log"])
                self.assertNotIn("promote", self.state["log"])

    def test_late_older_tag_and_retry_never_downgrade_latest(self):
        self.state.update(releases=[release("v1.10.0", 2, draft=False)], latest=2)
        self.invoke("plan")
        self.invoke("finish")
        self.assertFalse(self.state["releases"][1]["draft"])
        self.resume()
        self.assertEqual(self.state["latest"], 2)
        self.assertNotIn("promote", self.state["log"])

    def test_interrupted_promotion_superseded_before_retry(self):
        self.invoke("finish", fault="promotion", success=False)
        # A second release completed under the same lock before this retry.
        self.state["releases"].append(release("v1.10.0", 2, draft=False))
        newer_digest = "sha256:" + "b" * 64
        self.state.update(latest=2, image=newer_digest, log=[])
        self.resume()
        self.assertEqual(self.state["image"], newer_digest)
        self.assertNotIn("promote", self.state["log"])

    def test_invalid_digest_and_missing_arch_stop_before_publication(self):
        for digest in ("", "sha256:abcd", DIGEST + "\n", "sha256:" + "g" * 64):
            self.invoke("finish", digest=digest, success=False)
        self.invoke("finish", fault="single-arch", success=False)
        self.assertEqual(self.state["releases"], [])
        self.assertNotIn("promote", self.state["log"])

    def test_latest_mismatch_or_deleted_tag_blocks_promotion(self):
        for fault in ("wrong-id", "wrong-tag", "draft", "prerelease", "deleted-tag"):
            with self.subTest(fault=fault):
                self.state = dict(releases=[], log=[], latest=None, image=None)
                self.invoke("finish", fault=fault, success=False)
                self.assertIn("publish", self.state["log"])
                self.assertNotIn("promote", self.state["log"])


if __name__ == "__main__":
    if len(sys.argv) > 1 and sys.argv[1] in ("gh", "docker"):
        path = Path(os.environ["FAKE_STATE"])
        state = json.loads(path.read_text())
        try:
            result = fake(state, sys.argv[1], sys.argv[2:])
            if result is not None:
                print(json.dumps(result))
        finally:
            path.write_text(json.dumps(state))
    else:
        unittest.main()
