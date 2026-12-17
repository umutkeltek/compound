"""Bounded recovery fixtures: never contact or restart a real service."""
import datetime
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import signal
import tempfile
import time
import unittest
from unittest.mock import patch
from urllib.parse import urlunparse

spec = importlib.util.spec_from_file_location("memory_service", Path(__file__).with_name("memory-service.py"))
service = importlib.util.module_from_spec(spec)
spec.loader.exec_module(service)

LOCAL_ENDPOINT = urlunparse(("http", "127.0.0.1:11434", "/v1", "", "", ""))
READY = {"status": "ready", "backends": [{"status": "ready", "base_url": LOCAL_ENDPOINT, "identity": "ollama:fixture:2:f32"}]}
DOWN = {"status": "backend_unavailable", "backends": [{"status": "process_unavailable", "recovery_eligible": True, "base_url": LOCAL_ENDPOINT, "identity": "ollama:fixture:2:f32"}]}


class RecoveryTests(unittest.TestCase):
    def test_ready_never_restarts_or_reads_history(self):
        with patch.object(service, "backend_health", return_value=READY), patch.object(service.subprocess, "run") as run:
            service.recover_backend(Path("/fixture/bin/compound"), Path("/fixture/home"))
            run.assert_not_called()

    def invoke_down(self, after=None, active=False, budget=None, restart_code=0):
        def command(args, **kwargs):
            if args[1] == "print":
                return subprocess.CompletedProcess(args, 0, "program = /fixture/bin/ollama\nstate = running\n", "")
            if args[1] == "kickstart":
                self.kills += 1
                return subprocess.CompletedProcess(args, restart_code)
            self.fail("unexpected command: " + str(args))
        self.kills = 0
        return (
            patch.object(service, "backend_health", side_effect=[DOWN] + (after or [DOWN, DOWN, DOWN])),
            patch.object(service, "refresh_active", return_value=active),
            patch.object(service, "recovery_budget", side_effect=budget),
            patch.object(service.subprocess, "run", side_effect=command),
            patch.object(service.time, "sleep"),
            patch.object(service, "require_admitted_refresh"),
        )

    def test_one_restart_then_retrieval_can_continue(self):
        patches = self.invoke_down([READY])
        with patches[0] as probe, patches[1], patches[2], patches[3], patches[4], patches[5]:
            service.recover_backend(Path("/fixture/bin/compound"), Path("/fixture/home"))
            self.assertEqual(probe.call_count, 2)
            self.assertEqual(self.kills, 1)

    def test_exhaustion_stops_after_one_restart_three_probes(self):
        patches = self.invoke_down()
        with patches[0] as probe, patches[1], patches[2], patches[3], patches[4], patches[5]:
            with self.assertRaisesRegex(RuntimeError, "exhausted"):
                service.recover_backend(Path("/fixture/bin/compound"), Path("/fixture/home"))
            self.assertEqual(self.kills, 1)
            self.assertEqual(probe.call_count, 4)

    def test_active_refresh_and_cooldown_never_restart(self):
        for active, budget, expected in [(True, None, "active memory refresh"), (False, RuntimeError("cooldown"), "cooldown")]:
            patches = self.invoke_down(active=active, budget=budget)
            with patches[0], patches[1], patches[2], patches[3], patches[4], patches[5]:
                with self.assertRaisesRegex(RuntimeError, expected):
                    service.recover_backend(Path("/fixture/bin/compound"), Path("/fixture/home"))
                self.assertEqual(self.kills, 0)

    def test_missing_incompatible_or_custom_owner_never_restart(self):
        for status, base in [("model_missing", LOCAL_ENDPOINT), ("incompatible", LOCAL_ENDPOINT), ("model_changed", LOCAL_ENDPOINT), ("process_unavailable", "http://backend.invalid/v1")]:
            report = {"status": "backend_unavailable", "backends": [{"status": status, "base_url": base}]}
            with patch.object(service, "backend_health", return_value=report), patch.object(service.subprocess, "run") as run:
                with self.assertRaises(RuntimeError):
                    service.recover_backend(Path("/fixture/bin/compound"), Path("/fixture/home"))
                run.assert_not_called()

    def test_sanitized_or_generic_endpoint_without_ownership_never_restarts(self):
        for eligibility in (False, None):
            report = {"status": "backend_unavailable", "backends": [{"status": "process_unhealthy", "base_url": LOCAL_ENDPOINT}]}
            if eligibility is not None:
                report["backends"][0]["recovery_eligible"] = eligibility
            with patch.object(service, "backend_health", return_value=report), patch.object(service.subprocess, "run") as run:
                with self.assertRaisesRegex(RuntimeError, "approved service owner"):
                    service.recover_backend(Path("/fixture/bin/compound"), Path("/fixture/home"))
                run.assert_not_called()

    def test_persistent_budget_survives_new_service_process(self):
        now = service.time.time()
        with tempfile.TemporaryDirectory() as tmp:
            home = Path(tmp)
            directory = home / "run_attempts"
            directory.mkdir()
            ids = []
            def add(seconds):
                rid = "ratt_fixture_" + str(len(ids))
                ids.append(rid)
                when = datetime.datetime.fromtimestamp(now - seconds, datetime.timezone.utc).isoformat()
                (directory / (rid + ".json")).write_text(json.dumps({"created_at": when, "origin": "harness_execution", "status": "failed"}))
                (directory / (rid + ".transcript")).write_text("stdout: " + service.RECOVERY_MARKER + str(now - seconds) + "\n")
            base = service.work_id(home)
            successor = service.work_id(home, 2)
            records = {
                base: {"id": base, "owner": service.ACTOR, "state": "failed", "run_attempt_ids": ids},
                successor: {"id": successor, "owner": service.ACTOR, "state": "running"},
            }
            with patch.object(service, "show_work", side_effect=lambda _, wid: records.get(wid)):
                service.recovery_budget(Path("/fixture/bin/compound"), home, now)
                add(60)
                with self.assertRaisesRegex(RuntimeError, "cooldown"):
                    service.recovery_budget(Path("/fixture/bin/compound"), home, now)
                add(3600)
                add(7200)
                with self.assertRaisesRegex(RuntimeError, "daily"):
                    service.recovery_budget(Path("/fixture/bin/compound"), home, now)

    def test_refresh_outage_is_error_not_empty_success(self):
        with patch.object(service, "require_admitted_refresh"), patch.object(service, "recover_backend", side_effect=RuntimeError("backend_unavailable")), patch.object(service.subprocess, "run") as run:
            with self.assertRaisesRegex(RuntimeError, "backend_unavailable"):
                service.refresh(Path("/fixture/bin/compound"), Path("/fixture/home"))
            run.assert_not_called()

    def test_index_failure_is_reported_separately(self):
        with patch.object(service, "require_admitted_refresh"), patch.object(service, "recover_backend"), patch.object(service.subprocess, "run", return_value=subprocess.CompletedProcess([], 1)):
            with self.assertRaisesRegex(RuntimeError, "indexing_degraded"):
                service.refresh(Path("/fixture/bin/compound"), Path("/fixture/home"))

    def test_admission_requires_current_native_work_and_attempt(self):
        now = datetime.datetime.now(datetime.timezone.utc).isoformat()
        with tempfile.TemporaryDirectory() as tmp:
            home = Path(tmp)
            (home / "run_attempts").mkdir()
            rid = "ratt_fixture_current"
            path = home / "run_attempts" / (rid + ".json")
            record = {"id": service.work_id(home), "state": "running", "owner": service.ACTOR,
                      "run_ids": ["act_fixture"], "policy_decision_id": "pol_fixture"}
            attempt = {"work_id": record["id"], "origin": "harness_execution", "status": "running",
                       "action_intent_id": "act_fixture", "created_at": now}
            path.write_text(json.dumps(attempt))
            with patch.dict(service.os.environ, {"COMPOUND_RUN_ATTEMPT_ID": rid}), patch.object(service, "show_work", side_effect=lambda _, wid: record if wid == record["id"] else None):
                service.require_admitted_refresh(Path("/fixture/bin/compound"), home)
                record["run_ids"] = ["act_changed"]
                with self.assertRaisesRegex(RuntimeError, "reservation changed"):
                    service.require_admitted_refresh(Path("/fixture/bin/compound"), home)
            with patch.dict(service.os.environ, {}, clear=True):
                with self.assertRaisesRegex(RuntimeError, "governed"):
                    service.require_admitted_refresh(Path("/fixture/bin/compound"), home)



