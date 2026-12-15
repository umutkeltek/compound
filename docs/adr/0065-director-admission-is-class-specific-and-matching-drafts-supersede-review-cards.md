# ADR-0065: Director admission is class-specific and matching drafts supersede review cards

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/director/director_slice3_test.go`, `internal/director/director_supersession_test.go`, `internal/director/evidence_autonomy_test.go`, `internal/director/grant.go`, ADR-0008

## Context

These choices explain the behaviour of `internal/director` at `15c030566`. ADR-0008 moves the original wording here.

## Decision

### Report the original source of a suppressed proposal

From `internal/director/director_slice3_test.go:11-18`

> Slice 3 (product-loop-momentum 2026-09-08): the dedupe must surface
> the candidate's actual source id alongside the calculated trigger
> digest. Previously the consumer of a SuppressedDuplicate saw only
> the digest (TriggerRef = "director_trigger:<kind>:<digest12>"), which
> is recomputable from the candidate but not the source's identity.
> The fix exposes CandidateSourceID so consumers can correlate the
> suppressed duplicate with the actual source (loop.ProductID,
> card.ID, reviewSourceID, plan.ID).

### Match by product and change before applying the cap

From `internal/director/director_supersession_test.go:11-33`

> TestDraftSupersedesMatchingReviewCard is the W5 J9-R3H red falsifier: a
> product_hypothesis_draft for (productID, changeEvent) is the SAME group
> information as the matching product_signal_without_hypothesis card, one step
> further along. Proposing both is redundant; the older review card must NOT
> starve the newer draft under the round-robin cap. The review card must be
> recorded as superseded_by_draft (truthful skip reason), not silently dropped
> and not pushed into cap_reached.
>
> Fixture shape:
>   - 4 review-only products (2 signals each → review card, no draft).
>   - 1 matching-pair product (3 signals → review card + draft).
>
> All 6 product_loop candidates sort by SourceID. Review cards start with
> "product-loop-signal-hypothesis-…" which sorts BEFORE draft SourceIDs that
> start with "product:". So the round-robin first picks the 5 review cards
> (alpha's review wins slot 5), then the draft is cap_reached.
>
> After the fix:
>   - The draft supersedes the review card for the SAME (productID,
>     changeEvent) group. The review card for that pair is recorded in
>     Skipped with reason="superseded_by_draft" and never reaches Proposals.
>   - The draft reaches Proposals.
>   - The 4 review-only reviews are still proposed (no regression).

From `internal/director/director_supersession_test.go:209-212`

> hasProductIDRef reports whether refs contains a "product_loop:<id>" or
> "product_action_card:<id>" ref tied to the given productID. Used by the
> supersession tests to attribute candidates back to a product without
> relying on the human-readable Title.

### Keep other classes in preview and allow operational writes

From `internal/director/evidence_autonomy_test.go:218-219`

> The same run may still suggest other classes, but the first autonomy
> grant is intentionally class-scoped: review_debt remains preview-only.

From `internal/director/evidence_autonomy_test.go:416`

> enclosing Director run only; job lease absence is asserted above

From `internal/director/evidence_autonomy_test.go:418`

> C1: every claim mints a RunAttempt; the enclosing Director run claims, so a run-attempt write is legitimate, not an escape

From `internal/director/evidence_autonomy_test.go:419`

> v0.1 compatibility fence for old and new RunAttempt writers

From `internal/director/evidence_autonomy_test.go:420`

> validated per-attempt companion beneath the compatibility fence

### Require a unique safe grant for automatic admission

From `internal/director/grant.go:3-13`

> Director-apply grant consumption (grants-as-gates, 2026-07-10): director
> --apply now requires an active operator grant decision record (kind=grant,
> status=accepted, scope=director-apply, reviewed_by present) before it
> files anything. That broad grant authorizes filing only. A separate,
> class-scoped autonomy grant carries explicit sample/window/failure
> thresholds and is sealed into a content-addressed eligibility artifact;
> neither grant can bypass the kill-switch or operator-only risk frontier.
>
> The read path is decisions.ActiveDecisions over mem.Store claims ONLY —
> never markdown, worklog, or brain prose (falsifier e): a worklog line or a
> brain paragraph ratifying a grant binds nothing here.

From `internal/director/grant.go:30-32`

> resolvedApplyGrant is the active broad director-apply grant
> Propose(apply=true) resolves before filing anything. It never authorizes
> proposed -> admitted.

From `internal/director/grant.go:44-51`

> HasActiveAutonomyGrant reports whether a complete, safe, operator-reviewed
> autonomy-evidence-threshold grant is active for the given auto-admit class.
> It wraps the same resolveAutonomyGrant authority the job_health evidence
> slice uses, so callers outside the director (e.g. the experiential-smoke
> circuit deciding whether it may autonomously file ux_friction fix-work) can
> gate on a real active grant without re-deriving the match semantics or
> touching markdown/prose. A missing grant returns (false, nil); a malformed
> or ambiguous grant returns a non-nil error.

From `internal/director/grant.go:57-61`

> resolveAutonomyGrant is deliberately stricter than resolveApplyGrant. The
> broad director-apply grant authorizes filing suggestions; this grant may
> move exactly one class across proposed -> admitted, so zero or multiple
> active records are both non-authority. Thresholds must be complete and
> safe before any evidence compiler sees them.

From `internal/director/grant.go:107-110`

> resolveApplyGrant reads ONLY decision records (mem claims) for an active
> grant scoped to director-apply. No matching record => a named refusal;
> more than one => the most recently promoted wins (deterministic by claim
> seq), matching decisions' own "latest edit wins" semantics elsewhere.

## Consequences

Check supersession before counting proposals and check class authority again at admission.
