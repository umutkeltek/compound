---
name: save-what-the-work-taught
description: "Use when a job ends and it taught something another agent or a later session could use: a result, a failed try, a working method, a guess you had to make, or a decision taken on someone's behalf. Also use before a job begins, to read what earlier work already learned."
license: Apache-2.0
---

# Notes that outlive the session

A session forgets everything when it ends, unless something is written where the next
session will look. Long reports are rarely read twice; a short note in the right place
is. Writing one takes about two minutes per job.

## Where notes live

By default an agent keeps notes in a folder named `notes` inside the project folder,
unless the person's rules file names another place. If there is no such folder yet,
the agent creates it, writes the first note there, and mentions the new folder in its
report. A shared sheet or Compound works too (see "Storage options").

## Before a job

Read the notes left by earlier, related work before you plan. Treat each one as a lead,
not a fact: it says where it came from, and you check that place before acting on it.

## After a job: one note for each thing learned

One to four notes is usual. Each answers six questions:

1. **What is now known?** One statement about the world, not about your activity:
   "Friday deliveries arrived on Monday in three of the last four weeks", not "I looked
   at the deliveries".
2. **Which kind?** See the table below.
3. **How certain?** `measured` (counted in a real record), `observed` (seen directly at
   the source), `inferred` (your own conclusion or estimate), or `unknown`.
4. **Based on what?** A file and line, or a link with the date you read it.
5. **Which result would disprove it?** Required for an assumption or a method.
6. **Who needs it next?** Give it the tags that the next related job will search for,
   such as the project, the customer group or the topic.

| Kind | For |
|---|---|
| result | how a try turned out, with its numbers |
| observation | something seen at its source; never your own conclusion |
| assumption | something you assumed or concluded: certainty `inferred`, plus "wrong if ..." |
| method | a tested rule, "When <situation>: <move>", only after it held in real use more than once |
| decision | a choice made for one piece of work, naming what it covers (in Compound: a campaign, an experiment or a product) |

## Rules for notes

- **One statement per note.** Two findings make two notes.
- **Never mark a note surer than it is.** An estimate is `inferred`; what nobody knows is
  `unknown`; when the source does not say when it was made, leave that date blank.
- **Write down what failed, too.** A try that did not work, with its reason, often helps
  the next person more than a success does. Give it the same care.
- **Exact words or none.** A person's words enter a note only as an exact quote, with
  where they said it. A summary of what someone "wants" is an assumption; mark it so.
- **No personal data in notes.** Names, addresses and contact details stay in their own
  file; a note may say that such a list exists, how long it is and where it sits.
- **Replace, do not delete.** A note that proves wrong gets a newer note that replaces it
  and says why; the old one stays in the history.
- **Skip what is already written down** as a rule or a task somewhere else.

## Decisions taken for someone else

This note is for a decision that the person's rules already allowed you to take in their
place. The person being away is never permission on its own, and a step with no way back
still waits for them (see [only-three-things-reach-me](../only-three-things-reach-me/SKILL.md)).
For each such decision, save one note with three labelled parts:

- **Decision:** what you did.
- **How to reverse it:** the steps, or "cannot be reversed".
- **Reason:** why you did it.

When they are back, the person reads these notes starting with the least certain. Notes
about a decision that cannot be reversed, or that do not say how to reverse it, go first.

## Storage options

- **Plain folder:** one short text file per note, the six questions as headings, named
  like `2030-03-14-friday-deliveries-late.md` so the files sort by date.
- **Shared sheet:** one row per note, one column per question.
- **Compound:** the simplest correct line records an observation:

  ```bash
  compound finding record --kind observation --certainty observed \
    --topic "friday deliveries late" --body "<the note>" --source "<file:line or link>"
  ```

  The other kinds need a little more:

  | Kind | Add |
  |---|---|
  | result | `--outcome worked`, `failed` or `inconclusive`, and `--facet experiment=<name>` (or `--facet channel=<name>`) |
  | assumption | `--wrong-if "<what would disprove it>"`; Compound stores its certainty as assumed |
  | method | `--certainty measured` or `observed`, `--wrong-if`, `--review-by <YYYY-MM-DD>`, `--facet area=<name>` |
  | decision | `--scope campaign:<name>` (or `experiment:<name>`, `product:<name>`) |

  These five forms are accepted as written. When a line is refused, the message names
  what is missing. Recorded notes are offered to later tasks that share their tags.

## Example (made up, round numbers)

For one month, a small office's assistant sent invoice reminders three days before the
due date instead of on it. It saves:

- result, measured: "With early reminders, 20 of 30 invoices were paid on time; the month
  before, 15 of 30." Source: the invoice list, columns "due" and "paid".
- assumption, inferred: "The earlier reminder caused the rise, not the season. Wrong if:
  on-time payments stay this high next month with reminders back on the due date."
- decision (scope `campaign:invoice-reminders`): "Decision: kept the early reminders.
  How to reverse it: set the reminder back to the due date. Reason: more invoices were
  paid on time and no client complained."
