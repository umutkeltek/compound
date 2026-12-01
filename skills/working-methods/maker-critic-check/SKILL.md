---
name: maker-critic-check
description: "Use when a kind of work repeats and its result goes to customers, the public or other people (a newsletter, translations, reports, product text, support replies, code changes), and you want it to come out right every time. Also use when an agent-made result went out wrong, or when a review loop never ends."
license: Apache-2.0
---

# Maker, critic, check

One agent doing a repeated job alone will sometimes get it wrong in the same way twice.
This method gives every repeated kind of work three roles and one rule:

- **Maker:** does the work. Free to use any tool.
- **Critic:** reviews the maker's result. A model from a **different AI company** than
  the maker, because models from the same family tend to share blind spots.
- **Check:** a fixed test that does not use judgment and can say no. A small script, a
  spreadsheet formula, or a checklist with yes/no items.
- **The rule:** nothing goes out without a PASS from the check for that exact result.

## The recipe: one page per kind of work

Write one page for each repeated kind of work, with the same eight parts. Use the
[recipe template](recipe-template.md).

1. **Trigger.** The event that starts the work (a new order, a new month's data, a
   customer message). A timer is only a safety net for missed events.
2. **Inputs.** The exact files and facts the maker gets every time, and what earlier
   runs taught (see part 8).
3. **Maker.** Its instructions, its model, and the one output it returns.
4. **Critic.** Its model (a different company), the list of faults to hunt for, and its
   answer: a list of faults (where, what, why, fix). The maker then revises **once**,
   accepting or rejecting each fault with a reason.
5. **Check.** What it tests, how it answers PASS or FAIL with a reason for each FAIL, and
   the bar (which parts must pass 100%).
6. **Ship step.** The one action that sends the result out, and how it refuses without a
   fresh PASS.
7. **Outside read.** What later confirms it worked, seen from outside: the page read back
   after publishing, a reply from the customer, a number a week later.
8. **Lessons.** When the same reason fails twice, add one line to a lessons file that
   the next maker reads.

## Rules that keep the loop finite

- **Decide the bar before the first review.** Word it as a count or a check's answer
  ("all links open", "no sentence over 30 words", "every price matches the price list").
  "The critic is happy" is not a bar: a careful critic always finds something.
- **Cap the rounds.** One critic round, one revision, then the check. If the check
  fails, fix and re-run the check. If you need more critic rounds, allow at most two
  more, then ask the critic one narrow question: "Is anything still wrong that would
  change a decision?" If the answer is no, the remaining small remarks go into the
  result notes, and the work is done.
- **Bind the pass to the result.** The check records a fingerprint of what it judged (a
  hash, or simply the file's date and size plus a copy). The ship step compares it.
  Edits after the pass need a new pass.
- **The maker never writes or changes its own check** in the same sitting.

## The registry: every repeated job in one table

Keep one [registry](registry-template.md) with a row per kind of work: where it goes,
who makes it, who criticizes it, what checks it, and whether the ship step really
refuses without a pass. Look at the rows where results go to customers or the public and
there is no check, or the check does not block the ship step. Those are the gaps to
close first.

## Example (made up)

A small accounting office sends a monthly newsletter to clients.

- **Trigger:** the first working day of the month.
- **Maker:** an assistant drafts the newsletter from the month's tax-date list.
- **Critic:** a model from another company checks every date against the official list
  and flags unclear sentences.
- **Check:** a short script confirms every date in the text appears in the official
  list, every link opens, no "TODO" or "[name]" placeholder is left, and the text is
  under 600 words.
- **Ship step:** the mailing tool sends only the file whose fingerprint matches the
  latest PASS.
- **Outside read:** a week later, count replies that ask about a date. More than two
  means the text was unclear; add a lesson.

## When not to use it

A one-off task, or a small change in work that already has a check, does not need a
recipe. Start a recipe when a kind of work has gone out more than twice, or once with a
costly mistake.
