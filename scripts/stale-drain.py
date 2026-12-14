#!/usr/bin/env python3
"""stale-drain.py — the weekly close-debt drain for a compound home.

Landed works whose lane went silent mid-ceremony used to fossilize into the
non-terminal queue (670 open items by 2026-11-23). The drain keeps the queue
honest on a schedule, in three steps, all idempotent:

  1. dry-run the native stale sweep (compound work sweep-stale --dry-run)
  2. for every would-reclaim candidate whose LATEST commit artifact is covered
     by a green remote-verifier verdict, close it completed through compound's
     own gates — coverage check, verdict attach via same-state advance (dead
     leases stolen with a reason; a live-lease refusal skips the work),
     land-check, close with per-attempt acknowledgements
  3. sweep only the exact planned generations with no recorded Git delivery

Correctness is DELEGATED to the compound gates: the script only routes. A
work is never labeled completed unless the verifier-verdict containment check
and the close gate both pass; any refusal or probe error skips the work and
leaves it for attention. Work with a candidate commit or Git delivery
remains open until the completed close passes the native gates.

No personal paths live in this tracked file: install-schedule resolves HOME at
install time and writes the launchd agent under the user's Library, which is
never tracked.

Usage:
  stale-drain.py run [--threshold-hours N] [--home PATH] [--json]
  stale-drain.py install-schedule [--weekday N] [--hour N] [--minute N]
  stale-drain.py schedule-doctor

Exit codes (run): 0 drained (possibly no-op); 1 native sweep failed or the
run itself broke; 20 sweep succeeded and nothing failed, but some work stays
protected for proof or owner attention (the normal outcome schedule doctor may
list as ok; 20 because Python itself never exits 20, while 2 also means
"cannot open script"); 3 a close step was refused or failed for at least one
landed item, including a verifier that errored or was killed.
"""

import ctypes
import fcntl
import glob
import json
import os
import plistlib
import re
import stat
import subprocess
import sys
import tempfile
import time
from pathlib import Path

DEFAULT_THRESHOLD_HOURS = 72
ACTOR = "automation:stale-drain"
STEAL_REASON = ("scheduled stale-drain: lane went silent after landing; "
                "tip covered by a green remote-verifier verdict; closing "
                "completed to keep the queue honest")
LABEL = "local.compound.stale-drain"
PROTECTED_EXIT = 20


def run_cmd(*args, home=None):
    env = dict(os.environ)
    if home:
        env["COMPOUND_HOME"] = home
    r = subprocess.run(list(args), capture_output=True, text=True, env=env)
    return r.returncode, (r.stdout if r.returncode == 0 else r.stdout + r.stderr).strip()


def compound_home(home):
    return home or os.environ.get("COMPOUND_HOME") or os.path.expanduser("~/.compound")


def attempt_statuses(item, home):
    out = []
    for ra in item.get("run_attempt_ids") or []:
        hits = glob.glob(os.path.join(home, "run_attempts", "**", ra + ".json"),
                         recursive=True)
        if not hits:
            continue
        try:
            d = json.load(open(hits[0]))
            out.append((ra, d.get("status")))
        except (OSError, ValueError):
            continue
    return out


def show_work(work, home):
    rc, out = run_cmd("compound", "work", "show", work, "--json", home=home)
    if rc != 0:
        return None
    try:
        return json.loads(out)
    except ValueError:
        return None


