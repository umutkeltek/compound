#!/usr/bin/env python3
"""spend_gate: reserve money before paying, inside limits set in a budget file.

It records; it does not pay. The rule for every agent and person who uses it:
  1. open a project: purpose, owner, dates, expected total, when to stop;
  2. reserve before paying, and pay only after this tool prints ALLOW;
  3. charge what was really paid, with a receipt reference;
     cancel a monthly plan when it is no longer needed; close the project at its end.
Paid without a reservation? Stop and tell the person who owns the budget.

Commands (amounts are plain numbers in the budget's currency; dates are YYYY-MM-DD):
  open    --id ID --purpose TEXT --owner WHO --start D --end D --expected N --stop TEXT
  reserve --project ID --what TEXT --vendor V --amount N --kind once|monthly --by WHO [--date D]
  charge  --reservation RID --amount N --date D --receipt REF --by WHO
  cancel  --reservation RID --date D --evidence TEXT --by WHO
  close   --project ID --date D --by WHO [--note TEXT]
  status
Options for every command: --budget FILE, --ledger FILE, --today D, --json.
Exit codes: 0 ok or ALLOW; 2 usage or setup error; 3 REFUSED, do not pay;
4 recorded, but the budget owner must hear about it.
"""

import argparse
import contextlib
import datetime as dt
import json
import os
import sys
import tempfile
from decimal import Decimal, InvalidOperation

try:
    import fcntl
except ImportError:
    fcntl = None

SCHEMA = "spend-gate.v1"
OK, USAGE, REFUSED, ATTENTION = 0, 2, 3, 4


class Stop(Exception):
    def __init__(self, code, message):
        super().__init__(message)
        self.code = code
        self.message = message


def cents(text):
    try:
        value = Decimal(str(text))
    except InvalidOperation:
        raise Stop(USAGE, f"not an amount: {text}")
    if value < 0 or value != value.quantize(Decimal("0.01")):
        raise Stop(USAGE, f"amount must be positive with at most two decimals: {text}")
    return int(value * 100)


def show(c):
    return f"{c // 100}.{c % 100:02d}"


def day(text):
    try:
        return dt.date.fromisoformat(text)
    except (TypeError, ValueError):
        raise Stop(USAGE, f"not a date (YYYY-MM-DD): {text}")


def month_of(d):
    return (d.year, d.month)


def months(first, last):
    y, m = first
    while (y, m) <= last:
        yield (y, m)
        y, m = (y + 1, 1) if m == 12 else (y, m + 1)


def load_budget(path):
    try:
        with open(path, encoding="utf-8") as f:
            b = json.load(f)
    except FileNotFoundError:
        raise Stop(USAGE, f"no budget file at {path}: copy budget.example.json and set your limits")
    except json.JSONDecodeError as e:
        raise Stop(USAGE, f"budget file is not valid JSON: {e}")
    for key in ("currency", "month_limit", "project_limit"):
        if key not in b:
            raise Stop(USAGE, f"budget file lacks {key}")
    return {
        "currency": str(b["currency"]),
        "month_limit": cents(b["month_limit"]),
        "project_limit": cents(b["project_limit"]),
        "kinds": list(b.get("kinds", ["once", "monthly"])),
        "never_for": [w.lower() for w in b.get("never_for", [])],
    }


@contextlib.contextmanager
def locked(ledger):
    with open(ledger + ".lock", "a") as lock:
        if fcntl is not None:
            fcntl.flock(lock, fcntl.LOCK_EX)
        yield


def load_ledger(path):
    if not os.path.exists(path):
        return {"schema": SCHEMA, "projects": [], "reservations": [], "log": []}
    with open(path, encoding="utf-8") as f:
        data = json.load(f)
    if data.get("schema") != SCHEMA:
        raise Stop(USAGE, f"{path} is not a spend-gate ledger")
    return data


def save_ledger(path, data):
    folder = os.path.dirname(os.path.abspath(path))
    fd, tmp = tempfile.mkstemp(dir=folder, prefix=".spend-ledger-")
    with os.fdopen(fd, "w", encoding="utf-8") as f:
        json.dump(data, f, indent=2, sort_keys=True)
        f.write("\n")
    os.replace(tmp, path)


def find(items, key, value, what):
    for item in items:
        if item[key] == value:
            return item
    raise Stop(REFUSED, f"no {what} named {value}")


def active_until(res, project):
    if res["status"] == "cancelled":
        return month_of(day(res["cancelled_on"]))
    return max(month_of(day(project["end"])), month_of(day(res["date"])))


