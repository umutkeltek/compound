#!/usr/bin/env python3
"""A small ledger that answers ALLOW or REFUSED before anyone pays (spend_gate.py).

The tool never moves money. An agent asks it for room in the budget first, and
pays only when `reserve` answers ALLOW (exit 0). Afterwards the agent records the
payment that really happened. Limits come from a budget file (budget.json); the
records go to spend-ledger.json in the same folder as the budget file.

Subcommands (run any of them with --help for its options):
  open     start a project: purpose, owner, first and last day, expected total, stop condition
  reserve  ask for room before paying; prints ALLOW or REFUSED
  charge   record a payment that happened, with its receipt
  cancel   record that a reservation or a monthly plan was stopped, with proof
  close    end a project
  status   show what is committed this month and for each project

"Today" is the local date of this computer's clock; no option changes it.
Exit codes: 0 means ALLOW after reserve, and recorded or fine after any other
command; 2 means a usage or setup problem; 3 means REFUSED; after 2 or 3 nobody
pays. 4 means the entry was written and the budget owner must hear about it.
"""

import sys
import os
import re
import json
import argparse
import datetime
import tempfile
from pathlib import Path

try:
    import fcntl
except ImportError:
    fcntl = None

LEDGER_NAME = "spend-ledger.json"
LEDGER_FORMAT = "spend-gate/2"
EXIT_OK, EXIT_SETUP, EXIT_REFUSED, EXIT_NOTICE = 0, 2, 3, 4
KINDS = ("once", "monthly")
PLAIN_AMOUNT = re.compile(r"[0-9]{1,9}(?:\.[0-9]{1,2})?")
PLAIN_DAY = re.compile(r"[0-9]{4}-[0-9]{2}-[0-9]{2}")
PLAIN_ID = re.compile(r"\w[\w.-]{0,63}", re.ASCII)


class GateError(Exception):
    def __init__(self, code, text):
        super().__init__(text)
        self.code = code
        self.text = text


def real_today():
    return datetime.date.today()


def to_cents(raw, label):
    if isinstance(raw, bool) or not isinstance(raw, (int, float, str)):
        raise GateError(EXIT_SETUP, "%s must be a plain number such as 12 or 12.50" % label)
    text = raw.strip() if isinstance(raw, str) else repr(raw)
    if isinstance(raw, float) and text.endswith(".0"):
        text = text[:-2]
    if not PLAIN_AMOUNT.fullmatch(text):
        raise GateError(EXIT_SETUP, "%s must be a plain number such as 12 or 12.50, at most nine digits "
                        "before the point, got %r" % (label, text[:24]))
    whole, _, part = text.partition(".")
    return int(whole) * 100 + int((part + "00")[:2])


def shown(cents):
    return "%d.%02d" % divmod(cents, 100)


def to_day(text, label):
    if not isinstance(text, str) or not PLAIN_DAY.fullmatch(text.strip()):
        raise GateError(EXIT_SETUP, "%s must be a date written YYYY-MM-DD" % label)
    try:
        return datetime.date.fromisoformat(text.strip())
    except ValueError:
        raise GateError(EXIT_SETUP, "%s is not a real calendar date: %s" % (label, text.strip()))


def month_of(day):
    return day.year * 12 + day.month - 1