def close_landed(work, item, tip, home):
    """Close one landed-but-silent work completed. Returns a status string.
    Every refusal returns early — the work stays fail-closed for the sweep
    or for attention."""
    state = item["state"]

    rc, out = run_cmd("compound", "work", "verifier-verdict", work,
                      "--tip", tip, home=home)
    if rc == 1 and re.search(r"\bstatus=(?!covered\b)\S+", out):
        return "uncovered"
    if rc != 0 or "status=covered" not in out:
        return "verifier-error-%s" % rc
    ref = ""
    for line in out.splitlines():
        if "ref=verifier-verdict:" in line:
            ref = line.split("ref=")[1].split()[0]
            break
    if not ref:
        return "uncovered-ref-unparsed"

    rc, out = run_cmd("compound", "work", "advance", work, "--to", state,
                      "--by", ACTOR, "--steal", "--reason", STEAL_REASON,
                      "--verification", ref,
                      "--note", "scheduled stale-drain verdict attach",
                      home=home)
    if rc != 0:
        return "verdict-attach-refused"

    rc, out = run_cmd("compound", "work", "land-check", work, "--tip", tip,
                      "--actor", ACTOR, "--steal", "--reason", STEAL_REASON,
                      home=home)
    if rc != 0 or "status=landed" not in out:
        return "land-check-refused"

    statuses = attempt_statuses(item, home)
    succeeded = any(s == "succeeded" for _, s in statuses)
    acks = []
    for ra, s in statuses:
        if s == "abandoned":
            acks += ["--acknowledge-abandoned", ra, "--reason",
                     "lane went silent mid-flight; governed termination "
                     "evidence recorded; the tip landed and is closed completed"]
        elif s == "failed" and succeeded:
            acks += ["--acknowledge-failed", ra, "--reason",
                     "attempt failed before the lane went silent; a sibling "
                     "execution succeeded and the tip landed"]
    rc, out = run_cmd("compound", "work", "close", work, "--outcome",
                      "completed", "--move-type", "outward_delta", "--by",
                      ACTOR, "--steal", "--reason", STEAL_REASON, "--changed",
                      "--summary",
                      "tip %s covered by a green remote-verifier verdict; "
                      "closed completed by the scheduled stale-drain after "
                      "the lane went silent" % tip[:12],
                      *acks, home=home)
    if rc != 0:
        return "close-refused"
    return "closed"


def drain_pass(threshold_hours, home, as_json):
    home = compound_home(home)
    rc, out = run_cmd("compound", "work", "sweep-stale", "--dry-run", "--json",
                     "--threshold", "%dh" % threshold_hours, home=home)
    if rc != 0:
        print(out or "sweep dry-run failed", file=sys.stderr)
        return 1
    try:
        plan = json.loads(out)
        candidates = plan["candidates"] or []
        if not isinstance(candidates, list) or any(not isinstance(row, dict) for row in candidates):
            raise ValueError("invalid candidates")
    except (ValueError, TypeError, KeyError) as err:
        print("could not read stale sweep plan:", err, file=sys.stderr)
        return 1
    header = "sweep-stale dry-run scanned=%s" % plan.get("scanned", "?")
    results = {"threshold_hours": threshold_hours,
               "dry_run_header": header,
               "candidates": len(candidates),
               "closed_completed": [], "close_refused": [],
               "protected": [], "selected": [],
               "uncovered_or_no_commit": 0}

    unreadable = plan.get("unreadable_ids") or []
    if isinstance(unreadable, list):
        results["protected"].extend((work, "unreadable-sweep-work") for work in unreadable)

    selections = []
    for candidate in candidates:
        work = candidate.get("work_id")
        generation = candidate.get("source_work_sha256")
        if (not isinstance(work, str) or not re.fullmatch(r"work_[A-Za-z0-9_-]+", work)
                or not isinstance(generation, str) or not re.fullmatch(r"sha256:[a-f0-9]{64}", generation)):
            results["protected"].append((work, "unreadable-sweep-candidate"))
            continue
        item = show_work(work, home)
        artifacts = item.get("artifact_ids") if isinstance(item, dict) else None
        if (not isinstance(item, dict) or item.get("id") != work
                or not isinstance(item.get("state"), str) or "artifact_ids" not in item
                or (artifacts is not None and (not isinstance(artifacts, list)
                                               or any(not isinstance(ref, str) for ref in artifacts)))):
            results["protected"].append((work, "unreadable-work-envelope"))
            continue
        commits = [ref.removeprefix("commit:") for ref in (artifacts or [])
                   if ref.startswith("commit:")]
        if commits:
            status = close_landed(work, item, commits[-1], home)
            if status == "closed":
                results["closed_completed"].append(work)
            elif status.startswith("uncovered"):
                results["uncovered_or_no_commit"] += 1
                results["protected"].append((work, status))
            else:
                results["close_refused"].append((work, status))
        elif item.get("git_delivery") is not None or item.get("expected_base_sha"):
            results["protected"].append((work, "git-delivery-without-candidate"))
        else:
            results["uncovered_or_no_commit"] += 1
            results["selected"].append(work)
            selections.extend(("--only", work + "@" + generation))

    rc = 0
    sweep = "sweep-stale apply skipped: no selected generations"
    if selections:
        rc, out = run_cmd("compound", "work", "sweep-stale", "--yes",
                         "--experimental-sweep-stale-mutations", "--threshold",
                         "%dh" % threshold_hours, *selections, home=home)
        sweep = out.splitlines()[0] if out else "sweep apply produced no output"
    results["sweep_apply"] = sweep
    results["sweep_exit"] = rc
    if rc != 0:
        results["sweep_error"] = out

    if as_json:
        print(json.dumps(results, indent=1))
    else:
        print("stale-drain pass at", time.strftime("%Y-%m-%dT%H:%M:%SZ",
                                                   time.gmtime()))
        print(" ", header)
        print("  candidates:", results["candidates"])
        print("  closed completed:", len(results["closed_completed"]))
        print("  close refused:", len(results["close_refused"]))
        print("  selected for sweep:", len(results["selected"]))
        print("  protected for owner attention:", len(results["protected"]))
        print(" ", results.get("sweep_error") or sweep)
        for work, status in results["close_refused"]:
            print("   REFUSED", work, status)
        for work, status in results["protected"]:
            print("   PROTECTED", work, status)
    if rc != 0:
        return 1
    if results["close_refused"]:
        return 3
    return PROTECTED_EXIT if results["protected"] else 0


