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

1. **Open a project** before any money is spent on it: what it is for, who owns it, its
   start and end dates, the expected total, and when to stop.
2. **Reserve before paying.** Ask the gate for the exact amount. Pay **only** after it
   answers ALLOW. Any other answer means do not pay.
3. **Record what was really paid**, with a receipt reference.
4. **Cancel monthly plans** when they are no longer needed, with proof of the
   cancellation.
5. **Close the project** at its end.

A payment made without a reservation is a mistake to report at once, not something to
fix quietly.

## The budget file

Limits live in a small file the budget owner writes, not in the agent's head. See
[budget.example.json](budget.example.json):

| Field | Meaning |
|---|---|
| `currency` | The currency every amount is in. |
| `month_limit` | The most that may be committed in one calendar month, across all projects. |
| `project_limit` | The most one project may cost over its whole life. |
| `kinds` | Allowed payment kinds: `once` and `monthly`. Leave out `monthly` to forbid subscriptions. |
| `never_for` | Words that make a reservation refused when they appear in what is bought or from whom (for example "annual"). |

A monthly plan counts in full in **every** month from its first payment until the
project's planned end, so a cheap monthly plan can still be refused when the months add
up. A plan that was not cancelled keeps counting after the end.

Raising a limit is the budget owner's decision. An agent never edits the budget file to
make a reservation fit; it reports the refusal instead (see
[only-three-things-reach-me](../only-three-things-reach-me/SKILL.md)).

## The tool

[spend_gate.py](spend_gate.py) is a small Python 3 script with no extra packages. It
records; it does not pay. Copy the folder, copy `budget.example.json` to `budget.json`,
set your limits, then:

```bash
python3 spend_gate.py open --id note-app-trial --purpose "try a note-taking app" \
  --owner dana --start 2030-03-01 --end 2030-04-30 --expected 12 --stop "if nobody uses it"
python3 spend_gate.py reserve --project note-app-trial --what "one month, team plan" \
  --vendor "the app maker" --amount 6 --kind monthly --by assistant
python3 spend_gate.py charge --reservation note-app-trial/r1 --amount 6 \
  --date 2030-03-02 --receipt "invoice 0012" --by assistant
python3 spend_gate.py status
```

| Exit | Meaning | What to do |
|---|---|---|
| 0 | ok, or ALLOW for a reservation | Go ahead and pay that amount. |
| 2 | usage or setup error (for example no budget file) | Do not pay. Fix the command or the setup. |
| 3 | REFUSED | Do not pay. Tell the budget owner what was refused and why. |
| 4 | recorded, but needs attention (paid more than reserved, a plan still running) | Tell the budget owner. |

Every change is written under a file lock, so two agents can never both take the last
of a budget. Add `--json` for a machine-readable answer. `--budget` and `--ledger` (or
the variables `SPEND_GATE_BUDGET` and `SPEND_GATE_LEDGER`) choose the files. Run
`python3 -m unittest discover -s <this folder>` to test the tool.

## Without the tool

A shared spreadsheet works too: one row per reservation with project, what, amount, kind,
date, status (reserved, charged, cancelled), receipt. Add one total per month and one
per project, and a rule that a row must exist, under the limits, before anyone pays.
The tool only makes the arithmetic and the "no two people take the last money" part
automatic.

## Example (made up)

Sam keeps the books for a small repair shop and lets an assistant handle small software
purchases. The shop's budget allows a modest monthly total and a smaller amount per
project, and never yearly plans. The assistant wants to try a booking tool for two months.
It opens a project, reserves the first month, and gets ALLOW. A week later it tries to
add a second tool to the same project; the gate refuses because the two monthly plans
would pass the project limit by the second month. The assistant tells Sam in one line
and waits.