def cost_in_month(res, project, month):
    if res["kind"] == "once":
        if month_of(day(res["date"])) != month:
            return 0
        if res["status"] == "cancelled" and not res["charges"]:
            return 0
        return max(res["amount"], sum(c["amount"] for c in res["charges"]))
    if month_of(day(res["date"])) <= month <= active_until(res, project):
        return res["amount"]
    if res["status"] != "cancelled" and month > active_until(res, project):
        return res["amount"]
    return 0


def month_total(data, month):
    projects = {p["id"]: p for p in data["projects"]}
    return sum(cost_in_month(r, projects[r["project"]], month) for r in data["reservations"])


def project_total(data, project):
    total = 0
    for r in data["reservations"]:
        if r["project"] != project["id"]:
            continue
        first = month_of(day(r["date"]))
        total += sum(cost_in_month(r, project, m) for m in months(first, active_until(r, project)))
    return total


def log(data, by, action, **fields):
    data["log"].append({"day": fields.pop("today"), "by": by, "action": action, **fields})


def cmd_open(data, a, budget, today):
    if any(p["id"] == a.id for p in data["projects"]):
        raise Stop(REFUSED, f"project {a.id} already exists")
    start, end = day(a.start), day(a.end)
    if end < start:
        raise Stop(USAGE, "end is before start")
    expected = cents(a.expected)
    data["projects"].append({"id": a.id, "purpose": a.purpose, "owner": a.owner, "start": a.start,
                             "end": a.end, "expected": expected, "stop": a.stop, "status": "open"})
    log(data, a.owner, "open", today=today.isoformat(), project=a.id)
    if expected > budget["project_limit"]:
        return ATTENTION, f"opened {a.id}, but the expected total {show(expected)} is over the project limit {show(budget['project_limit'])} {budget['currency']}: tell the budget owner"
    return OK, f"opened {a.id}"


def cmd_reserve(data, a, budget, today):
    project = find(data["projects"], "id", a.project, "project")
    if project["status"] != "open":
        raise Stop(REFUSED, f"REFUSED: project {a.project} is closed")
    if a.kind not in budget["kinds"]:
        raise Stop(REFUSED, f"REFUSED: kind {a.kind} is not allowed by the budget ({', '.join(budget['kinds'])})")
    words = f"{a.what} {a.vendor}".lower()
    for word in budget["never_for"]:
        if word in words:
            raise Stop(REFUSED, f"REFUSED: the budget never pays for '{word}'")
    amount = cents(a.amount)
    if amount == 0:
        raise Stop(USAGE, "amount must be more than zero")
    when = day(a.date) if a.date else today
    first = month_of(when)
    last = first if a.kind == "once" else max(first, month_of(day(project["end"])))
    for m in months(first, last):
        if month_total(data, m) + amount > budget["month_limit"]:
            left = budget["month_limit"] - month_total(data, m)
            raise Stop(REFUSED, f"REFUSED: month {m[0]}-{m[1]:02d} has {show(max(left, 0))} {budget['currency']} left")
    new_cost = amount * len(list(months(first, last)))
    project_left = budget["project_limit"] - project_total(data, project)
    if new_cost > project_left:
        raise Stop(REFUSED, f"REFUSED: project {a.project} has {show(max(project_left, 0))} {budget['currency']} left; this needs {show(new_cost)}")
    rid = f"{a.project}/r{1 + sum(1 for r in data['reservations'] if r['project'] == a.project)}"
    data["reservations"].append({"id": rid, "project": a.project, "what": a.what, "vendor": a.vendor,
                                 "amount": amount, "kind": a.kind, "date": when.isoformat(), "by": a.by,
                                 "status": "reserved", "charges": []})
    log(data, a.by, "reserve", today=today.isoformat(), reservation=rid, amount=amount)
    return OK, f"ALLOW {rid}: {show(amount)} {budget['currency']} {a.kind} for {a.what}; project has {show(project_left - new_cost)} left"


