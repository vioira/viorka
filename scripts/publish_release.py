#!/usr/bin/env python3
"""Finish the tag workflow under its repository-wide release lock."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys

from release import version_key

DIST = Path("dist")
ASSETS = ("viorka-server-linux-amd64", "viorka-server-linux-arm64", "viorka-web.tar.gz", "SHA256SUMS")
RECORD = "viorka-image.json"
SHA256 = re.compile(r"sha256:[0-9a-f]{64}")


def require(condition, message):
    if not condition:
        raise ValueError(message)


def output(*args):
    return subprocess.check_output(args)


def sha256(data):
    return "sha256:" + hashlib.sha256(data).hexdigest()


def record_bytes(record):
    return (json.dumps(record, sort_keys=True) + "\n").encode()


def check_tag(tag, sha):
    subprocess.run(["git", "-c", "credential.helper=!gh auth git-credential", "fetch",
                    "--no-tags", "--depth=1", "origin", f"refs/tags/{tag}"], check=True)
    for ref in ("HEAD", "FETCH_HEAD^{commit}"):
        require(output("git", "rev-parse", ref).decode().strip() == sha,
                f"{tag}: {ref} no longer points to the tested commit {sha}")


def inspect_image(ref, digest):
    manifest = json.loads(output("docker", "buildx", "imagetools", "inspect",
                                 "--format", "{{json .Manifest}}", ref))
    platforms = [item.get("platform", {}) for item in manifest.get("manifests", [])]
    linux = {p.get("architecture") for p in platforms if p.get("os") == "linux"}
    require(manifest.get("digest") == digest and linux >= {"amd64", "arm64"},
            f"{ref} is not the expected multi-platform index {digest}")


def assets_by_name(release):
    assets = {a["name"]: a for a in release["assets"]}
    require(len(assets) == len(release["assets"]) and assets.keys() <= {*ASSETS, RECORD},
            "Unexpected or duplicate assets, review the release before retrying")
    return assets


def uploaded(asset, digest):
    return asset.get("state") == "uploaded" and asset.get("digest") == digest


class Publication:
    def __init__(self):
        self.tag = os.environ["RELEASE_TAG"]
        self.sha = os.environ["GITHUB_SHA"]
        repo = os.environ["GITHUB_REPOSITORY"]
        self.api = f"repos/{repo}/releases"
        self.image = f"ghcr.io/{repo.lower()}"
        self.version = version_key(self.tag)
        self.prerelease = not self.version[3]
        self.identity = dict(tag=self.tag, commit=self.sha, image=self.image,
                             run_id=os.environ["GITHUB_RUN_ID"])

    def lookup(self):
        # The by-tag REST endpoint omits drafts. Never interpret a failed query as absence.
        pages = json.loads(output("gh", "api", self.api + "?per_page=100", "--paginate", "--slurp"))
        current, newer = None, False
        for page in pages:
            for item in page:
                tag = item["tag_name"]
                if tag == self.tag:
                    require(current is None, f"Multiple releases for {tag}")
                    require(item["prerelease"] is self.prerelease, f"Release type conflicts with {tag}")
                    current = item
                elif not item["draft"] and not item["prerelease"] and not self.prerelease:
                    try:
                        other = version_key(tag)
                    except ValueError as exc:
                        raise ValueError(f"Cannot safely order published tag {tag!r} by SemVer") from exc
                    require(other != self.version, f"Equivalent SemVer tag already published: {tag}")
                    newer = newer or other > self.version
        return current, newer

    def plan(self):
        current, _ = self.lookup()
        build = True
        if current:
            record = assets_by_name(current).get(RECORD)
            build = not record or record["state"] != "uploaded"
            require(current["draft"] or not build,
                    "Already public without a build record. Refusing to replace assets or image tags")
        print(f"{self.tag}: " + ("prepare candidate" if build else "verify saved candidate, skip build"))
        with open(os.environ["GITHUB_OUTPUT"], "a") as outputs:
            print(f"build={str(build).lower()}", file=outputs)

    def read_release(self, release_id, *, draft):
        item = json.loads(output("gh", "api", f"{self.api}/{release_id}"))
        require(item["id"] == release_id and item["draft"] is draft and item["tag_name"] == self.tag
                and item["prerelease"] is self.prerelease,
                f"Release {release_id} changed while preparing {self.tag}")
        return item

    def stage(self, current, digest):
        if not current:
            # The list can lag behind creation. Keep the ID returned by GitHub.
            check_tag(self.tag, self.sha)
            current = json.loads(output("gh", "api", self.api, "-X", "POST",
                                        "-f", f"tag_name={self.tag}", "-F", "draft=true",
                                        "-F", f"prerelease={str(self.prerelease).lower()}",
                                        "-F", "generate_release_notes=true", "-f", "make_latest=false"))
        require(current["draft"] is True and current["tag_name"] == self.tag
                and current["prerelease"] is self.prerelease, f"Expected a matching draft for {self.tag}")
        release_id = current["id"]
        print(f"Staging {self.tag} (release {release_id})", flush=True)
        current = self.read_release(release_id, draft=True)
        assets = assets_by_name(current)
        require(RECORD not in assets or assets[RECORD]["state"] != "uploaded",
                "A build record appeared during the build. Re-run to verify it")
        subprocess.run(["sha256sum", "-c", "SHA256SUMS"], cwd=DIST, check=True)
        hashes = {name: sha256((DIST / name).read_bytes()) for name in ASSETS}
        record = dict(self.identity, digest=digest, assets=hashes)
        (DIST / RECORD).write_bytes(record_bytes(record))
        # Refresh only known, stale draft assets. Never clobber a public file.
        # Upload the record separately and last, so incomplete uploads are resumable.
        upload_url = f"https://uploads.github.com/{self.api}/{release_id}/assets"
        for name in (*ASSETS, RECORD):
            asset = assets.get(name)
            if name != RECORD and asset and uploaded(asset, hashes[name]):
                continue
            if asset:
                self.read_release(release_id, draft=True)
                print(f"Replacing stale draft asset {name} on {self.tag}", flush=True)
                subprocess.run(["gh", "api", f"{self.api}/assets/{asset['id']}", "-X", "DELETE"],
                               check=True)
            self.read_release(release_id, draft=True)
            subprocess.run(["gh", "api", f"{upload_url}?name={name}", "-X", "POST",
                            "-H", "Content-Type: application/octet-stream", "--input", DIST / name,
                            "--silent"], check=True)
        return current, record

    def verify_assets(self, current, record):
        assets = assets_by_name(current)
        require(set(assets) == {*ASSETS, RECORD}, "Release assets are incomplete")
        marker = assets[RECORD]
        require(uploaded(marker, sha256(record_bytes(record)))
                and marker["uploader"]["login"] == "github-actions[bot]",
                "Build record is not an intact Actions upload")
        require(isinstance(record, dict) and all(record.get(k) == v for k, v in self.identity.items()),
                "Build record does not belong to this tag, SHA, image and workflow run")
        for name in ASSETS:
            digest = record["assets"][name]
            require(SHA256.fullmatch(digest) and uploaded(assets[name], digest),
                    f"Release asset missing or changed: {name}")

    def restore(self, current):
        require(current, "Saved release disappeared")
        marker = assets_by_name(current)[RECORD]
        data = output("gh", "api", f"{self.api}/assets/{marker['id']}",
                      "-H", "Accept: application/octet-stream")
        require(uploaded(marker, sha256(data)), "Downloaded build record digest mismatch")
        record = json.loads(data)
        self.verify_assets(current, record)
        return record

    def finish(self):
        current, newer = self.lookup()
        build = os.environ["BUILD_IMAGE"]
        require(build in ("true", "false"), "Missing build decision")
        if build == "true":
            digest = os.environ["IMAGE_DIGEST"]
        else:
            record = self.restore(current)
            digest = record["digest"]
        require(SHA256.fullmatch(digest), "Invalid build-push-action digest")
        source = f"{self.image}@{digest}"
        print(f"{self.tag} ({self.sha}) candidate: {source}", flush=True)
        inspect_image(source, digest)
        if build == "true":
            current, record = self.stage(current, digest)
        # Both the initial attempt and a recovery must re-read the state after
        # potentially slow registry operations and uploads.
        check_tag(self.tag, self.sha)
        listed, now_newer = self.lookup()
        if listed:
            require(listed["id"] == current["id"] and listed["draft"] == current["draft"],
                    "Release changed while preparing the candidate")
        fresh = self.read_release(current["id"], draft=current["draft"])
        self.verify_assets(fresh, record)
        if self.prerelease:
            print(f"{self.tag}: prerelease, no publication or latest update")
            return

        newer = newer or now_newer
        release_id = fresh["id"]
        if fresh["draft"]:
            print(f"Publishing {self.tag} (release {release_id}, make_latest={not newer})", flush=True)
            public = json.loads(output("gh", "api", f"{self.api}/{release_id}", "-X", "PATCH",
                                       "-F", "draft=false", "-F", "prerelease=false",
                                       "-f", f"make_latest={str(not newer).lower()}"))
            self.check_public(public, release_id)
        print(f"{self.tag} is public (release {release_id}). If promotion fails, re-run this "
              f"workflow to retry {source} without rebuilding.", flush=True)
        if newer:
            print("A newer stable version is public. Leaving latest unchanged.")
            return
        check_tag(self.tag, self.sha)
        latest = json.loads(output("gh", "api", f"{self.api}/latest"))
        self.check_public(latest, release_id)
        self.verify_assets(latest, record)
        target = f"{self.image}:latest"
        print(f"Promoting {source} to {target}", flush=True)
        subprocess.run(["docker", "buildx", "imagetools", "create", "-t", target, source], check=True)
        inspect_image(target, digest)
        print(f"Verified {target} at {digest}")

    def check_public(self, item, release_id):
        require(item["id"] == release_id and item["tag_name"] == self.tag
                and item["draft"] is False and item["prerelease"] is False,
                f"GitHub did not confirm public stable {self.tag} (release {release_id}), "
                f"got {item['tag_name']} (release {item['id']}). Refusing to promote latest")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("step", choices=["plan", "finish"])
    args = parser.parse_args()
    try:
        publication = Publication()
        if args.step == "plan":
            publication.plan()
        else:
            publication.finish()
    except (KeyError, OSError, TypeError, ValueError, subprocess.CalledProcessError) as exc:
        sys.exit(f"Release {args.step} failed: {exc}")
