---
name: reserve-before-paying
description: "Use when an agent or assistant is about to pay for anything (a subscription, a trial, a tool, an order, a service), when someone sets a spending limit for agents, or when you need to know how much of a budget is left. Also use when a payment happened without a record."
license: Apache-2.0
---

# Reserve before paying

An agent that can pay can overspend: two agents each take "the last of the budget", a
monthly plan keeps charging after the project ended, a trial turns into a yearly plan.
This method puts one simple record between every agent and every payment.

## The rule

1. **Open a project** before any money goes to it: its purpose, its owner, its first
   and last day, the total you expect, and the condition that ends it early.
2. **Reserve first.** Ask for the exact amount. Pay **only** when the answer is ALLOW.
   Every other answer means: do not pay.
3. **Record the real payment** afterwards, with a receipt number or link.
4. **Stop a monthly plan** the day it is no longer needed, and keep the proof.
5. **Close the project** when its last day comes.

A payment made without a reservation is reported to the budget owner the same day. It is
never fixed quietly.

## The budget file

Limits sit in a small file the budget owner writes, not in an agent's memory. Start from
[budget.example.json](budget.example.json); every name and number in it is invented, so
put in your own.

| Field | Meaning |
|---|---|
| `currency` | The currency of every amount. |
| `month_limit` | The most that may be committed in one calendar month, all projects together. |
| `project_limit` | The most one project may cost from start to end. |
| `kinds` | Which kinds are allowed: `once`, `monthly`. Remove `monthly` to forbid plans that renew. |
| `never_for` | Words that refuse a reservation when they appear in its description or its seller. |

A monthly plan counts in full in each month from its first month to the project's last
day. A plan nobody stopped goes on counting, month by month, until it is stopped.

Raising a limit is the budget owner's call. An agent never edits the budget file to make
a payment fit; it reports the refusal (see
[only-three-things-reach-me](../only-three-things-reach-me/SKILL.md)).

## The tool

[spend_gate.py](spend_gate.py) keeps the record; it never moves money. It needs a
terminal and Python 3, nothing else. Copy this folder, copy `budget.example.json` to
`budget.json`, set your limits, and try it (these four lines were run as shown):

```bash
python3 spend_gate.py open --id note-app-trial --purpose "try a note-taking app" \
  --owner dana --start 2030-03-01 --end 2030-04-30 --expected 12 --stop "if nobody uses it"
python3 spend_gate.py reserve --project note-app-trial --what "one month, team plan" \
  --vendor "the app maker" --amount 6 --kind monthly --by assistant --date 2030-03-01
python3 spend_gate.py charge --reservation note-app-trial/r1 --amount 6 \
  --date 2030-03-02 --receipt "invoice 0012" --by assistant
python3 spend_gate.py status
```

- `reserve --date` is the day the payment will happen; without it, today. It may not lie
  before the first day of this month, before the project's first day, or after its last
  day. The limits are checked for every month the plan runs and for this month too.
- `cancel` stops a reservation or a monthly plan: give `--reservation`, the `--date` it
  stopped, the `--evidence` (a cancellation mail, a screenshot name) and `--by`. That
  date may not be earlier than the reservation or than a payment already recorded.
- `close` ends a project: `--project`, `--date`, `--by`, and an optional `--note`. A
  project past its last day gets no new reservation: close it, or open a new one.
- "Today" is the date on this computer's clock. No option changes it.
- Add `--json` for an answer a script can read. `--budget FILE` (or the variable
  `SPEND_GATE_BUDGET`) picks the budget; the record, `spend-ledger.json`, always sits in
  the same folder as the budget, so every agent that uses that budget shares one record.
  A budget or record that is a symbolic link is refused.

| Exit | Meaning | What to do |
|---|---|---|
| 0 | On `reserve`: ALLOW. On other commands: recorded, or all is well. | After ALLOW, pay that amount. |
| 2 | A usage or setup problem (no budget file, a damaged record, no file locking). | Do not pay. Fix the setup. |
| 3 | REFUSED. | Keep the money. Tell the budget owner what was refused and why. |
| 4 | Recorded, but needs the owner (paid more than reserved, a month over its limit, a plan still running). | Tell the budget owner. |

Every write happens under a file lock. On macOS and Linux, agents that share one budget
file therefore cannot both take its last money. Where no file locking exists (Windows,
for example), the tool refuses to record anything; use it inside Linux there, or use the
spreadsheet below.

`never_for` reads only the `--what` and `--vendor` texts. It will not catch a yearly plan
described as "12 months, paid up front"; the agent still reads the checkout page.

Test the tool with `python3 -I -m unittest discover -v -s <this folder>`.

## Without the tool

A shared spreadsheet does the same job and needs no terminal and no Python. Give each
reservation a row: project, item, seller, amount, once or monthly, date, state (reserved,
paid, stopped), receipt. Add a total per month and one per project, and agree that the
row exists, inside both limits, before anyone pays. The tool only makes the sums and the
"nobody takes the last money twice" part automatic.

## Example (made up)

Sam keeps the books for a small repair shop and lets an assistant buy small software.
The shop's budget allows a modest monthly total, a smaller total per project, and no
yearly plans. The assistant wants to try a booking tool for two months. It opens a
project, reserves the first month and gets ALLOW. A week later it wants a second tool
for the same project; the gate refuses, because both monthly plans together would pass
the project limit in the second month. The assistant tells Sam in one line and waits.
