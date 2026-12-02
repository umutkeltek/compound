#!/usr/bin/env python3
"""A small ledger that answers ALLOW or REFUSED before anyone pays (spend_gate.py).

The tool never moves money. An agent asks it for room in the budget first, and
pays only when `reserve` answers ALLOW. Afterwards the agent records the payment
that really happened. Limits come from a budget file (budget.json); the records
go to spend-ledger.json in the same folder as the budget file.

Subcommands (run any of them with --help for its options):
  open     start a project: purpose, owner, first and last day, expected total, stop condition
  reserve  ask for room before paying; prints ALLOW or REFUSED
  charge   record a payment that happened, with its receipt
  cancel   record that a reservation or a monthly plan was stopped, with proof
  close    end a project
  status   show what is committed this month and for each project

How money is counted: a reservation counts in the month of its date (a monthly
plan in each month it runs), whatever date its payment carries. Until it is paid
or cancelled, a reservation dated in a later month also holds room in the
current month. A cancelled reservation with no recorded payment counts nothing.

"Today" is the local date of this computer's clock; no option changes it.
Exit codes: 0 means ALLOW after reserve, and recorded or shown after any other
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

try:
    import fcntl
except ImportError:
    fcntl = None

LEDGER_NAME = "spend-ledger.json"
LEDGER_FORMAT = "spend-gate/3"
EXIT_OK, EXIT_SETUP, EXIT_REFUSED, EXIT_NOTICE = 0, 2, 3, 4
KINDS = ("once", "monthly")
STATES = ("reserved", "charged", "cancelled")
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
    usable = isinstance(raw, (int, float, str)) and not isinstance(raw, bool)
    text = "" if not usable else (raw.strip() if isinstance(raw, str) else repr(raw))
    if usable and isinstance(raw, float) and text.endswith(".0"):
        text = text[:-2]
    if not PLAIN_AMOUNT.fullmatch(text):
        raise GateError(EXIT_SETUP, "%s must be a plain number such as 12 or 12.50, at most nine digits "
                        "before the point, got %r" % (label, text[:24] or raw))
    whole, _, part = text.partition(".")
    return int(whole) * 100 + int((part + "00")[:2])


def shown(cents):
    return "%d.%02d" % divmod(cents, 100)


def to_day(text, label):
    candidate = text.strip() if isinstance(text, str) else ""
    if not PLAIN_DAY.fullmatch(candidate):
        raise GateError(EXIT_SETUP, "%s must be a date written YYYY-MM-DD" % label)
    try:
        return datetime.date.fromisoformat(candidate)
    except ValueError:
        raise GateError(EXIT_SETUP, "%s is not a real calendar date: %s" % (label, candidate))


def month_of(day):
    return day.year * 12 + day.month - 1


def month_name(index):
    return "%04d-%02d" % (index // 12, index % 12 + 1)


def refuse_link(where, what):
    if os.path.islink(where):
        raise GateError(EXIT_SETUP, "the %s %s is a symbolic link; give the real file instead" % (what, where))


def parse_json_file(where):
    with open(where, "rb") as stream:
        raw = stream.read()
    return json.loads(raw.decode("utf-8"))


def read_budget(where):
    refuse_link(where, "budget file")
    if os.path.isdir(where):
        raise GateError(EXIT_SETUP, "the budget path %s is a folder, not a file" % where)
    try:
        raw = parse_json_file(where)
    except FileNotFoundError:
        raise GateError(EXIT_SETUP, "no budget file at %s; copy budget.example.json to budget.json "
                        "and set your own limits" % where)
    except (OSError, UnicodeDecodeError, ValueError) as err:
        raise GateError(EXIT_SETUP, "the budget file %s cannot be read as JSON (%s)" % (where, type(err).__name__))
    if type(raw) is not dict:
        raise GateError(EXIT_SETUP, "the budget file must hold one JSON object with currency, "
                        "month_limit and project_limit")
    missing = [key for key in ("currency", "month_limit", "project_limit") if key not in raw]
    if missing:
        raise GateError(EXIT_SETUP, "the budget file has no %s" % missing[0])
    currency = raw["currency"]
    if type(currency) is not str or not currency.strip() or len(currency) > 12:
        raise GateError(EXIT_SETUP, "currency in the budget file must be a short text such as EUR")
    kinds = raw.get("kinds", list(KINDS))
    if type(kinds) is not list or any(k not in KINDS for k in kinds):
        raise GateError(EXIT_SETUP, "kinds in the budget file must hold once and/or monthly in a list")
    banned = raw.get("never_for", [])
    if type(banned) is not list or any(type(w) is not str or not w.strip() for w in banned):
        raise GateError(EXIT_SETUP, "never_for in the budget file must hold words in a list")
    return {
        "currency": currency.strip(),
        "month_limit": to_cents(raw["month_limit"], "month_limit in the budget file"),
        "project_limit": to_cents(raw["project_limit"], "project_limit in the budget file"),
        "kinds": kinds,
        "never_for": [w.strip().lower() for w in banned],
    }


def ledger_beside(budget_path):
    folder = os.path.split(os.path.realpath(budget_path))[0]
    return os.path.join(folder, LEDGER_NAME)


def empty_ledger():
    return {"format": LEDGER_FORMAT, "projects": [], "reservations": [], "events": []}


def is_count(value):
    return type(value) is int and value >= 0


def shape_problem(data):
    if type(data) is not dict or data.get("format") != LEDGER_FORMAT:
        return "it is not a spend-gate ledger of format %s" % LEDGER_FORMAT
    for key in ("projects", "reservations", "events"):
        if type(data.get(key)) is not list:
            return "its %s list is missing" % key
    known = set()
    for project in data["projects"]:
        if type(project) is not dict or type(project.get("id")) is not str:
            return "a project entry is incomplete"
        if project.get("status") not in ("open", "closed"):
            return "a project entry is incomplete"
        to_day(project.get("start"), "a project start in the ledger")
        to_day(project.get("end"), "a project end in the ledger")
        known.add(project["id"])
    for item in data["reservations"]:
        if type(item) is not dict:
            return "a reservation entry is incomplete"
        kind_ok = item.get("kind") in KINDS
        if not kind_ok or item.get("project") not in known:
            return "a reservation entry is incomplete"
        if type(item.get("id")) is not str or not is_count(item.get("amount")) or item.get("status") not in STATES:
            return "a reservation entry is incomplete"
        if type(item.get("charges")) is not list:
            return "a reservation entry is incomplete"
        to_day(item.get("date"), "a reservation date in the ledger")
        if item["status"] == "cancelled":
            to_day(item.get("cancelled_on"), "a cancel date in the ledger")
        for paid in item["charges"]:
            if type(paid) is not dict or not is_count(paid.get("amount")):
                return "a recorded payment is incomplete"
            to_day(paid.get("date"), "a payment date in the ledger")
    return ""


def read_ledger(where):
    refuse_link(where, "ledger")
    if not os.path.lexists(where):
        return empty_ledger()
    if os.path.isdir(where):
        raise GateError(EXIT_SETUP, "the ledger path %s is a folder, not a file" % where)
    damaged = "the ledger %s is empty or damaged; restore it from a copy before anyone pays" % where
    try:
        data = parse_json_file(where)
    except (OSError, UnicodeDecodeError, ValueError):
        raise GateError(EXIT_SETUP, damaged)
    try:
        problem = shape_problem(data)
    except GateError:
        problem = "a date in it is not valid"
    if problem:
        raise GateError(EXIT_SETUP, "%s (%s)" % (damaged, problem))
    return data


def write_ledger(where, ledger):
    body = json.dumps(ledger, sort_keys=True, indent=2).encode("utf-8") + b"\n"
    descriptor, scratch = tempfile.mkstemp(prefix=".spend-ledger.", suffix=".tmp", dir=os.path.split(where)[0])
    try:
        os.write(descriptor, body)
        os.fsync(descriptor)
        os.close(descriptor)
        descriptor = None
        os.replace(scratch, where)
    except BaseException:
        if descriptor is not None:
            os.close(descriptor)
        if os.path.lexists(scratch):
            os.unlink(scratch)
        raise


def by_id(items, wanted, what):
    found = [item for item in items if item["id"] == wanted]
    if not found:
        raise GateError(EXIT_REFUSED, "there is no %s called %s" % (what, wanted))
    return found[0]


def project_table(data):
    return dict((project["id"], project) for project in data["projects"])


def first_month(item):
    return month_of(to_day(item["date"], "reservation date"))


def paid_in(item, month):
    return sum(paid["amount"] for paid in item["charges"] if month_of(to_day(paid["date"], "payment date")) == month)


def months_counted(item, project, today):
    start = first_month(item)
    if item["kind"] == "once":
        return range(start, start + 1)
    if item["status"] == "cancelled":
        stop = month_of(to_day(item["cancelled_on"], "cancel date"))
    else:
        stop = max(month_of(to_day(project["end"], "project end")), month_of(today))
    return range(start, max(start, stop) + 1)


def cost_in_month(item, project, month, today):
    span = months_counted(item, project, today)
    if month not in span or (item["status"] == "cancelled" and not item["charges"]):
        return 0
    if item["kind"] == "once":
        paid_total = sum(paid["amount"] for paid in item["charges"])
        return paid_total if item["status"] == "cancelled" else max(item["amount"], paid_total)
    stray = sum(paid["amount"] for paid in item["charges"]
                if month_of(to_day(paid["date"], "payment date")) not in span)
    extra = stray if month == span[0] else 0
    return max(item["amount"], paid_in(item, month) + extra)


def held_now(item, today):
    return item["status"] == "reserved" and first_month(item) > month_of(today)


def committed_in_month(data, month, today):
    owners = project_table(data)
    total = 0
    for item in data["reservations"]:
        total += cost_in_month(item, owners[item["project"]], month, today)
        if month == month_of(today) and held_now(item, today):
            total += item["amount"]
    return total


def committed_to_project(data, project, today):
    total = 0
    for item in data["reservations"]:
        if item["project"] != project["id"]:
            continue
        for month in months_counted(item, project, today):
            total += cost_in_month(item, project, month, today)
    return total


def note_event(data, today, who, action, **details):
    entry = dict(details, on=today.isoformat(), by=who, action=action)
    data["events"].append(entry)


def do_open(args, budget, data, today):
    if not PLAIN_ID.fullmatch(args.id):
        raise GateError(EXIT_SETUP, "--id may hold letters, digits, dot, dash and underscore (up to 64)")
    if args.id in project_table(data):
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
    hits = [word for word in budget["never_for"] if word in described]
    if hits:
        raise GateError(EXIT_REFUSED, "the budget never pays for anything described as '%s'" % hits[0])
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
    final = month_of(start) if args.kind == "once" else month_of(last_day)
    plan = list(range(month_of(start), final + 1))
    for month in sorted(set(plan) | {month_of(today)}):
        used = committed_in_month(data, month, today)
        if used + amount > budget["month_limit"]:
            why = "" if month in plan else " (until it is paid, a later reservation holds room in the current month)"
            raise GateError(EXIT_REFUSED, "%s has %s %s left of its month limit; this needs %s%s"
                            % (month_name(month), shown(max(0, budget["month_limit"] - used)), budget["currency"],
                               shown(amount), why))
    needed = amount * len(plan)
    used = committed_to_project(data, project, today)
    if used + needed > budget["project_limit"]:
        raise GateError(EXIT_REFUSED, "project %s has %s %s left; this plan needs %s over %d month(s)"
                        % (args.project, shown(max(0, budget["project_limit"] - used)), budget["currency"],
                           shown(needed), len(plan)))
    earlier = [item for item in data["reservations"] if item["project"] == args.project]
    rid = "%s/r%d" % (args.project, len(earlier) + 1)
    data["reservations"].append({"id": rid, "project": args.project, "what": args.what, "vendor": args.vendor,
                                 "kind": args.kind, "amount": amount, "date": start.isoformat(), "by": args.by,
                                 "status": "reserved", "charges": []})
    note_event(data, today, args.by, "reserve", reservation=rid, amount=amount)
    return EXIT_OK, ("%s: %s %s, %s, from %s; project %s has %s left"
                     % (rid, shown(amount), budget["currency"], args.kind, start, args.project,
                        shown(budget["project_limit"] - used - needed)))


def do_charge(args, budget, data, today):
    item = by_id(data["reservations"], args.reservation, "reservation")
    if item["status"] == "cancelled":
        raise GateError(EXIT_REFUSED, "%s is cancelled; a payment on it must go to the budget owner" % item["id"])
    amount = to_cents(args.amount, "--amount")
    if amount == 0:
        raise GateError(EXIT_SETUP, "--amount must be more than zero")
    paid_on = to_day(args.date, "--date")
    if paid_on > today:
        raise GateError(EXIT_REFUSED, "--date %s lies in the future (today is %s); record a payment only once "
                        "it has happened" % (paid_on, today))
    item["charges"].append({"amount": amount, "date": paid_on.isoformat(), "receipt": args.receipt, "by": args.by})
    item["status"] = "charged"
    note_event(data, today, args.by, "charge", reservation=item["id"], amount=amount)
    project = project_table(data)[item["project"]]
    span = months_counted(item, project, today)
    notices = []
    if month_of(paid_on) not in span:
        notices.append("the payment is dated %s, outside the month of its reservation (%s)"
                       % (paid_on, month_name(span[0])))
    elif paid_on < to_day(item["date"], "reservation date"):
        notices.append("the payment is dated before its reservation")
    if item["kind"] == "once":
        paid_so_far = sum(paid["amount"] for paid in item["charges"])
    else:
        paid_so_far = paid_in(item, month_of(paid_on))
    if paid_so_far > item["amount"]:
        notices.append("more was paid than the %s reserved" % shown(item["amount"]))
    counted = month_of(paid_on) if month_of(paid_on) in span else span[0]
    if committed_in_month(data, counted, today) > budget["month_limit"]:
        notices.append("%s is now over its month limit" % month_name(counted))
    if committed_to_project(data, project, today) > budget["project_limit"]:
        notices.append("project %s is now over its limit" % project["id"])
    if notices:
        return EXIT_NOTICE, "recorded %s on %s, but %s; tell the budget owner" % (
            shown(amount), item["id"], "; ".join(notices))
    return EXIT_OK, "recorded %s %s on %s" % (shown(amount), budget["currency"], item["id"])


def do_cancel(args, budget, data, today):
    item = by_id(data["reservations"], args.reservation, "reservation")
    if item["status"] == "cancelled":
        raise GateError(EXIT_REFUSED, "%s was already cancelled on %s" % (item["id"], item["cancelled_on"]))
    stop = to_day(args.date, "--date")
    reserved_on = to_day(item["date"], "reservation date")
    if stop < reserved_on:
        raise GateError(EXIT_REFUSED, "--date %s lies before the reservation (%s); a cancel cannot be back-dated"
                        % (stop, reserved_on))
    paid_days = [to_day(paid["date"], "payment date") for paid in item["charges"]]
    if paid_days and stop < max(paid_days):
        raise GateError(EXIT_REFUSED, "--date %s lies before a payment recorded on %s" % (stop, max(paid_days)))
    item.update({"status": "cancelled", "cancelled_on": stop.isoformat(), "proof": args.evidence})
    note_event(data, today, args.by, "cancel", reservation=item["id"])
    return EXIT_OK, "cancelled %s from %s" % (item["id"], stop)


def do_close(args, budget, data, today):
    project = by_id(data["projects"], args.project, "project")
    if project["status"] == "closed":
        raise GateError(EXIT_REFUSED, "project %s is already closed" % project["id"])
    closed_on = to_day(args.date, "--date")
    project.update({"status": "closed", "closed_on": closed_on.isoformat(), "note": args.note or ""})
    note_event(data, today, args.by, "close", project=project["id"])
    running = [item["id"] for item in data["reservations"] if item["project"] == project["id"]
               and item["kind"] == "monthly" and item["status"] != "cancelled"]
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
    for project in data["projects"]:
        total = committed_to_project(data, project, today)
        projects.append({"id": project["id"], "status": project["status"], "committed": shown(total)})
        lines.append("%s (%s, %s to %s): %s of %s" % (project["id"], project["status"], project["start"],
                                                     project["end"], shown(total), shown(budget["project_limit"])))
        if total > budget["project_limit"]:
            notices.append("project %s is over its limit" % project["id"])
        if project["status"] == "open" and to_day(project["end"], "project end") < today:
            notices.append("project %s passed its end on %s; close it" % (project["id"], project["end"]))
    owners = project_table(data)
    for item in data["reservations"]:
        owner = owners[item["project"]]
        ended = owner["status"] == "closed" or to_day(owner["end"], "project end") < today
        if item["kind"] == "monthly" and item["status"] != "cancelled" and ended:
            notices.append("%s still runs after its project ended; cancel it" % item["id"])
    lines += ["needs the budget owner: " + text for text in notices]
    extra = {"month": month_name(now), "month_committed": shown(this_month), "projects": projects}
    return (EXIT_NOTICE if notices else EXIT_OK), "\n".join(lines), extra


class LedgerLock:
    def __init__(self, lock_path):
        self.lock_path = lock_path
        self.stream = None

    def __exit__(self, *problem):
        try:
            fcntl.flock(self.stream.fileno(), fcntl.LOCK_UN)
        finally:
            self.stream.close()
        return False

    def __enter__(self):
        if fcntl is None:
            raise GateError(EXIT_SETUP, "this computer offers no file locking (Windows, for example), so two "
                            "agents could both take the last of the budget; nothing was recorded; use macOS or "
                            "Linux, or keep the spreadsheet described in SKILL.md")
        refuse_link(self.lock_path, "lock file")
        self.stream = open(self.lock_path, "a")
        fcntl.flock(self.stream.fileno(), fcntl.LOCK_EX)
        return self


class Parser(argparse.ArgumentParser):
    def error(self, message):
        raise GateError(EXIT_SETUP, "%s (add --help to see the options)" % message)


LAYOUT = (
    ("open", do_open, ("id", "purpose", "owner", "start", "end", "expected", "stop"), ()),
    ("reserve", do_reserve, ("project", "what", "vendor", "amount", "by"), ("date",)),
    ("charge", do_charge, ("reservation", "amount", "date", "receipt", "by"), ()),
    ("cancel", do_cancel, ("reservation", "date", "evidence", "by"), ()),
    ("close", do_close, ("project", "date", "by"), ("note",)),
    ("status", None, (), ()),
)


def build_parser():
    shared = Parser(add_help=False)
    shared.add_argument("--budget", default=os.environ.get("SPEND_GATE_BUDGET", "budget.json"),
                        help="budget file (default: budget.json in the current folder, or $SPEND_GATE_BUDGET)")
    shared.add_argument("--json", help="answer in one line of JSON", action="store_true")
    top = Parser(description="Reserve money inside a budget before paying. The tool never pays.")
    commands = top.add_subparsers(dest="command")
    commands.required = True
    for name, handler, needed, optional in LAYOUT:
        piece = commands.add_parser(name, parents=[shared])
        for flag in needed:
            piece.add_argument("--" + flag, required=True)
        for flag in optional:
            piece.add_argument("--" + flag)
        if name == "reserve":
            piece.add_argument("--kind", choices=KINDS, required=True)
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


def main(argv):
    words = list(argv)
    as_json, command, extra = "--json" in words, None, {}
    try:
        parsed = build_parser().parse_args(words)
        as_json, command = parsed.json, parsed.command
        outcome, text, extra = execute(parsed)
    except GateError as err:
        outcome, text = err.code, err.text
    except Exception as err:
        outcome, text = EXIT_SETUP, "stopped by an unexpected %s; do not pay" % type(err).__name__
    word = verdict_word(outcome, command)
    if as_json:
        answer = dict(extra, verdict=word, exit=outcome, message=text)
        print(json.dumps(answer, sort_keys=True))
    else:
        plain_status = command == "status" and outcome in (EXIT_OK, EXIT_NOTICE)
        print(text if plain_status else "%s: %s" % (word, text))
    return outcome


if __name__ == "__main__":
    exit_status = main(sys.argv[1:])
    sys.exit(exit_status)
