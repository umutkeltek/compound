# ADR-0071: Terminal results close review plans and prose stays readable

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/reviewartifact/readability.go`, `internal/reviewartifact/readability_test.go`, `internal/reviewartifact/resolution.go`, `internal/reviewartifact/status.go`, ADR-0008

## Context

These choices explain the behaviour of `internal/reviewartifact` at `15c030566`. ADR-0008 moves the original wording here.

## Decision

### Use a deterministic grade ceiling without a dictionary

From `internal/reviewartifact/readability.go:9-13`

> ReadabilityGradeCeiling is the highest Flesch–Kincaid grade operator-facing
> daily surfaces (narrate scripts, digest letters, and the derived/fallback
> card prose they echo) may score. Eighth grade is the operator-legibility
> bar: anything denser reads as agent-speak, which is exactly what the
> plain-language card work exists to remove.

From `internal/reviewartifact/readability.go:16-28`

> GradeLevel scores text on the deterministic Flesch–Kincaid grade scale every
> operator-legibility check shares:
>
> 	0.39 × (words / sentences) + 11.8 × (syllables / words) − 15.59
>
> The determinism contract is fixed (no locale, no dictionary, no network):
> sentences are segments split on . ! ? … ; : and newlines; words are runs of
> letters or digits; syllables are vowel groups (a e i o u y) with a
> silent-trailing-e adjustment — the e is kept for -le endings ("table",
> "cycle"), dropped otherwise ("make", "route"), and silent -ed endings drop
> their e-group except after t/d ("recorded", "waited" keep it, "joined" and
> "failed" lose it). A word always counts as at least one syllable, so digit
> tokens like "27" or "4KB" score 1. Empty or wordless text scores 0.

From `internal/reviewartifact/readability.go:58-60`

> countProse walks text once, counting words, syllables, and sentences that
> contain at least one word (a trailing terminator without words is not a
> sentence, so "…!" cannot deflate the average).

From `internal/reviewartifact/readability.go:101-102`

> countSyllables applies the documented vowel-group heuristic to one
> already-lowercased word token (letters and digits only).

From `internal/reviewartifact/readability.go:119`

> "table", "cycle": the trailing e sounds — keep it.

From `internal/reviewartifact/readability.go:123`

> silent ed: "joined", "failed"; "recorded"/"waited" keep it

### Check fallback text as well as authored prose

From `internal/reviewartifact/readability_test.go:8-10`

> TestGradeLevelDeterministicAndOrdered pins the two properties the operator
> surfaces rely on: identical input scores identically, and genuinely dense
> prose scores far above plain prose.

From `internal/reviewartifact/readability_test.go:55-59`

> TestOperatorProseCorpusHoldsEighthGrade is the regression gate for every
> plain-language sentence the derived card, attention, narrate, and digest
> composers emit: each must sit at or below the shared ceiling. A template
> edit that drifts above eighth grade fails here before it ships to the
> operator.

From `internal/reviewartifact/readability_test.go:88-89`

> TestLegacyGenericCardSummaryDetection pins the exact retired sentence the
> queue must re-derive on load, including the truncated variant.

From `internal/reviewartifact/readability_test.go:113-115`

> TestGradeLevelFailsJargonRegression proves the check itself trips on the
> failure mode it exists to catch: a card that leans on machine-flavored
> compound jargon instead of plain words.

### Reapply generic resolutions safely during recounts

From `internal/reviewartifact/resolution.go:28-30`

> ReviewResolution is the generic, authority-neutral disposition sidecar for
> one review artifact. The reviewed_by alias preserves the existing archive
> convention while actor is the canonical provenance field for this record.

From `internal/reviewartifact/resolution.go:153-155`

> ApplyGenericResolutions is deliberately idempotent. Recount invokes it after
> every owner annotator so a valid generic sidecar remains the final queue
> disposition without changing any owner-specific annotator.

### Use one terminal vocabulary and fold in owner results

From `internal/reviewartifact/status.go:12-28`

> terminalStatuses is the ONE owner of "this review artifact is finished".
>
> Before this existed the same six-word literal was copied into three
> identically-bodied private predicates under three different names —
> internal/home's terminalReviewStatus, internal/director's
> reviewStatusTerminal, and this package's terminalResolutionStatus — plus
> several inline switches. Every copy omitted "completed", so every consumer
> independently billed finished work to the operator as a pending decision.
>
> The measured cost of that omission on a live home: 107 of 191
> review_required rows were `status: completed` worktree-retirement RESULTS,
> i.e. governed work that had already run to completion. The operator's
> backlog read 56% larger than it was.
>
> A status word belongs here when some producer in this repo writes it to mean
> "there is nothing left to decide". Add to this set rather than to a caller;
> a seventh copy of the literal is how the sixth one drifted.

From `internal/reviewartifact/status.go:47-49`

> TerminalStatuses returns the terminal status words, sorted. It serves a copy
> that cannot import this package (internal/home imports nothing above it), so
> that copy's test can fail when the two sets differ.

From `internal/reviewartifact/status.go:59-62`

> OwnerResult is an owner-written `<stem>.result.json` sibling of a core
> review artifact whose status is terminal. It is the owner saying "this plan
> ran to completion" in its own schema, outside the generic
> `<stem>.reviewed.json` resolution sidecar.

From `internal/reviewartifact/status.go:69-78`

> ownerTerminalResult reads `<dir>/<stem>.result.json` and returns it only
> when its status is terminal. A missing or non-terminal result returns nil.
>
> Why this exists: a plan artifact freezes its birth status (`review_required`)
> into the file; the owner later records the outcome in a sibling result. The
> result is itself counted OK, but nothing carried that verdict back onto the
> plan, so 651 completed worktree retirements kept surfacing as decisions the
> operator owed. The rule: a terminal owner result on the same stem
> terminalizes the plan. A result that is not terminal (still running) leaves
> the plan open — the fold must never hide a retirement that has not happened.

From `internal/reviewartifact/status.go:93`

> an unreadable result is no verdict; leave the plan open

## Consequences

Recounting must preserve completed work. Check operator text against the shared reading grade.
