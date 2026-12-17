#!/usr/bin/env python3
"""Configure and run approved memory refresh through Compound's execution rail.

Setup is itself run inside an operator-authorized WorkEnvelope. Every hook-triggered pass
reserves a fresh action/policy through work advance --execute; it never edits the
ledger, promotes source statements, or revives retired ingestion jobs.
Explicit tick --start may claim only this service's existing READY work.
Tick --recovery-only runs the same admitted recovery without corpus refresh;
HELD work still requires operator release outside this helper.
A tick that finds the work still running after its launcher died replays the dropped
running -> verifying write of a succeeded harness attempt, then goes on as usual.
"""
import argparse
import fcntl
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys

ACTOR = "automation:memory-refresh"
MAX_WORK_REVISION = 64
TERMINAL_WORK_STATES = ("failed", "cancelled", "completed")
SETTLE_TIMEOUT = 120
FAILED_AFTER = 120
ADMISSION_TIMEOUT = 15 * 60
FINALIZE_TIMEOUT = 5 * 60
ORPHAN_AFTER = 15 * 60
MAX_SETTLE_SCAN = 5000

import datetime
import re
import time
from urllib.parse import urlparse

RECOVERY_MARKER = "memory-backend-recovery:"


def backend_health(binary):
    result = subprocess.run([str(binary), "corpus", "backend-health"], text=True,
                            capture_output=True, timeout=50, check=False)
    report = json.loads(result.stdout)
    if report.get("status") == "ready" and result.returncode != 0:
        raise RuntimeError("backend health command failed")
    if not isinstance(report.get("backends"), list):
        raise RuntimeError("backend health report is invalid")
    return report


def recovery_budget(binary, home, now):
    # Reuse the native attempt transcript: no parallel retry ledger or new
    # COMPOUND_HOME family. The marker is flushed BEFORE kickstart, so a crash
    # consumes a retry rather than creating an endless restart loop.
    records = maintenance_family(binary, home)
    if not records:
        raise RuntimeError("maintenance setup required")
    ids = [rid for record in records for rid in record.get("run_attempt_ids", [])]
    recent = []
    for rid in ids[-512:]:
        if not re.fullmatch(r"ratt_[A-Za-z0-9_]+", rid):
            raise RuntimeError("invalid recovery attempt identity")
        attempt = json.loads((home / "run_attempts" / (rid + ".json")).read_text())
        created = datetime.datetime.fromisoformat(attempt["created_at"].replace("Z", "+00:00")).timestamp()
        if created > now + 60:
            raise RuntimeError("recovery history clock is ahead")
        if now - created > 86400 + 480:
            continue
        if attempt.get("origin") != "harness_execution":
            continue
        path = home / "run_attempts" / (rid + ".transcript")
        if not path.exists() and attempt.get("status") in ("pending", "running"):
            continue
        with path.open() as stream:
            for line in stream.read(65536).splitlines():
                if line.startswith("stdout: " + RECOVERY_MARKER):
                    stamp = float(line.removeprefix("stdout: " + RECOVERY_MARKER))
                    if stamp < created - 1 or stamp > created + 480 or stamp > now + 60:
                        raise RuntimeError("recovery marker clock is invalid")
                    if now - stamp <= 86400:
                        recent.append(stamp)
                    break
    if len(ids) > 512:
        oldest = json.loads((home / "run_attempts" / (ids[-512] + ".json")).read_text())
        age = now - datetime.datetime.fromisoformat(oldest["created_at"].replace("Z", "+00:00")).timestamp()
        if age < 86400:
            raise RuntimeError("recovery history exceeds bounded inspection")
    if len(recent) >= 3:
        raise RuntimeError("backend_unavailable: daily recovery limit reached")
    if recent and now - max(recent) < 1800:
        raise RuntimeError("backend_unavailable: recovery cooldown (30 minutes)")


def refresh_active(binary=None):
    probe = subprocess.run(["/bin/ps", "-axo", "args="], text=True,
                           capture_output=True, timeout=5, check=True)
    exact = re.escape(str(binary)) + "|" if binary is not None else ""
    executable = re.compile(r"^\s*(?:" + exact + r"(?:\S*/)?compound)\s+")
    operation = re.compile(r"^(?:--home(?:=|\s+).+?\s+)?corpus\s+(?:refresh|index)(?:\s|$)")
    for line in probe.stdout.splitlines():
        match = executable.match(line)
        if match and operation.match(line[match.end():]):
            return True
    return False


