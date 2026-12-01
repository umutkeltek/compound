---
name: when-to-add-a-second-agent
description: "Use when deciding whether a job needs one agent, a second agent, a reviewer or a team, and when writing the brief for a helper agent. Also use when helpers duplicated existing work, stopped too early, reviewed in endless rounds, or overloaded the computer."
license: Apache-2.0
---

# When to add a second agent

More agents feel faster, but each one adds setup, coordination and review. Start with
the smallest team that can deliver an accepted result. Add a second agent only when you
can name what it buys.

## Six lines before any job of size

Write these before starting. They take five minutes and decide the team size.

```text
Outcome and user     What can someone do when this is finished?
Plausible wrong      What result could look finished and still hurt that person?
Acceptance check     Which check fails on that wrong result? What output proves success?
Owner and scope      Who owns which files or inputs? Which actions are allowed?
Help trigger         What visible failure, or independent piece, earns a second agent?
Return               The result, the check's output, what is left, who takes it next.
```

One person or agent owns the final result and the conversation with the user. Every
helper returns its work and its evidence to that owner.

## Choose the arrangement

| What you know before starting | How to run it |
|---|---|
| One owner can do and check the work, or each step depends on the last. | **One agent.** Let it fix what its own check finds. |
| A first pass is cheap, and a specialist could fix one known kind of failure. | **One agent, then a specialist on failure.** Send only the failing input, the expected result and the evidence. Re-run the same check. |
| Two parts can be made and checked separately. | **Two agents, separate scopes.** Each gets its own files and a named result. One owner joins them and runs the joint check. Split only if parallel time plus setup and joining beats doing it in order. |
| An independent review or sign-off is required. | **Book the reviewer before starting**, and count its time in the plan. |

## What a brief for a helper must contain

A helper knows only what the brief says. These items prevent the most common failures:

- **The goal and who will use the result.**
- **What already exists.** Search first, by every name the thing might have: "what
  already does this job, under any name?" Put what you find in the brief as "this
  exists; build on it". Helpers that are not told rebuild what is already there.
- **The scope, and a stop rule with its edge.** Not "stop if you must change shared
  files" (read as widely as possible, it stops the whole job), but "do not change shared
  files; if one step needs that, write the exact change for that step and finish the
  others".
- **The bar, as a count or a check's answer, decided before the first review.** A reviewer
  always finds something, so "until the reviewer is satisfied" never ends. Cap review
  rounds (see [maker-critic-check](../maker-critic-check/SKILL.md)).
- **What to hand back:** the result, the check output, what is left, and a short handoff
  note so a stopped helper can be restarted in minutes.
- **No knots.** For anything that waits on a condition, ask: can this condition come true
  without this helper's own work? If not, the helper will wait forever.

## Mind the machine

Each helper uses memory, processor time and rate limits. Start helpers in small waves (a
few at a time), check that the computer has room before each start, and let heavy jobs
finish between waves. Two helpers that call the same online service share its limits.

## Check that the extra agent paid off

Compare arrangements on the same kind of job, with the same inputs. Count, per job:
accepted results, time to acceptance, your own minutes, cost, and rework. Count failed
and timed-out attempts too. Keep the current arrangement when the comparison is unclear.
Often the cheaper fix for slow work is a better check, a smaller input or a clearer
handoff, not another agent.

## Example (made up)

A two-person software team adds export to their invoicing tool. The owner writes:

- Outcome: a user downloads this month's invoices as a spreadsheet and as PDF files.
- Plausible wrong: totals in the spreadsheet differ from the PDFs by rounding.
- Acceptance check: a test exports the same ten invoices both ways and compares every total.
- Scope: helper A owns the spreadsheet export, helper B the PDF export; the owner owns the
  shared invoice model and the joint test.
- Help trigger: the two exports are independent, so two helpers save time.
- Return: each helper returns its code, its own test output, and open questions.
