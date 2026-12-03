---
name: when-to-add-a-second-agent
description: "Use when deciding whether a job needs one agent, a second agent, a reviewer or a team, and when writing the brief for a helper agent. Also use when helpers duplicated existing work, stopped too early, reviewed in endless rounds, or overloaded the computer."
license: Apache-2.0
---

# When to add a second agent

Extra agents feel faster, but each one costs setup, coordination and review. Begin with
the fewest agents that can deliver a result someone accepts, and add one only when you
can say what it will buy.

## Which jobs need this

Use this page for a job that passes any one of these tests: it will take more than an
hour; it touches more than one file, system or person; or a mistake in it would reach a
customer or the public. Smaller jobs: just do them.

## Six lines to write first

Write these before starting. Five minutes of answers settle how many agents to use.

```text
Who gains             When this is finished, who can do what they cannot do today?
Boundaries            Which files, inputs and actions belong to whom? What is off limits?
Wrong but looks done  Which result would pass a quick glance and still let that person down?
Done means            Which check, run at the end, proves it finished, and fails on that result?
Handed back           What comes back at the end, and who takes over from there?
Second agent if       Which visible failure, or which separate piece of work, justifies a helper?
```

Exactly one owner, a person or one agent, keeps the final result and talks to whoever
asked for the work. Helpers hand their work and their proof to that owner and to nobody
else.

## Pick the arrangement

| Before starting, you know that... | Run it as |
|---|---|
| The work is one chain (each step needs the last), or one owner can make and check all of it. | **One agent**, which fixes whatever its own check finds. |
| A cheap first try usually works, and one known kind of failure needs a specialist. | **One agent first; a specialist only for that failure.** Give the specialist just the failing input, the expected result and the evidence, then run the same check again. |
| The job splits into parts that can be made and checked apart. | **Two agents, each with its own part.** Each owns its files and returns a named result; the owner joins them and checks the whole. Worth it only when working side by side, plus setup and joining, beats working one after the other. |
| Someone else must review or approve. | **Book that reviewer at the start**, and plan for their time. |

## What a helper's brief must hold

A helper knows only what its brief says. These items prevent the usual failures:

- **The goal, and who will use the result.**
- **What is already there.** Before writing the brief, search under every name the thing
  could have, and put what you find in the brief as "build on this". Helpers who are not
  told will rebuild it.
- **Limits that say what to do at the edge.** A limit such as "stop if you must change
  shared files" gets read as broadly as possible and halts everything. Write instead:
  "do not change shared files; when one step would need that, describe that one change
  exactly and finish the rest."
- **The bar, set before any review**, as a number or a check result. Reviews always find
  one more thing, so "until the reviewer is happy" never ends. Limit the rounds (see
  [maker-critic-check](../maker-critic-check/SKILL.md)). A helper may run the check it was
  given and repair its work until it passes; it never writes or edits the check that
  approves its own work.
- **What comes back:** the result, the check's output, what is unfinished, and a short
  handoff file that lets someone restart a stopped helper within minutes.

## The owner's check: can every wait end?

Before starting helpers, the owner looks at each thing a helper will wait for ("start
when the page is live", "go on after the review") and asks: does it depend on something
that very helper is supposed to do? If it does, the helper will wait forever; change the
order of the steps before anyone starts.

## With a single chat assistant

All of this works with one chat app. The second agent is simply a second chat: open a
new conversation, paste in the brief, then copy its answer back into the first chat,
which stays the owner. A new chat has not seen the first one, which makes it a fair
reviewer; it also knows only what you paste.

Example (made up): Ana drafts a grant application with one assistant. In a new chat she
pastes the draft and the funder's checklist and asks: "Which checklist items does this
draft miss?" She copies the answer into her first chat and asks it to fix those items.

## Spare the computer

Each helper takes memory, processor time and a share of any online service's usage
limits. Start helpers a few at a time, check that the machine has room before each
start, and let heavy jobs finish between waves. Helpers that use the same online service
share its limits.

## Did the helper pay off?

Run both arrangements on the same kind of job, with the same inputs, and fill in:

| Per job | One agent | With a helper |
|---|---|---|
| Results accepted | | |
| Time until accepted | | |
| Your own minutes | | |
| Cost | | |
| Rework, failed and timed-out tries | | |

Keep the current arrangement when the numbers do not clearly favour the change. A sharper
check, a smaller input or a better handoff note often helps more than another agent.

## Example (made up)

A two-person software team adds export to its invoicing tool. The owner writes:

- Who gains: a user downloads this month's invoices as a spreadsheet and as PDF files.
- Boundaries: helper A owns the spreadsheet export, helper B the PDF export; the owner
  owns the shared invoice model and the joint test.
- Wrong but looks done: spreadsheet totals that differ from the PDFs by rounding.
- Done means: a test exports the same ten invoices both ways and compares every total.
- Handed back: each helper returns its code, its own test output and open questions.
- Second agent if: the two exports do not depend on each other, so two helpers save time.