def cmd_charge(data, a, budget, today):
    res = find(data["reservations"], "id", a.reservation, "reservation")
    if res["status"] == "cancelled":
        raise Stop(REFUSED, f"{a.reservation} is cancelled: a payment here needs the budget owner")
    amount = cents(a.amount)
    res["charges"].append({"amount": amount, "date": day(a.date).isoformat(), "receipt": a.receipt, "by": a.by})
    res["status"] = "charged"
    log(data, a.by, "charge", today=today.isoformat(), reservation=a.reservation, amount=amount)
    paid = amount if res["kind"] == "monthly" else sum(c["amount"] for c in res["charges"])
    if paid > res["amount"]:
        return ATTENTION, f"recorded, but {show(paid)} is more than the reserved {show(res['amount'])}: tell the budget owner"
    return OK, f"recorded {show(amount)} {budget['currency']} on {a.reservation}"


def cmd_cancel(data, a, budget, today):
    res = find(data["reservations"], "id", a.reservation, "reservation")
    res["status"], res["cancelled_on"], res["evidence"] = "cancelled", day(a.date).isoformat(), a.evidence
    log(data, a.by, "cancel", today=today.isoformat(), reservation=a.reservation)
    return OK, f"cancelled {a.reservation} from {a.date}"


def cmd_close(data, a, budget, today):
    project = find(data["projects"], "id", a.project, "project")
    project["status"], project["closed_on"] = "closed", day(a.date).isoformat()
    project["note"] = a.note or ""
    log(data, a.by, "close", today=today.isoformat(), project=a.project)
    running = [r["id"] for r in data["reservations"]
               if r["project"] == a.project and r["kind"] == "monthly" and r["status"] != "cancelled"]
    if running:
        return ATTENTION, f"closed {a.project}, but these monthly plans still run: {', '.join(running)}. Cancel them."
    return OK, f"closed {a.project}"


def cmd_status(data, a, budget, today):
    month = month_of(today)
    lines = [f"this month: {show(month_total(data, month))} of {show(budget['month_limit'])} {budget['currency']}"]
    code = OK
    for p in data["projects"]:
        lines.append(f"{p['id']} ({p['status']}): {show(project_total(data, p))} of {show(budget['project_limit'])}")
        if p["status"] == "open" and day(p["end"]) < today:
            lines.append(f"  past its end date {p['end']}: close it or extend it")
            code = ATTENTION
    for r in data["reservations"]:
        project = find(data["projects"], "id", r["project"], "project")
        if r["kind"] == "monthly" and r["status"] != "cancelled" and day(project["end"]) < today:
            lines.append(f"  {r['id']} still runs after its project ended: cancel it")
            code = ATTENTION
    return code, "\n".join(lines)


COMMANDS = {"open": cmd_open, "reserve": cmd_reserve, "charge": cmd_charge,
            "cancel": cmd_cancel, "close": cmd_close, "status": cmd_status}

FIELDS = {
    "open": ["id", "purpose", "owner", "start", "end", "expected", "stop"],
    "reserve": ["project", "what", "vendor", "amount", "kind", "by"],
    "charge": ["reservation", "amount", "date", "receipt", "by"],
    "cancel": ["reservation", "date", "evidence", "by"],
    "close": ["project", "date", "by"],
    "status": [],
}


def parser():
    common = argparse.ArgumentParser(add_help=False)
    common.add_argument("--budget", default=os.environ.get("SPEND_GATE_BUDGET", "budget.json"))
    common.add_argument("--ledger", default=os.environ.get("SPEND_GATE_LEDGER", "spend-ledger.json"))
    common.add_argument("--today")
    common.add_argument("--json", action="store_true")
    p = argparse.ArgumentParser(description="Reserve money before paying, inside a budget.")
    sub = p.add_subparsers(dest="command", required=True)
    for name, fields in FIELDS.items():
        s = sub.add_parser(name, parents=[common])
        for field in fields:
            s.add_argument("--" + field, required=True)
        if name == "reserve":
            s.add_argument("--date")
        if name == "close":
            s.add_argument("--note")
    return p


def main(argv=None):
    a = parser().parse_args(argv)
    try:
        today = day(a.today) if a.today else dt.date.today()
        budget = load_budget(a.budget)
        with locked(a.ledger):
            data = load_ledger(a.ledger)
            code, message = COMMANDS[a.command](data, a, budget, today)
            if a.command != "status":
                save_ledger(a.ledger, data)
    except Stop as stop:
        code, message = stop.code, stop.message
    verdict = {OK: "ALLOW" if a.command == "reserve" else "ok", USAGE: "error",
               REFUSED: "REFUSED", ATTENTION: "attention"}[code]
    if a.json:
        print(json.dumps({"verdict": verdict, "exit": code, "message": message}))
    else:
        print(message)
    return code


if __name__ == "__main__":
    sys.exit(main())