def plist_path():
    return os.path.join(os.path.expanduser("~/Library/LaunchAgents"),
                        LABEL + ".plist")


def schedule_file_snapshot(path):
    try:
        descriptor = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    except FileNotFoundError:
        return None
    with os.fdopen(descriptor, "rb") as file:
        initial = os.fstat(file.fileno())
        if not stat.S_ISREG(initial.st_mode):
            raise RuntimeError(f"{path} is not a regular plist")
        body = file.read()
        final = os.stat(path, follow_symlinks=False)
        if schedule_file_version(initial) != schedule_file_version(final):
            raise RuntimeError(f"{path} changed while it was being read")
    return body, schedule_file_version(final)


def readable_schedule_file(path):
    try:
        return schedule_file_snapshot(path)
    except (OSError, RuntimeError):
        return None


def schedule_file_version(info):
    return (info.st_dev, info.st_ino, info.st_mode, info.st_mtime_ns, info.st_ctime_ns)


def stage_schedule_file(directory, body, mode):
    descriptor, name = tempfile.mkstemp(dir=directory, prefix=".stale-drain-stage.")
    try:
        with os.fdopen(descriptor, "wb") as file:
            os.fchmod(file.fileno(), stat.S_IMODE(mode))
            file.write(body)
            file.flush()
            os.fsync(file.fileno())
        return Path(name)
    except BaseException:
        Path(name).unlink(missing_ok=True)
        raise


def rename_schedule_file(source, destination, *, exchange=False):
    system = ctypes.CDLL(None, use_errno=True)
    src, dst = os.fsencode(source), os.fsencode(destination)
    if sys.platform == "darwin":
        fn = system.renamex_np
        fn.argtypes = [ctypes.c_char_p, ctypes.c_char_p, ctypes.c_uint]
        result = fn(src, dst, 2 if exchange else 4)
    elif sys.platform.startswith("linux") and hasattr(system, "renameat2"):
        fn = system.renameat2
        fn.argtypes = [ctypes.c_int, ctypes.c_char_p, ctypes.c_int, ctypes.c_char_p, ctypes.c_uint]
        result = fn(-100, src, -100, dst, 2 if exchange else 1)
    else:
        raise RuntimeError("conditional rename unavailable for schedule installation")
    if result != 0:
        code = ctypes.get_errno()
        raise OSError(code, os.strerror(code), str(destination))


class ScheduleChanged(RuntimeError):
    pass


def moved_schedule_matches(path, expected):
    observed = readable_schedule_file(path)
    return (observed is not None and observed[0] == expected[0]
            and observed[1][:-1] == expected[1][:-1])


def publish_schedule_file(path, staged, expected):
    if schedule_file_snapshot(path) != expected:
        raise ScheduleChanged(f"preserved intervening change to {path}")
    if expected is None:
        rename_schedule_file(staged, path)
        return

    directory = Path(tempfile.mkdtemp(dir=path.parent, prefix=".stale-drain-recovery."))
    displaced = directory / "displaced"
    retain = False
    try:
        if staged is None:
            rename_schedule_file(path, displaced)
        else:
            os.rename(staged, displaced)
            prepared = schedule_file_snapshot(displaced)
            rename_schedule_file(displaced, path, exchange=True)
        retain = True
        if moved_schedule_matches(displaced, expected):
            retain = False
            return
        if staged is None:
            rename_schedule_file(displaced, path)
            retain = False
        elif moved_schedule_matches(path, prepared):
            rename_schedule_file(displaced, path, exchange=True)
            retain = not moved_schedule_matches(displaced, prepared)
        raise ScheduleChanged(f"preserved intervening change to {path}")
    finally:
        if retain:
            print(f"check {path} against retained schedule file {displaced}", file=sys.stderr)
        else:
            displaced.unlink(missing_ok=True)
            directory.rmdir()


