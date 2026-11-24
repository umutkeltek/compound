# ADR-0008: Comment-Free Code

**Status:** Accepted
**Date:** 2026-11-24
**Supersedes:** none
**Related:** `internal/arch/comment_ratchet_test.go`, `internal/arch/comment-ratchet-baseline.tsv`, `scripts/strip-comments/`, `skills/delete-comment/SKILL.md`, ADR-0009, ADR-0010

## Context

On 2026-11-24 the tracked source carried 81,456 comment lines in 2,738 files:

| Language | Files with comments | Comment lines | Whole-line comments |
|---|---:|---:|---:|
| Go | 2,293 | 72,054 | 70,490 |
| TypeScript / JavaScript | 370 | 8,180 | 8,068 |
| Shell | 28 | 871 | 869 |
| Python | 45 | 321 | 254 |
| Swift | 2 | 30 | 30 |

Most of them do one of four things:

- **Tautology:** they say again what the names and types already say.
- **Excuse:** they explain why a known shortcut is acceptable, so the shortcut stays and gets copied.
- **Stale:** they describe code, history or a procedure that is no longer true.
- **Decision record:** they keep a real, non-obvious decision next to the code.

The first three cost reading time and drift from the code. The fourth has value, but a comment is a
poor home for it: it cannot be found from outside the file, it is never reviewed as a decision, and it
dies silently when the code moves.

## Decision

Code carries no comments. Each comment goes one of four ways:

| Kind | Action |
|---|---|
| Tautology | Delete it. |
| Stale | Delete it. |
| Excuse | Delete it and file an issue to fix the shortcut. Put the removed text in the issue, word for word. |
| Decision record | Move it into an ADR in `docs/adr/`, word for word, with a heading that names the decision. |

When code cannot say something with names, types and tests, the answer is a better name, a smaller
function, a test, an issue or an ADR. It is not a comment.

### Not counted as comments

Text a tool reads, not a person: Go directives (`//go:`, `//nolint`, `//line`, `//export`,
`// +build`), Go example `// Output:` blocks, TypeScript and lint pragmas (`@ts-`, `eslint-`,
`prettier-ignore`, `/// <reference`), Python pragmas (`noqa`, `type:`, `pragma`), the encoding line,
`shellcheck` directives and shebangs. Generated files (`Code generated ... DO NOT EDIT.`) and
`testdata/`, `fixtures/`, `vendor/` and `node_modules/` paths are exempt.

Python docstrings are string literals, so the ratchet does not count them. Clean them in the same
pass as the comments of that file.

### Enforcement: a ratchet, not a big bang

`TestCommentRatchet` in `internal/arch` counts comment lines in every tracked source file and compares
each file with its ceiling in `internal/arch/comment-ratchet-baseline.tsv`.

- A file whose count goes **up**, or a file with no ceiling that **gains** a comment, fails the test.
  New files start at zero.
- A file whose count goes **down** passes, and the test log names it. Lower its ceiling with
  `COMPOUND_COMMENT_RATCHET_UPDATE=1 go test ./internal/arch -run 'TestCommentRatchet$'` so the gain
  cannot come back. The update refuses to run while any file grew, so the ceiling only goes down.
  A shrink does not fail the test: many lanes land here, and a lane that only removed a comment must
  not turn the shared test run red for everyone else.
- A deleted or renamed file loses its row. A renamed file that keeps its comments fails as a new file,
  so a rename is a good moment to clean it.

The test runs in the normal `go test ./...` battery, so it gates every landing. No new linter and no
new dependency is needed, and one rule covers Go, TypeScript, JavaScript, Python, Shell and Swift.

`scripts/strip-comments` removes the comments from Go files once they have been classified and their
decision records and excuses have been moved. `/delete-comment` (`skills/delete-comment/SKILL.md`)
is the repeatable procedure for one slice at a time.

## Consequences

- Removing every comment sheds about **79,700 lines** of code: the whole-line comments above. Trailing
  comments are on lines that keep their code, so they shed no lines. Decision records move into ADRs,
  so the repository as a whole shrinks by less.
- The first slice (`internal/flagaudit`, `internal/verdictflow`: 193 comment lines) split as 103
  decision record, 25 excuse, 10 stale and 55 tautology lines. That slice was chosen for its variety
  and is not a fair sample of the repository.
- Exported Go identifiers lose their doc comments, so `go doc` shows signatures only. Names and
  package layout carry that load now.
- An agent that wants to leave a note writes an issue or an ADR, which other people can find and
  review.
