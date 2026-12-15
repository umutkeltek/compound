# ADR-0061: Directors limit proposals and keep product drafts reviewable

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/director/director.go`, `internal/director/director_hypothesis_draft_test.go`, ADR-0008

## Context

These choices explain the behaviour of `internal/director` at `15c030566`. ADR-0008 moves the original wording here.

## Decision

### Separate proposal priority, evidence and permission to act

From `internal/director/director.go:38-43`

> decision_preparation ranks just below live review debt: it serves the
> operator's decision throughput (a needs-you card sitting past a threshold
> gets a brief prepared before the operator looks), so it outranks
> self-improvement (harness_edit) and retirement debt (absorption_debt). It
> never outranks a class that resolves a real pending item, and it is
> propose-only with no autonomy grant.

From `internal/director/director.go:45-49`

> harness_edit ranks just above absorption_debt: the self-harness loop
> (proposing bounded edits to editable harness surfaces) is real
> improvement work, but self-improvement must never starve an operational
> class — every live-operations class above outranks it, so a harness-edit
> proposal only takes a slot once the operational classes have theirs.

From `internal/director/director.go:51-53`

> absorption_debt ranks last: os-absorption retirement debt is real but
> never more urgent than live review debt (W5 J15). The operator can
> reorder later; today it just must not starve behind the cap forever.

From `internal/director/director.go:119-125`

> Slice 3 (product-loop-momentum 2026-09-08): CandidateSourceID is the
> actual source id (e.g. loop.ProductID, card.ID, plan.ID, reviewSourceID)
> the dedup candidate came from. TriggerRef is a digest derived from
> kind+source_id+evidence_refs; consumers that need to correlate the
> suppressed duplicate with the actual source use CandidateSourceID
> instead of parsing TriggerRef. The trigger digest is still the lookup
> key — only the consumer-facing surface changed.

From `internal/director/director.go:224-229`

> W5 J9-R3G apply-mode side: every product_hypothesis_draft candidate we
> just discovered is a parked draft with a placeholder expected_effect.
> Minting the file is review-gated by construction (verdict=park,
> BuildHypothesisPlan refuses to lock causality). Non-placeholder
> candidates, the only-write branch below, and the signal/jsonl ledger
> are all off-limits here.

From `internal/director/director.go:235-247`

> Supersession: a product_hypothesis_draft for a given
> (productID, changeEvent) pair is the SAME group information as the
> matching product_signal_without_hypothesis card, one step further
> along ("review these signals" vs "here is a parked hypothesis, fill
> in the placeholder"). Proposing both is redundant AND the older review
> card starves the newer draft under the round-robin cap (review SourceIDs
> sort alphabetically before draft SourceIDs, and round-robin walks in
> CreatedAt order). Compute the structural supersession set ONCE before
> the proposal loop: for every draft candidate, every action_card id in its
> EvidenceRefs becomes a "this review is already handled by a draft" key.
> The matching product_signal_without_hypothesis candidate has the SAME
> action_card id in its own EvidenceRefs and as its SourceID, so the lookup
> is by SourceID alone — no title heuristics.

From `internal/director/director.go:260-263`

> Supersession is checked BEFORE the cap so a deterministic starvation
> never masquerades as cap_reached: a review that matches a draft
> must record the truthful reason (superseded_by_draft), not "we ran
> out of slots before reaching the draft".

From `internal/director/director.go:547-551`

> mintDraftCandidatesForApply mints one inbox/product-hypotheses/<id>.json
> per product_hypothesis_draft candidate the scanner found. It is the ONLY
> apply-side write outside the suggestion-only allowlist; the candidate is
> verdict=park with a placeholder expected_effect, so it never promotes
> memory, never touches a ProductSignal, and never invents a metric value.

From `internal/director/director.go:569-572`

> candidateDraftInputs recovers (productID, changeEvent, metrics, signalIDs)
> from the RequiredInputs lines productHypothesisDraftCandidate authored. The
> apply-side mints need the SAME inputs a dry-run proposal surfaces so the
> deterministic candidate id matches regardless of mode.

From `internal/director/director.go:762-768`

> W5 J9-R3G: emit one proposal per starved product that says
> "draft a hypothesis candidate from this signal group" instead of
> only "review the signals". The existing product_signal_without_hypothesis
> candidates above keep telling the operator to run action-plan; the new
> kind closes the unattended loop by minting a product_hypothesis
> candidate with verdict=park and a placeholder expected_effect the
> human must replace before review.

From `internal/director/director.go:776-780`

> largestStarvedSignalGroup returns the unconsumed signals_without_hypothesis
> group with the most signals (>= 3) for this product, or nil when none
> qualifies. The director emits AT MOST one product_hypothesis_draft per
> starved product — the most-signal-rich group — so the loop gap shrinks
> without flooding the operator with N parallel drafts on the same change.

From `internal/director/director.go:798-802`

> productHypothesisDraftCandidate builds the candidate a starved-product draft
> promotes. The candidate id is the SAME deterministic digest the writer
> (`product.MintHypothesisDraftCandidate`) uses, so dry-run proposals and
> apply-mode mints always agree on `compound product hypothesis-plan
> --candidate <id>` and the proposal itself is the proof surface.

From `internal/director/director.go:816-818`

> RequiredInputs double as the round-trip surface the apply-mode mints
> read back (productID, changeEvent, metrics, signalIDs) — see
> candidateFromSourceProductID / candidateMetrics / candidateSignalIDs.

From `internal/director/director.go:1121-1134`

> absorptionDebtCandidates turns os-absorption-doctor debt into director
> proposals (W5 J15 → W9 seam): the doctor already distinguishes machine
> proven (proof_status=ok) rows from asserted-but-unproven (manual) and
> broken (failed) rows; this scanner reads that existing doctor report plus
> the underlying matrix (both existing authority readers — no new state, no
> matrix mutation) and proposes the next retirement move so an orchestrator
> does not have to notice by hand.
>
> Every manual/failed row becomes a candidate (bounded further by the
> per-run cap and class-fair round-robin). Only ONE pending row is proposed
> per run. Pending rows are considered by ascending row ID, but an
> operator-gated row does not block a later actionable row; if all are gated,
> the lowest ID remains visible. A gated proposal names the gate instead of
> instructing the gated step.

From `internal/director/director.go:1280-1284`

> absorptionOperatorGateText reports the row's operator-only gate text, if
> any, by checking the same free-text fields the matrix already carries
> (retirement_gate, proof, consumer) for the word "operator" — the matrix
> schema is not mutated to add a new boolean field; this reads what is
> already there. Empty means the row's next step is not operator-gated.

### Test the candidate before projection drops draft inputs

From `internal/director/director_hypothesis_draft_test.go:32-36`

> productLoopCandidates is the package-internal scanner; it is the
> surface the W5 J9-R3G red test asserts (precise candidate shape,
> evidence refs, command). The full Propose() suppresses irrelevant
> noise and only exposes Proposal fields, which intentionally drop the
> Command/RequiredInputs the candidate-side test depends on.

From `internal/director/director_hypothesis_draft_test.go:151-155`

> seedStarvedProduct writes JSONL signal rows for one product so the loop
> model sees ONE signals_without_hypothesis group with >= `len(signalIDs)`
> signals. It mirrors what `apply-product-signals` does after a real ASC/GSC
> import — the lighter shape lets us stage products without a full signal
> pipeline.

## Consequences

Changing the draft ranking can displace live work. Keep dry runs and apply in agreement on draft identity. Issue #95 tracks the duplicated calculation.
