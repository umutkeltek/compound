---
name: only-three-things-reach-me
description: "Use when deciding whether to interrupt a person with a question, an approval request or an update, or when setting up how much an agent may do alone. Also use when a person says they get too many questions from agents, or that an agent stopped and waited for something it could have settled itself."
license: Apache-2.0
---

# Three kinds of interruption, and nothing else

Every message an agent sends costs the person some attention. Most questions never needed
asking: a file, an earlier note or the person's own rules held the answer, or a sensible
default was there to take. This method saves the person's attention for the few matters
nobody else can settle.

## What may reach the person

An agent interrupts the person for these three kinds, and for nothing else:

1. **A payment outside the budget.** Any spending beyond a limit the person wrote down.
   No budget set: every payment reaches the person. Inside a budget, the agent follows
   [reserve-before-paying](../reserve-before-paying/SKILL.md) and pays without asking.
   When the rules file and the gate's `budget.json` name different numbers, `budget.json`
   wins, because the gate reads it; the rules file should point at it, not repeat it.
2. **An action with no way back.** Deleting the only copy, sending mail that cannot be
   recalled, signing, publishing, ending a contract or an account for good.
3. **A decision or step only they can take.** Their signature or sign-in, anything that
   needs them in person, a choice about their own life or values, money that no written
   budget covers (a payment inside the budget is not this kind), every piece of work in
   the "draft first" mode below, and a plan they asked to see first: the agent presents
   the plan and waits.

For these three kinds, silence never means yes. The agent asks and then waits; until the
answer comes, the default is to do nothing about that item.

Everything else the agent simply does, and afterwards reports in a line.

## How to ask

Send one message with one question that a yes or a no answers. Put the two or three facts
the person needs above it. Say plainly that nothing happens until they reply, and name
the work that carries on meanwhile, if any.

## Modes: how far an agent may go with each kind of work

Give every repeating kind of work one of three modes:

| Mode | What it means | What the agent does |
|---|---|---|
| **parked** | Nothing is promised yet: an idea, a link, a maybe. | Adds it to `parked.md` beside the rules file, with related items, and shows it again when it fits. Never turns it into a task. |
| **draft first** | Not agreed yet, including anything that goes out in the person's name. | Prepares it fully; it reaches the person as a kind-3 decision and waits for their answer. |
| **agreed** | The person has already said yes to this kind of work. | Decides, acts, and reports afterwards. |

Only the person moves a parked item up to draft first or agreed. Work that goes out under
the person's own name stays draft first until they say otherwise.

## A missing fact is not yet a question

First look: the files, earlier notes, the rules file, the original source. If the fact is
still missing and a safe default exists, take the default, write down which one and why,
and carry on; the person can correct it later. A missing fact becomes a question only
when no safe default exists, and then it must fit one of the three kinds above.

## Keep count

Attention is spent like money, so it gets counted. Whoever sends the person a weekly
summary (an agent or an assistant) counts the questions and approval requests that
reached them that week and puts the number at the top of that summary. With no weekly
summary, keep a log of one line per week in the folder that holds the rules file. When
the number climbs, look for the cause (a rule not written yet, a missing budget, work
left in draft first that could be agreed) and fix the cause instead of asking faster.

## Example (made up)

Mira runs a small bakery and lets an assistant handle the paperwork.

- **Reordering flour** inside the monthly budget is agreed work. The assistant orders and
  then tells her: "Ordered the usual flour; it arrives Thursday."
- **A new price list** is draft-first work. The assistant prepares it with last year's
  prices beside the new ones and asks: "The new price list is ready. Shall I publish it
  on Monday as drafted? Until you answer, the old list stays up."
- **An idea for a summer menu** from a phone call is parked. The assistant files it with
  the date of the call and brings it back when she plans the summer.
- **A supplier offers a two-year contract** with a large discount. That money is outside
  the budget and hard to undo, so it reaches her with a short comparison and one
  question. Nothing is signed while she has not answered.

## Setting it up

1. List the repeating kinds of work in the person's week and give each one a mode.
2. Write the budget and a few examples of "no way back" into their rules file (see
   [my-rules](../my-rules/SKILL.md)).
3. Agree how the agent reports after acting: one daily summary, one message per action,
   or a log the person reads when they like.
