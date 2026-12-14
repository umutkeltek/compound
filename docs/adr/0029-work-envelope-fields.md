# ADR-0029: Work envelope fields stay additive and keep the stored work hash

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/envelope/envelope.go`, `internal/envelope/envelope_test.go`, `internal/envelope/execution_selection.go`, `internal/envelope/non_source_delivery.go`, `internal/envelope/non_source_delivery_test.go`, `internal/envelope/plan_class_test.go`, `internal/envelope/rework_of_test.go`, ADR-0008

## Context

The WorkEnvelope carries the fields that decide how a work is admitted, run and closed: git delivery, origin, proposal kind, plan class, route deviation, prediction, rework lineage, run attempt ids and the saved execution selection. Its code and tests carried the reasons for these fields, their order and their wire names as comments. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from.

### Route deviations stake a prediction or are refused

From `internal/envelope/envelope.go:67-70`:

> RouteDeviationRiskGrades enumerates the three admission tiers a RouteDeviation may declare
> (see the RouteDeviation type). The values mirror attention.RiskGrade{Gate,Judge,Tidy};
> envelope keeps its OWN copy because internal/attention imports internal/envelope, so
> envelope importing attention back would cycle.

From `internal/envelope/envelope.go:91-93`:

> Route-deviation admission grades mirror attention.RiskGrade{Gate,Judge,Tidy}. envelope carries a
> local copy of the string values instead of importing internal/attention because attention already
> imports envelope; importing back would create an import cycle.

From `internal/envelope/envelope.go:916-922`:

> RouteDeviation, when set, marks this work as an explicit deviation from the served policy
> line (compound route plan) for a capability class. It is OPTIONAL and additive: work WITHOUT
> it is ordinary work whose admission is unchanged, and every existing envelope/fixture
> re-marshals byte-identically because the field is nil + `omitempty`. When present it is the
> MECHANICAL deviation signal admission binds on -- see the RouteDeviation type and
> validateRouteDeviation for the fail-closed rule (a judge-grade deviation stakes a Prediction
> or is refused). Declared LAST so the additive field never reorders existing marshaled bytes.

From `internal/envelope/envelope.go:983-991`:

> RouteDeviation marks a WorkEnvelope as an explicit deviation from the served policy line
> (compound route plan) for a capability class -- the executor is choosing a lane the served
> routing did NOT pick, on receipt-fed belief that the deviation lane is better here.
>
> It is deliberately INDEPENDENT of the EV card (compound.route.evcard.v0.1). The card is advisory
> evidence a renderer may show a human; admission MUST NOT depend on it. If the refusal keyed on
> the card's presence, then simply omitting the card would become the bypass -- so CardRef is a
> free-standing pointer here that validateRouteDeviation never reads. The fail-closed admission
> rule binds on deviation-ness (this marker present) + RiskGrade ALONE.

From `internal/envelope/envelope.go:993`:

> Lane is REQUIRED: the deviation lane id chosen instead of the served policy line.

From `internal/envelope/envelope.go:995-996`:

> CapabilityClass is OPTIONAL: the class the deviation is priced under (echoes the EV card's
> capability_class). Carried for legibility; it never gates admission.

From `internal/envelope/envelope.go:998-999`:

> CardRef is OPTIONAL: a pointer to the advisory EV card that priced this deviation. Evidence
> ONLY -- admission never consults it, so a missing card is never a bypass.

From `internal/envelope/envelope.go:1001-1009`:

> RiskGrade is OPTIONAL on the wire but load-bearing for admission: gate|judge|tidy, mirroring
> attention.RiskGrade* (internal/attention owns the canonical three-tier). An envelope-level
> grade is NOT derivable from the envelope alone at create time -- attention.Class derives from
> a Group's BlastRadius/Reversibility/Kind, which a bare WorkEnvelope does not carry -- so the
> grade is stated explicitly here. An EMPTY grade resolves to `judge`, never `tidy`
> (effectiveRouteDeviationGrade): an ungraded deviation is the fail-closed case, and defaulting
> it to the strong rule (stake a prediction or be refused) is the safe choice when the caller
> did not declare how much downside the deviation carries. Defaulting an unstated grade to the
> ungated `tidy` tier would let an omitted flag silently bypass the stake.

From `internal/envelope/envelope.go:1128-1132`:

> effectiveRouteDeviationGrade resolves the admission grade a RouteDeviation binds on. An empty or
> unrecognized grade resolves to `judge` -- fail-closed: an ungraded deviation gets the strong rule
> (stake a prediction or be refused), never the ungated `tidy` path. An out-of-enum value is
> separately reported by validateRouteDeviation so the caller sees the typo, but for the admission
> decision it still binds at judge rather than silently going ungated.

From `internal/envelope/envelope.go:1144-1151`:

> validateRouteDeviation enforces the S3 admission binding for an explicit route deviation: a
> deviation graded `judge` (or ungraded -- see effectiveRouteDeviationGrade) MUST carry a staked
> WorkPrediction or admission REFUSES the envelope. The refusal binds on deviation-ness (this marker
> present) + risk grade ALONE; the advisory CardRef is never read, so omitting the EV card can never
> become the bypass. `gate` rides along to a human via the existing attention.Class -> ActionIntent
> -> PolicyDecision machinery (this validator adds no gate for it); `tidy` flows ungated
> (decisions-down: a reversible in-envelope act needs no per-item stake). Holds a hand-written
> envelope to the same rule as the CLI create path, since both funnel through WorkEnvelope.Validate.

### Plan class is an alignment depth dial

From `internal/envelope/envelope.go:72-79`:

> PlanClasses is how much ALIGNMENT a work owes before it may run, in ascending depth:
> oneshot (the spec is the request), plan_doc (a written plan exists), phased (the work is
> decomposed and must show a design sketch first). It is a DEPTH dial, not a size estimate
> -- what scales with it is the review cost the work would otherwise incur downstream. The
> enforcement that binds today lives in internal/work's design-sketch gate, which refuses a
> `phased` work into `running` without an attached `design-sketch:` artifact; the other
> classes are declarative. EMPTY is legal and means oneshot, so every envelope written
> before this field keeps validating and nothing retroactively becomes gated.

From `internal/envelope/envelope.go:924-933`:

> PlanClass declares how much alignment this work owes before it may run: one of
> PlanClasses (oneshot | plan_doc | phased). It is OPTIONAL and additive -- EMPTY means
> oneshot, so every envelope that predates the field keeps validating and re-marshals
> byte-identically (nothing retroactively becomes gated, mirroring freeze's "absent means
> nothing gated"). Validate enforces the vocabulary so an unrecognized free string can
> never reach disk and become a silently ungated class. The only class that gates today is
> `phased`, refused into `running` by internal/work's design-sketch guard without an
> attached `design-sketch:` artifact. Declared LAST, after RouteDeviation, so the additive
> field never reorders existing marshaled bytes (see the workEnvelopeSHA256 discipline on
> ActionIntentIDs above).

From `internal/envelope/envelope.go:1022`:

> Optional: empty is legal and means oneshot (see PlanClasses / PlanClass).

From `internal/envelope/plan_class_test.go:33`:

> enums are compared verbatim; a padded value is not the gated class

### Proposal kind must be declared

From `internal/envelope/envelope.go:81-87`:

> ProposalKinds classifies what KIND of system-originated proposal a WorkEnvelope carries.
> It closes the EVOLVE-BLOCK omission seam: empty is NO LONGER "ordinary" — it means
> "classification unknown", and a system-originated admission with an unknown
> classification is denied (recorded), not silently exempted. ordinary work is the
> explicit declaration; harness_edit is the explicit declaration of a proposed edit at
> a named editable surface. The discrimination is stamped by the trusted producer
> (internal/director.director.go), not derived from TargetSurface being empty.

From `internal/envelope/envelope.go:98-99`:

> ProposalKind values. EMPTY means "classification unknown" and is refused at the
> EVOLVE-BLOCK guard for autonomous admissions — see WorkEnvelope.ProposalKind.

From `internal/envelope/envelope.go:849-853`:

> TargetSurface, when set, marks this work as an explicit harness-edit proposal
> aimed at a named editable surface (EVOLVE-BLOCK). It is OPTIONAL and additive: work
> without it is ordinary work. A system-originated proposal that declares a
> TargetSurface is admitted only while that surface is actively whitelisted in the
> policy-owned editable-surfaces registry (see internal/policy/editable_surfaces.go).

From `internal/envelope/envelope.go:855-859`:

> ProposalKind classifies what KIND of system-originated proposal this work carries.
> EMPTY is reserved for unknown and is REFUSED at the EVOLVE-BLOCK guard for autonomous
> admissions; ordinary work and harness_edit work are explicit declarations the trusted
> producer stamps (internal/director). The discrimination closes the omission seam:
> autonomous proposal without a ProposalKind is denied as unclassified, not bypassed.

From `internal/envelope/envelope.go:1024-1027`:

> Optional: empty is reserved for "unknown" and is REFUSED at the EVOLVE-BLOCK guard
> for autonomous admissions (see internal/work.editableSurfaceGuard). An unrecognized
> non-empty value is a malformed envelope and is refused here so producers cannot
> smuggle arbitrary strings into the discriminated field.

### Git delivery binds completion to one repository and target

From `internal/envelope/envelope.go:818-821`:

> GitDeliveryContract binds source-controlled completion to one logical
> repository, one exact local target, and one publication policy. The root is
> only a locator; RepositoryFingerprint proves which repository occupies it.
> Land-check callers may assert the contract, but may never replace it.

From `internal/envelope/envelope.go:861-863`:

> ExpectedBaseSHA is the legacy, incomplete pre-contract field. It remains
> readable so existing envelopes do not become corrupt, but new admissions
> must use GitDelivery and completed commit-bearing work fails closed without it.

From `internal/envelope/envelope.go:1161-1165`:

> An exactly empty fingerprint is the readable legacy v0.1 shape from
> before repository identity entered GitDeliveryContract. Current writers
> derive it before admission; work execution gates require governed
> backfill. Whitespace and every other malformed non-empty value remain
> invalid rather than masquerading as legacy state.

### Work origin separates the accountable owner from the executor

From `internal/envelope/envelope.go:831-835`:

> WorkOrigin separates accountable ownership from the executor identity that
> created the work. Owner remains the legacy lifecycle label; this additive
> record answers who is accountable, which harness/model authored the intent,
> and which lane did so without pretending that requested model identity is
> observed provider execution.

From `internal/envelope/envelope.go:957-958`:

> Origin is populated for newly built work. It is optional so pre-origin
> v0.1 envelopes remain valid and re-marshal byte-identically.

### The run_ids wire name and the run attempt slot

From `internal/envelope/envelope.go:874-896`:

> ActionIntentIDs holds ActionIntent ids (act_*), NOT run identifiers. The wire name
> `run_ids` is a LEGACY MISNOMER retained deliberately: the canonical work hash is
> sha256(json.Marshal(WorkEnvelope)) (see internal/work.workEnvelopeSHA256), and that hash is
> internal/routeevidence/autonomy/proof.go hard-fails on the mismatch. The key moves to
> `action_intent_ids` only at the compound.work.v0.2 schema bump, where new envelopes carry the
> new shape and v0.1 envelopes keep theirs, so continuity is preserved per-version rather than
> rewritten. Do not "fix" this tag in isolation.
>
> v0.1 SEMANTIC MIX (RETIRED by S1 -- historical only): before S1, WorkStore.Advance appended
> AdvanceInput.RunID into this slice, so a v0.1 envelope could carry `act_*` ids AND legacy
> run refs (today the only contributor was panel apply's `prun_*` ids from
> internal/panel/apply.go). The wire-name legacy above silently covered the mix because the
> field is `[]string` with no prefix validation. S1 retired AdvanceInput.RunID entirely; the
> panel apply path now mints a RunAttempt via internal/runattempt and attaches the `ratt_*`
> id on RunAttemptIDs, never on this slot. ActionIntentIDs is act_*-only post-S1. The retired
> v0.1 mix is no longer pinned by any test -- the surviving pins below all assert the new
> shape (ActionIntentIDs holds only the Advance's internal act_* id; RunAttemptIDs holds the
> minted ratt_* id):
>   - TestAdvanceRecordsPolicyAction
>   - TestActivePacketProofReportsClosedPacketChain
>   - TestActivePacketProofReportsArchivedClosedPacketChain
> Do not reintroduce AdvanceInput.RunID. The dedicated slot exists for a reason -- a single
> field holding two identity classes is the exact bug that produced the v0.1 mix.

From `internal/envelope/envelope.go:898-902`:

> RunAttemptIDs carries RunAttempt ids (ratt_*). S1 introduces internal/runattempt as the
> sole writer; WorkStore.Advance attaches RunAttempt ids via AdvanceInput.RunAttemptIDs,
> and envelope.validateRunAttemptIDs enforces the ratt_* prefix so legacy prun_*/run_*
> ids cannot leak back into the slot. Hash-neutral when empty (`omitempty`), so introducing
> the populated form here does not invalidate stored work_sha256.

From `internal/envelope/envelope.go:1094-1107`:

> validateRunAttemptIDs enforces two rules on the reserved run slot:
>
>  1. non-emptiness (the floor that has applied since the slot was reserved, so legacy
>     envelopes with `run_attempt_ids` never serialize a blank);
>  2. ratt_<UTC>_<8 hex> prefix (settled by S1; see internal/runattempt.Prefix / Valid).
>
> The prefix rule is the load-bearing one: it is what stops the slot from silently
> re-accumulating the heterogeneous run-shaped evidence (prun_*, run_*, free strings) that
> the v0.1 ActionIntentIDs mix allowed. Pinned by TestRunAttemptIDsRequireRattPrefix and
> TestRunAttemptIDsRejectEmptyEntries.
>
> No prefix rule is applied to ActionIntentIDs: real v0.1 data already violates one (the
> `prun_*` legacy run ids appended by panel.Apply land there), and the v0.1 SEMANTIC MIX
> comment on the field names the path that retires them.

From `internal/envelope/envelope_test.go:523-525`:

> canonicalWorkSHA256 mirrors internal/work.workEnvelopeSHA256: the canonical work hash is taken
> over the MARSHALED struct, not the on-disk file bytes. Duplicated here (rather than imported)
> because internal/work depends on this package, not the reverse.

From `internal/envelope/envelope_test.go:536-538`:

> legacyPreRunAttemptWorkJSON is a WorkEnvelope written BEFORE RunAttemptIDs existed. It is the
> exact shape whose canonical hash is already persisted in lifecycle events, leases, and terminal
> proof evidence across COMPOUND_HOME.

From `internal/envelope/envelope_test.go:541-546`:

> TestEmptyRunAttemptIDsIsHashNeutral is the migration guard for the RESERVED run slot. Declaring
> RunAttemptIDs must not move the canonical work hash of any envelope written before it existed,
> or every stored work_sha256 is invalidated at once. It proves neutrality by hashing the same
> envelope through the new struct and requiring a byte-exact match against the pre-field JSON --
> and then proves the guard is real by showing a POPULATED value does move the hash, so the test
> fails if `omitempty` is ever dropped from the tag.

From `internal/envelope/envelope_test.go:576-578`:

> The guard must be able to FAIL: a populated run slot is expected to change the hash. If this
> does not diverge, `omitempty` is gone or the field is not marshaled at all, and the
> neutrality assertion above proves nothing.

From `internal/envelope/envelope_test.go:586-591`:

> TestActionIntentIDsKeepsLegacyRunIDsWireName pins the deliberate misnomer. The Go field is
> ActionIntentIDs because it holds act_* ids, but the wire key stays `run_ids` until the
> compound.work.v0.2 bump: renaming it changes sha256(json.Marshal(WorkEnvelope)) and invalidates
> every work_sha256 already persisted in events, leases, and terminal proof evidence (measured:
> 120/121 real envelopes match today, 0/121 under a renamed key). This test fails on a premature
> rename.

### A work may stake a prediction of how it closes

From `internal/envelope/envelope.go:907-914`:

> Prediction is an OPTIONAL, additive stake of how this work is expected to CLOSE, set at
> CREATE time only (v1: no restaking at Claim/Advance -- Claim carries no payload to widen).
> A work without it is ordinary work; close-time mechanically diffs it against the actual
> close and bakes a SurpriseSignal into the Receipt (see Receipt.Surprise, and
> internal/work's surpriseOnClose). It is the harness-layer analog of a prediction-error
> signal: compound has a policy (orient/routing), a perception (ContextPack), and a
> transition model (the ledger) -- staking + diffing a prediction is what lets prediction
> error accumulate as adjudicable evidence.

From `internal/envelope/envelope.go:966-971`:

> WorkPrediction is staked at create time and predicts the CLOSE outcome enum
> (work close outcomes: completed|failed|cancelled -- CloseInput.Outcome in internal/work), NEVER
> Receipt.Outcome (mapped via receiptOutcome, e.g. cancelled->no_op) and NEVER DesiredOutcome
> (free text staked via `create --outcome`). Naming avoids both scouted landmines: "Expected*"
> already means the legacy git-delivery contract fields, and "outcome" is triply overloaded
> across this envelope/Receipt pair.

From `internal/envelope/envelope.go:973`:

> Outcome is REQUIRED whenever Prediction is present; must be a work close outcome.

From `internal/envelope/envelope.go:975-977`:

> MoveType is OPTIONAL; when set, must be one of MoveTypes. Left empty, the move_type
> dimension is simply not staked and is never compared at close (an unstaked dimension
> cannot itself cause a divergence).

From `internal/envelope/envelope.go:1120-1122`:

> validateWorkPrediction holds a hand-written work envelope's staked prediction to the same rule
> as any other writer: outcome REQUIRED and must be a close outcome (never a Receipt.Outcome
> value like "no_op" or "blocked"), move_type optional but must be one of MoveTypes when set.

From `internal/envelope/envelope.go:1595-1598`:

> Surprise is the mechanical diff between the closing WorkEnvelope's staked WorkPrediction
> and what actually happened at close (see internal/work's surpriseOnClose). Nil when the
> work staked no prediction. When staked, ALWAYS set -- Diverged=false (a confirmed
> prediction) is signal too, not merely the absence of a divergence flag.

From `internal/envelope/envelope.go:1608-1612`:

> SurpriseSignal is the harness-layer prediction-error record: what the work staked at create
> vs. what its close actually was. PredictedMoveType is empty when that dimension was left
> unstaked (and is then excluded from the Diverged comparison). Named consumers: the
> adjudication inbox (via the observed candidate ObserveWorkSurprise mints on divergence), the
> ACE/injection-observation weekly compile, and the canonized value-function Revisit trigger.

From `internal/envelope/envelope_test.go:273-276`:

> TestWorkPredictionRoundTripsAndLegacyMissingFieldLoads covers F2: a WorkEnvelope carrying a
> staked WorkPrediction round-trips byte-identical, and a hand-written legacy envelope JSON
> WITHOUT "prediction" loads, validates, and remains legacy-shaped (mirrors the GitDelivery
> legacy-missing-field precedent — additive optional fields need no schema_version bump).

### The rework lineage edge

From `internal/envelope/envelope.go:935-955`:

> ReworkOfWorkID records the LINEAGE EDGE "this work exists because an earlier landed work
> broke something" -- the input a rework-rate fold (per class / lane / plan_class) is
> computed from later. It is OPTIONAL and additive: empty means "not a rework", every
> envelope that predates the field re-marshals byte-identically, and no schema version
> moves.
>
> Set at CREATE time only and immutable thereafter: immutability comes from "set once",
> like a content-addressed finding, not from a guard on a mutation path -- there is no
> attach-at-advance route to police. A later need to attach post-create is a separate
> change mirroring runattempt.SetPredecessor's append-only / refuse-different semantics.
>
> NAMING: this is deliberately NOT `caused_by`. Transition.Cause.CausedByRefs is an
> unrelated, shipped canon-evolution mechanism with its own consumer (internal/mem's cause
> consumption); reusing that name here would collapse two different meanings into one
> searchable term.
>
> Validate enforces the shape (work_ prefix, single path element, not the work_live_
> namespace, not self); internal/work's admission additionally proves the target RESOLVES
> in the store, so the edge can never point at a phantom. Declared LAST, after PlanClass,
> so the additive field never reorders existing marshaled bytes (see the workEnvelopeSHA256
> discipline on ActionIntentIDs above).

From `internal/envelope/envelope.go:1064-1079`:

> validateReworkOfWorkID enforces the shape of the rework lineage edge (see
> WorkEnvelope.ReworkOfWorkID). Empty is legal and means "not a rework".
>
> The shape rule is deliberately the LOOSE work-id check already used across the tree (see
> reviewartifact.validDurableWorkID), not a strict `work_<12hex>` regex: `work create --work-id`
> admits arbitrary shapes, so a strict rule here would refuse edges to ids the store itself
> accepts and holds on disk. What it does refuse is anything that cannot be a durable work id --
> a value with no `work_` prefix, a bare prefix with no body, the ephemeral `work_live_`
> namespace, and any value that is not a single path element (a phantom edge that reads as data
> is worse than no edge, and an id carrying a separator is also a path-traversal shape once a
> caller joins it onto a store directory).
>
> Self-reference is refused here rather than at the store, because this is the only place both
> ids are visible at once -- and because at create time the work being created does not exist
> yet, so the store's existence check would refuse a self-edge for the wrong reason and would
> silently accept one if an id were ever reused.

### The saved execution selection

From `internal/envelope/envelope.go:960-962`:

> ExecutionSelection is the work-level saved harness/route/model/effort
> choice (see execution_selection.go). Optional and declared LAST so
> pre-selection envelopes re-marshal byte-identically.

From `internal/envelope/execution_selection.go:5-23`:

> ExecutionSelection is the WORK-LEVEL saved choice of what runs this work:
> the executor owner's launch profile (the stable lane identity), the Compound
> harness family, the provider route, the resolved model id, and the requested
> semantic effort. It answers "what will run next time this work is opened"
> and survives process exit, reopen, and unrelated global-default edits,
> because it is stored ON the envelope rather than derived from whatever the
> launcher, route plan, or preset currently says.
>
> It is a SELECTION, not evidence: what actually ran is recorded per attempt
> in runattempt.ExecutionSelectionSnapshot, which is immutable once set. A
> later change of this field records a new Revision and a lifecycle event;
> historical attempts keep the snapshot they were launched with.
>
> Precedence at launch (see docs/architecture/execution-plane.md, "Execution
> selection"): an explicit one-run override on the launch call wins for THAT
> run and is recorded on the attempt as source=override without touching this
> field; otherwise this saved selection; otherwise the project/profile default
> (route plan for the capability); otherwise the system default. Only an
> explicit save (a producer setting Source=explicit) replaces this field.

From `internal/envelope/execution_selection.go:25-26`:

> LaunchProfileID is the executor owner's launch profile id
> (e.g. "claude-minimax", "omp-minimax"): the stable lane identity.

From `internal/envelope/execution_selection.go:28-31`:

> LaunchProfileRevision is the owner revision observed when the selection
> was saved (sha256:...). It is evidence of what the profile meant at
> selection time, not a pin: a changed revision is reported at launch as a
> settings change, never silently applied and never silently ignored.

From `internal/envelope/execution_selection.go:33-34`:

> Harness is the Compound harness family that drives the profile
> (claude_code | oh_my_pi | codex | ...), never a display alias.

From `internal/envelope/execution_selection.go:38-39`:

> RequestedModelID is the resolved model identifier (MiniMax-M3), never a
> preset alias such as "opus" or "default".

From `internal/envelope/execution_selection.go:41-43`:

> RequestedEffort is the semantic effort the work asks for (xhigh | high |
> medium | low). Empty means "profile default". Whether a harness can
> apply it is decided and recorded per attempt, never assumed here.

From `internal/envelope/execution_selection.go:47-48`:

> Revision starts at 1 and increments on every explicit save, so a
> concurrent or stale writer can be detected by compare-and-set.

From `internal/envelope/execution_selection.go:50`:

> SelectedBy is the actor that saved this selection; SelectedAt is RFC3339.

From `internal/envelope/execution_selection.go:55-59`:

> ExecutionSelectionSources are the legal work-level selection sources.
>   - explicit: a producer (operator, orchestrator, CLI flag) saved it on purpose.
>   - project_default: copied from the project/profile default at creation so
>     the work keeps meaning even if the default later changes.
>   - system_default: copied from the system default for the same reason.

From `internal/envelope/execution_selection.go:76-82`:

> Validate runs the same field rules envelope.WorkEnvelope.Validate uses,
> on the selection alone. Callers (e.g. the work SaveExecutionSelection
> seam) use this to refuse an invalid selection BEFORE persisting; the
> envelope's own Validate will re-run these rules after the field lands
> on the envelope, so the two paths share one definition.
>
> work_r7a_execution_selection_20260911.

### Non-source delivery evidence

From `internal/envelope/non_source_delivery.go:5-8`:

> ActionDeliveryBinding names immutable evidence for one non-source effect.
> It is not a work-wide exemption from Git delivery. The Work owner must resolve
> and validate the typed evidence and its binding action before using it at close.
> Omission preserves the byte shape of historical hash-bound WorkEnvelopes.

From `internal/envelope/non_source_delivery_test.go:10-11`:

> Use the wire seam so the regression fails on a dropped declaration, not on a
> missing Go symbol. A binding is per action; it never replaces git_delivery.

### A durable work never uses the work_live_ namespace

From `internal/envelope/envelope_test.go:767-769`:

> The ephemeral work_live_ namespace is for unattributed live-hook mutations;
> a durable WorkEnvelope must never occupy it (reviewqueue, sourcecontrol, and
> decisions already refuse it as non-durable).

### Legacy fixtures keep the canonical marshal order

From `internal/envelope/plan_class_test.go:70-71`:

> Written in canonical marshal order so the byte-identity assertion below is meaningful:
> this is the exact shape json.Marshal emits for a stored envelope that predates plan_class.

From `internal/envelope/rework_of_test.go:92-93`:

> Written in canonical marshal order so the byte-identity assertion below is meaningful:
> this is the exact shape json.Marshal emits for a stored envelope that predates the field.

## Consequences

The code carries no comment that points here; this record points at the code. A change to one of these behaviours updates the section it changes.