def recover_backend(binary, home):
    report = backend_health(binary)
    print(json.dumps({"memory_backend": report}), flush=True)
    if report["status"] == "ready":
        return
    bad = [c for c in report["backends"] if c.get("status") != "ready"]
    if not bad or any(c.get("status") not in ("process_unavailable", "process_unhealthy") for c in bad):
        raise RuntimeError("backend_unavailable: model missing or incompatible; manual repair required")
    # The installed owner controls only its canonical local listener. A custom
    # port, proxy, remote endpoint or another service must never be restarted.
    for check in report["backends"]:
        endpoint = urlparse(check["base_url"])
        if (check.get("recovery_eligible") is not True or endpoint.scheme != "http"
                or endpoint.username is not None or endpoint.password is not None
                or endpoint.query or endpoint.fragment
                or endpoint.hostname not in ("localhost", "127.0.0.1", "::1") or endpoint.port != 11434):
            raise RuntimeError("backend_unavailable: endpoint has no approved service owner")
    label = "gui/" + str(os.getuid()) + "/sh.brew.ollama"
    owner = subprocess.run(["/bin/launchctl", "print", label], capture_output=True,
                           text=True, timeout=5, check=False)
    if owner.returncode != 0 or not re.search(r"program = /[^\n]+/ollama\s", owner.stdout):
        raise RuntimeError("process_unavailable: existing Ollama service owner unavailable")
    classification = "process_unhealthy" if "state = running" in owner.stdout else "process_unavailable"
    print(json.dumps({"memory_backend_status": classification}), flush=True)
    if refresh_active(binary):
        raise RuntimeError("backend_unavailable: active memory refresh/index; recovery deferred")
    now = time.time()
    recovery_budget(binary, home, now)
    require_admitted_refresh(binary, home)
    print(RECOVERY_MARKER + str(int(now)), flush=True)
    restarted = subprocess.run(["/bin/launchctl", "kickstart", "-k", label],
                               timeout=15, check=False)
    if restarted.returncode:
        raise RuntimeError("backend_unavailable: existing owner restart failed")
    # Exactly three readiness checks after one restart. No pull, install, model
    # replacement, daemon creation, or second kill on the failure path.
    for delay in (1, 2, 4):
        time.sleep(delay)
        recovered = backend_health(binary)
        if recovered["status"] == "ready":
            print(json.dumps({"memory_backend_status": "recovered",
                              "backends": recovered["backends"]}), flush=True)
            return
    raise RuntimeError("backend_unavailable: recovery exhausted")



def require_admitted_refresh(binary, home):
    rid = os.environ.get("COMPOUND_RUN_ATTEMPT_ID", "")
    if not re.fullmatch(r"ratt_[A-Za-z0-9_]+", rid):
        raise RuntimeError("refresh requires governed execution")
    attempt = json.loads((home / "run_attempts" / (rid + ".json")).read_text())
    record = maintenance_work(binary, home)
    actions = record.get("run_ids", [])
    if (record.get("state") != "running" or record.get("owner") != ACTOR
            or attempt.get("work_id") != record.get("id")
            or attempt.get("origin") != "harness_execution"
            or attempt.get("status") != "running"
            or not actions or attempt.get("action_intent_id") != actions[-1]
            or not record.get("policy_decision_id")):
        raise RuntimeError("refresh execution reservation changed")


def recover(binary, home):
    require_admitted_refresh(binary, home)
    recover_backend(binary, home)


def refresh(binary, home):
    require_admitted_refresh(binary, home)
    recover_backend(binary, home)
    result = subprocess.run([str(binary), "corpus", "refresh"], check=False)
    if result.returncode:
        print(json.dumps({"memory_backend_status": "indexing_degraded",
                          "detail": "backend ready; corpus refresh failed"}), flush=True)
        raise RuntimeError("indexing_degraded: corpus refresh failed")



