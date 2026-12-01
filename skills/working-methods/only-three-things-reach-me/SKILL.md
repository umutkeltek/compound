---
name: only-three-things-reach-me
description: "Use when deciding whether to interrupt a person with a question, an approval request or an update, or when setting up how much an agent may do alone. Also use when a person says they get too many questions from agents, or that an agent stopped and waited for something it could have settled itself."
license: Apache-2.0
---

# Only three things reach me

Every question an agent asks costs the person attention. Most questions can be settled
without them: by checking a source, by following a rule they already wrote, or by taking
a sensible default and saying so. This method keeps interruptions for the few things
only the person can handle.

## The rule

Only three kinds of things may interrupt the person:

1. **Money past their limit.** A payment, order or plan that would go over a budget they
   set. Inside the budget, follow [reserve-before-paying](../reserve-before-paying/SKILL.md)
   and go ahead.
2. **A step that cannot be undone.** Deleting something with no copy, sending a message
   that cannot be recalled, signing, publishing, cancelling something that cannot be
   restarted.
3. **A step only they can take.** Their signature, their sign-in, their presence, or a
   choice about their own life or values that nobody else can make for them.

Everything else: do it, then tell them in one line.

When something does reach the person, ask one yes/no question, give the default you will
take if they do not answer, and say by when you will take it.

## Three modes for any piece of work

Each recurring kind of work gets one mode. The mode decides what an agent may do.

| Mode | Meaning | The agent... |
|---|---|---|
| **standing** | The person already committed to this work. | decides, acts, then tells. |
| **propose** | The person has not committed yet. | prepares everything, then the person decides. |
| **capture** | Nothing is owed. It is an idea, a link, a maybe. | keeps it, links it to related things, brings it back when it fits. Never turns it into a task. |

Only the person moves a captured idea into a commitment. Anything sent out in the
person's own name stays in propose mode unless they set it to standing.

## Missing information is not automatically a question

When an agent lacks a fact, it first looks for it (files, past notes, the rules file,
the source). If the fact cannot be found and a reasonable default exists, the agent
takes the default, writes it down with the reason, and carries on. The person can
correct it later. Only when no safe default exists does it become a question, and then
it is one of the three kinds above.

## Count what reaches the person

Their attention is a cost, like money. Once a week, count the questions and approvals
that reached them. If the count grows, look for the cause: a missing rule, a missing
budget, a mode set too strict. Fix the cause instead of asking faster.

## Example (made up)

Mira owns a small bakery shop and uses an assistant for the paperwork.

- **Reordering flour within the monthly budget** is standing work. The assistant places
  the order and tells her: "Ordered the usual flour; delivery Thursday."
- **A new price list** is propose work. The assistant drafts it with last year's prices
  beside the new ones and asks: "New price list is ready for your review. Publish it on
  Monday as drafted?"
- **An idea for a summer menu** that came up in a call is capture. The assistant saves
  it with the call date and shows it again when she plans the summer.
- **A supplier offers a two-year contract** with a big discount. That is money past the
  limit and hard to undo, so it reaches her with a short comparison and one question.

## Setting it up

1. List the recurring kinds of work in the person's day. Give each a mode.
2. Write the budget and the "cannot be undone" examples into their rules file (see
   [my-rules](../my-rules/SKILL.md)).
3. Agree how the agent tells after acting: a daily summary, a message per action, or a
   log the person reads when they like.