class HelperAdmissionTests(unittest.TestCase):
    binary = Path("/fixture/bin/compound")
    def setUp(self):
        self._home = tempfile.TemporaryDirectory()
        self.addCleanup(self._home.cleanup)
        self.home = Path(self._home.name)

    workspace = Path("/fixture/workspace")

    def record(self, state="ready", revision=1):
        base = service.work_id(self.home)
        wid = base if revision == 1 else f"{base}_r{revision}"
        return {"id": wid, "owner": service.ACTOR, "state": state}

    def show_base(self, record):
        return patch.object(service, "show_work", side_effect=lambda _, wid: record if wid == service.work_id(self.home) else None)

    def test_explicit_start_claims_only_existing_ready_work_then_executes(self):
        record = self.record()
        commands = []
        def command(binary, args, **kwargs):
            commands.append(args)
            if args[:2] == ["work", "claim"]:
                self.assertEqual(args, ["work", "claim", record["id"], "--by", service.ACTOR])
                record["state"] = "claimed"
        with self.show_base(record), patch.object(service, "run", side_effect=command):
            service.tick(self.binary, self.home, self.workspace, start=True)
        self.assertEqual([args[1] for args in commands], ["claim", "advance"])
        self.assertNotIn("--resume-verifying", commands[-1])
        self.assertIn("refresh", commands[-1])

    def test_guard_confirms_only_idle_samples_still_overdue_under_lock(self):
        idle = dict(READY, indexing_status="stale", indexing_recheck=True)
        for report, runs in [(idle, 1), (READY, 0), (DOWN, 0), (dict(READY, indexing_status="stale"), 0)]:
            with self.subTest(report=report), self.show_base(self.record("verifying")), patch.object(
                    service, "backend_health", return_value=report), patch.object(service, "run") as run:
                service.tick(self.binary, self.home, self.workspace, confirm_idle=True)
                self.assertEqual(run.call_count, runs)
                if runs:
                    self.assertIn("refresh", run.call_args.args[1])

    def test_guard_keeps_a_busy_refresh_red_at_its_deadline(self):
        with patch.object(service.fcntl, "flock", side_effect=BlockingIOError), patch.object(
                service.time, "monotonic", side_effect=[0, 541]), patch.object(service, "run") as run:
            with self.assertRaisesRegex(RuntimeError, "active refresh"):
                service.tick(self.binary, self.home, self.workspace, confirm_idle=True)
            run.assert_not_called()

    def test_terminal_handoff_rechecks_generation_when_launch_lock_is_acquired(self):
        for generation, state, expected_advances in [
                ("pol_prior", "verifying", 0), ("pol_seen", "held", 0), ("pol_seen", "verifying", 1),
                ("pol_seen", "running", 0)]:
            record = dict(self.record(state), policy_decision_id=generation)
            with self.subTest(generation=generation, state=state), self.show_base(record), patch.object(service, "run") as run:
                service.tick(self.binary, self.home, self.workspace, after_generation="pol_seen")
                self.assertEqual(run.call_count, expected_advances)
                if expected_advances:
                    self.assertEqual(run.call_args.args[1][:2], ["work", "advance"])

    def test_ready_without_explicit_start_and_held_with_start_refuse(self):
        for state, start in [("ready", False), ("held", True)]:
            with self.subTest(state=state), self.show_base(self.record(state)), patch.object(service, "run") as run:
                with self.assertRaises(RuntimeError):
                    service.tick(self.binary, self.home, self.workspace, start=start)
                run.assert_not_called()

    def write_attempt(self, attempt):
        (self.home / "run_attempts" / (attempt["id"] + ".json")).write_text(json.dumps(attempt))
        (self.home / "run_attempts" / (attempt["id"] + ".transcript")).write_text("fixture transcript\n")

    def wedged(self, **overrides):
        (self.home / "run_attempts").mkdir(exist_ok=True)
        record = dict(self.record("running"), policy_decision_id="pol_running", run_ids=["act_prior", "act_running"],
                      run_attempt_ids=["ratt_20261214T135529Z_4bcd75aa"])
        attempt = {"id": "ratt_20261214T140640Z_7f80ca1d", "work_id": record["id"], "action_intent_id": "act_running",
                   "origin": "harness_execution", "status": "succeeded", "harness": "os-harness-entrypoints"}
        attempt.update(overrides)
        self.write_attempt(attempt)
        return record, attempt

    def advance_recorder(self, record, commands):
        def command(binary, args, **kwargs):
            commands.append((args, kwargs))
            if args[:2] == ["work", "advance"] and args[4] == "verifying":
                record["state"] = "verifying"
        return command

    def test_tick_replays_a_dropped_finalization_then_resumes_the_normal_refresh(self):
        record, attempt = self.wedged()
        self.write_attempt({"id": "ratt_20261214T140900Z_ffffffff", "work_id": "work_unrelated",
                            "action_intent_id": "act_running", "origin": "harness_execution", "status": "succeeded"})
        commands = []
        with self.show_base(record), patch.object(service, "run", side_effect=self.advance_recorder(record, commands)):
            service.tick(self.binary, self.home, self.workspace)
        self.assertEqual([args[4] for args, _ in commands], ["verifying", "running"])
        settle, settle_options = commands[0]
        self.assertEqual(settle, [
            "work", "advance", record["id"], "--to", "verifying", "--by", service.ACTOR,
            "--expected-work-state", "running", "--expected-policy-decision", "pol_running",
            "--expected-action-intent", "act_running", "--run-attempt", attempt["id"],
            "--note", "harness os-harness-entrypoints succeeded; finalization replayed by the memory service tick",
            "--verification", str(self.home / "run_attempts" / (attempt["id"] + ".transcript"))])
        self.assertEqual(settle_options, {"timeout": service.SETTLE_TIMEOUT, "lock_fd": commands[1][1]["lock_fd"]})
        launch, launch_options = commands[1]
        self.assertNotIn("--execute", settle)
        self.assertIn("--execute", launch)
        self.assertIn("--resume-verifying", launch)
        self.assertIn("refresh", launch)
        self.assertEqual(launch_options["timeout"], 540)
        self.assertIsNotNone(launch_options["lock_fd"])

    def test_guard_confirmation_heals_the_same_wedge(self):
        record, _ = self.wedged()
        commands = []
        with self.show_base(record), patch.object(service, "backend_health", return_value=dict(
                READY, indexing_status="stale", indexing_recheck=True)), patch.object(
                service, "run", side_effect=self.advance_recorder(record, commands)):
            service.tick(self.binary, self.home, self.workspace, confirm_idle=True)
        self.assertEqual([args[4] for args, _ in commands], ["verifying", "running"])
        self.assertIn("--resume-verifying", commands[1][0])
        self.assertIn("refresh", commands[1][0])

    def test_settling_previous_work_does_not_charge_execution(self):
        for recovery_only, expected in [(False, 540), (True, 240)]:
            record, _ = self.wedged()
            commands = []
            with self.subTest(recovery_only=recovery_only), self.show_base(record), patch.object(
                    service, "run", side_effect=self.advance_recorder(record, commands)), patch.object(
                    service.time, "monotonic", side_effect=[0, 100, 209]):
                service.tick(self.binary, self.home, self.workspace, recovery_only=recovery_only)
            self.assertEqual(commands[1][1]["timeout"], expected)

    def simulate_launch(self, start, finish, closed, expected_stop=None):
        record, attempt = self.wedged(status="pending")
        record.update(state="verifying", run_ids=["act_prior"])
        elapsed = 0
        epoch = datetime.datetime(2026, 12, 14, 14, 6, 40, tzinfo=datetime.timezone.utc)
        def instant(seconds):
            return epoch + datetime.timedelta(seconds=seconds)
        def stamp(seconds):
            return instant(seconds).isoformat().replace("+00:00", "Z")
        directory = self.home / "run_attempts" / "launch"
        directory.mkdir(exist_ok=True)
        def wait(timeout):
            nonlocal elapsed
            if process.terminate.called:
                return
            elapsed = min(elapsed + timeout, closed)
            if elapsed >= closed:
                return
            record.update(state="running", run_ids=["act_prior", "act_running"])
            if elapsed >= start:
                evidence = {"kind": "committed", "attempt_id": attempt["id"], "at": stamp(start)}
                (directory / (attempt["id"] + ".committed.json")).write_text(json.dumps(evidence))
                attempt.update(status="running")
            if elapsed >= finish:
                attempt.update(status="succeeded", completed_at=stamp(finish))
            self.write_attempt(attempt)
            raise subprocess.TimeoutExpired("advance", timeout)
        with self.show_base(record), patch.object(service.subprocess, "Popen") as popen, patch.object(
                service.time, "monotonic", side_effect=lambda: elapsed), patch.object(
                service, "utc_now", side_effect=lambda: instant(elapsed)):
            process = popen.return_value.__enter__.return_value
            process.returncode = 0
            process.communicate.side_effect = wait
            if expected_stop is None:
                service.tick(self.binary, self.home, self.workspace)
                process.terminate.assert_not_called()
            else:
                with self.assertRaisesRegex(RuntimeError, "deadline exceeded"):
                    service.tick(self.binary, self.home, self.workspace)
                process.terminate.assert_called_once()
                self.assertEqual(elapsed, expected_stop)

    def test_admission_wait_does_not_use_refresh_time(self):
        self.simulate_launch(471, 640, 660)

    def test_still_waiting_at_nine_minutes_then_full_refresh(self):
        self.simulate_launch(650, 1120, 1150)

    def test_close_after_success_has_its_own_grace(self):
        self.simulate_launch(0, 470, 650)

    def test_hung_refresh_still_stops_after_execution_budget(self):
        self.simulate_launch(471, 2000, 2100, expected_stop=1011)

    def test_unstarted_admission_is_bounded(self):
        self.simulate_launch(2000, 2100, 2200, expected_stop=900)

    def test_failed_reservation_releases_without_sweep_or_success_credit(self):
        record, attempt = self.wedged(status="failed", completed_at="2026-12-15T20:36:04.836015Z")
        now = datetime.datetime.fromisoformat("2026-12-15T20:38:04.836015+00:00")
        commands = []
        with self.show_base(record), patch.object(service, "utc_now", return_value=now), patch.object(
                service, "run", side_effect=self.advance_recorder(record, commands)):
            service.tick(self.binary, self.home, self.workspace)
        self.assertEqual(len(commands), 2)
        release, launch = (cmd for cmd, opts in commands)
        self.assertEqual(release[:13], [
            "work", "advance", record["id"], "--to", "verifying", "--by", service.ACTOR,
            "--expected-work-state", "running", "--expected-policy-decision", "pol_running",
            "--expected-action-intent", "act_running"])
        self.assertIn(attempt["id"], release[-1])
        self.assertNotIn("--run-attempt", release)
        self.assertNotIn("--verification", release)
        self.assertIn("--resume-verifying", launch)
        self.assertIn("refresh", launch)

    def test_failed_release_needs_a_valid_old_completion(self):
        now = datetime.datetime.fromisoformat("2026-12-15T20:38:04+00:00")
        for stamp in (None, "bad", "2026-12-15T20:36:04.000000001Z", "2026-12-15T20:36:04.000001Z", "2026-12-15T21:00:00Z",
                      "2026-02-30T00:00:00Z", 7):
            record, _ = self.wedged(status="failed", completed_at=stamp, created_at="2026-12-14T14:06:40Z")
            with self.subTest(stamp=stamp), patch.object(service, "utc_now", return_value=now):
                self.assert_settle_refused(record)

    def test_native_variable_precision_launch_clock(self):
        now = datetime.datetime.fromisoformat("2026-12-15T20:38:04.707490+00:00")
        for fraction in ("7", "70", "700", "7000", "70000", "700000", "700000000"):
            with self.subTest(fraction=fraction):
                self.assertAlmostEqual(service.age_seconds("2026-12-15T20:36:04." + fraction + "Z", now), 120.00749)

    def test_running_handoff_checks_generation_under_lock(self):
        for state, generation, expected in [("running", "pol_running", 2), ("running", "pol_prior", 0),
                                            ("verifying", "pol_running", 0), ("held", "pol_running", 0)]:
            record, _ = self.wedged()
            record["state"] = state
            commands = []
            with self.subTest(state=state, generation=generation), self.show_base(record), patch.object(
                    service, "run", side_effect=self.advance_recorder(record, commands)):
                service.tick(self.binary, self.home, self.workspace, running_generation=generation)
            self.assertEqual(len(commands), expected)

    def test_running_work_without_one_succeeded_reserved_attempt_is_still_refused(self):
        for label, change in [
            ("live", {"status": "running"}), ("pending", {"status": "pending"}), ("failed", {"status": "failed"}),
            ("abandoned", {"status": "abandoned"}), ("superseded", {"status": "superseded"}),
            ("claim origin", {"origin": "claim"}), ("another reservation", {"action_intent_id": "act_prior"}),
            ("another work", {"work_id": "work_unrelated"}),
        ]:
            record, _ = self.wedged(**change)
            with self.subTest(label), self.show_base(record), patch.object(service, "run") as run:
                with self.assertRaisesRegex(RuntimeError, "maintenance work is running; no automatic takeover"):
                    service.tick(self.binary, self.home, self.workspace)
                run.assert_not_called()
                self.assertEqual(record["state"], "running")
        for label, build in [
            ("missing", lambda record: os.remove(self.home / "run_attempts" / "ratt_20261214T140640Z_7f80ca1d.json")),
            ("no reservation", lambda record: record.update(policy_decision_id="")),
            ("unreadable", lambda record: (self.home / "run_attempts" / "ratt_20261214T140640Z_7f80ca1d.json").write_text("{")),
            ("two reserved attempts", lambda record: self.write_attempt({
                "id": "ratt_20261214T140701Z_00000000", "work_id": record["id"],
                "action_intent_id": "act_running", "origin": "harness_execution", "status": "running"})),
        ]:
            with self.subTest(label):
                record, _ = self.wedged()
                build(record)
                with self.show_base(record), patch.object(service, "run") as run:
                    with self.assertRaisesRegex(RuntimeError, "maintenance work is running; no automatic takeover"):
                        service.tick(self.binary, self.home, self.workspace)
                    run.assert_not_called()

    def assert_settle_refused(self, record):
        with self.show_base(record), patch.object(service, "run") as run:
            with self.assertRaisesRegex(RuntimeError, "maintenance work is running"):
                service.tick(self.binary, self.home, self.workspace)
            run.assert_not_called()

    def test_tick_refuses_unreadable_second_candidate(self):
        record, _ = self.wedged()
        (self.home / "run_attempts" / "ratt_20261214T140701Z_00000000.json").write_text("{")
        self.assert_settle_refused(record)

    def test_tick_refuses_mismatched_attempt_id(self):
        record, attempt = self.wedged()
        path = self.home / "run_attempts" / (attempt["id"] + ".json")
        for wrong_id in ("ratt_20261214T140701Z_11111111", "../escape"):
            with self.subTest(wrong_id):
                path.write_text(json.dumps(dict(attempt, id=wrong_id)))
                self.assert_settle_refused(record)

    def test_tick_refuses_missing_action(self):
        record, _ = self.wedged(action_intent_id=None)
        record["run_ids"] = []
        self.assert_settle_refused(record)

    def test_tick_counts_other_attempts_in_the_same_second(self):
        record, attempt = self.wedged()
        record["run_attempt_ids"] = ["ratt_20261214T135529Z_ffffffff"]
        self.write_attempt(dict(attempt, id="ratt_20261214T135529Z_00000000", status="running"))
        self.assert_settle_refused(record)

    def test_running_work_is_refused_when_newer_attempts_exceed_the_bounded_scan(self):
        record, _ = self.wedged()
        for n in range(2):
            self.write_attempt({"id": "ratt_20261214T14%02d00Z_ffffffff" % (10 + n), "work_id": "work_unrelated"})
        with patch.object(service, "MAX_SETTLE_SCAN", 2), self.show_base(record), patch.object(service, "run") as run:
            with self.assertRaisesRegex(RuntimeError, "maintenance work is running; no automatic takeover"):
                service.tick(self.binary, self.home, self.workspace)
            run.assert_not_called()
        with patch.object(service, "MAX_SETTLE_SCAN", 3), self.show_base(record), patch.object(
                service, "run", side_effect=self.advance_recorder(record, [])):
            service.tick(self.binary, self.home, self.workspace)
        self.assertEqual(record["state"], "verifying")

    def test_settle_refused_by_native_policy_launches_nothing(self):
        record, _ = self.wedged()
        def refuse(binary, args, **kwargs):
            raise RuntimeError("Compound refused or failed: work advance")
        with self.show_base(record), patch.object(service, "run", side_effect=refuse) as run:
            with self.assertRaisesRegex(RuntimeError, "settle Compound refused or failed: work advance"):
                service.tick(self.binary, self.home, self.workspace)
        self.assertEqual(run.call_count, 1)
        self.assertEqual(run.call_args.args[1][:5], ["work", "advance", record["id"], "--to", "verifying"])
        self.assertEqual(record["state"], "running")

    def test_no_launch_when_the_settle_did_not_read_back_verifying(self):
        record, _ = self.wedged()
        with self.show_base(record), patch.object(service, "run") as run:
            with self.assertRaisesRegex(RuntimeError, "settle left the maintenance work in running"):
                service.tick(self.binary, self.home, self.workspace)
        self.assertEqual(run.call_count, 1)
        self.assertEqual(run.call_args.args[1][4], "verifying")

    def test_tick_releases_an_orphaned_refresh_then_resumes_the_normal_refresh(self):
        record, attempt = self.wedged(status="running", last_heartbeat_at="2026-12-15T05:29:00.073232666Z")
        commands = []
        now = service.datetime.datetime(2026, 12, 15, 8, 29, tzinfo=service.datetime.timezone.utc)
        with self.show_base(record), patch.object(service, "run", side_effect=self.advance_recorder(record, commands)), \
                patch.object(service, "utc_now", return_value=now):
            service.tick(self.binary, self.home, self.workspace)
        self.assertEqual([args[:2] for args, _ in commands], [["run-attempt", "sweep"], ["work", "advance"], ["work", "advance"]])
        self.assertEqual(commands[0][0], ["run-attempt", "sweep", "--attempt", attempt["id"], "--threshold", "900s"])
        release_args = commands[1][0]
        self.assertEqual(release_args[:13], [
            "work", "advance", record["id"], "--to", "verifying", "--by", service.ACTOR,
            "--expected-work-state", "running", "--expected-policy-decision", "pol_running",
            "--expected-action-intent", "act_running"])
        self.assertNotIn("--run-attempt", release_args)
        self.assertIn("silent 10800s", release_args[-1])
        self.assertIn("--resume-verifying", commands[2][0])
        self.assertIn("refresh", commands[2][0])

    def test_orphan_release_needs_a_long_silence(self):
        now = service.datetime.datetime(2026, 12, 15, 5, 40, tzinfo=service.datetime.timezone.utc)
        for label, change in [("recent heartbeat", {"last_heartbeat_at": "2026-12-15T05:29:00Z"}),
                              ("no time", {}), ("bad time", {"last_heartbeat_at": "yesterday"}),
                              ("future", {"last_heartbeat_at": "2026-12-15T06:00:00Z"}),
                              ("zero time", {"last_heartbeat_at": "0001-01-01T00:00:00Z"}),
                              ("finished failed", {"status": "failed", "last_heartbeat_at": "2026-12-15T01:00:00Z"})]:
            record, _ = self.wedged(**dict({"status": "running"}, **change))
            with self.subTest(label), self.show_base(record), patch.object(service, "run") as run, patch.object(service, "utc_now", return_value=now):
                with self.assertRaisesRegex(RuntimeError, "maintenance work is running; no automatic takeover"):
                    service.tick(self.binary, self.home, self.workspace)
                run.assert_not_called()

    def test_orphan_release_stops_when_the_sweep_is_refused(self):
        record, _ = self.wedged(status="running", last_heartbeat_at="2026-12-15T05:29:00Z")
        now = service.datetime.datetime(2026, 12, 15, 8, 29, tzinfo=service.datetime.timezone.utc)
        def refuse(binary, args, **kwargs):
            raise RuntimeError("Compound refused or failed: run-attempt sweep")
        with self.show_base(record), patch.object(service, "run", side_effect=refuse) as run, patch.object(service, "utc_now", return_value=now):
            with self.assertRaisesRegex(RuntimeError, "release Compound refused or failed: run-attempt sweep"):
                service.tick(self.binary, self.home, self.workspace)
        self.assertEqual(run.call_count, 1)
        self.assertEqual(record["state"], "running")

    def test_tick_refuses_wrong_owner_or_work_id_before_mutation(self):
        for state in ("ready", "claimed", "verifying"):
            for field, value in [("owner", "unrelated-actor"), ("id", "work_unrelated")]:
                record = self.record(state)
                record[field] = value
                with self.subTest(state=state, field=field), self.show_base(record), patch.object(service, "run") as run:
                    with self.assertRaises(RuntimeError):
                        service.tick(self.binary, self.home, self.workspace, start=True)
                    run.assert_not_called()

    def test_setup_admits_existing_ready_owner_without_replacement_or_refresh(self):
        record = self.record()
        commands = []
        def command(binary, args, **kwargs):
            commands.append(args)
            if args[:2] == ["work", "claim"]:
                record["state"] = "claimed"
        with self.show_base(record), patch.object(service, "run", side_effect=command):
            service.setup(self.binary, self.home, self.workspace, Path("/fixture/config.yaml"))
        self.assertEqual([args[1] for args in commands if args[0] == "work"], ["claim"])
        self.assertNotIn("refresh", [item for args in commands for item in args])

    def test_setup_creates_successor_once_and_tick_resumes_it(self):
        base = self.record("failed")
        successor = self.record("ready", revision=2)
        records = {base["id"]: base}
        commands = []

        def probe(args, **kwargs):
            self.assertEqual(args[1:3], ["work", "show"])
            wid = args[3]
            if wid not in records:
                return subprocess.CompletedProcess(args, 1, "", f"error: not found: {wid}.json: missing")
            return subprocess.CompletedProcess(args, 0, json.dumps(records[wid]), "")

        def command(binary, args, **kwargs):
            commands.append(args)
            if args[:2] == ["work", "create"]:
                records[args[3]] = successor
            if args[:2] == ["work", "advance"]:
                records[args[2]]["state"] = "verifying"

        config = Path("/fixture/config.yaml")
        with patch.object(service.subprocess, "run", side_effect=probe), patch.object(service, "run", side_effect=command):
            service.setup(self.binary, self.home, self.workspace, config)
            service.setup(self.binary, self.home, self.workspace, config)
            service.tick(self.binary, self.home, self.workspace)
        creates = [args for args in commands if args[:2] == ["work", "create"]]
        self.assertEqual(len(creates), 1)
        self.assertEqual(creates[0][2:4], ["--work-id", successor["id"]])
        self.assertEqual(creates[0][-2:], ["--rework-of", base["id"]])
        self.assertEqual(base["state"], "failed")
        self.assertIn(["work", "claim", successor["id"], "--by", service.ACTOR], commands)
        advances = [args for args in commands if args[:2] == ["work", "advance"]]
        self.assertEqual(len(advances), 2)
        self.assertEqual([args[2] for args in advances], [successor["id"], successor["id"]])
        self.assertEqual(advances[0][-2:], ["--", "/usr/bin/true"])
        self.assertIn("--resume-verifying", advances[1])
        self.assertIn("refresh", advances[1])

    def test_setup_held_or_wrong_identity_does_not_reconfigure_or_claim(self):
        for patch_record in [{"state": "held"}, {"owner": "unrelated-actor"}, {"id": "work_unrelated"}]:
            record = self.record()
            record.update(patch_record)
            with self.subTest(record=patch_record), self.show_base(record), patch.object(service, "run") as run:
                with self.assertRaises(RuntimeError):
                    service.setup(self.binary, self.home, self.workspace, Path("/fixture/config.yaml"))
                run.assert_not_called()

    def test_explicit_start_cannot_bypass_native_claim_refusal(self):
        with self.show_base(self.record()), patch.object(service, "run", side_effect=RuntimeError("native claim refused")) as run:
            with self.assertRaisesRegex(RuntimeError, "native claim refused"):
                service.tick(self.binary, self.home, self.workspace, start=True)
        self.assertEqual(run.call_count, 1)
        self.assertEqual(run.call_args_list[-1].args[1][:2], ["work", "claim"])

    def test_recovery_refuses_attempt_for_a_different_home_work(self):
        with tempfile.TemporaryDirectory() as tmp:
            home = Path(tmp)
            (home / "run_attempts").mkdir()
            rid = "ratt_fixture_foreign"
            record = {"id": "work_unrelated", "owner": service.ACTOR, "state": "running",
                      "run_ids": ["act_fixture"], "policy_decision_id": "pol_fixture"}
            attempt = {"work_id": record["id"], "origin": "harness_execution",
                       "status": "running", "action_intent_id": "act_fixture"}
            (home / "run_attempts" / (rid + ".json")).write_text(json.dumps(attempt))
            with patch.dict(service.os.environ, {"COMPOUND_RUN_ATTEMPT_ID": rid}), patch.object(service, "show_work", return_value=record), patch.object(service, "recover_backend") as recover:
                with self.assertRaisesRegex(RuntimeError, "identity or owner"):
                    service.recover(self.binary, home)
                recover.assert_not_called()

    def test_recovery_tick_uses_current_native_attempt_and_never_full_refresh(self):
        with self.show_base(self.record("verifying")), patch.object(service, "run") as run:
            service.tick(self.binary, self.home, self.workspace, recovery_only=True)
        args = run.call_args_list[-1].args[1]
        self.assertIn("--execute", args)
        self.assertIn("--resume-verifying", args)
        self.assertIn("recover", args)
        self.assertNotIn("refresh", args)
        with patch.object(service, "require_admitted_refresh") as guard, patch.object(service, "recover_backend") as recover, patch.object(service.subprocess, "run") as process:
            service.recover(self.binary, self.home)
            guard.assert_called_once_with(self.binary, self.home)
            recover.assert_called_once_with(self.binary, self.home)
            process.assert_not_called()
        with patch.object(service, "require_admitted_refresh", side_effect=RuntimeError("reservation changed")), patch.object(service, "recover_backend") as recover:
            with self.assertRaisesRegex(RuntimeError, "reservation changed"):
                service.recover(self.binary, self.home)
            recover.assert_not_called()



