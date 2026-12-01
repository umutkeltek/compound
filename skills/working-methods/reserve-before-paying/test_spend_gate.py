"""Tests for spend_gate.py. Run: python3 -I -m unittest discover -v -s <this folder>

The clock is pinned by replacing spend_gate.real_today, so every test knows what
"today" is. Amounts are written without a currency on purpose.
"""

import os
import io
import json
import types
import datetime
import tempfile
import unittest
import contextlib
from pathlib import Path

TOOL = Path(__file__).resolve().with_name("spend_gate.py")


def fresh_tool():
    module = types.ModuleType("spend_gate_under_test")
    module.__file__ = str(TOOL)
    exec(compile(TOOL.read_text(encoding="utf-8"), str(TOOL), "exec"), module.__dict__)
    return module


class GateCase(unittest.TestCase):
    maxDiff = None

    def setUp(self):
        self.tool = fresh_tool()
        self.scratch = tempfile.TemporaryDirectory()
        self.home = os.path.realpath(self.scratch.name)
        self.budget = os.path.join(self.home, "budget.json")
        self.ledger = os.path.join(self.home, "spend-ledger.json")
        self.set_budget()
        self.set_today("2030-03-10")

    def tearDown(self):
        self.scratch.cleanup()

    def set_budget(self, **changes):
        limits = {"currency": "EUR", "month_limit": 20, "project_limit": 15,
                  "kinds": ["once", "monthly"], "never_for": ["annual", "yearly"]}
        limits.update(changes)
        with open(self.budget, "w", encoding="utf-8") as handle:
            json.dump(limits, handle)

    def set_today(self, text):
        day = datetime.date.fromisoformat(text)
        self.tool.real_today = lambda: day

    def gate(self, command, *rest, budget=None):
        printed, warned = io.StringIO(), io.StringIO()
        argv = [command, "--budget", budget or self.budget, "--json", *rest]
        with contextlib.redirect_stdout(printed), contextlib.redirect_stderr(warned):
            code = self.tool.main(argv)
        answer = json.loads(printed.getvalue())
        self.assertEqual(code, answer["exit"])
        return code, answer

    def open_project(self, name="trial", start="2030-03-01", end="2030-05-31", expected="12"):
        code, answer = self.gate("open", "--id", name, "--purpose", "try a scheduling tool", "--owner", "dana",
                                 "--start", start, "--end", end, "--expected", expected, "--stop", "if unused")
        self.assertEqual(code, 0, answer)

    def reserve(self, amount, kind="once", what="one month of a tool", project="trial", date=None):
        rest = ["--project", project, "--what", what, "--vendor", "toolmaker", "--amount", amount,
                "--kind", kind, "--by", "agent"]
        if date:
            rest += ["--date", date]
        return self.gate("reserve", *rest)

    def charge(self, rid, amount, date):
        return self.gate("charge", "--reservation", rid, "--amount", amount, "--date", date,
                         "--receipt", "invoice 17", "--by", "agent")

    def reservations(self):
        if not os.path.exists(self.ledger):
            return []
        with open(self.ledger, encoding="utf-8") as handle:
            return json.load(handle)["reservations"]

    def assertRefused(self, result):
        code, answer = result
        self.assertEqual((code, answer["verdict"]), (3, "REFUSED"), answer)
        return answer

    def assertSetupError(self, result):
        code, answer = result
        self.assertEqual((code, answer["verdict"]), (2, "ERROR"), answer)
        self.assertNotIn("\n", answer["message"])
        return answer


class Basics(GateCase):
    def test_reserve_inside_limits_prints_allow(self):
        self.open_project()
        code, answer = self.reserve("9.50")
        self.assertEqual((code, answer["verdict"]), (0, "ALLOW"))

    def test_project_limit_refuses_and_records_nothing(self):
        self.open_project()
        self.assertEqual(self.reserve("10")[0], 0)
        self.assertRefused(self.reserve("6"))
        self.assertEqual(len(self.reservations()), 1)

    def test_monthly_plan_counts_every_month_to_the_planned_end(self):
        self.open_project()
        self.assertRefused(self.reserve("6", kind="monthly"))
        self.assertEqual(self.reserve("5", kind="monthly")[0], 0)

    def test_month_limit_counts_all_projects(self):
        self.open_project("a")
        self.open_project("b")
        self.assertEqual(self.reserve("12", project="a")[0], 0)
        self.assertRefused(self.reserve("9", project="b"))

    def test_status_flags_monthly_plan_running_after_project_end(self):
        self.open_project(end="2030-03-31")
        self.reserve("4", kind="monthly")
        self.set_today("2030-04-15")
        code, answer = self.gate("status")
        self.assertEqual(code, 4, answer)
        self.assertIn("still runs", answer["message"])

    def test_missing_budget_file_is_an_error_not_an_allow(self):
        os.remove(self.budget)
        self.assertSetupError(self.gate("status"))