def launchctl(*args):
    return subprocess.run(["launchctl", *args], capture_output=True, text=True)


def scheduled_service_path(domain):
    result = launchctl("print", domain + "/" + LABEL)
    if result.returncode == 113:
        return None
    if result.returncode != 0:
        raise RuntimeError("could not read launchd service state: " + result.stderr.strip())
    for line in result.stdout.splitlines():
        if line.strip().startswith("path = "):
            return Path(line.strip().removeprefix("path = "))
    raise RuntimeError("loaded stale-drain service has no restorable plist path")


def validate_prior_schedule(path, canonical, snapshot):
    legitimate_recovery_path = (
        path.parent.parent == canonical.parent
        and path.parent.name.startswith(".stale-drain-recovery.")
        and path.name == "previous.plist"
    )
    if (path != canonical and not legitimate_recovery_path) or snapshot is None:
        raise RuntimeError("loaded stale-drain service has no owned prior plist")
    definition = plistlib.loads(snapshot[0])
    if not isinstance(definition, dict) or definition.get("Label") != LABEL:
        raise RuntimeError("loaded stale-drain service has no matching prior definition")


def restore_schedule(domain, path, previous, prior_path, prior_definition, installed, bootstrap_attempted):
    current_path = scheduled_service_path(domain)
    changed = installed is not None and readable_schedule_file(path) != installed
    if bootstrap_attempted and current_path == path and not changed:
        stopped = launchctl("bootout", domain + "/" + LABEL)
        if stopped.returncode != 0 or scheduled_service_path(domain) is not None:
            raise RuntimeError("could not remove the failed replacement service")
        current_path = None

    if installed is not None and not changed:
        try:
            if previous is None:
                publish_schedule_file(path, None, installed)
            else:
                staged = stage_schedule_file(path.parent, previous[0], previous[1][2])
                try:
                    publish_schedule_file(path, staged, installed)
                finally:
                    staged.unlink(missing_ok=True)
        except (ScheduleChanged, FileExistsError, FileNotFoundError):
            changed = True
    if changed:
        print(f"preserved intervening change to {path}", file=sys.stderr)

    if prior_path is None:
        if current_path is not None:
            raise RuntimeError("service became loaded by another actor during replacement")
        return

    if current_path == prior_path and not bootstrap_attempted:
        return
    if current_path is not None:
        raise RuntimeError("another service definition is loaded. Preserved its state.")
    restored_path = prior_path
    on_disk = readable_schedule_file(prior_path)
    if on_disk is None or on_disk[0] != prior_definition[0]:
        directory = Path(tempfile.mkdtemp(dir=path.parent, prefix=".stale-drain-recovery."))
        restored_path = directory / "previous.plist"
        staged = stage_schedule_file(directory, prior_definition[0], 0o600)
        publish_schedule_file(restored_path, staged, None)
        print(f"retained prior launchd definition at {restored_path}", file=sys.stderr)
    restored = launchctl("bootstrap", domain, str(restored_path))
    if restored.returncode != 0 or scheduled_service_path(domain) != restored_path:
        raise RuntimeError("could not reload the prior service: " + restored.stderr.strip())


def replace_schedule(path, domain, body):
    previous = schedule_file_snapshot(path)
    prior_path = scheduled_service_path(domain)
    prior_definition = None
    if prior_path is not None:
        prior_definition = previous if prior_path == path else schedule_file_snapshot(prior_path)
        validate_prior_schedule(prior_path, path, prior_definition)
    staged = stage_schedule_file(path.parent, body, previous[1][2] if previous else 0o600)
    installed = None
    bootstrap_attempted = False
    try:
        if prior_path is not None:
            if scheduled_service_path(domain) != prior_path or schedule_file_snapshot(prior_path) != prior_definition:
                raise RuntimeError("prior launchd service changed before replacement")
            stopped = launchctl("bootout", domain + "/" + LABEL)
            if stopped.returncode != 0:
                raise RuntimeError("launchctl bootout failed: " + stopped.stderr.strip())
        prepared = schedule_file_snapshot(staged)
        publish_schedule_file(path, staged, previous)
        installed = prepared
        visible = schedule_file_snapshot(path)
        if visible is None or visible[0] != body or visible[1][:-1] != prepared[1][:-1]:
            raise RuntimeError(f"{path} changed during publication")
        installed = visible
        bootstrap_attempted = True
        started = launchctl("bootstrap", domain, str(path))
        if started.returncode != 0 or scheduled_service_path(domain) != path:
            raise RuntimeError("launchctl bootstrap failed: " + started.stderr.strip())
    except (OSError, RuntimeError) as error:
        try:
            restore_schedule(domain, path, previous, prior_path, prior_definition, installed, bootstrap_attempted)
        except (OSError, RuntimeError) as rollback_error:
            raise RuntimeError(f"{error}. Schedule recovery needs attention: {rollback_error}") from error
        raise
    finally:
        staged.unlink(missing_ok=True)