class ProcessObservationTests(unittest.TestCase):
    def observed(self, line, binary=Path("/fixture/bin/compound")):
        completed = subprocess.CompletedProcess(["/bin/ps"], 0, line + "\n", "")
        with patch.object(service.subprocess, "run", return_value=completed):
            return service.refresh_active(binary)

    def test_manual_index_and_global_home_refresh_are_active(self):
        for line, binary in [
            ("/fixture/bin/compound corpus index --lane fixture", Path("/fixture/bin/compound")),
            ("/fixture/bin/compound --home /fixture/home corpus refresh", Path("/fixture/bin/compound")),
            ("/fixture tools/memory-runtime --home=/fixture home corpus index --lane fixture", Path("/fixture tools/memory-runtime")),
            ("compound corpus refresh --home /fixture/home", Path("/fixture/bin/compound")),
        ]:
            with self.subTest(line=line):
                self.assertTrue(self.observed(line, binary))

    def test_health_helpers_and_embedded_command_text_are_not_ingestion(self):
        for line in [
            "/fixture/bin/compound corpus backend-health",
            "python3 /fixture/compound-memory-service refresh --binary /fixture/bin/compound",
            "/fixture/bin/compound work advance fixture --prompt corpus index",
            "/fixture/bin/compound --home /fixture/home corpus doctor --lane fixture",
        ]:
            with self.subTest(line=line):
                self.assertFalse(self.observed(line))

    def test_actual_manual_index_observation_prevents_kickstart(self):
        def command(args, **kwargs):
            if args[0] == "/bin/ps":
                return subprocess.CompletedProcess(args, 0, "/fixture/bin/compound corpus index --lane fixture\n", "")
            if args[1] == "print":
                return subprocess.CompletedProcess(args, 0, "program = /fixture/bin/ollama\nstate = running\n", "")
            self.fail("active manual indexing must exclude restart: " + str(args))
        with patch.object(service, "backend_health", return_value=DOWN), patch.object(service.subprocess, "run", side_effect=command), patch.object(service, "recovery_budget") as budget, patch.object(service, "require_admitted_refresh") as admitted:
            with self.assertRaisesRegex(RuntimeError, "active memory refresh"):
                service.recover_backend(Path("/fixture/bin/compound"), Path("/fixture/home"))
            budget.assert_not_called()
            admitted.assert_not_called()


class LaunchCoordinationTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        deadline = os.environ.get("COMPOUND_RECOVERY_FIXTURE_DEADLINE")
        self.deadline = time.monotonic() + (int(deadline) - time.time_ns()) / 1e9 if deadline else None
        self.home = self.root / "home"
        self.home.mkdir()
        self.binary = self.root / "fixture-command"
        self.binary.write_text("""#!/usr/bin/env python3
import hashlib,json,os,pathlib,sys,time
home=pathlib.Path(os.environ["COMPOUND_HOME"])
if sys.argv[1:3]==["work","show"]:
 base="work_memory_refresh_"+hashlib.sha256(str(home).encode()).hexdigest()[:16]
 if sys.argv[3]!=base:
  sys.exit("error: not found: "+sys.argv[3]+".json: missing")
 print(json.dumps({"id":base,"owner":"automation:memory-refresh","state":"verifying"}))
elif os.environ["COMPOUND_RECOVERY_FIXTURE_BLOCK"] == "1":
 (home/"entered").write_text(str(os.getpid()))
 deadline = os.environ.get("COMPOUND_RECOVERY_FIXTURE_DEADLINE")
 while not (home/"release").exists() and (not deadline or time.time_ns() < int(deadline)):
  time.sleep(.02)
else:
 print(json.dumps({"status": "fixture_completed"}))
""")
        self.binary.chmod(0o700)

    def launch(self, block=False):
        env = dict(os.environ, COMPOUND_RECOVERY_FIXTURE_BLOCK=str(int(block)))
        process = subprocess.Popen([service.sys.executable, str(Path(service.__file__).resolve()), "tick",
                                    "--binary", str(self.binary), "--memory-home", str(self.home),
                                    "--workspace", str(self.root)], stdout=subprocess.PIPE,
                                   stderr=subprocess.PIPE, text=True, env=env)
        self.addCleanup(self.reap, process)
        return process

    def reap(self, process):
        (self.home / "release").touch()
        if process.poll() is None:
            process.kill()
        process.communicate(timeout=self.remaining())

    def remaining(self):
        return None if self.deadline is None else max(0, self.deadline - time.monotonic())

    def wait_marker(self, path, process):
        while True:
            try:
                marker = path.read_text().strip()
            except FileNotFoundError:
                marker = ""
            if marker:
                return marker
            if process.poll() is not None:
                self.fail(f"fixture exited with {process.returncode} before writing {path.name}")
            if self.remaining() == 0:
                self.fail(f"test runner deadline waiting for {path.name}")
            time.sleep(.02)

    def assert_lock_held(self):
        second = self.launch()
        out, err = second.communicate(timeout=self.remaining())
        self.assertEqual(second.returncode, 0, err)
        self.assertEqual(json.loads(out)["status"], "already_running")

    def assert_lock_released(self):
        third = self.launch()
        out, err = third.communicate(timeout=self.remaining())
        self.assertEqual(third.returncode, 0, err)
        self.assertEqual(json.loads(out)["status"], "fixture_completed")

    def test_only_one_waiting_command_and_lock_releases_after_completion(self):
        first = self.launch(block=True)
        self.wait_marker(self.home / "entered", first)
        self.assert_lock_held()
        (self.home / "release").touch()
        _, err = first.communicate(timeout=self.remaining())
        self.assertEqual(first.returncode, 0, err)
        self.assert_lock_released()

    def test_waiting_child_keeps_lock_if_helper_crashes(self):
        first = self.launch(block=True)
        self.wait_marker(self.home / "entered", first)
        first.kill()
        first.wait(timeout=self.remaining())
        self.assert_lock_held()
        (self.home / "release").touch()
        first.communicate(timeout=self.remaining())
        self.assert_lock_released()

    def test_launch_lock_releases_after_helper_and_native_child_are_killed(self):
        first = self.launch(block=True)
        native_pid = int(self.wait_marker(self.home / "entered", first))
        first.kill()
        first.wait(timeout=self.remaining())
        self.assert_lock_held()
        os.kill(native_pid, signal.SIGKILL)
        first.communicate(timeout=self.remaining())
        self.assert_lock_released()

    def test_deadline_requests_graceful_native_cancellation(self):
        marker = self.root / "terminated"
        ready = self.root / "ready"
        child = self.root / "slow.py"
        child.write_text("import pathlib,signal,sys\n"
                         "def stop(*args):\n pathlib.Path(sys.argv[1]).touch()\n sys.exit(0)\n"
                         "signal.signal(signal.SIGTERM,stop)\n"
                         "pathlib.Path(sys.argv[2]).write_text('ready')\n"
                         "while True:signal.pause()\n")
        communicate = subprocess.Popen.communicate
        expired = False
        def expire_after_readiness(process, timeout=None):
            nonlocal expired
            if not expired:
                expired = True
                try:
                    self.wait_marker(ready, process)
                except BaseException:
                    process.kill()
                    communicate(process, timeout=self.remaining())
                    raise
                raise subprocess.TimeoutExpired(process.args, timeout)
            return communicate(process, timeout=self.remaining())

        with patch.object(subprocess.Popen, "communicate", expire_after_readiness):
            with self.assertRaisesRegex(RuntimeError, "deadline exceeded"):
                service.run(Path(service.sys.executable), [str(child), str(marker), str(ready)], timeout=1)
        self.assertTrue(marker.exists(), "native child did not receive SIGTERM")

if __name__ == "__main__":
    unittest.main()