class CaseADateDodge(GateCase):
    def test_a_reserve_in_another_month_is_refused_while_this_month_is_full(self):
        self.set_budget(project_limit=100)
        self.open_project()
        self.assertEqual(self.reserve("20")[0], 0)
        answer = self.assertRefused(self.reserve("5", date="2030-04-02"))
        self.assertIn("2030-03", answer["message"])

    def test_a_reserve_dated_before_this_month_is_refused(self):
        self.set_budget(project_limit=100)
        self.open_project(start="2030-01-01")
        self.assertRefused(self.reserve("5", date="2030-02-27"))
        self.assertEqual(self.reservations(), [])

    def test_a_charge_dated_today_on_next_months_reservation_is_flagged(self):
        self.set_budget(project_limit=100)
        self.open_project()
        self.assertEqual(self.reserve("5", date="2030-04-02")[0], 0)
        self.assertEqual(self.reserve("18")[0], 0)
        code, answer = self.charge("trial/r1", "5", "2030-03-10")
        self.assertEqual((code, answer["verdict"]), (4, "NOTICE"), answer)
        self.assertIn("2030-03 is now over its month limit", answer["message"])


class CaseBProjectPastItsEnd(GateCase):
    def test_b_once_and_monthly_are_refused_after_the_end(self):
        self.open_project(end="2030-03-31")
        self.set_today("2030-04-15")
        for kind in ("once", "monthly"):
            answer = self.assertRefused(self.reserve("2", kind=kind))
            self.assertIn("close it, or open a new project", answer["message"])
        self.assertEqual(self.reservations(), [])


class CaseCPlanAfterTheEnd(GateCase):
    def test_c_monthly_plan_starting_after_the_planned_end_is_refused(self):
        self.open_project(end="2030-04-30")
        self.assertRefused(self.reserve("2", kind="monthly", date="2030-05-03"))
        self.assertRefused(self.reserve("2", kind="once", date="2030-05-03"))
        self.assertEqual(self.reservations(), [])


class CaseDPlanThatKeepsRunning(GateCase):
    def test_d_uncancelled_plan_counts_every_month_through_today(self):
        self.set_budget(project_limit=100)
        self.open_project(end="2030-03-31")
        self.assertEqual(self.reserve("4", kind="monthly")[0], 0)
        self.set_today("2030-06-15")
        code, answer = self.gate("status")
        self.assertEqual(code, 4, answer)
        self.assertEqual(answer["projects"], [{"id": "trial", "status": "open", "committed": "16.00"}])


class CaseEBackDatedCancel(GateCase):
    def test_e_cancel_before_the_reservation_is_refused(self):
        self.open_project()
        self.reserve("4", kind="monthly", date="2030-03-20")
        self.assertRefused(self.gate("cancel", "--reservation", "trial/r1", "--date", "2030-03-15",
                                     "--evidence", "mail from the vendor", "--by", "agent"))
        self.assertEqual(self.reservations()[0]["status"], "reserved")

    def test_e_cancel_before_a_recorded_payment_is_refused(self):
        self.open_project()
        self.reserve("4", kind="monthly")
        self.charge("trial/r1", "4", "2030-04-02")
        self.assertRefused(self.gate("cancel", "--reservation", "trial/r1", "--date", "2030-03-20",
                                     "--evidence", "mail from the vendor", "--by", "agent"))
        code, answer = self.gate("cancel", "--reservation", "trial/r1", "--date", "2030-04-05",
                                 "--evidence", "mail from the vendor", "--by", "agent")
        self.assertEqual(code, 0, answer)


class CaseFChargeAboveReservation(GateCase):
    def test_f_monthly_charge_above_the_reservation_counts_the_larger(self):
        self.open_project(end="2030-04-30")
        self.assertEqual(self.reserve("4", kind="monthly")[0], 0)
        code, answer = self.charge("trial/r1", "7", "2030-03-11")
        self.assertEqual(code, 4, answer)
        self.assertRefused(self.reserve("5"))
        code, answer = self.gate("status")
        self.assertEqual(answer["projects"][0]["committed"], "11.00")

    def test_f_once_charge_above_the_reservation_counts_the_larger(self):
        self.open_project()
        self.reserve("5")
        self.charge("trial/r1", "9", "2030-03-11")
        self.assertRefused(self.reserve("7"))
        self.assertEqual(self.reserve("6")[0], 0)


