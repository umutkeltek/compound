# ADR-0063: Director grants and write boundaries protect operator control

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/director/backfill_grants_as_gates_test.go`, `internal/director/boundary_test.go`, `internal/director/director.go`, ADR-0008

## Context

These choices explain the behaviour of `internal/director` at `15c030566`. ADR-0008 moves the original wording here.

## Decision

### Filing permission cannot admit work

From `internal/director/backfill_grants_as_gates_test.go:108-110`

> Materialize the review_debt proposal. It matches no freeze, but the broad
> director-apply grant still cannot admit it: only a typed class grant and
> evidence artifact may do that. The operator can always admit manually.

### Limit apply writes to proposals and run evidence

From `internal/director/boundary_test.go:16-22`

> TestProposeApplyWritesConfinedToProposalSurfaces is the non-autonomous-class
> boundary expressed as an enforced invariant: this review_debt apply run may
> only touch proposal-preview and run-receipt surfaces. The separate
> job_health success-path boundary test pins the one admitted exception.
> If the director ever gains a new write surface (memory, policy owners,
> config, source/product owners, scheduler state), the observed write set
> escapes the allowlist and this test FAILS.

From `internal/director/boundary_test.go:47-56`

> The complete set of prefixes a suggestion-only director is allowed to
> write, pinned to the observed --apply write set. Every entry is either a
> proposed create-plan preview, the director run report, or the enclosing
> run WorkEnvelope's own proof (work snapshot + its ActionIntent /
> PolicyDecision / Receipt / Transition envelopes and the work event log).
>
> It deliberately does NOT include memory (mem/, knowledge/, candidates/),
> policy owners, config, source / product / review owners, or scheduler
> state. If the director ever gains such a write surface, a path escapes
> this allowlist and the test FAILS — that failure is the whole point.

From `internal/director/boundary_test.go:62`

> immutable nil/action-context admission snapshot for the run WorkEnvelope

From `internal/director/boundary_test.go:64-68`

> DELIBERATE allowlist extension: a harness-edit proposal (7th class)
> additionally emits ONE propose-only operator review card per proposal
> here. It is a review artifact that mutates no owner state and admits
> nothing; the surface is exercised by
> TestHarnessEditProposeApplyWritesCardConfined.

From `internal/director/boundary_test.go:70-73`

> DELIBERATE allowlist extension: C1 (mint a RunAttempt on every claim)
> adds run_attempts/ as a legitimate operational write surface. The
> enclosing director run claims its WorkEnvelope, so a run-attempt is
> minted; it is an execution-record artifact, not an owner-state escape.

From `internal/director/boundary_test.go:75-76`

> v0.1 RunAttempt mutations retain the exact legacy compatibility fence
> and layer valid per-attempt flock companions beneath it.

From `internal/director/boundary_test.go:79-82`

> DELIBERATE allowlist extension (REL-P0-004 adoption, 2026-09-04): the shared
> work-admission lock (internal/home/work_admission_lock.go) pins one flocked
> file per work id under this directory; like lock/runattempts/ it is a lock,
> not a proposal surface.

From `internal/director/boundary_test.go:84-89`

> DELIBERATE allowlist extension (W5 J9-R3G, 2026-09-04): a starved-product
> draft candidate is a parked product_hypothesis with a placeholder
> expected_effect. The director mints exactly ONE per starved product in
> apply mode; the draft is review-gated by construction (verdict=park,
> BuildHypothesisPlan refuses to invent causality), never touches a
> ProductSignal, and never invents a metric value.

From `internal/director/boundary_test.go:103-105`

> Pin the shape: the load-bearing proposal + run surfaces must appear, so a
> future regression that stops emitting proposals or the run receipt can't
> vacuously pass the allowlist check.

### Separate proposal priority, evidence and permission to act

From `internal/director/director.go:79-81`

> GrantRef cites the active broad director-apply grant this run resolved.
> That grant authorizes filing suggestions only; class-scoped autonomy uses
> the separate grant sealed into each eligibility artifact.

From `internal/director/director.go:103-107`

> AutoAdmit records the typed request used at the sole admission seam.
> It is present only for a job-health apply attempt with a current
> class-scoped autonomy grant; dry runs and broad filing grants cannot
> construct it. AutoAdmitResult records whether the revalidated evidence
> threshold actually admitted the proposal.

From `internal/director/director.go:151-156`

> TargetSurface, when non-empty, marks this candidate as a harness-edit
> proposal (EVOLVE-BLOCK): the named editable surface the proposed edit
> aims at. It is threaded into the WorkEnvelope so the admission seam gates
> it against the operator-owned editable-surfaces whitelist. It is NEVER a
> hard-deny-core surface — newHarnessEditCandidate refuses those at
> construction, before this candidate ever exists.

From `internal/director/director.go:158-162`

> EditAction / EditSignal are the plain-language phrasing a harness-edit
> candidate carries for its operator review card ("trim the never-fired
> example helper offer" / "12 receipts show it never fired"). Empty for
> every non-harness candidate; a harness-edit card writer that finds them
> empty fails its card rather than emitting mush (grammar G6).

From `internal/director/director.go:203-206`

> The broad director-apply grant authorizes filing create-plan previews and
> proposed work. It is deliberately not autonomy authority: job-health
> admission below independently resolves a typed class grant and replays
> its evidence at AdmitAuto. Dry runs require neither grant.

From `internal/director/director.go:344-348`

> A harness-edit proposal also emits an operator review card under
> reviews/harness-edit-proposals/ — a propose-only artifact that
> mutates no owner state and admits nothing; it just makes the
> bounded edit legible for the operator gate. Kept apply-only so a
> dry run stays read-only.

From `internal/director/director.go:1343-1346`

> A harness-edit proposal keeps every propose-only non-goal above, and adds
> the two that make the EVOLVE-BLOCK boundary explicit: it may never target a
> hard-deny-core surface, and it may never apply the edit itself — the
> envelope only proposes it, admission stays operator-gated.

From `internal/director/director.go:1579-1584`

> proposalKindFor maps a candidate kind to the envelope ProposalKind the
> EVOLVE-BLOCK guard uses. Harness-edit candidates are explicitly classified
> as harness_edit; every other candidate kind is ordinary. This is the
> trusted-producer stamp: a missing TargetSurface no longer silently grants
> the ordinary exemption because the classification lives on a separate
> field, not on the presence/absence of TargetSurface.

## Consequences

A new write destination needs an explicit boundary test. A filing grant alone cannot authorize admission.
