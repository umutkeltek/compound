---
name: right-amount-of-checking
description: "Use when you are about to hand an agent a task of more than a few minutes, or when agents spend more time testing, reviewing and comparing than making. It sets how much checking a task deserves before the work starts, and when the checking stops."
license: Apache-2.0
---

# The right amount of checking

Newer AI models check their own work without being told. Add old instructions such as "test
everything" and "review it again", and a ten-minute job turns into an hour of repeated
tests. Too little checking lets a costly mistake through. So decide the amount first, in
one line of the request.

## Pick a level

| Level | For | What the agent does |
|---|---|---|
| Light | Work you can undo in a minute: a draft, a small fix, a rename | Runs the tests for the part it changed, once. |
| Normal | Most work | The same, then the full test set one time, at the end. |
| Careful | Moving data, payments, deleting, sign-in, a bug that comes and goes | Checks as often as it needs, tries the way back, and has another agent read the result. |

If you cannot choose, ask: "If this is wrong, who notices, and what does it cost to put
right?" You notice, and it costs a minute: light. A customer notices: careful.

## Four lines to put in the request

Change them to fit; each one prevents a common waste.

1. **The finish line.** A number or a test that says done: "the page opens in under one
   second", "all 40 rows match the invoice list".
2. **The level.** "Light checking: test what you touched, once."
3. **The edge of the job.** "If you see something else worth fixing, tell me at the end.
   Do not start on it."
4. **The time.** "Plan for about half an hour. If it needs much longer, stop and say why."

Then leave the method to the agent. A long list of steps often makes the result worse
than a clear finish line does.

## When a second look pays

- **Things people look at** (a page, a picture, slides, an animation): ask for one more
  round, and say what to look for: "text that is cut off, uneven spacing, a button that is
  hard to find". "Make it better" is not enough. An animation needs a person's eyes.
- **Work that must be fast:** measure first, repair the slowest part, measure again, and
  keep the change only when the second number is clearly better and the tests pass.
- **A fresh reader:** give the task and the result to an agent that did not make it, and
  leave out the maker's explanation. Two rounds are the limit; after that, you decide.

A repeated job deserves more than this: see
[maker-critic-check](../maker-critic-check/SKILL.md).

## Signs that the amount is wrong

- **Too much:** a passing test runs again with nothing changed; old and new are compared
  though nobody asked; agents ask each other for permission; the third review finds only
  matters of taste.
- **Too little:** "it should work" with no output shown; a check skipped and not
  mentioned; the same mistake comes back a week later.

Once a month, look at your standing instructions and remove the ones written for an older
model. If a line only says "think hard" or "double-check everything", try a week without it.

## Example (made up)

A shop owner wants a price list turned into a web page. The request: "Here is the list.
Done means every price on the page equals the list. Light checking for the layout, but
compare every price once. Tell me about other problems on the site; do not fix them. About
twenty minutes." The agent builds the page, compares the prices one time, and closes with
one note: the phone number in the footer is out of date.