def launch_deadline(binary, home, wid, prior_action, elapsed, timeout):
    record = show_work(binary, wid)
    if not record or record.get("id") != wid or record.get("owner") != ACTOR:
        return "work_changed", 0
    waiting = ("admission", ADMISSION_TIMEOUT - elapsed)
    if record.get("state") != "running" or (record.get("run_ids") or [None])[-1] == prior_action:
        return waiting
    attempt = reserved_attempt(home, record)
    if not attempt:
        return waiting
    rid = attempt["id"]
    now = utc_now()
    if attempt.get("status") in ("failed", "succeeded"):
        age = age_seconds(attempt.get("completed_at"), now)
        if age is not None:
            return "finalization", FINALIZE_TIMEOUT - age
    try:
        launch = json.loads((home / "run_attempts" / "launch" / (rid + ".committed.json")).read_text())
    except FileNotFoundError:
        return waiting
    if not isinstance(launch, dict) or launch.get("attempt_id") != rid or launch.get("kind") != "committed":
        return "invalid_launch", 0
    age = age_seconds(launch.get("at"), now)
    return "refresh", timeout - age if age is not None else 0


def wait_for_command(process, binary, timeout, launch):
    started = time.monotonic()
    remaining = timeout
    while True:
        try:
            process.communicate(timeout=remaining)
            return
        except subprocess.TimeoutExpired:
            if launch is None:
                raise
            elapsed = time.monotonic() - started
            try:
                phase, extra = launch_deadline(binary, *launch, elapsed, timeout)
            except (OSError, ValueError, RuntimeError, subprocess.TimeoutExpired) as error:
                print("memory service: cannot read launch evidence: " + str(error), file=sys.stderr)
                phase, extra = "unreadable", 0
            remaining = min(extra, ADMISSION_TIMEOUT + timeout + FINALIZE_TIMEOUT - elapsed)
            print(json.dumps({"status": "refresh_deadline_check", "phase": phase, "elapsed_seconds": round(elapsed),
                              "remaining_seconds": max(0, round(remaining))}), flush=True)
            if remaining <= 0:
                raise


def run(binary, args, timeout=None, lock_fd=None, launch=None):
    if timeout is None:
        result = subprocess.run([str(binary), *args], text=True, check=False)
    else:
        # SIGTERM lets the native execution owner finalize its attempt and stop
        # its own children. subprocess.run(timeout=...) would send SIGKILL.
        with subprocess.Popen([str(binary), *args], text=True,
                              pass_fds=() if lock_fd is None else (lock_fd,)) as process:
            try:
                wait_for_command(process, binary, timeout, launch)
            except subprocess.TimeoutExpired:
                process.terminate()
                try:
                    process.communicate(timeout=30)
                except subprocess.TimeoutExpired:
                    process.kill()
                    process.communicate()
                raise RuntimeError("memory launch deadline exceeded; inspect native work before retry")
            result = subprocess.CompletedProcess(process.args, process.returncode)
    if result.returncode:
        raise RuntimeError("Compound refused or failed: " + " ".join(args[:2]))


def work_id(home, revision=1):
    base = "work_memory_refresh_" + hashlib.sha256(str(home).encode()).hexdigest()[:16]
    return base if revision == 1 else f"{base}_r{revision}"


def validate_maintenance_work(record, home):
    base = work_id(home)
    wid = record.get("id")
    if record.get("owner") != ACTOR or (wid != base and
            wid not in (f"{base}_r{revision}" for revision in range(2, MAX_WORK_REVISION + 1))):
        raise RuntimeError("maintenance work identity or owner mismatch")


def show_work(binary, wid):
    result = subprocess.run([str(binary), "work", "show", wid, "--json"],
                            capture_output=True, text=True, check=False)
    if result.returncode == 1 and result.stderr.startswith(f"error: not found: {wid}.json: "):
        return None
    if result.returncode:
        raise RuntimeError("Compound refused or failed: work show " + wid)
    return json.loads(result.stdout)


def maintenance_family(binary, home):
    records = []
    for revision in range(1, MAX_WORK_REVISION + 1):
        wid = work_id(home, revision)
        record = show_work(binary, wid)
        if record is None:
            break
        if record.get("id") != wid:
            raise RuntimeError("maintenance work identity or owner mismatch")
        records.append(record)
    if records:
        validate_maintenance_work(records[-1], home)
    return records


def maintenance_work(binary, home):
    records = maintenance_family(binary, home)
    if not records:
        raise RuntimeError("maintenance setup required")
    return records[-1]


