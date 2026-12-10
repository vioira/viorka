import io
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

from go_test_summary import summarize


class SummaryTests(unittest.TestCase):
    def report(self, events, **kwargs):
        lines = [json.dumps(e) if not isinstance(e, str) else e for e in events]
        out, log = io.StringIO(), io.StringIO()
        rc = summarize(lines, out, log, **kwargs)
        return rc, out.getvalue(), log.getvalue()

    @staticmethod
    def event(action, test="", **fields):
        return dict(Package="pkg", Test=test, Action=action, **fields)

    def test_success_and_timing_budget(self):
        event = self.event
        events = [event("start"), event("run", "Parent"),
                  event("attr", "Parent", Key="required_contracts", Value="21")]
        for i in range(21):
            name = f"Parent/child{i}"
            events += [event("run", name), event("pass", name, Elapsed=i)]
        events += [event("output", Output="diagnostic\n"), event("pass", "Parent", Elapsed=479),
                   event("pass", Elapsed=480)]
        rc, out, log = self.report(events, required_suites=["pkg/Parent"])
        self.assertEqual(rc, 0)
        self.assertIn("pkg (480.000s)", out)
        self.assertNotIn("Parent (479.", out)
        self.assertIn("Subtests (slowest 20 of 21)", out)
        self.assertNotIn("child0`", out)
        self.assertIn("pkg/Parent/child20", out)
        self.assertEqual(log, "diagnostic\n")

    def test_timeout_lists_failed_and_unfinished(self):
        e = self.event
        rc, out, _ = self.report([e("start"), e("run", "Parent"), e("run", "Parent/child"),
                                  e("fail", "Parent/child"), e("fail", Elapsed=600)])
        self.assertNotEqual(rc, 0)
        self.assertIn("Failed\n\n- pkg\n- pkg/Parent/child", out)
        self.assertIn("Unfinished\n\n- pkg/Parent", out)

    def test_skipped_missing_and_empty_suite(self):
        e = self.event
        for events in ([], [e("skip", "Parent")], [e("pass", "Parent")],
                       [e("skip", "Parent/child"), e("pass", "Parent")]):
            with self.subTest(events=events):
                rc, _, _ = self.report([*events, e("pass")], required_suites=["pkg/Parent"])
                self.assertNotEqual(rc, 0)
        self.assertNotEqual(self.report([e("skip", "Test"), e("pass")], required=["pkg/Test"])[0], 0)
        self.assertEqual(self.report([e("skip", "Optional"), e("pass")])[0], 0)

    def test_filtered_suite_cannot_pass(self):
        e = self.event
        rc, out, _ = self.report([e("attr", "Parent", Key="required_contracts", Value="2"),
                                  e("pass", "Parent/a"), e("pass", "Parent/a/nested"),
                                  e("pass", "Parent"), e("pass")], required_suites=["pkg/Parent"])
        self.assertNotEqual(rc, 0)
        self.assertIn("1 direct contracts passed, expected 2", out)

    def test_malformed_and_truncated_events(self):
        e = self.event
        for bad in ("{", "null", "[]", "{}", e("unknown"), e("pass", Elapsed="oops"),
                    e("output", Output=12)):
            with self.subTest(bad=bad):
                rc, out, log = self.report([bad, e("pass")])
                self.assertNotEqual(rc, 0)
                self.assertIn("invalid JSON", out)
                self.assertIn("line 1", log)
        for truncated in ([], [e("start")], [e("start"), e("run", "Test")]):
            self.assertNotEqual(self.report(truncated)[0], 0)

    def test_build_errors(self):
        rc, out, log = self.report([{"Action": "build-output", "ImportPath": "p", "Output": "error"},
                                    {"Action": "build-fail", "ImportPath": "p"}])
        self.assertNotEqual(rc, 0)
        self.assertIn("Failed\n\n- p", out)
        self.assertEqual(log, "error")


class RunnerTests(unittest.TestCase):
    def test_pipeline_preserves_status_logs_and_summary(self):
        package = "github.com/vioira/viorka/internal/storage"
        suite = "TestPostgresRepositories"
        tests = ["turnstile_settings", "turnstile_restore", "relay_admission_isolation",
                 "overview_subscription_fetch_migration_and_snapshot"]
        events = [dict(Action="start", Package=package),
                  dict(Action="run", Test=suite, Package=package),
                  dict(Action="attr", Test=suite, Package=package, Key="required_contracts", Value=str(len(tests)))]
        for test in tests:
            for action in ("run", "pass"):
                events.append(dict(Action=action, Package=package, Test=f"{suite}/{test}"))
        events += [dict(Action="pass", Test=suite, Package=package), dict(Action="pass", Package=package)]
        stream = "".join(json.dumps(event) + "\n" for event in events)
        with tempfile.TemporaryDirectory() as tmp:
            work = Path(tmp)
            go = work / "go"
            go.write_text('#!/bin/sh\nprintf "%s\\n" "$@" > "$GO_TEST_ARTIFACT_DIR/args"\n'
                          'cat "$STREAM"\necho diagnostic >&2\nexit "$GO_RC"\n')
            go.chmod(0o755)
            for raw, go_rc, expected in ((stream, 0, 0), (stream, 17, 17), (stream + "{", 0, 1)):
                with self.subTest(go_rc=go_rc, expected=expected):
                    dest = work / f"artifacts-{expected}"
                    step = work / f"step-{expected}.md"
                    source = work / "stream"
                    source.write_text(raw)
                    env = dict(os.environ, PATH=tmp + os.pathsep + os.environ["PATH"], STREAM=str(source),
                               GO_RC=str(go_rc), GO_TEST_ARTIFACT_DIR=str(dest), GITHUB_STEP_SUMMARY=str(step))
                    result = subprocess.run([Path(__file__).with_name("run_go_tests.sh").resolve(), "postgres"],
                                            env=env, capture_output=True, text=True)
                    self.assertEqual(result.returncode, expected, result.stderr)
                    self.assertEqual((dest / "events.jsonl").read_text(), raw)
                    self.assertEqual((dest / "stderr.log").read_text(), "diagnostic\n")
                    self.assertEqual((dest / "summary.md").read_text(), step.read_text())
                    self.assertIn(f"go test={go_rc}", step.read_text())
                    self.assertEqual((dest / "args").read_text().splitlines(),
                                     ["test", "-race", "-count=1", "-timeout=10m", "-json", "-run",
                                      "^TestPostgresRepositories$", "./internal/storage"])


if __name__ == "__main__":
    unittest.main()
