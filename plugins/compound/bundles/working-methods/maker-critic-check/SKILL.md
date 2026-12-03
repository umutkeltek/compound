---
name: maker-critic-check
description: "Use when a kind of work repeats and its result reaches customers, the public or colleagues (a newsletter, translations, reports, office letters and forms, product text, support replies, code changes), and you want it right every time. Also use when an agent-made result went out wrong, or when a review loop never ends."
license: Apache-2.0
---

# Maker, critic, check

Give a repeated job to one agent and sooner or later it makes the same mistake twice.
This method splits every repeated job into three roles and adds one rule:

- **Maker:** produces the result, with any tools it likes.
- **Critic:** reads the result and lists problems. Best taken from a **different AI
  company** than the maker, because models of one family tend to miss the same things.
- **Check:** a fixed test that uses no judgment and can say no: a small script, a
  spreadsheet formula, or a yes/no list that a person ticks. A list ticked by a model is
  a second critic, not a check.
- **The rule:** nothing goes out unless the check said PASS on that exact, final version.

The check is written by the job's owner, or by a helper who is not the maker, before the
first run. The maker may run the check and repair its work until it passes; it never
writes or edits the check that approves its own work.

A critic may be left out only for a job whose registry row says it runs without one (a
low-stakes job the team chose to run with maker and check alone). The check is never
left out.

## The recipe: a page for each repeated job

Use the [recipe template](recipe-template.md). Its parts, in running order:

1. **Starts when.** The event that begins a run: a new order, a month's figures, a
   customer message. A timer only catches events that were missed.
2. **Given to the maker.** What the maker receives on every run, including the lessons
   file of part 8.
3. **Made by.** The maker's instructions, which assistant, and the one file it hands back.
4. **Second look.** The critic: which assistant, what it hunts for, and its answer (for
   each problem: where, what is wrong, a suggested change). The maker makes one revision
   and answers each point: taken, or not taken and why.
5. **The check.** What it tests, its verdict (PASS, or FAIL plus why each failed item
   failed), the bar, and who wrote it.
6. **Release.** The single action that sends the result out; it must stop when no new
   PASS exists for this exact version.
7. **Did it work?** A sign from outside, some time later: the published page read back, a
   customer's answer, a figure a week on.
8. **Lessons.** When the check fails twice for the same reason, one line goes into a
   lessons file that every later maker reads.

The template ends with **Proof**: one real run that passed and one planted mistake that
the check refused, so anyone can see the check is able to say no.

## Keeping the loop short

- **Set the bar before the first review**, as a number or a check result: "every link
  opens", "no sentence over 30 words", "each price equals the price list". "The critic is
  satisfied" is not a bar; a thorough critic always finds one more thing.
- **Limit the rounds.** The steps run in this order:
  1. One critic round; then the maker revises its result one time.
  2. If the job's owner (not the maker) judges that the points need another look, up to
     two more critic rounds, each followed by one revision.
  3. Only when those extra rounds are used up and points remain, one narrow question to
     the critic: "Would anything you still see change what we decide?" On no, leftover
     small points go into the run notes. On yes, fix exactly that point; if the critic
     still says yes after the fix, the job's owner decides, and nothing is released
     until the owner has answered.
  4. Last, the check runs on the final version. On FAIL, fix and run it again; release
     only on PASS.
- **Check again after the last change.** The PASS must belong to the final text. Any edit
  after a PASS, even one comma, needs a new PASS.
- **Tie the PASS to the result.** The check records a fingerprint of what it judged (a
  hash, or the file's size and time plus a saved copy), and the release step compares it.

## The registry: all repeated jobs in one table

Keep one [registry](registry-template.md) with a row per repeated job: who makes it, who
reviews it, what checks it, how it is released, whether release truly refuses without a
PASS, and who sees the result. Start with the rows whose results reach customers or the
public with no check, or with a check that does not block release.

## No tools? A spreadsheet works

With only a spreadsheet, keep one sheet per job: a column per yes/no check item, a PASS
cell that is a formula over those items, and the agreement that nothing is sent while
that cell says FAIL.

## Example (made up)

A small accounting office sends its clients a newsletter every month.

- **Starts when:** the first working day of the month.
- **Made by:** an assistant drafts it from the month's list of tax dates.
- **Second look:** an assistant from another company compares every date with the
  official list and marks unclear sentences.
- **The check:** a short script, written by the office manager before the first issue,
  confirms that each date in the text is on the official list, each link opens, no
  placeholder such as "TODO" or "[name]" is left, and the whole text is shorter than 600
  words.
- **Release:** the mailing tool sends only the file whose fingerprint matches the latest
  PASS.
- **Did it work?** A week later, someone counts the client replies that ask about a date.
- **Lessons:** when the check fails twice for the same reason (say, a date missing from
  the official list), one line goes into the lessons file.

## When not to use it

A one-off task, or a small change to work that already has a check, needs no recipe.
Write one when a kind of work has gone out more than twice, or once with a costly mistake.