def claim_ready(binary, home, record):
    validate_maintenance_work(record, home)
    if record.get("state") != "ready":
        raise RuntimeError("only ready maintenance work may be claimed")
    # The service claims as itself through native policy; no takeover or new work.
    wid = record["id"]
    run(binary, ["work", "claim", wid, "--by", ACTOR])
    claimed = maintenance_work(binary, home)
    if claimed["id"] != wid or claimed.get("state") != "claimed":
        raise RuntimeError("maintenance claim reservation changed")
    return claimed


def reserved_attempt(home, record):
    action = (record.get("run_ids") or [None])[-1]
    if not action or not record.get("policy_decision_id"):
        return None
    attached = set(record.get("run_attempt_ids") or [])
    latest_second = max(attached, default="").rpartition("_")[0]
    matched = None
    scanned = 0
    with os.scandir(home / "run_attempts") as entries:
        for entry in entries:
            name = entry.name
            if name < latest_second or not re.fullmatch(r"ratt_[0-9]{8}T[0-9]{6}Z_[0-9a-f]{8}\.json", name):
                continue
            if name[:-5] in attached:
                continue
            scanned += 1
            if scanned > MAX_SETTLE_SCAN or not entry.is_file(follow_symlinks=False):
                return None
            attempt = json.loads(Path(entry.path).read_text())
            if not isinstance(attempt, dict) or attempt.get("id") != name[:-5]:
                return None
            if attempt.get("work_id") != record["id"] or attempt.get("action_intent_id") != action:
                continue
            if matched is not None or attempt.get("origin") != "harness_execution":
                return None
            matched = attempt
    return matched


