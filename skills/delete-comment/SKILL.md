---
name: delete-comment
description: Remove the code comments from one slice of the repository under ADR-0008. Classify every comment as tautology, excuse, stale or decision record; delete tautology and stale comments, file an issue for each excuse, move each decision record into an ADR, strip the rest and lower the comment ratchet. Use when asked to delete comments, clean comments out of a package, run /delete-comment, or when TestCommentRatchet fails because comments grew.
---

# delete-comment — clear the comments out of one slice

The rule and its reasons are in `docs/adr/0008-comment-free-code.md`. This skill is the procedure.
One run handles one slice: a package, a directory or a short list of files. Pick a slice you can read
in full; a slice you only skim gets every comment called a tautology.

## 0 · Pick the slice and work in a worktree

Without a slice from the operator, take the files with the most comments that no other branch is
changing:

```sh
sort -t$'\t' -k2 -nr internal/arch/comment-ratchet-baseline.tsv | head -20
```

Work in a worktree on a new branch (AGENTS.md, main-checkout hygiene). Keep the slice to one owner
area so the change is easy to review.

## 1 · List every comment

```sh
COMPOUND_COMMENT_RATCHET_LIST=internal/<pkg>/ go test ./internal/arch -run 'TestCommentRatchet$' -count=1 -v | grep '^internal/'
```

Each line is `path:line:pure|trailing:source`. The listing uses the same rules as the ratchet, so
directives and generated files are already left out.

## 2 · Read each file in full and classify each comment

Read the code, not only the comments. Then put each comment block in one class:

| Class | The test | Action |
|---|---|---|
| Tautology | The names, types, tests or an error message already say it. | Delete. |
| Stale | It names code, a path, a commit, a person's procedure or a state that no longer exists or no longer applies. Check with `git grep` and `git log`. | Delete. |
| Excuse | It explains why a shortcut, a copy, a known wrong result or a "for now" is acceptable. | Delete, and file an issue (step 3). |
| Decision record | It states a non-obvious choice and why, and the code alone would not tell a new reader. | Move into an ADR (step 4). |

When unsure between tautology and decision record, ask: would a careful reader who sees only the code
make the wrong change? If yes, it is a decision record. When unsure between decision record and
excuse, ask: does the comment defend the code as it should be, or as it happens to be? The second is
an excuse.

Write the classification down as a table (file, lines, class, destination) for the PR body.

## 3 · File one issue per shortcut

Group excuses that share one fix into one issue. In each issue, state the defect in plain words,
paste the removed comment text **word for word** with its `path:line`, and give the fix and the
"done when" check. File with `gh issue create --body-file <file>` and build the body file with a
script that reads the comment lines from `git show HEAD:<path>`; never retype comment text, because
tool output in some environments drops words.

## 4 · Move decision records into an ADR

One ADR per decision area, numbered after the highest file in `docs/adr/`. Use the existing header
(`Status`, `Date`, `Supersedes`, `Related`). Under a heading that names the decision, say which
comment the text came from, then paste the text word for word, again built by script from
`git show HEAD:<path>`. Link the issues from step 3 under `Consequences` when they belong to the same
area.

Do not write new prose into the code to point at the ADR. The ADR's `Related` line points at the code.

## 5 · Strip and check

```sh
go run ./scripts/strip-comments <files.go>
```

It removes every comment except directives and example `// Output:` blocks, then runs gofmt. For
TypeScript, Python and shell, delete by hand or with a script against the listed line numbers.

Then prove nothing but comments changed and nothing broke:

```sh
git diff -U0 -- <slice> | grep -E '^[+-]' | grep -v -E '^(\+\+\+|---) ' | grep -v -E '^-\s*(//|#)'
go build ./... && go vet ./<slice>/... && go test ./<slice>/... <packages that import it>
```

The first command should print only trailing-comment lines and gofmt realignment. Any other line is a
real change: undo it or explain it in the PR.

Fix error messages, help text or docs that told people to add a comment (for example "add it WITH a
justification comment"); point them to an issue or an ADR instead.

## 6 · Lower the ratchet

```sh
go test ./internal/arch -run 'TestCommentRatchet$' -count=1
COMPOUND_COMMENT_RATCHET_UPDATE=1 go test ./internal/arch -run 'TestCommentRatchet$' -count=1
```

The first run passes and its `-v` log lists your files under `comments shrank`. The second pins the
lower ceiling; it refuses while any file grew. Commit the baseline change with the slice.

## 7 · Report

PR body: the classification table, line counts per class, the issues filed, the ADRs written, and the
ceiling before and after. Land through `compound-land`.
