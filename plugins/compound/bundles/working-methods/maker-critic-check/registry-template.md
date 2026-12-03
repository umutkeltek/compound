# Registry of repeated jobs

Fill each row from what exists today (the recipe page, the check, the release step),
never from a plan. Look at a row again whenever its check changes.

Columns:

- **job:** the repeated kind of work.
- **made by:** the person or assistant that produces it.
- **second look:** who reviews it, written as "other company" or "same company", then
  "always" or "sometimes"; "none" for a job that runs without one.
- **check:** the script, formula or yes/no list, or "none".
- **release:** the action that sends the result out.
- **refuses without PASS?** yes or no. Write yes only if release really cannot happen
  without a fresh PASS.
- **reaches:** who sees the result (customers, the public, the team, only me).
- **recipe:** the recipe page, or "none".

The two rows below are made-up examples. Delete them and add your own.

| job | made by | second look | check | release | refuses without PASS? | reaches | recipe |
|---|---|---|---|---|---|---|---|
| (example) monthly client newsletter | assistant with newsletter instructions | other company, always | date and link check script | mailing tool sends only a file with a matching PASS | yes | customers | newsletter/RECIPE.md |
| (example) meeting notes | assistant | none | none | shared notes folder | no | team | none |

## Gaps to close first

List every row that reaches customers or the public and has `check = none`, or
`refuses without PASS? = no`. Start with the one whose mistake would cost most.