def install_schedule(weekday, hour, minute):
    script = os.path.abspath(__file__)
    home = compound_home(None)
    agent = {
        "Label": LABEL,
        "ProgramArguments": [
            sys.executable or "/usr/bin/python3", "-I", script, "run"],
        "EnvironmentVariables": {
            "HOME": os.path.expanduser("~"),
            "COMPOUND_HOME": home,
            "PATH": os.path.expanduser("~/.local/bin") +
                    ":/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin" +
                    ":/usr/sbin:/sbin",
        },
        "WorkingDirectory": os.path.dirname(os.path.dirname(script)),
        "StartCalendarInterval": [{"Weekday": weekday, "Hour": hour,
                                   "Minute": minute}],
        "StandardOutPath": os.path.join(home, "logs", "stale-drain.log"),
        "StandardErrorPath": os.path.join(home, "logs", "stale-drain.log"),
    }
    path = Path(plist_path())
    domain = f"gui/{os.getuid()}"
    try:
        path.parent.mkdir(parents=True, exist_ok=True)
        os.makedirs(os.path.join(home, "logs"), exist_ok=True)
        lock_path = path.with_suffix(".install.lock")
        descriptor = os.open(lock_path, os.O_CREAT | os.O_RDWR | os.O_NOFOLLOW, 0o600)
        with os.fdopen(descriptor, "rb") as lock:
            if not stat.S_ISREG(os.fstat(lock.fileno()).st_mode):
                raise RuntimeError("schedule installer lock must be a regular file")
            fcntl.flock(lock.fileno(), fcntl.LOCK_EX | fcntl.LOCK_NB)
            replace_schedule(path, domain, plistlib.dumps(agent))
    except (OSError, RuntimeError, ValueError, plistlib.InvalidFileException) as error:
        print("stale-drain schedule:", error, file=sys.stderr)
        return 1
    print("installed", LABEL, "->", path)
    print("fires weekly; next check:")
    subprocess.run(["launchctl", "print", domain + "/" + LABEL])
    print(f"remove with: launchctl bootout {domain}/{LABEL} && rm {path}")
    return 0


def schedule_doctor():
    r = subprocess.run(["launchctl", "list"], capture_output=True, text=True)
    line = next((ln for ln in r.stdout.splitlines() if LABEL in ln), None)
    print(line if line else LABEL + " is NOT loaded")
    path = plist_path()
    print("plist:", path, "exists" if os.path.exists(path) else "missing")
    return 0 if line else 1


def main():
    args = sys.argv[1:]
    if not args:
        print(__doc__)
        return 0
    cmd = args[0]
    if cmd == "run":
        threshold = DEFAULT_THRESHOLD_HOURS
        home = None
        as_json = False
        rest = args[1:]
        i = 0
        while i < len(rest):
            if rest[i] == "--threshold-hours" and i + 1 < len(rest):
                threshold = int(rest[i + 1])
                i += 2
            elif rest[i] == "--home" and i + 1 < len(rest):
                home = rest[i + 1]
                i += 2
            elif rest[i] == "--json":
                as_json = True
                i += 1
            else:
                print("unknown flag", rest[i], file=sys.stderr)
                return 1
        return drain_pass(threshold, home, as_json)
    if cmd == "install-schedule":
        weekday, hour, minute = 0, 3, 30  # Monday 03:30 local
        rest = args[1:]
        i = 0
        while i < len(rest):
            if rest[i] == "--weekday" and i + 1 < len(rest):
                weekday = int(rest[i + 1])
                i += 2
            elif rest[i] == "--hour" and i + 1 < len(rest):
                hour = int(rest[i + 1])
                i += 2
            elif rest[i] == "--minute" and i + 1 < len(rest):
                minute = int(rest[i + 1])
                i += 2
            else:
                print("unknown flag", rest[i], file=sys.stderr)
                return 1
        return install_schedule(weekday, hour, minute)
    if cmd == "schedule-doctor":
        return schedule_doctor()
    print(__doc__)
    return 1


if __name__ == "__main__":
    sys.exit(main())
