"""Let main reuse only a successful tag CI for the exact same commit."""

import json
import os
from pathlib import Path
import subprocess
import time

from release import check_versions


def read(*args):
    return subprocess.check_output(args, text=True, timeout=15)


def tag_matches(tag, sha):
    ref = f"refs/tags/{tag}"
    lines = read("git", "-c", "credential.helper=!gh auth git-credential",
                 "ls-remote", "--tags", "origin", ref, ref + "^{}")
    refs = {name: value for value, name in (line.split() for line in lines.splitlines())}
    return ref in refs and refs.get(ref + "^{}", refs[ref]) == sha


def verified_run(repo, tag, sha):
    if not tag_matches(tag, sha):
        return None
    # Atomic pushes can become visible before the matching run is indexed.
    endpoint = f"repos/{repo}/actions"
    for attempt in range(4):
        if attempt:
            time.sleep(3)
        runs = json.loads(read("gh", "api", f"{endpoint}/workflows/release.yml/runs?event=push&head_sha={sha}"))
        matches = [r for r in runs["workflow_runs"]
                   if r["event"] == "push" and r["head_branch"] == tag and r["head_sha"] == sha
                   and r["path"] == ".github/workflows/release.yml" and r["repository"]["full_name"] == repo]
        if matches:
            break
    if len(matches) != 1:
        return None
    run_id = int(matches[0]["id"])
    print(f"Checking {repo} release run {run_id} for {tag} at {sha}", flush=True)
    # Stop at the read-only gate. Publication may be queued on another tag.
    deadline = time.monotonic() + 600
    while time.monotonic() < deadline:
        jobs = json.loads(read("gh", "api", f"{endpoint}/runs/{run_id}/jobs?filter=latest&per_page=100"))["jobs"]
        gates = [j for j in jobs if j["name"] == "ci / gate"]
        if len(gates) > 1:
            return None
        if gates and gates[0]["status"] == "completed":
            gate = gates[0]
            if (gate["run_id"] == run_id and gate["head_sha"] == sha
                    and gate["conclusion"] == "success" and tag_matches(tag, sha)):
                return run_id
            return None
        if jobs and all(job["status"] == "completed" for job in jobs) and any(
                job["conclusion"] in ("cancelled", "failure") for job in jobs):
            return None
        time.sleep(12)
    return None


def main():
    if os.environ["GITHUB_EVENT_NAME"] != "push" or os.environ["GITHUB_REF"] != "refs/heads/main":
        raise SystemExit("Only a main push can reuse tag CI")
    sha, repo = os.environ["GITHUB_SHA"], os.environ["GITHUB_REPOSITORY"]
    try:
        run_id = verified_run(repo, "v" + check_versions(), sha)
    except (OSError, subprocess.SubprocessError, ValueError, TypeError, KeyError) as exc:
        print(f"::warning::Could not verify tag CI ({type(exc).__name__}). Running the complete suite.")
        return
    if run_id is None:
        print("No verified tag gate. Running the complete suite.")
        return
    url = f"{os.environ['GITHUB_SERVER_URL']}/{repo}/actions/runs/{run_id}"
    with Path(os.environ["GITHUB_STEP_SUMMARY"]).open("a") as out:
        print(f"All suites passed in [tag CI]({url}) for `{sha}`. No duplicate main build.", file=out)
    with Path(os.environ["GITHUB_OUTPUT"]).open("a") as out:
        print(f"verified={sha}", file=out)


if __name__ == "__main__":
    main()
