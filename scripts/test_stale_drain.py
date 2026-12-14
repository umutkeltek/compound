import contextlib
import io
import json
from pathlib import Path
import runpy
import unittest
from unittest.mock import patch


GENERATION = "sha256:" + "a" * 64


class StaleDrainTest(unittest.TestCase):
    def run_drain(self, run_cmd):
        module = runpy.run_path(str(Path(__file__).with_name("stale-drain.py")))
        drain_pass = module["drain_pass"]
        stdout = io.StringIO()
        with patch.dict(drain_pass.__globals__, {"run_cmd": run_cmd}):
            with contextlib.redirect_stdout(stdout):
                result = drain_pass(72, "/synthetic/compound-home", True)
        return result, json.loads(stdout.getvalue())

    def test_drain_reports_native_apply_failure(self):
        def run_command(*args, home):
            self.assertEqual(home, "/synthetic/compound-home")
            if "--dry-run" in args:
                return 0, self.plan("work_safe")
            if args[:3] == ("compound", "work", "show"):
                return 0, self.item("work_safe")
            self.assertEqual(args[:3], ("compound", "work", "sweep-stale"))
            self.assertEqual(args[-2:], ("--only", "work_safe@" + GENERATION))
            return 1, "error: work sweep-stale: fixture apply failed"

        result, report = self.run_drain(run_command)
        self.assertEqual(result, 1)
        self.assertEqual(report["sweep_exit"], 1)
        self.assertEqual(report["sweep_apply"], "error: work sweep-stale: fixture apply failed")
        self.assertEqual(report["close_refused"], [])

    def test_drain_protects_uncovered_and_unreadable_work(self):
        def run_command(*args, home):
            if "--dry-run" in args:
                return 0, self.plan("work_uncovered", "work_unreadable", "work_delivery", "work_safe")
            if args[:3] == ("compound", "work", "show"):
                work = args[3]
                if work == "work_unreadable":
                    return 1, "unreadable work"
                if work == "work_uncovered":
                    return 0, self.item(work, artifact_ids=["commit:" + "b" * 40])
                if work == "work_delivery":
                    return 0, self.item(work, git_delivery={"target_ref": "refs/heads/main"})
                self.assertEqual(work, "work_safe")
                return 0, self.item(work)
            if args[:3] == ("compound", "work", "verifier-verdict"):
                return 0, "status=uncovered"
            self.assertEqual(args[:3], ("compound", "work", "sweep-stale"))
            self.assertEqual(args[-2:], ("--only", "work_safe@" + GENERATION))
            self.assertEqual(args.count("--only"), 1)
            return 0, "sweep-stale applied reclaimed=1"

        result, report = self.run_drain(run_command)
        self.assertEqual(result, 2)
        self.assertEqual(report["selected"], ["work_safe"])
        self.assertEqual(report["protected"], [
            ["work_uncovered", "uncovered"],
            ["work_unreadable", "unreadable-work-envelope"],
            ["work_delivery", "git-delivery-without-candidate"],
        ])

    def test_drain_never_falls_back_to_bulk_apply(self):
        def run_command(*args, home):
            self.assertIn("--dry-run", args)
            return 0, self.plan()

        result, report = self.run_drain(run_command)
        self.assertEqual(result, 0)
        self.assertIn("no selected generations", report["sweep_apply"])

    def test_refused_close_is_not_the_normal_protected_exit(self):
        def run_command(*args, home):
            if "--dry-run" in args:
                return 0, self.plan("work_landed", "work_uncovered")
            if args[:3] == ("compound", "work", "show"):
                return 0, self.item(args[3], artifact_ids=["commit:" + "c" * 40])
            if args[:3] == ("compound", "work", "verifier-verdict"):
                if args[3] == "work_uncovered":
                    return 0, "status=uncovered"
                return 0, "status=covered ref=verifier-verdict:fixture"
            if args[:3] == ("compound", "work", "advance"):
                return 0, "advanced"
            if args[:3] == ("compound", "work", "land-check"):
                return 1, "error: land-check failed"
            self.fail("unexpected command %r" % (args,))

        result, report = self.run_drain(run_command)
        self.assertEqual(result, 3)
        self.assertEqual(report["close_refused"], [["work_landed", "land-check-refused"]])
        self.assertEqual(report["protected"], [["work_uncovered", "uncovered"]])

    @staticmethod
    def plan(*work_ids):
        return json.dumps({"scanned": len(work_ids), "candidates": [
            {"work_id": work_id, "source_work_sha256": GENERATION} for work_id in work_ids
        ]})

    @staticmethod
    def item(work_id, **fields):
        return json.dumps({"id": work_id, "state": "verifying", "artifact_ids": [], **fields})


if __name__ == "__main__":
    unittest.main()
