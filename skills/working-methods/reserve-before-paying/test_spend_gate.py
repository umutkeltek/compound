"""Tests for spend_gate.py. Run: python3 -m unittest discover -s <this folder>"""

import json
import os
import subprocess
import sys
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
TOOL = os.path.join(HERE, "spend_gate.py")


class SpendGateTest(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.TemporaryDirectory()
        self.budget = os.path.join(self.dir.name, "budget.json")
        self.ledger = os.path.join(self.dir.name, "spend-ledger.json")
        with open(os.path.join(HERE, "budget.example.json"), encoding="utf-8") as f:
            budget = json.load(f)
        budget.update({"month_limit": 20, "project_limit": 15})
        with open(self.budget, "w", encoding="utf-8") as f:
            json.dump(budget, f)

    def tearDown(self):
        self.dir.cleanup()

    def run_gate(self, *args, today="2030-03-10"):
        cmd = [sys.executable, "-I", TOOL, args[0], "--budget", self.budget, "--ledger", self.ledger,
               "--today", today, "--json", *args[1:]]
        out = subprocess.run(cmd, capture_output=True, text=True)
        return out.returncode, json.loads(out.stdout)

    def open_project(self, pid="trial", end="2030-05-31"):
        code, _ = self.run_gate("open", "--id", pid, "--purpose", "try a scheduling tool", "--owner", "dana",
                                "--start", "2030-03-01", "--end", end, "--expected", "12", "--stop", "if unused")
        self.assertEqual(code, 0)

    def reserve(self, amount, kind="once", what="one month of a tool", pid="trial", date="2030-03-10"):
        return self.run_gate("reserve", "--project", pid, "--what", what, "--vendor", "toolmaker",
                             "--amount", amount, "--kind", kind, "--by", "agent", "--date", date)

    def test_reserve_inside_limits_prints_allow(self):
        self.open_project()
        code, out = self.reserve("9.50")
        self.assertEqual((code, out["verdict"]), (0, "ALLOW"))

    def test_project_limit_refuses_and_records_nothing(self):
        self.open_project()
        self.assertEqual(self.reserve("10")[0], 0)
        code, out = self.reserve("6")
        self.assertEqual((code, out["verdict"]), (3, "REFUSED"))
        with open(self.ledger, encoding="utf-8") as f:
            self.assertEqual(len(json.load(f)["reservations"]), 1)

    def test_monthly_plan_counts_every_month_until_project_end(self):
        self.open_project()
        code, out = self.reserve("6", kind="monthly")
        self.assertEqual(code, 3, out)
        self.assertEqual(self.reserve("5", kind="monthly")[0], 0)

    def test_month_limit_counts_all_projects(self):
        self.open_project("a")
        self.open_project("b")
        self.assertEqual(self.reserve("12", pid="a")[0], 0)
        code, out = self.reserve("9", pid="b")
        self.assertEqual((code, out["verdict"]), (3, "REFUSED"))
        self.assertEqual(self.reserve("9", pid="b", date="2030-04-02")[0], 0)

    def test_never_for_words_refuse(self):
        self.open_project()
        code, out = self.reserve("3", what="annual plan for a tool")
        self.assertEqual((code, out["verdict"]), (3, "REFUSED"))

    def test_charge_over_reserved_amount_needs_attention(self):
        self.open_project()
        self.reserve("5")
        code, out = self.run_gate("charge", "--reservation", "trial/r1", "--amount", "5.40", "--date",
                                  "2030-03-11", "--receipt", "invoice 17", "--by", "agent")
        self.assertEqual((code, out["verdict"]), (4, "attention"))

    def test_status_flags_monthly_plan_running_after_project_end(self):
        self.open_project(end="2030-03-31")
        self.reserve("4", kind="monthly")
        code, out = self.run_gate("status", today="2030-04-15")
        self.assertEqual(code, 4, out)
        self.assertIn("still runs", out["message"])

    def test_missing_budget_file_is_an_error_not_an_allow(self):
        os.remove(self.budget)
        code, out = self.run_gate("status")
        self.assertEqual((code, out["verdict"]), (2, "error"))


if __name__ == "__main__":
    unittest.main()