def month_name(index):
    return "%04d-%02d" % (index // 12, index % 12 + 1)


def refuse_link(path, what):
    if os.path.islink(path):
        raise GateError(EXIT_SETUP, "the %s %s is a symbolic link; give the real file instead" % (what, path))


def read_budget(path):
    refuse_link(path, "budget file")
    if os.path.isdir(path):
        raise GateError(EXIT_SETUP, "the budget path %s is a folder, not a file" % path)
    try:
        with open(path, "r", encoding="utf-8") as source:
            raw = json.load(source)
    except FileNotFoundError:
        raise GateError(EXIT_SETUP, "no budget file at %s; copy budget.example.json to budget.json "
                        "and set your own limits" % path)
    except (OSError, UnicodeDecodeError, ValueError) as err:
        raise GateError(EXIT_SETUP, "the budget file %s cannot be read as JSON (%s)" % (path, type(err).__name__))
    if not isinstance(raw, dict):
        raise GateError(EXIT_SETUP, "the budget file must hold one JSON object with currency, "
                        "month_limit and project_limit")
    for key in ("currency", "month_limit", "project_limit"):
        if key not in raw:
            raise GateError(EXIT_SETUP, "the budget file has no %s" % key)
    currency = raw["currency"]
    if not isinstance(currency, str) or not currency.strip() or len(currency) > 12:
        raise GateError(EXIT_SETUP, "currency in the budget file must be a short text such as EUR")
    kinds = raw.get("kinds", list(KINDS))
    if not isinstance(kinds, list) or not all(k in KINDS for k in kinds):
        raise GateError(EXIT_SETUP, "kinds in the budget file must hold once and/or monthly in a list")
    banned = raw.get("never_for", [])
    if not isinstance(banned, list) or not all(isinstance(w, str) and w.strip() for w in banned):
        raise GateError(EXIT_SETUP, "never_for in the budget file must hold words in a list")
    return {
        "currency": currency.strip(),
        "month_limit": to_cents(raw["month_limit"], "month_limit in the budget file"),
        "project_limit": to_cents(raw["project_limit"], "project_limit in the budget file"),
        "kinds": kinds,
        "never_for": [w.strip().lower() for w in banned],
    }


def ledger_beside(budget_path):
    return str(Path(os.path.realpath(budget_path)).parent / LEDGER_NAME)


def empty_ledger():
    return {"format": LEDGER_FORMAT, "projects": [], "reservations": [], "events": []}


def check_ledger_shape(data):
    def whole(n):
        return isinstance(n, int) and not isinstance(n, bool) and n >= 0

    if not isinstance(data, dict) or data.get("format") != LEDGER_FORMAT:
        return "it is not a spend-gate ledger of format %s" % LEDGER_FORMAT
    for key in ("projects", "reservations", "events"):
        if not isinstance(data.get(key), list):
            return "its %s list is missing" % key
    known = set()
    for p in data["projects"]:
        if not isinstance(p, dict) or not isinstance(p.get("id"), str) or p.get("status") not in ("open", "closed"):
            return "a project entry is incomplete"
        to_day(p.get("start"), "a project start in the ledger")
        to_day(p.get("end"), "a project end in the ledger")
        known.add(p["id"])
    for entry in data["reservations"]:
        if not isinstance(entry, dict) or entry.get("project") not in known or entry.get("kind") not in KINDS:
            return "a reservation entry is incomplete"
        if not isinstance(entry.get("id"), str) or not whole(entry.get("amount")):
            return "a reservation entry is incomplete"
        if entry.get("status") not in ("reserved", "charged", "cancelled") or not isinstance(entry.get("charges"), list):
            return "a reservation entry is incomplete"
        to_day(entry.get("date"), "a reservation date in the ledger")
        if entry["status"] == "cancelled":
            to_day(entry.get("cancelled_on"), "a cancel date in the ledger")
        for c in entry["charges"]:
            if not isinstance(c, dict) or not whole(c.get("amount")):
                return "a recorded payment is incomplete"
            to_day(c.get("date"), "a payment date in the ledger")
    return ""


def read_ledger(path):
    refuse_link(path, "ledger")
    if not os.path.lexists(path):
        return empty_ledger()
    if os.path.isdir(path):
        raise GateError(EXIT_SETUP, "the ledger path %s is a folder, not a file" % path)
    damaged = ("the ledger %s is empty or damaged; restore it from a copy before anyone pays" % path)
    try:
        with open(path, "r", encoding="utf-8") as source:
            data = json.load(source)
    except (OSError, UnicodeDecodeError, ValueError):
        raise GateError(EXIT_SETUP, damaged)
    try:
        problem = check_ledger_shape(data)
    except GateError:
        problem = "a date in it is not valid"
    if problem:
        raise GateError(EXIT_SETUP, "%s (%s)" % (damaged, problem))
    return data


def write_ledger(path, data):
    handle, temp = tempfile.mkstemp(prefix=".spend-ledger.", suffix=".tmp", dir=os.path.dirname(path))
    try:
        with os.fdopen(handle, "w", encoding="utf-8") as out:
            json.dump(data, out, indent=2, sort_keys=True)
            out.write("\n")
            out.flush()
            os.fsync(out.fileno())
        os.replace(temp, path)
    except BaseException:
        try:
            os.unlink(temp)
        except OSError:
            pass
        raise


class LedgerLock:
    def __init__(self, path):
        self.path = path
        self.handle = None

    def __enter__(self):
        if fcntl is None:
            raise GateError(EXIT_SETUP, "this computer offers no file locking (Windows, for example), so two "
                            "agents could both take the last of the budget; nothing was recorded; use macOS or "
                            "Linux, or keep the spreadsheet described in SKILL.md")
        refuse_link(self.path, "lock file")
        self.handle = open(self.path, "a")
        fcntl.flock(self.handle.fileno(), fcntl.LOCK_EX)
        return self

    def __exit__(self, *exc):
        fcntl.flock(self.handle.fileno(), fcntl.LOCK_UN)
        self.handle.close()
        return False


def by_id(items, wanted, what):
    for item in items:
        if item["id"] == wanted:
            return item
    raise GateError(EXIT_REFUSED, "there is no %s called %s" % (what, wanted))


def projects_by_id(data):
    return {p["id"]: p for p in data["projects"]}


def charge_months(res):
    return {month_of(to_day(c["date"], "payment date")) for c in res["charges"]}


def last_month_counted(res, project, today):
    first = month_of(to_day(res["date"], "reservation date"))
    if res["kind"] == "once":
        return first
    if res["status"] == "cancelled":
        return max(first, month_of(to_day(res["cancelled_on"], "cancel date")))
    return max(first, month_of(to_day(project["end"], "project end")), month_of(today))


def cost_in_month(res, project, month, today):
    first = month_of(to_day(res["date"], "reservation date"))
    paid_here = sum(c["amount"] for c in res["charges"] if month_of(to_day(c["date"], "payment date")) == month)
    if res["kind"] == "once":
        if res["status"] == "cancelled" or month != first:
            return paid_here
        still_open = max(0, res["amount"] - sum(c["amount"] for c in res["charges"]))
        return paid_here + still_open
    planned = res["amount"] if first <= month <= last_month_counted(res, project, today) else 0
    return max(planned, paid_here)


def months_touched(res, project, today):
    first = month_of(to_day(res["date"], "reservation date"))
    return set(range(first, last_month_counted(res, project, today) + 1)) | charge_months(res)


def committed_in_month(data, month, today):
    projects = projects_by_id(data)
    return sum(cost_in_month(entry, projects[entry["project"]], month, today) for entry in data["reservations"])


def committed_to_project(data, project, today):
    total = 0
    for entry in data["reservations"]:
        if entry["project"] == project["id"]:
            total += sum(cost_in_month(entry, project, m, today) for m in months_touched(entry, project, today))
    return total


def note_event(data, today, who, action, **details):
    entry = {"on": today.isoformat(), "by": who, "action": action}
    entry.update(details)
    data["events"].append(entry)


def do_open(args, budget, data, today):
    if not PLAIN_ID.fullmatch(args.id):
        raise GateError(EXIT_SETUP, "--id may hold letters, digits, dot, dash and underscore (up to 64)")
    if any(p["id"] == args.id for p in data["projects"]):
        raise GateError(EXIT_REFUSED, "a project called %s already exists" % args.id)
    first, last = to_day(args.start, "--start"), to_day(args.end, "--end")
    if last < first:
        raise GateError(EXIT_SETUP, "--end %s comes before --start %s" % (last, first))
    expected = to_cents(args.expected, "--expected")
    data["projects"].append({"id": args.id, "purpose": args.purpose, "owner": args.owner,
                             "start": first.isoformat(), "end": last.isoformat(), "expected": expected,
                             "stop_when": args.stop, "status": "open"})
    note_event(data, today, args.owner, "open", project=args.id)
    if expected > budget["project_limit"]:
        return EXIT_NOTICE, ("opened %s, but its expected total %s is above the project limit %s %s; "
                             "tell the budget owner" % (args.id, shown(expected), shown(budget["project_limit"]),
                                                        budget["currency"]))
    return EXIT_OK, "opened %s, %s to %s" % (args.id, first, last)


def do_reserve(args, budget, data, today):
    project = by_id(data["projects"], args.project, "project")
    first_day, last_day = to_day(project["start"], "project start"), to_day(project["end"], "project end")
    if project["status"] != "open":
        raise GateError(EXIT_REFUSED, "project %s is closed; open a new project for new spending" % args.project)
    if last_day < today:
        raise GateError(EXIT_REFUSED, "project %s ended on %s; close it, or open a new project with new dates"
                        % (args.project, last_day))
    if args.kind not in budget["kinds"]:
        raise GateError(EXIT_REFUSED, "the budget does not allow kind %s (allowed: %s)"
                        % (args.kind, ", ".join(budget["kinds"]) or "none"))
    described = ("%s %s" % (args.what, args.vendor)).lower()
    for word in budget["never_for"]:
        if word in described:
            raise GateError(EXIT_REFUSED, "the budget never pays for anything described as '%s'" % word)
    amount = to_cents(args.amount, "--amount")
    if amount == 0:
        raise GateError(EXIT_SETUP, "--amount must be more than zero")
    start = to_day(args.date, "--date") if args.date else today
    if start < today.replace(day=1):
        raise GateError(EXIT_REFUSED, "--date %s lies before this month; a reservation cannot be back-dated" % start)
    if start < first_day:
        raise GateError(EXIT_REFUSED, "--date %s lies before project %s starts (%s)" % (start, args.project, first_day))
    if start > last_day:
        raise GateError(EXIT_REFUSED, "--date %s lies after project %s ends (%s)" % (start, args.project, last_day))
    plan = list(range(month_of(start), (month_of(start) if args.kind == "once" else month_of(last_day)) + 1))
    for month in sorted(set(plan) | {month_of(today)}):
        used = committed_in_month(data, month, today)
        if used + amount > budget["month_limit"]:
            why = "" if month in plan else " (an ALLOW can be paid at once, so the current month counts too)"
            raise GateError(EXIT_REFUSED, "%s has %s %s left of its month limit; this needs %s%s"
                            % (month_name(month), shown(max(0, budget["month_limit"] - used)), budget["currency"],
                               shown(amount), why))
    needed = amount * len(plan)
    used = committed_to_project(data, project, today)
    if used + needed > budget["project_limit"]:
        raise GateError(EXIT_REFUSED, "project %s has %s %s left; this plan needs %s over %d month(s)"
                        % (args.project, shown(max(0, budget["project_limit"] - used)), budget["currency"],
                           shown(needed), len(plan)))
    earlier = [entry for entry in data["reservations"] if entry["project"] == args.project]
    rid = "%s/r%d" % (args.project, len(earlier) + 1)
    data["reservations"].append({"id": rid, "project": args.project, "what": args.what, "vendor": args.vendor,
                                 "kind": args.kind, "amount": amount, "date": start.isoformat(), "by": args.by,
                                 "status": "reserved", "charges": []})
    note_event(data, today, args.by, "reserve", reservation=rid, amount=amount)
    return EXIT_OK, ("%s: %s %s, %s, from %s; project %s has %s left"
                     % (rid, shown(amount), budget["currency"], args.kind, start, args.project,
                        shown(budget["project_limit"] - used - needed)))


def do_charge(args, budget, data, today):
    res = by_id(data["reservations"], args.reservation, "reservation")
    if res["status"] == "cancelled":
        raise GateError(EXIT_REFUSED, "%s is cancelled; a payment on it must go to the budget owner" % res["id"])
    amount = to_cents(args.amount, "--amount")
    if amount == 0:
        raise GateError(EXIT_SETUP, "--amount must be more than zero")
    paid_on = to_day(args.date, "--date")
    res["charges"].append({"amount": amount, "date": paid_on.isoformat(), "receipt": args.receipt, "by": args.by})
    res["status"] = "charged"
    note_event(data, today, args.by, "charge", reservation=res["id"], amount=amount)
    project = projects_by_id(data)[res["project"]]
    notices = []
    if paid_on < to_day(res["date"], "reservation date"):
        notices.append("the payment is dated before its reservation")
    month = month_of(paid_on)
    in_scope = res["charges"] if res["kind"] == "once" else [
        c for c in res["charges"] if month_of(to_day(c["date"], "payment date")) == month]
    if sum(c["amount"] for c in in_scope) > res["amount"]:
        notices.append("more was paid than the %s reserved" % shown(res["amount"]))
    if committed_in_month(data, month, today) > budget["month_limit"]:
        notices.append("%s is now over its month limit" % month_name(month))
    if committed_to_project(data, project, today) > budget["project_limit"]:
        notices.append("project %s is now over its limit" % project["id"])
    if notices:
        return EXIT_NOTICE, "recorded %s on %s, but %s; tell the budget owner" % (
            shown(amount), res["id"], "; ".join(notices))
    return EXIT_OK, "recorded %s %s on %s" % (shown(amount), budget["currency"], res["id"])


def do_cancel(args, budget, data, today):
    res = by_id(data["reservations"], args.reservation, "reservation")
    if res["status"] == "cancelled":
        raise GateError(EXIT_REFUSED, "%s was already cancelled on %s" % (res["id"], res["cancelled_on"]))
    stop = to_day(args.date, "--date")
    reserved_on = to_day(res["date"], "reservation date")
    if stop < reserved_on:
        raise GateError(EXIT_REFUSED, "--date %s lies before the reservation (%s); a cancel cannot be back-dated"
                        % (stop, reserved_on))
    paid = [to_day(c["date"], "payment date") for c in res["charges"]]
    if paid and stop < max(paid):
        raise GateError(EXIT_REFUSED, "--date %s lies before a payment recorded on %s" % (stop, max(paid)))
    res.update({"status": "cancelled", "cancelled_on": stop.isoformat(), "proof": args.evidence})
    note_event(data, today, args.by, "cancel", reservation=res["id"])
    return EXIT_OK, "cancelled %s from %s" % (res["id"], stop)


def do_close(args, budget, data, today):
    project = by_id(data["projects"], args.project, "project")
    if project["status"] == "closed":
        raise GateError(EXIT_REFUSED, "project %s is already closed" % project["id"])
    closed_on = to_day(args.date, "--date")
    project.update({"status": "closed", "closed_on": closed_on.isoformat(), "note": args.note or ""})
    note_event(data, today, args.by, "close", project=project["id"])
    running = [entry["id"] for entry in data["reservations"] if entry["project"] == project["id"]
               and entry["kind"] == "monthly" and entry["status"] != "cancelled"]
    if running:
        return EXIT_NOTICE, "closed %s, but these monthly plans still run: %s; cancel them" % (
            project["id"], ", ".join(running))
    return EXIT_OK, "closed %s" % project["id"]


def do_status(budget, data, today):
    now = month_of(today)
    this_month = committed_in_month(data, now, today)
    lines = ["today is %s (this computer's clock)" % today,
             "%s: %s of %s %s committed" % (month_name(now), shown(this_month), shown(budget["month_limit"]),
                                            budget["currency"])]
    notices = []
    if this_month > budget["month_limit"]:
        notices.append("%s is over its month limit" % month_name(now))
    projects = []
    for p in data["projects"]:
        total = committed_to_project(data, p, today)
        projects.append({"id": p["id"], "status": p["status"], "committed": shown(total)})
        lines.append("%s (%s, %s to %s): %s of %s" % (p["id"], p["status"], p["start"], p["end"], shown(total),
                                                     shown(budget["project_limit"])))
        if total > budget["project_limit"]:
            notices.append("project %s is over its limit" % p["id"])
        if p["status"] == "open" and to_day(p["end"], "project end") < today:
            notices.append("project %s passed its end on %s; close it" % (p["id"], p["end"]))
    owners = projects_by_id(data)
    for entry in data["reservations"]:
        p = owners[entry["project"]]
        ended = p["status"] == "closed" or to_day(p["end"], "project end") < today
        if entry["kind"] == "monthly" and entry["status"] != "cancelled" and ended:
            notices.append("%s still runs after its project ended; cancel it" % entry["id"])
    lines += ["needs the budget owner: " + n for n in notices]
    extra = {"month": month_name(now), "month_committed": shown(this_month), "projects": projects}
    return (EXIT_NOTICE if notices else EXIT_OK), "\n".join(lines), extra


class Parser(argparse.ArgumentParser):
    def error(self, message):
        raise GateError(EXIT_SETUP, "%s (add --help to see the options)" % message)


def build_parser():
    shared = Parser(add_help=False)
    shared.add_argument("--budget", default=os.environ.get("SPEND_GATE_BUDGET", "budget.json"),
                        help="budget file (default: budget.json in the current folder, or $SPEND_GATE_BUDGET)")
    shared.add_argument("--json", help="answer in one line of JSON", action="store_true")
    top = Parser(description="Reserve money inside a budget before paying. The tool never pays.")
    sub = top.add_subparsers(dest="command", required=True)
    layout = [
        ("open", do_open, ["id", "purpose", "owner", "start", "end", "expected", "stop"], []),
        ("reserve", do_reserve, ["project", "what", "vendor", "amount", "by"], ["date"]),
        ("charge", do_charge, ["reservation", "amount", "date", "receipt", "by"], []),
        ("cancel", do_cancel, ["reservation", "date", "evidence", "by"], []),
        ("close", do_close, ["project", "date", "by"], ["note"]),
        ("status", None, [], []),
    ]
    for name, handler, needed, optional in layout:
        piece = sub.add_parser(name, parents=[shared])
        for flag in needed:
            piece.add_argument("--" + flag, required=True)
        for flag in optional:
            piece.add_argument("--" + flag)
        if name == "reserve":
            piece.add_argument("--kind", required=True, choices=KINDS)
        piece.set_defaults(handler=handler)
    return top


def execute(args):
    today = real_today()
    budget_path = os.path.abspath(args.budget)
    budget = read_budget(budget_path)
    ledger_path = ledger_beside(budget_path)
    if args.handler is None:
        return do_status(budget, read_ledger(ledger_path), today)
    with LedgerLock(ledger_path + ".lock"):
        data = read_ledger(ledger_path)
        code, text = args.handler(args, budget, data, today)
        write_ledger(ledger_path, data)
    return code, text, {}


def verdict_word(code, command):
    if code == EXIT_OK:
        return "ALLOW" if command == "reserve" else "OK"
    return {EXIT_SETUP: "ERROR", EXIT_REFUSED: "REFUSED", EXIT_NOTICE: "NOTICE"}.get(code, "ERROR")


def main(argv=None):
    if argv is None:
        argv = sys.argv[1:]
    argv = list(argv)
    as_json, command, extra = "--json" in argv, None, {}
    try:
        args = build_parser().parse_args(argv)
        as_json, command = args.json, args.command
        code, text, extra = execute(args)
    except GateError as err:
        code, text = err.code, err.text
    except Exception as err:
        code, text = EXIT_SETUP, "stopped by an unexpected %s; do not pay" % type(err).__name__
    word = verdict_word(code, command)
    if not as_json:
        plain_status = command == "status" and code in (EXIT_OK, EXIT_NOTICE)
        print(text if plain_status else "%s: %s" % (word, text))
    else:
        answer = {"verdict": word, "exit": code, "message": text}
        answer.update(extra)
        print(json.dumps(answer, sort_keys=True))
    return code


if __name__ == "__main__":
    raise SystemExit(main())
