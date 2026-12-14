# ADR-0030: Action, hook, receipt, transition and source envelopes say what happened and how far it can be trusted

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/envelope/capability_class_test.go`, `internal/envelope/envelope.go`, `internal/envelope/source_envelope.go`, `internal/envelope/state_delta.go`, ADR-0008

## Context

The ActionIntent, HookEvent, Receipt, Transition and SourceEnvelope types record what an executor asked to do, what a hook did, what a work produced, what a change means for later work, and how far content can be trusted. Their code carried the reasons for these fields as comments. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from.

### Transition causes and future branches

From `internal/envelope/envelope.go:47-49`:

> DeltaCauses is the causal CLASS of a source-truth change carried on a Transition's optional
> Cause (see TransitionCause and docs/architecture/transition.md). It lets a future agent choose
> repair/retirement/acceptance/invalidation instead of re-litigating the old value.

From `internal/envelope/envelope.go:51-55`:

> BranchKinds is the branch-lifecycle enum a Transition's OpensBranches entry may declare
> (docs/architecture/transition.md future-branch semantics: opened → expanded → resolved →
> retired). Only validates|supersedes|retires COVER an opened branch; blocks|routes_to are
> neutral records; a repeated `opens` is an expansion. Coverage is computed by the read
> model (internal/work BranchCoverage), never by this schema.

From `internal/envelope/envelope.go:147-148`:

> nextConsumerRe: a Transition cause's next_consumer is a consumer slug/ref
> (component or surface id), never prose — no whitespace, lowercase start.

From `internal/envelope/envelope.go:160-162`:

> branchSlugRe: an opens_branches branch is a single machine slug (no path
> separators, no prose) — it names a future-branch handle other transitions
> cover by exact slug match.

From `internal/envelope/envelope.go:1797-1802`:

> TransitionCause is the OPTIONAL causal cross-ref carried with a Transition: the causal CLASS of
> the source-truth change (delta_cause), the refs that caused it (caused_by_refs), and who is
> expected to act next (next_consumer, empty => audit_only). It ships a proven subset of the
> future-branch semantics in docs/architecture/transition.md; opens_branches[]/prevents_branch are
> deferred until a real consumer exists. Additive + omitempty: absence leaves every existing
> Transition unaffected.

From `internal/envelope/envelope.go:1805`:

> >=1 non-empty: work_id / decision: / commit / source:<path>#rev

From `internal/envelope/envelope.go:1806`:

> consumer slug/ref matching nextConsumerRe; empty => audit_only

From `internal/envelope/envelope.go:1809-1813`:

> BranchRef is ONE future-branch statement on a Transition: which branch slug,
> who is expected to act on it next (owner, a consumer ref matching
> nextConsumerRe), and the lifecycle kind (one of BranchKinds). One statement
> per branch per transition. Coverage is explicit-only: a later transition's
> validates|supersedes|retires on the same slug resolves the branch.

From `internal/envelope/envelope.go:1830-1833`:

> OpensBranches ships the deferred future-branch semantics of
> docs/architecture/transition.md: additive + omitempty, so absence leaves
> every pre-existing Transition untouched. prevents_branch stays deferred
> (no consumer yet).

### A hook that fails open says why

From `internal/envelope/envelope.go:62-63`:

> FailOpenReasons name WHY a hook failed open. Empty is always legal (pre-existing
> events state no reason); a non-empty value must be one of these.

From `internal/envelope/envelope.go:1356-1366`:

> FailOpenReason disambiguates the two meanings of Status=="fail_open". The status
> itself cannot: three writers use it for an ABSENT NATIVE CAPABILITY (an expected,
> static property of the harness — the honest "an adapter must enforce this") and one
> uses it for a CONTEXT BUILD FAILURE, where construction errored or blew its budget
> and the model received nothing. Only the second is alarming, and a consumer reading
> persisted events could not tell them apart: the breaker's in-memory signal
> (Result.BreakerTripped) never reaches the event.
>
> OPTIONAL and additive, declared LAST: absent means "not stated", every pre-existing
> event re-marshals byte-identically, and no reader is required to consult it. Values
> are FailOpenReasons; empty stays legal so this can never fail a stored event.

From `internal/envelope/envelope.go:1368-1370`:

> Budget watchdog responses state policy intent separately from what the
> harness actually observes. These are optional because ordinary events
> and pre-budget envelopes predate the distinction.

From `internal/envelope/envelope.go:1380-1381`:

> FailOpenCapabilityAbsent: the harness has no native hook, so enforcement or
> delivery is delegated to an adapter. Expected, static, not alarming.

From `internal/envelope/envelope.go:1383-1384`:

> FailOpenContextUnavailable: context construction errored or exceeded its budget,
> so NO context reached the model. A runtime failure, and the alarming one.

From `internal/envelope/envelope.go:1386-1393`:

> FailOpenBudgetExceeded: the hook command as a whole exceeded its wall-clock
> budget and answered fail-open from the watchdog instead of finishing.
> Lived 2026-08-24: hooks outran the harness's kill timeout and died with
> no output at all, which reads as a broken hook rather than a bounded
> one. This reason names that the answer is a budget decision, not a
> finished evaluation; the event carrying it never reaches disk (the
> process exits at the watchdog), so it exists to make the RESPONSE
> truthful.

From `internal/envelope/envelope.go:1404-1406`:

> Optional: empty is legal so every pre-existing event still validates. A stated
> reason must be a known one, so an unrecognized free string can never reach disk and
> become a silently unreadable signal.

### Capability use from a native Skill tool is bounded

From `internal/envelope/envelope.go:156-157`:

> capabilitySkillRe is the native Skill tool's bounded identity grammar.
> It excludes paths, URIs, whitespace, and provider payloads.

From `internal/envelope/envelope.go:1336-1337`:

> CapabilityUse is the bounded, normalized fact emitted when a native Skill
> tool completes. Raw tool input and output never enter the envelope.

### A receipt declares its capability class

From `internal/envelope/envelope.go:165-166`:

> capabilityClassRe: a declared Receipt capability_class is one lowercase routing slug
> (build-implement, judge-critique, ...) — no dots, paths, whitespace, or prose.

From `internal/envelope/envelope.go:1600-1604`:

> CapabilityClass is the routing capability class the closing attempt DECLARED (work close
> --capability-class), never inferred from predicate text. It conditions the lanebeliefs
> per-(lane, class) completion posterior; empty means undeclared, which buckets as "unknown".
> Validation checks shape only (ValidCapabilityClassSlug); which classes exist is the close
> door's call, against routeevidence.KnownCapabilityClasses.

From `internal/envelope/capability_class_test.go:9-11`:

> legacyReceiptCanonicalJSON is a pre-capability_class Receipt in its exact canonical marshal form
> (frozen from the base codec). Decoding and re-encoding it must reproduce these bytes exactly: the
> additive field is omitempty, so a receipt that never declared a class stays byte-stable.

From `internal/envelope/capability_class_test.go:14-15`:

> receiptWithCapabilityClass splices a capability_class key into the legacy wire shape, so the
> test speaks the persisted JSON a fold reads rather than a Go field a stale codec cannot see.

### Action intent fields policy reads

From `internal/envelope/envelope.go:1264-1265`:

> RequiresExactApproval keeps target/autonomy authority separate from a
> one-use operator approval. It is included in the full intent binding.

From `internal/envelope/envelope.go:1267-1271`:

> CapturesWorkInProgress marks an action that would COMMIT, STAGE, STASH, or
> DESTROY uncommitted working-tree changes rather than merely run beside
> them. The source-control gate uses it to tell the actions a foreign dirty
> path is actually at risk from apart from the ones that just happen to run
> in the same repository.

From `internal/envelope/envelope.go:1280-1285`:

> DesktopSurface is where the action lands on the operator's machine
> (isolated_headless, isolated_visible, background_gui, operator_browser,
> foreground_gui); empty for an action that touches no desktop surface.
> It travels on the intent because the live hook re-evaluates the intent,
> not the monitor's decision: policy attaches the operator-live obligation
> from this field. The unattended hold rides SecurityFloorOutcome.

### Unknown effects in a receipt

From `internal/envelope/envelope.go:1472`:

> Empty preserves legacy known-effect encoding. Unknown omits changed.

From `internal/envelope/state_delta.go:9-10`:

> MarshalJSON keeps the legacy known-effect bytes exactly. A failed remote
> operation with unknown effects must not emit either boolean assertion.

### Skill use in a receipt needs a recorded mechanism

From `internal/envelope/envelope.go:1497-1498`:

> UsedDeclared is retained for explicit typed declarations and historical wire
> compatibility. It does not establish non-use of other injected refs.

From `internal/envelope/envelope.go:1505-1506`:

> ApplicationObserved requires a recorded mechanism. Legacy Used/UsedDeclared alone
> cannot distinguish a real application from an automatic transcript reference.

### A receipt may name why work failed

From `internal/envelope/envelope.go:1576-1579`:

> FailureCause is the OPTIONAL causal-failure annotation on a close receipt:
> what the operator/agent observed (surface_outcome) and the mechanism they
> attribute it to. Additive and omitempty — absence changes no existing behavior;
> present, it lets the usage projection aggregate why work failed.

### Source envelopes carry lineage that can only narrow

From `internal/envelope/source_envelope.go:42-44`:

> SourceOrigin identifies the principal and transport that introduced content.
> Authenticated marks transport authentication only; it cannot raise model,
> repository, web, tool, or connector output to operator authority.

From `internal/envelope/source_envelope.go:52-53`:

> SourceParent is the immutable lineage projection needed to prove that a
> transformation did not raise trust, lower confidentiality, or widen sinks.

From `internal/envelope/source_envelope.go:69-70`:

> SourceBinding is the content-addressed lineage carried onto an ActionIntent.
> A source id without its content hash is not an exact action input binding.

From `internal/envelope/source_envelope.go:78-80`:

> SourceEnvelope makes hostile and derived content data with enforceable
> lineage. Trust is inherited from the least-trusted ancestor; sinks may only
> narrow and confidentiality may only stay equal or become more restrictive.

From `internal/envelope/source_envelope.go:204-207`:

> DeriveSourceEnvelopeWithPolicy applies origin-specific restrictions before
> validation. This is required for outputs such as web or subagent results:
> their parent may be an authenticated operator prompt, but the new output
> must be born untrusted rather than temporarily validating as operator input.

## Consequences

The code carries no comment that points here; this record points at the code. A change to one of these behaviours updates the section it changes.
