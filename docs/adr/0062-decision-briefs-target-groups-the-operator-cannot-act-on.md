# ADR-0062: Decision briefs target groups the operator cannot act on

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/director/decision_preparation.go`, `internal/director/decision_preparation_test.go`, ADR-0008

## Context

These choices explain the behaviour of `internal/director` at `15c030566`. ADR-0008 moves the original wording here.

## Decision

### Use the freshest member and a stable group identity

From `internal/director/decision_preparation.go:11-18`

> decisionPreparationStaleAfter is the default age a needs-you review group
> must exceed before the director proposes preparing a decision brief for it.
> "Older than" is STRICT (see evaluateBriefableGroup): a group whose freshest
> member sits exactly at the threshold is not yet stale. Two reasons: it matches
> the operator's "sitting past a threshold" intent, and it is load-bearing —
> the existing class-fairness fixtures seed cards exactly at the 2h mark, so a
> non-strict comparison would inject spurious decision_preparation candidates
> into those runs.

From `internal/director/decision_preparation.go:21-28`

> decisionPreparationCandidates is the director's decision_preparation scanner
> (preparation flow, slice B). It reads the generic review-queue projection and
> proposes — propose-only — one "prepare a decision brief" WorkEnvelope per
> needs-you group that has (a) been sitting longer than the threshold, (b) no
> wired one-click action, and (c) no decision-brief sidecar on any member yet.
> The work chain each envelope points at is the existing `compound reviews
> brief-plan --item <id>` instruction packet (slice A). Silence is the default:
> a home with no briefable needs-you group yields zero candidates.

From `internal/director/decision_preparation.go:37-40`

> briefableCandidates is the pure core over an already-built queue projection so
> the trigger logic is unit-testable without touching disk. It emits one
> decision_preparation candidate per eligible group, in the queue's own group
> order (the director's class-fair round-robin re-sorts within the class).

From `internal/director/decision_preparation.go:57-62`

> briefableGroup is the resolved, deterministic description of one eligible
> needs-you group: enough to mint a stable trigger, cite evidence, and phrase
> the operator card. Every field is stable across runs for an unchanged group —
> no elapsed-time value leaks in (the age anchor is the freshest member's
> created_at TIMESTAMP, not a live duration), so the director trigger ref stays
> stable and open-work / prior-proposal dedupe holds across runs.

From `internal/director/decision_preparation.go:73-82`

> evaluateBriefableGroup applies the three deterministic triggers to one group
> and returns its resolved description when all pass:
>
> 	band     — only needs-you groups (the operator's own decision surface).
> 	no act   — no safe batch action AND no per-member action; nothing the
> 	           operator can already one-click (the console renders copy-mode).
> 	no brief — no member carries a decision-brief sidecar yet; an already-briefed
> 	           group is evidence, not another envelope.
> 	stale    — the freshest member is STRICTLY older than staleAfter. A group
> 	           whose age is unknown (no parseable timestamp) is never eligible.

From `internal/director/decision_preparation.go:141-144`

> groupHasWiredAction reports whether the operator already has a one-click act
> on this group — a safe batch action, or any per-member action. Both are
> checked because the console's copy-mode fallback (which this class targets)
> only appears when NEITHER exists.

From `internal/director/decision_preparation.go:157-160`

> freshestCreatedAt returns the most recent parseable created_at across a
> group's members — the group's age anchor. A group is only stale when even its
> freshest member has been sitting past the threshold, which prevents
> re-proposing preparation the moment a fresh member joins an old group.

From `internal/director/decision_preparation.go:188-193`

> decisionPreparationCandidate turns a resolved briefable group into a
> propose-only director candidate. CapabilityClass is a preparation class
> (classify-extract) so the dispatch-plan lane router ranks preparation lanes by
> fit/speed/cost instead of hardcoding an executor. The candidate never carries
> a TargetSurface — this is not a harness edit — so it inherits the standard
> propose-only non-goals and the suggestion-only write allowlist.

### Stay silent unless preparation can help

From `internal/director/decision_preparation_test.go:113-115`

> TestDecisionPreparationSilenceDefault pins the silence default: any home
> whose needs-you groups are fresh, already briefed, age-unknown, or terminal
> yields ZERO decision_preparation candidates.

From `internal/director/decision_preparation_test.go:264-266`

> TestDecisionPreparationCannotAdvancePastProposedWithoutOperator is the
> propose-only falsifier: an admitted decision_preparation proposal stays
> proposed and refuses a non-operator advance.

### The per-run cap test isolates decision preparation

From `internal/director/decision_preparation_test.go:233-239`

> TestDecisionPreparationRespectsPerRunCap proves the class obeys the shared
> per-run cap of five, recording the overflow as cap_reached skips. The cards
> are seeded under the "job-health" area precisely because reviewDebtCandidates
> skips that area and no other director scanner reads reviews/job-health as a
> generic group — so decision_preparation is the ONLY class firing here and the
> cap is exercised in isolation (a normal area would also raise review_debt
> candidates that share the same five-slot round-robin).

## Consequences

A new member can make an old group ineligible. Preparation still requires operator action to proceed.
