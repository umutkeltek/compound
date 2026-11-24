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
  3. sweep the genuinely-silent remainder with recorded evidence

Correctness is DELEGATED to the compound gates: the script only routes. A
work is never labeled completed unless the verifier-verdict containment check
and the close gate both pass; any refusal or probe error skips the work and
leaves it fail-closed for attention. Landed-but-uncovered works stay
untouched (the sweep's live evidence checks protect them; they need their own
proof).

No personal paths live in this tracked file: install-schedule resolves HOME at
install time and writes the launchd agent under the user's Library, which is
never tracked.

Usage:
  stale-drain.py run [--threshold-hours N] [--home PATH] [--json]
  stale-drain.py install-schedule [--weekday N] [--hour N] [--minute N]
  stale-drain.py schedule-doctor

Exit codes (run): 0 drained (possibly no-op); 2 drained but some completed
closes were refused — read the log, those works need attention; 1 failure
before any mutation.
"""

import glob
import json
import os
import plistlib
import subprocess
import sys
import time

DEFAULT_THRESHOLD_HOURS = 72
ACTOR = "automation:stale-drain"
STEAL_REASON = ("scheduled stale-drain: lane went silent after landing; "
                "tip covered by a green remote-verifier verdict; closing "
                "completed to keep the queue honest")
LABEL = "local.compound.stale-drain"


def run_cmd(*args, home=None):
    env = dict(os.environ)
    if home:
        env["COMPOUND_HOME"] = home
    r = subprocess.run(list(args), capture_output=True, text=True, env=env)
    return r.returncode, (r.stdout + r.stderr).strip()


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


def close_landed(work, home):
    """Close one landed-but-silent work completed. Returns a status string.
    Every refusal returns early — the work stays fail-closed for the sweep
    or for attention."""
    item = show_work(work, home)
    if item is None:
        return "skip: unreadable envelope"
    state = item.get("state")
    latest = [str(a) for a in (item.get("artifact_ids") or [])
              if str(a).startswith("commit:")]
    if not latest:
        return "no-commit"
    tip = latest[-1].split("commit:")[1]

    rc, out = run_cmd("compound", "work", "verifier-verdict", work,
                      "--tip", tip, home=home)
    if rc != 0 or "status=covered" not in out:
        return "uncovered"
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
    rc, out = run_cmd("compound", "work", "sweep-stale", "--dry-run",
                     "--threshold", "%dh" % threshold_hours, home=home)
    if rc != 0 or "sweep-stale dry-run" not in out:
        print(out or "sweep dry-run failed", file=sys.stderr)
        return 1
    header = out.splitlines()[0]
    candidates = []
    for line in out.splitlines():
        parts = line.split()
        if len(parts) >= 2 and parts[0].startswith("work_") and \
                "would-reclaim" in line:
            candidates.append(parts[0])

    results = {"threshold_hours": threshold_hours,
               "dry_run_header": header,
               "candidates": len(candidates),
               "closed_completed": [], "close_refused": [],
               "uncovered_or_no_commit": 0}
    for work in candidates:
        status = close_landed(work, home)
        if status == "closed":
            results["closed_completed"].append(work)
        elif status in ("uncovered", "no-commit",
                         "uncovered-ref-unparsed"):
            results["uncovered_or_no_commit"] += 1
        elif status.startswith("skip"):
            results["uncovered_or_no_commit"] += 1
        else:
            results["close_refused"].append((work, status))

    rc, out = run_cmd("compound", "work", "sweep-stale", "--yes",
                     "--experimental-sweep-stale-mutations", "--threshold",
                     "%dh" % threshold_hours, home=home)
    sweep = out.splitlines()[0] if out else "sweep apply produced no output"
    results["sweep_apply"] = sweep
    results["sweep_exit"] = rc

    if as_json:
        print(json.dumps(results, indent=1))
    else:
        print("stale-drain pass at", time.strftime("%Y-%m-%dT%H:%M:%SZ",
                                                   time.gmtime()))
        print(" ", header)
        print("  candidates:", results["candidates"])
        print("  closed completed:", len(results["closed_completed"]))
        print("  close refused:", len(results["close_refused"]))
        print("  uncovered/no-commit (left to the sweep):",
              results["uncovered_or_no_commit"])
        print(" ", sweep)
        for work, status in results["close_refused"]:
            print("   REFUSED", work, status)
    return 2 if results["close_refused"] else 0


def plist_path():
    return os.path.join(os.path.expanduser("~/Library/LaunchAgents"),
                        LABEL + ".plist")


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
    os.makedirs(os.path.dirname(plist_path()), exist_ok=True)
    os.makedirs(os.path.join(home, "logs"), exist_ok=True)
    with open(plist_path(), "wb") as fh:
        plistlib.dump(agent, fh)
    uid = subprocess.run(["id", "-u"], capture_output=True,
                         text=True).stdout.strip()
    subprocess.run(["launchctl", "bootout", "gui/" + uid, plist_path()],
                   capture_output=True, text=True)
    r = subprocess.run(["launchctl", "bootstrap", "gui/" + uid, plist_path()],
                       capture_output=True, text=True)
    if r.returncode != 0:
        print("launchctl bootstrap failed:", r.stdout, r.stderr,
              file=sys.stderr)
        return 1
    print("installed", LABEL, "->", plist_path())
    print("fires weekly; next check:")
    subprocess.run(["launchctl", "print", "gui/" + uid + "/" + LABEL])
    print("remove with: launchctl bootout gui/%s %s && rm %s"
          % (uid, plist_path(), plist_path()))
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
