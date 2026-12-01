---
name: save-what-the-work-taught
description: "Use when a job ends and it taught something another agent or a later session could use: a result, a failed try, a working method, a guess you had to make, or a decision taken on someone's behalf. Also use at the start of a job, to read what earlier work already learned."
license: Apache-2.0
---

# Save what the work taught

What one session learns is lost when the session ends, unless it is written where the
next session will see it. A long report rarely gets read. A short note, saved where the
next related job looks first, does. This takes about two minutes per job.

## At the start of a job

Look for notes from earlier related work before you plan: the notes folder, the project
log, or your tool's memory search. Each note names its source; open the source before
you rely on it. A note is a lead, not a fact.

## At the end: one note per thing learned

Usually one to four notes. Each note answers these questions:

1. **What happened?** One statement. Say what happened, not what you did: "Friday
   deliveries arrived on Monday in three of the last four weeks", not "I checked the
   deliveries".
2. **What kind of note is it?** One of the kinds below.
3. **How sure are you?** `measured` (counted from a real record), `observed` (seen at the
   source), `inferred` (your conclusion), or `unknown`.
4. **Where did it come from?** A file and line, or a link and the day you read it.
5. **When would it be wrong?** For a guess or a rule: the result that would show it wrong.
6. **Who should see it next?** Tags that the next related job will search for: the
   project, the customer group, the topic.

| Kind | Use it for |
|---|---|
| result | the outcome of a try, with numbers if there are any |
| observation | something seen at its source, or a conclusion of yours (mark it `inferred`) |
| assumption | something you had to assume; always add "wrong if ..." |
| method | a checked rule: "When <situation>: <move>". Only after it held in real use more than once |
| decision | a choice made for one project or campaign, with its scope |

## Rules for notes

- **One statement per note.** Two findings make two notes.
- **Never raise the certainty.** An estimate stays `inferred`. Unknown stays `unknown`. A
  missing date stays empty.
- **A failed try is the most useful note there is.** Save it with the reason, as plainly
  as a success.
- **Quote people exactly or not at all.** A person's words go in a note only as an exact
  quote with the place they said it. A summary of what someone "wants" is your
  assumption; label it so.
- **A person is not a note.** Names, addresses and contact details stay in their own
  file. A note may say that a list exists, how long it is, and where it is.
- **Correct, do not erase.** When a note turns out wrong, write a new note that replaces
  it and says why. Keep the old one in the history.
- **Do not repeat what is already written** as a rule or a task elsewhere.

## Decided on someone's behalf

When you decide something that the person would normally decide (because they were away,
or the rules allowed it), save one note with three parts, in this order:

1. **What was done.**
2. **Why.**
3. **Undo:** how to reverse it, or "cannot be undone".

The person reads these when they come back, least certain first. A missing "Undo" part
moves the note to the top.

## Where to keep notes

- **A plain folder:** one small text file per note, with the questions above as headings.
  A name like `2030-03-14-friday-deliveries-late.md` keeps them sorted.
- **A shared document:** one row per note, one column per question.
- **With Compound:** `compound finding record --topic "<short name>" --body "<the note>"
  --kind <kind> --certainty <how sure> --source "<file:line or link>"`, plus
  `--wrong-if "<result>"` for an assumption or method and `--facet <tag>=<value>` for
  tags. The note then appears in the brief of the next related task.
  `compound finding --help` lists the other options.

## Example (made up)

A small office's assistant sent invoice reminders three days before the due date, instead
of on the due date, for one month. It saves:

- result, measured: "With early reminders, 22 of 30 invoices were paid on time, against
  15 of 31 the month before." Source: the invoice list, columns "due" and "paid".
- assumption: "The earlier reminder, not the time of year, caused the rise. Wrong if: on-time
  payments stay this high next month with reminders back on the due date."
- decision (scope: invoicing): "Kept the early reminders. Why: more invoices paid on time
  and no client complained. Undo: set the reminder back to the due date."
