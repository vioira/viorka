"""Summarize a single uncached go test -json invocation."""

import argparse
from collections import defaultdict
import hashlib
import json
import math
import os
from pathlib import Path
import sys

from storage_shard import PACKAGE, SHARDS, partitions


def summarize(lines, output, log, required=(), required_suites=(), shard=None, storage_list=None):
    timings = {"Packages": [], "Top-level tests": [], "Subtests": []}
    fixture_times = defaultdict(list)
    top_level = defaultdict(float)
    running = set()
    results = {}
    errors = []
    invalid = 0
    failed = set()
    warnings = []
    expected_counts = {}
    coverage = []
    for number, line in enumerate(lines, 1):
        try:
            event = json.loads(line)
            action = event["Action"]
            if action in ("build-output", "build-fail"):
                name = event["ImportPath"]
                if not isinstance(name, str) or not name:
                    raise ValueError("invalid build import path")
                if action == "build-fail":
                    failed.add(name)
                log.write(event.get("Output", ""))
                continue
            package = event["Package"]
            test = event.get("Test", "")
            if not isinstance(package, str) or not package or not isinstance(test, str):
                raise ValueError("invalid package or test")
            name = f"{package}/{test}" if test else package
            if action == "output":
                log.write(event["Output"])
            elif action in ("start", "run"):
                running.add(name)
            elif action in ("pass", "fail", "skip"):
                elapsed = event.get("Elapsed", 0)
                if type(elapsed) not in (int, float) or not math.isfinite(elapsed) or elapsed < 0:
                    raise ValueError("invalid Elapsed")
                running.discard(name)
                if name in results:
                    errors.append(f"Duplicate result for {name}")
                results[name] = action
                if action == "fail":
                    failed.add(name)
                group = "Packages" if not test else "Subtests" if "/" in test else "Top-level tests"
                timings[group].append((elapsed, name))
                if group == "Top-level tests":
                    top_level[package] += elapsed
                if elapsed >= 480:
                    warnings.append(f"{name} ({elapsed:.3f}s)")
            elif action == "attr" and event["Key"] == "required_contracts":
                expected_counts[name] = int(event["Value"])
            elif (action == "attr" and isinstance(event["Key"], str) and
                  event["Key"].startswith("fixture.") and event["Key"].endswith("_ns")):
                duration = int(event["Value"])
                if duration < 0:
                    raise ValueError("invalid fixture duration")
                phase = event["Key"].removeprefix("fixture.").removesuffix("_ns")
                fixture_times[package, phase].append(duration / 1e9)
            elif action not in ("pause", "cont", "bench", "attr", "artifacts"):
                raise ValueError("unknown action")
        except (ValueError, TypeError, KeyError) as exc:
            invalid += 1
            print(f"Invalid Go event on line {number}: {exc}", file=log)

    if invalid:
        errors.append(f"{invalid} invalid JSON event(s), see the job log.")
    if not timings["Packages"]:
        errors.append("No completed package.")
    if shard:
        try:
            names = storage_list.read_text().splitlines()
            groups = partitions(names)
            expected = set(groups[shard])
            prefix = PACKAGE + "/"
            actual = {name[len(prefix):] for name in results
                      if name.startswith(prefix) and "/" not in name[len(prefix):]}
            if results.get(PACKAGE) != "pass" or expected != actual:
                errors.append(f"{shard}: storage package {results.get(PACKAGE)}, "
                              f"missing {sorted(expected - actual)}, unexpected {sorted(actual - expected)}")
            # Keep the original mandatory checks. A deleted test must fail even
            # when it no longer appears in the discovered inventory.
            other = {prefix + name for key in groups if key != shard for name in groups[key]}
            required = [name for name in required if name not in other]
            digest = hashlib.sha256(json.dumps(groups, sort_keys=True).encode()).hexdigest()
            coverage.append(f"{shard}: {len(actual)}/{len(expected)} storage tests accounted for ({digest}).")
        except (ValueError, OSError) as exc:
            errors.append(f"Invalid storage inventory: {exc}")
    for name in (*required, *required_suites):
        if results.get(name) != "pass":
            errors.append(f"Required test {name}: {results.get(name, 'missing')}")
    for suite in required_suites:
        children = [name for name in results if name.startswith(suite + "/")]
        passed = sum(name.rpartition("/")[0] == suite and results[name] == "pass" for name in children)
        expected = expected_counts.get(suite)
        if not passed or passed != expected:
            errors.append(f"{suite}: {passed} direct contracts passed, expected {expected}.")
        else:
            coverage.append(f"{suite}: {passed}/{expected} direct contracts passed.")
        errors.extend(f"Required subtest {name}: {results[name]}" for name in children if results[name] != "pass")

    def write(value):
        print(value, file=output)

    write("## Go race test timings\n")
    write("Parent times include subtests. Package times can overlap.")
    for title, items in (("Required suites", coverage), ("Failed", sorted(failed)), ("Unfinished", sorted(running)),
                         ("Validation errors", errors), ("80% of 600s timeout budget", warnings)):
        if items:
            write(f"\n### {title}\n")
            for item in items:
                write(f"- {item}")
    if fixture_times:
        write("\n### Database fixtures (cumulative seconds)\n")
        write("SQLite template includes migration, clone includes the private key, open measures reopening.")
        write("Other test time = top-level test sum minus measured phases, including uninstrumented setup and cleanup.")
        write("Concurrent tests overlap. These totals are not wall time.\n")
        write("| Package | Phase | Count | Seconds |\n| --- | --- | ---: | ---: |")
        totals = defaultdict(float)
        for (package, phase), samples in sorted(fixture_times.items()):
            total = sum(samples)
            totals[package] += total
            write(f"| `{package}` | {phase} | {len(samples)} | {total:.3f} |")
        for package, total in totals.items():
            if package not in failed and not any(n.startswith(package + "/") for n in running):
                write(f"| `{package}` | Other test time | — | {top_level[package] - total:.3f} |")
    for group, entries in timings.items():
        if entries:
            write(f"\n### {group} (slowest 20 of {len(entries)})\n")
            write("| Seconds | Name |\n| ---: | --- |")
            for elapsed, name in sorted(entries, reverse=True)[:20]:
                name = name.replace("|", r"\|")
                write(f"| {elapsed:.3f} | `{name}` |")
    if failed or running or errors:
        return 1
    if shard and os.environ.get("GITHUB_OUTPUT"):
        with open(os.environ["GITHUB_OUTPUT"], "a") as outputs:
            print(f"partition={shard}:{digest}", file=outputs)
    return 0


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--require", action="append", default=[])
    parser.add_argument("--require-suite", action="append", default=[])
    parser.add_argument("--storage-shard", choices=SHARDS)
    parser.add_argument("--storage-list", type=Path)
    args = parser.parse_args()
    if bool(args.storage_shard) != bool(args.storage_list):
        parser.error("storage shard and list must be supplied together")
    sys.exit(summarize(sys.stdin, sys.stdout, sys.stderr, args.require, args.require_suite,
                       args.storage_shard, args.storage_list))