def age_seconds(stamp, now):
    if not isinstance(stamp, str):
        return None
    match = re.fullmatch(r"(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d{1,9}))?Z", stamp)
    if not match:
        return None
    try:
        seen = datetime.datetime.fromisoformat(match.group(1) + "+00:00")
        nanos = int((match.group(2) or "").ljust(9, "0"))
        seen += datetime.timedelta(microseconds=(nanos + 999) // 1000)
    except (ValueError, OverflowError):
        return None
    if seen.year < 2000 or seen > now:
        return None
    return (now - seen).total_seconds()


def utc_now():
    return datetime.datetime.now(datetime.timezone.utc)


def release_orphaned_reservation(binary, home, record, attempt, lock_fd=None):
    if not attempt or attempt.get("status") not in ("pending", "running", "failed"):
        return None
    failed = attempt["status"] == "failed"
    stamp = attempt.get("completed_at") if failed else attempt.get("last_heartbeat_at") or attempt.get("created_at")
    silence = age_seconds(stamp, utc_now())
    if silence is None or silence < (FAILED_AFTER if failed else ORPHAN_AFTER):
        return None
    wid, rid = record["id"], attempt["id"]
    print(json.dumps({"status": "releasing_failed_refresh" if failed else "releasing_orphaned_refresh",
                      "work_id": wid, "run_attempt_id": rid,
                      "silent_seconds": round(silence)}), flush=True)
    if not failed:
        run(binary, ["run-attempt", "sweep", "--attempt", rid, "--threshold", "%ds" % ORPHAN_AFTER],
            timeout=SETTLE_TIMEOUT, lock_fd=lock_fd)
    reason = "failed without closing the job" if failed else "stopped without a result"
    run(binary, ["work", "advance", wid, "--to", "verifying", "--by", ACTOR,
                 "--expected-work-state", "running",
                 "--expected-policy-decision", record["policy_decision_id"],
                 "--expected-action-intent", record["run_ids"][-1],
                 "--note", "refresh attempt " + rid + " " + reason + "; launcher gone, silent "
                 + str(round(silence)) + "s; released by the memory service tick"],
        timeout=SETTLE_TIMEOUT, lock_fd=lock_fd)
    return maintenance_work(binary, home)


def settle_dropped_finalization(binary, home, record, lock_fd=None):
    wid = record["id"]
    try:
        attempt = reserved_attempt(home, record)
    except (OSError, ValueError):
        attempt = None
    if not attempt or attempt.get("status") != "succeeded":
        try:
            released = release_orphaned_reservation(binary, home, record, attempt, lock_fd=lock_fd)
        except RuntimeError as error:
            raise RuntimeError("release " + str(error)) from None
        if released is not None:
            if released["id"] != wid or released.get("state") != "verifying":
                raise RuntimeError("release left the maintenance work in " + str(released.get("state")))
            return released
        raise RuntimeError("maintenance work is running; no automatic takeover (no eligible reservation)")
    rid = attempt["id"]
    print(json.dumps({"status": "settling_dropped_finalization", "work_id": wid,
                      "run_attempt_id": rid}), flush=True)
    args = ["work", "advance", wid, "--to", "verifying", "--by", ACTOR,
            "--expected-work-state", "running",
            "--expected-policy-decision", record["policy_decision_id"],
            "--expected-action-intent", record["run_ids"][-1],
            "--run-attempt", rid,
            "--note", "harness " + str(attempt.get("harness") or "os-harness-entrypoints")
            + " succeeded; finalization replayed by the memory service tick"]
    transcript = home / "run_attempts" / (rid + ".transcript")
    if transcript.is_file():
        args += ["--verification", str(transcript)]
    try:
        run(binary, args, timeout=SETTLE_TIMEOUT, lock_fd=lock_fd)
    except RuntimeError as error:
        raise RuntimeError("settle " + str(error)) from None
    settled = maintenance_work(binary, home)
    if settled["id"] != wid or settled.get("state") != "verifying":
        raise RuntimeError("settle left the maintenance work in " + str(settled.get("state")))
    return settled


def _tick_locked(binary, home, workspace, start=False, recovery_only=False, lock_fd=None, after_generation=None,
                 running_generation=None):
    record = maintenance_work(binary, home)
    wid = record["id"]
    generation = running_generation or after_generation
    expected_state = "running" if running_generation else "verifying"
    if generation and (record.get("state") != expected_state or record.get("policy_decision_id") != generation):
        print(json.dumps({"status": "generation_changed", "work_id": wid}))
        return
    if record.get("state") == "ready" and start:
        record = claim_ready(binary, home, record)
    budget = 240 if recovery_only else 540
    if record.get("state") == "running":
        record = settle_dropped_finalization(binary, home, record, lock_fd=lock_fd)
    state = record["state"]
    if state not in ("claimed", "verifying"):
        raise RuntimeError("maintenance work is " + state + "; no automatic takeover")
    args = ["work", "advance", wid, "--to", "running", "--by", ACTOR,
            "--execute", "--harness", "os-harness-entrypoints",
            "--workspace", str(workspace), "--timeout", "3m" if recovery_only else "8m"]
    if state == "verifying":
        args += ["--resume-verifying"]
    operation = "recover" if recovery_only else "refresh"
    launch = None if recovery_only else (home, wid, (record.get("run_ids") or [None])[-1])
    run(binary, args + ["--", sys.executable, str(Path(__file__).resolve()), operation,
                         "--binary", str(binary), "--memory-home", str(home), "--workspace", str(workspace)],
        timeout=budget, lock_fd=lock_fd, launch=launch)


def tick(binary, home, workspace, start=False, recovery_only=False, after_generation=None, confirm_idle=False,
         running_generation=None):
    # Cover waiting/admission as well as running refresh. The kernel releases
    # this coordination lock after failures or process exit.
    lock_dir = home / "lock"
    lock_dir.mkdir(parents=True, exist_ok=True)
    with (lock_dir / "memory-refresh-launch.lock").open("a") as lock:
        # Only a hook bound to completed coverage may wait. The cap leaves
        # time before the minimum retry. The hook itself never waits.
        deadline = time.monotonic() + (540 if confirm_idle else 30)
        while True:
            try:
                fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
                break
            except BlockingIOError:
                if confirm_idle and time.monotonic() >= deadline:
                    raise RuntimeError("active refresh did not finish before guard recheck")
                if not confirm_idle and (not after_generation or time.monotonic() >= deadline):
                    record = maintenance_work(binary, home)
                    print(json.dumps({"status": "already_running", "work_id": record["id"]}))
                    return
                time.sleep(1 if confirm_idle else 0.1)
        if confirm_idle:
            report = backend_health(binary)
            if report.get("status") != "ready" or report.get("indexing_recheck") is not True:
                return
        _tick_locked(binary, home, workspace, start=start, recovery_only=recovery_only,
                     lock_fd=lock.fileno(), after_generation=after_generation, running_generation=running_generation)


def setup(binary, home, workspace, config):
    # This operation is called inside the setup work's admitted subprocess.
    records = maintenance_family(binary, home)
    record = records[-1] if records else None
    create = record is None or record["state"] in TERMINAL_WORK_STATES
    if create:
        if len(records) == MAX_WORK_REVISION:
            raise RuntimeError("maintenance work revision limit reached")
        wid = work_id(home, len(records) + 1)
    else:
        if record["state"] not in ("ready", "claimed", "verifying"):
            raise RuntimeError("existing maintenance work is not available")
        wid = record["id"]
    # Refuse held or foreign work before changing configuration.
    run(binary, ["corpus", "configure", "--file", str(config)])
    if create:
        args = ["work", "create", "--work-id", wid, "--owner", ACTOR,
                "--by", ACTOR, "--state", "ready",
                "--predicate", "Continuously capture approved memory sources and report indexed coverage without promoting source evidence"]
        if record is not None:
            args += ["--rework-of", record["id"]]
        run(binary, args)
        run(binary, ["work", "claim", wid, "--by", ACTOR])
        # Establish a resumable lifecycle before the first potentially failing
        # capture. This no-op is not capture/index success evidence.
        run(binary, ["work", "advance", wid, "--to", "running", "--by", ACTOR,
                     "--execute", "--harness", "os-harness-entrypoints",
                     "--workspace", str(workspace), "--timeout", "1m",
                     "--", "/usr/bin/true"])
    elif record["state"] == "ready":
        claim_ready(binary, home, record)
    # Live hooks perform the first capture through the same native resume path.
    print(json.dumps({"status": "configured", "work_id": wid,
                      "trigger": "live PostToolUse and SessionEnd hooks",
                      "interval_seconds": 300}))


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("operation", choices=("setup", "tick", "refresh", "recover"))
    p.add_argument("--binary", type=Path, required=True)
    p.add_argument("--home", "--memory-home", dest="home", type=Path, required=True)
    p.add_argument("--workspace", type=Path, required=True)
    p.add_argument("--config", type=Path)
    p.add_argument("--start", action="store_true", help="explicitly claim this service's existing ready work")
    p.add_argument("--recovery-only", action="store_true", help="run admitted backend recovery without indexing")
    p.add_argument("--confirm-idle", action="store_true", help="verify age-only staleness under the refresh lock")
    p.add_argument("--after-generation", help="terminal correction observed in this verifying policy generation")
    p.add_argument("--running-generation", help="recheck an idle launcher for this running policy generation")
    a = p.parse_args()
    if a.running_generation is not None and (not a.running_generation or a.operation != "tick" or a.start
                                             or a.after_generation or a.recovery_only or a.confirm_idle):
        p.error("--running-generation requires an ordinary refresh tick and a running policy")
    if a.confirm_idle and (a.operation != "tick" or a.start or a.after_generation or a.recovery_only):
        p.error("--confirm-idle requires an ordinary refresh tick")
    if a.after_generation and (a.operation != "tick" or a.start or a.recovery_only):
        p.error("--after-generation requires an ordinary refresh tick")
    if (a.start or a.recovery_only) and a.operation != "tick":
        p.error("--start and --recovery-only require tick")
    for value in (a.binary, a.home, a.workspace):
        if not value.is_absolute() or not value.exists():
            p.error("binary, home and workspace must be existing absolute paths")
    os.environ["COMPOUND_HOME"] = str(a.home)
    try:
        if a.operation == "refresh":
            refresh(a.binary, a.home)
        elif a.operation == "recover":
            recover(a.binary, a.home)
        elif a.operation == "tick":
            tick(a.binary, a.home, a.workspace, start=a.start, recovery_only=a.recovery_only,
                 after_generation=a.after_generation, confirm_idle=a.confirm_idle, running_generation=a.running_generation)
        else:
            if a.config is None:
                p.error("setup requires --config with approved sources")
            setup(a.binary, a.home, a.workspace, a.config)
    except (RuntimeError, OSError, ValueError, subprocess.CalledProcessError, subprocess.TimeoutExpired) as e:
        print("memory service: " + str(e), file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
