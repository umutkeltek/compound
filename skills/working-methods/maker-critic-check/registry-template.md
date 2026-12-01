# Registry of repeated work

<!-- One row per kind of work. Fill a row only from what really exists (the recipe page,
the check, the ship step), not from a plan. Re-check a row when its check changes. -->

Columns:

- **goes to:** where the result ends up (customers, public, team, only me).
- **maker:** who or what makes it.
- **critic:** the second model, and whether it is from a different company (diff) and
  required (req) or optional (opt).
- **check:** the script, formula or checklist, or "none".
- **blocks:** does the ship step refuse without a PASS? (yes / partly / no)
- **ship step:** the action that sends the result out.
- **recipe:** the recipe page, or "none".

| kind of work | goes to | maker | critic | check | blocks | ship step | recipe |
|---|---|---|---|---|---|---|---|
| monthly client newsletter | customers | assistant, newsletter instructions | other-company model, diff, req | date and link check script | yes | mailing tool sends only a file with a matching PASS | newsletter/RECIPE.md |
| meeting notes | team | assistant | none | none | no | shared notes folder | none |

## Gaps to close first

List every row that goes to customers or the public and has `check = none` or
`blocks = no` or `partly`. Close the one with the costliest possible mistake first.
