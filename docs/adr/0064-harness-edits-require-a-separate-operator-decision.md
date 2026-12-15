# ADR-0064: Harness edits require a separate operator decision

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/director/harness_edit.go`, `internal/director/harness_edit_review_test.go`, `internal/director/harness_edit_test.go`, ADR-0008

## Context

These choices explain the behaviour of `internal/director` at `15c030566`. ADR-0008 moves the original wording here.

## Decision

### Bound the scan and require a reviewed surface

From `internal/director/harness_edit.go:3-26`

> harness_edit.go — the 7th director candidate class: the bounded, propose-only
> self-harness loop (Weng map item 4, Self-Harness lite).
>
> It mines three already-existing, read-only failure signals — the capability
> usage projection (offers that never fire / misfire / are injected but ignored),
> the latest bench report(s) (graph-parity gaps and per-split surfacing weakness),
> and route-remorse reviews (routes that did not prove out) — and turns each into
> a harness_edit candidate that names ONE editable surface (EVOLVE-BLOCK). Every
> candidate rides the same rails as the other six classes: it becomes a proposed
> WorkEnvelope whose TargetSurface the admission seam gates against the
> operator-owned editable-surfaces whitelist, and it emits an operator review card
> under reviews/harness-edit-proposals/.
>
> Two hard guarantees:
>   - It NEVER constructs a candidate targeting a hard-deny-core surface (policy,
>     permissions, ledger, evaluator): newHarnessEditCandidate refuses at
>     construction, before the candidate exists, so a tempting signal (e.g. a
>     misfiring evaluator/judge capability) yields zero candidates, not a denied
>     one. The grader/policy/ledger spine must stay outside the loop that could
>     edit it.
>   - It is propose-only: nothing here admits, claims, advances, or applies. The
>     success predicate REQUIRES a before/after bench run and operator approval;
>     the candidate only proposes the edit.
>

From `internal/director/harness_edit.go:53-56`

> maxHarnessEditPerSignal bounds how many candidates one sub-signal may emit
> per run, and maxHarnessEditCandidates bounds the whole class. The per-run
> cap and class-fair round-robin bound the final proposal set on top of this;
> these keep a noisy home from generating hundreds of raw candidates.

From `internal/director/harness_edit.go:63-65`

> harnessEditInput is the shaped, already-humanized signal newHarnessEditCandidate
> turns into a candidate. Keeping it a struct (not a positional signature) keeps
> each call site legible about which plain-language phrasing it supplies.

From `internal/director/harness_edit.go:67`

> editable surface id (never hard-deny-core; refused if it is)

From `internal/director/harness_edit.go:68`

> stable per-signal id (drives the dedup trigger digest)

From `internal/director/harness_edit.go:70`

> lowercase verb phrase for the operator card ("trim the …")

From `internal/director/harness_edit.go:71`

> plain "because" clause ("it was offered 12 times and never fired")

From `internal/director/harness_edit.go:72`

> plain future consequence for the card (no "?", <=90)

From `internal/director/harness_edit.go:73`

> mandatory: what justifies the edit

From `internal/director/harness_edit.go:98-99`

> Deterministic order + explicit class bound. SourceIDs are stable and unique
> per signal, so lexicographic order is reproducible across runs.

From `internal/director/harness_edit.go:260-263`

> newHarnessEditCandidate constructs a harness_edit candidate, or refuses. It
> refuses (returns ok=false) when the surface is empty, a hard-deny-core surface,
> or the signal carries no evidence — so a hard-deny-core surface can never be
> proposed, not merely denied at admission.

From `internal/director/harness_edit.go:311-314`

> harnessEditSurfaceForCapabilityRef maps a capability ref to the editable surface
> an edit would target, by node kind. `eval:` maps to the evaluator core surface
> on purpose: newHarnessEditCandidate then refuses it, keeping the grader outside
> the self-improvement loop.

From `internal/director/harness_edit.go:432`

> skip torn/foreign json rather than brick the scan

From `internal/director/harness_edit.go:438`

> synthetic_fixture / diagnostic reports are evidence, not suggested work

From `internal/director/harness_edit.go:454-456`

> loadRouteRemorseReviews reads $COMPOUND_HOME/reviews/route-remorse/*.json core
> artifacts (skipping the .reviewed/.apply/.decision siblings). The director is
> the first propose-time reader of this surface (Weng map item 6 gap).

From `internal/director/harness_edit.go:499-503`

> harnessEditProposalCard is the propose-only operator review artifact written
> under reviews/harness-edit-proposals/. Its ReviewOperatorCard builds the
> plain-language card the console grammar requires; whether the surface is
> currently whitelisted is carried as INFORMATION (admission_status), never a
> reason to suppress the proposal.

From `internal/director/harness_edit.go:523-524`

> ReviewOperatorCard builds the plain-language card. A card whose template hooks
> (action, signal, surface) are empty FAILS here rather than emitting mush (G6).

From `internal/director/harness_edit.go:548-550`

> recordHarnessEditCard writes one propose-only operator card. It reads the
> editable-surfaces registry (read-only) to report whether admission is currently
> blocked, and writes nothing else.

From `internal/director/harness_edit.go:582-593`

> --- Slice 2B: the review verb that resolves a harness-edit proposal card ---
>
> A harness-edit proposal card names ONE editable surface and rides in
> review_required until an operator decides. `compound authority
> harness-edit-review <card> --decision whitelist|reject --rationale <text>`
> records that decision. whitelist opens the target surface for edits (writes
> the editable-surfaces registry through policy.ActivateSurface); reject writes
> no registry byte. Both record a decision sidecar so the card leaves needs-you.
> The verb never executes, admits, or applies the edit — it only opens (or
> declines to open) the surface and files the decision. It mirrors the
> authority job-health-review shape: validate-then-write, record into a sidecar
> the annotator reads, refuse (writing nothing) on any invalid input.

From `internal/director/harness_edit.go:597-602`

> harnessEditReviewedSuffix names the recorded-decision sidecar written
> beside a card as <card-id>.harness-edit.reviewed.json. It ends in
> .reviewed.json so the queue excludes it from being its own review item,
> yet does NOT collide with the generic <card-id>.reviewed.json resolution
> sidecar (reviewartifact/resolution.go) — so a harness-edit decision keeps
> its whitelist|reject fidelity instead of collapsing to reviewed/parked.

From `internal/director/harness_edit.go:606-608`

> HarnessEditDecisionWhitelist opens the card's target surface for edits
> (writes the editable-surfaces registry); HarnessEditDecisionReject
> declines and writes no registry byte. Both decisions resolve the card.

From `internal/director/harness_edit.go:613-614`

> HarnessEditReviewInput carries the CLI flags into RecordHarnessEditReview.
> ReviewedBy defaults to operator-console when empty.

From `internal/director/harness_edit.go:622-624`

> HarnessEditReviewReport is the recorded-decision sidecar. It is deliberately
> NOT the generic review-resolution schema so the whitelist|reject decision (and
> its rationale/provenance) survives verbatim.

From `internal/director/harness_edit.go:640-645`

> RecordHarnessEditReview validates the decision, then records it. Every refusal
> (unknown decision, empty rationale, missing/schema-invalid card, a card path
> outside COMPOUND_HOME/reviews) returns an error BEFORE any write, so a refused
> run leaves the registry and card byte-identical. On whitelist it opens the
> card's target surface via policy.ActivateSurface (idempotent); on reject it
> writes no registry byte. Both write one decision sidecar.

From `internal/director/harness_edit.go:657-661`

> whitelist opens the card's target surface for edits (it writes the
> editable-surfaces registry), so the default reviewer can never satisfy
> it: an executor could author a card naming its own steering surface and
> whitelist it with no operator in the loop. Require an explicit
> reviewer carrying operator provenance BEFORE any write.

From `internal/director/harness_edit.go:707-711`

> loadHarnessEditProposalCardForReview resolves and validates the card path: it
> must sit under COMPOUND_HOME/reviews, be a readable .json, and carry the
> harness-edit card schema with a target_surface. It returns the parsed card and
> its filename stem (which names the decision sidecar). Every failure is a
> refusal the caller surfaces before writing anything.

From `internal/director/harness_edit.go:763-767`

> AnnotateHarnessEditProposalQueue gives every OPEN harness-edit card exactly one
> governed action — "Allow edits to this surface" — whose argv is the review verb
> with --decision whitelist (never --rationale; the console appends the operator's
> text). A card that already carries a recorded-decision sidecar is banded out of
> needs-you and carries no action. It owns only its own area's items.

### Only an explicit operator can open a surface

From `internal/director/harness_edit_review_test.go:229-231`

> --- B2b: whitelist opens the editable-surfaces registry, so it refuses
> without explicit operator provenance on the reviewer (the operator-console
> default can never open a surface); reject keeps the default reviewer. ---

From `internal/director/harness_edit_review_test.go:278`

> Reject still tolerates the default reviewer (it writes no registry byte).

### Exclude diagnostic signals and enforce the admission boundary

From `internal/director/harness_edit_test.go:208-211`

> TestHarnessEditIgnoresNonActionableBenchReports is the synthetic-fixture falsifier: a bench
> report marked actionable=false (synthetic_fixture / diagnostic) must NOT seed harness-edit
> candidates even when it reports absent graph nodes — fixture noise must not become suggested work.
> The same gap in an actionable report (the back-compat default) still seeds its candidate.

From `internal/director/harness_edit_test.go:255-259`

> --- Falsifier 2: the scanner REFUSES to construct a candidate targeting a
> hard-deny-core surface even when a signal tempts it (a misfiring eval/judge
> capability maps to the evaluator core surface); a non-core sibling signal in
> the same receipt still produces its candidate, proving the refusal is specific
> to core surfaces, not a blanket drop. ---

From `internal/director/harness_edit_test.go:369-370`

> No whitelist installed in this home ⇒ admission is honestly reported blocked,
> but the proposal is still emitted (state is information, not suppression).

From `internal/director/harness_edit_test.go:408-409`

> Operator whitelists the surface ⇒ the editable-surface denial clears, but
> harness_edit still has no enabled class-scoped autonomy slice.

### Bench report file names sort in time order

From `internal/director/harness_edit.go:402-406`

> loadLatestBenchReports reads $COMPOUND_HOME/reviews/bench/*.json and keeps the
> newest report per suite. Filenames start with a fixed-width UTC stamp
> (<ts>-<suite>[-<digest>].json), so lexicographic order is chronological and the
> last entry per suite wins. Reimplemented here (small,
> read-only) rather than importing cmd.

## Consequences

The operator can decline without opening a surface. Issue #96 tracks the separate bench report readers.