class CaseGOneLedgerPerBudget(GateCase):
    def test_g_another_working_folder_uses_the_same_ledger(self):
        first, second = os.path.join(self.home, "one"), os.path.join(self.home, "two")
        os.mkdir(first)
        os.mkdir(second)
        here = os.getcwd()
        try:
            os.chdir(first)
            self.open_project()
            self.assertEqual(self.reserve("10")[0], 0)
            os.chdir(second)
            self.gate("open", "--id", "trial", "--purpose", "p", "--owner", "dana", "--start", "2030-03-01",
                      "--end", "2030-05-31", "--expected", "12", "--stop", "s")
            self.assertRefused(self.reserve("10"))
        finally:
            os.chdir(here)
        self.assertTrue(os.path.exists(self.ledger))

    def test_g_budget_reached_through_a_linked_folder_shares_the_ledger(self):
        link = os.path.join(self.home, "alias")
        os.mkdir(os.path.join(self.home, "real"))
        os.symlink(os.path.join(self.home, "real"), link)
        os.replace(self.budget, os.path.join(self.home, "real", "budget.json"))
        direct = os.path.join(self.home, "real", "budget.json")
        self.gate("open", "--id", "trial", "--purpose", "p", "--owner", "dana", "--start", "2030-03-01",
                  "--end", "2030-05-31", "--expected", "12", "--stop", "s", budget=direct)
        rest = ["--project", "trial", "--what", "w", "--vendor", "v", "--amount", "10", "--kind", "once",
                "--by", "agent"]
        self.assertEqual(self.gate("reserve", *rest, budget=direct)[0], 0)
        self.assertRefused(self.gate("reserve", *rest, budget=os.path.join(link, "budget.json")))

    def test_g_budget_that_is_a_symlink_is_refused(self):
        target = os.path.join(self.home, "elsewhere.json")
        os.replace(self.budget, target)
        os.symlink(target, self.budget)
        self.assertSetupError(self.gate("status"))

    def test_g_ledger_that_is_a_symlink_is_refused(self):
        target = os.path.join(self.home, "other-ledger.json")
        with open(target, "w", encoding="utf-8") as handle:
            handle.write("{}")
        os.symlink(target, self.ledger)
        self.assertSetupError(self.gate("open", "--id", "x", "--purpose", "p", "--owner", "o", "--start",
                                        "2030-03-01", "--end", "2030-03-31", "--expected", "1", "--stop", "s"))


class CaseHNoFileLocking(GateCase):
    def test_h_without_file_locking_reserve_is_refused(self):
        self.open_project()
        self.tool.fcntl = None
        answer = self.assertSetupError(self.reserve("5"))
        self.assertIn("no file locking", answer["message"])
        self.assertEqual(self.reservations(), [])


class CaseIOddInput(GateCase):
    def test_i_odd_amounts_end_in_a_plain_error(self):
        self.open_project()
        for amount in ("NaN", "nan", "Infinity", "-inf", "-5", "0", "0.00", "1e3", "1.234", "5,00",
                       "1" * 400, "", " ", "١٢"):
            with self.subTest(amount=amount):
                self.assertSetupError(self.reserve(amount))
        self.assertEqual(self.reservations(), [])

    def test_i_empty_or_torn_ledger_is_a_plain_error(self):
        self.open_project()
        for body in ("", "{\"format\": \"spend-gate/2\", \"projects\": [", "[]", "5",
                     "{\"format\": \"spend-gate/2\", \"projects\": [], \"reservations\": [{}], \"events\": []}"):
            with self.subTest(body=body):
                with open(self.ledger, "w", encoding="utf-8") as handle:
                    handle.write(body)
                self.assertSetupError(self.reserve("5"))
                self.assertSetupError(self.gate("status"))

    def test_i_budget_of_the_wrong_shape_is_a_plain_error(self):
        for body in ("5", "[]", "\"80\"", "{\"currency\": \"EUR\", \"month_limit\": NaN, \"project_limit\": 3}",
                     "{\"currency\": \"EUR\", \"month_limit\": true, \"project_limit\": 3}",
                     "{\"currency\": \"EUR\", \"month_limit\": -4, \"project_limit\": 3}",
                     "{\"currency\": 7, \"month_limit\": 4, \"project_limit\": 3}", ""):
            with self.subTest(body=body):
                with open(self.budget, "w", encoding="utf-8") as handle:
                    handle.write(body)
                self.assertSetupError(self.gate("status"))
        with open(self.budget, "wb") as handle:
            handle.write(b"\xff\xfe{")
        self.assertSetupError(self.gate("status"))

    def test_i_budget_that_is_a_folder_is_a_plain_error(self):
        os.remove(self.budget)
        os.mkdir(self.budget)
        self.assertSetupError(self.gate("status"))

    def test_i_bad_dates_and_missing_options_are_plain_errors(self):
        self.open_project()
        self.assertSetupError(self.reserve("5", date="2030-02-30"))
        self.assertSetupError(self.reserve("5", date="next week"))
        self.assertSetupError(self.gate("reserve", "--project", "trial"))
        self.assertSetupError(self.gate("open", "--id", "a/b", "--purpose", "p", "--owner", "o", "--start",
                                        "2030-03-01", "--end", "2030-03-31", "--expected", "1", "--stop", "s"))


class CaseJNeverForWords(GateCase):
    def test_j_never_for_reads_what_and_vendor_only(self):
        self.open_project()
        self.assertRefused(self.reserve("3", what="Annual plan for a tool"))
        code, answer = self.gate("reserve", "--project", "trial", "--what", "team plan", "--vendor",
                                 "Yearly Tools Ltd", "--amount", "3", "--kind", "once", "--by", "agent")
        self.assertEqual(code, 3, answer)
        self.assertEqual(self.reserve("3", what="12 months, paid up front")[0], 0)


if __name__ == "__main__":
    unittest.main()
