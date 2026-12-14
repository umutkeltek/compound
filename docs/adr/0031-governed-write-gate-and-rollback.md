# ADR-0031: Every governed outbound write passes one gate and rolls back on failure

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/act/act.go`, `internal/act/adapter.go`, `internal/act/act_test.go`, `internal/act/adapter_test.go`, `internal/policy`, `docs/architecture/runtime.md`, `docs/architecture/transition.md`, ADR-0008

## Context

Package `internal/act` is the one place where Compound changes something outside itself: a config key, a file, a remote file, a provider setting. Its gate, its pre- and post-images and its rollback carried their reasons as comments. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from. When the same comment stood in several files, it appears once with every place listed.

### Only package act can reach a mutation

From `internal/act/act.go:165-180`:

> Execute performs ONE governed outbound write and returns its receipt + transition.
>
> The gate is BY CONSTRUCTION: Execute refuses to call adapter.write unless pd is a
> valid PolicyDecision that authorizes THIS exact intent (pd.action_intent_id ==
> ai.ID) and allows it. A missing, mismatched, or non-allowing decision returns an
> error before the adapter is ever touched, so the target stays byte-identical — a
> mutation without a matching allowing decision cannot happen. Because write is
> unexported (package act only), this gate is not merely the intended path but the
> ONLY reachable one: no external package can call an adapter's write to bypass it.
>
> On allow it (iii) captures the pre-image via ReadCurrent into a content-addressed
> artifact, (iv) writes, (v) reads the post-image back into an artifact, (vi) emits
> the outward_delta Receipt (proof_refs=[pre,post], state_delta.changed=true), and
> (vii) records the Transition (before_refs=[pre], after_refs=[post]). The policy's
> obligations for the granted path — emit a Receipt, record a rollback_plan, capture
> the pre-image — are therefore satisfied by construction, not by prompt obedience.

From `internal/act/act.go:188-191`:

> ExecuteRevert performs the governed restore of an adapter pre-image. Keeping
> restore control bytes on a distinct entrypoint means a forward file write is
> always opaque data, even when its bytes happen to match an adapter's encoded
> pre-image schema.

From `internal/act/act.go:390-396`:

> Gate reports whether Execute WOULD admit this (ai, pd) pair — the same
> by-construction refusal Execute applies — WITHOUT performing any write or touching
> the adapter. A caller that must materialize setup state (e.g. create the target key a
> repoint-only adapter needs) uses this to confirm the write is admissible BEFORE any
> mutation, so a refused decision leaves the target byte-identical. It returns nil iff
> Execute(store, adapter, ai, pd, ...) would proceed to the write. Execute re-checks the
> same gate internally, so this is an advisory pre-flight, never a substitute for it.

From `internal/act/act.go:399-401`:

> gate is the by-construction refusal: an outbound write proceeds only if pd is a
> valid PolicyDecision that authorizes THIS exact intent and allows it. Anything
> else errors before the adapter is called.

From `internal/act/act.go:468-472`:

> RevertIntent builds the governed revert of a completed outbound write: the same
> target, restoring the captured pre-image through ExecuteRevert. The caller loads
> the pre-image bytes from store.Get(res.PreImageRef); policy re-gates the restore
> exactly like the forward write, so a rollback is itself a governed outbound write,
> never a privileged bypass.

From `internal/act/act_test.go:29-37`:

> SEAL NOTE (structural proof — the guarantee is a compile error, not a runtime check):
> Adapter.write is unexported, so an external package — e.g. `package act_test` — is
> structurally UNABLE to call an adapter's write to mutate a config without a
> PolicyDecision. Both `act.NewConfigKeyAdapter().write(target, b)` and
> `act.ConfigKeyAdapter{}.write(target, b)` FAIL TO COMPILE ("write undefined (cannot
> refer to unexported method)"). That compile failure IS the by-construction seal:
> Execute — which refuses without an allowing PolicyDecision for the exact intent — is
> the only reachable path to a write. The tests below only ever mutate through Execute,
> obtaining the adapter via NewConfigKeyAdapter() exactly as an external caller must.

From `internal/act/adapter.go:1-11`:

> Package act is compound's ONE generic governed outbound-write seam: the single
> execute-and-receipt wrapper that makes "no external mutation without a valid
> PolicyDecision" true BY CONSTRUCTION. An Adapter is the only thing that touches the
> outside world, and its mutating methods are UNEXPORTED — unexported interface methods
> are package-scoped, so only types declared in package act can satisfy Adapter and only
> package act can invoke forward writes or pre-image restores. No external package can
> reach either mutation path: Execute and ExecuteRevert are the gated entrypoints. The
> gate is therefore the ONLY reachable path to a mutation, not merely the intended one.
> Every future outbound system (a config repoint, a DNS record, an API toggle) is a new
> Adapter plus a different ActionIntent.Target — never a new governance path.
> See docs/architecture/{runtime,transition}.md and internal/policy.

From `internal/act/adapter.go:24-30`:

> Adapter is a generic outbound target. ReadCurrent returns the current value at the
> target (the pre-image); write replaces it with opaque forward data. The mutating
> methods are UNEXPORTED on purpose: only package act can call write or an optional
> restorePreImage implementation. That is the structural seal — external packages
> hand adapters to Execute or ExecuteRevert, both of which refuse without an allowing
> PolicyDecision. Concrete adapters stay tiny and side-effect-only: all governance
> lives above them.

From `internal/act/adapter.go:56-59`:

> NewConfigKeyAdapter returns a ConfigKeyAdapter as an Adapter. External callers use
> this to OBTAIN an adapter to hand to Execute; they cannot invoke its write directly,
> because write is unexported (package-scoped). The only path from an Adapter to a
> mutation is Execute's PolicyDecision gate.

From `internal/act/adapter.go:167-169`:

> NewFileArtifactAdapter returns a FileArtifactAdapter as an Adapter. External
> callers use this to OBTAIN an adapter to hand to Execute; they cannot invoke
> its write directly, because write is unexported (package-scoped).

### Images are content-addressed and every write is recorded canonically

From `internal/act/act.go:19-24`:

> ArtifactStore is the content-addressed blob store the outbound wrapper writes
> pre/post images to, under COMPOUND_HOME/artifacts/sha256 (the home's declared
> content-addressed dir — never the repo). Same bytes -> same ref, so capture is
> idempotent and a revert can restore the exact pre-image bytes by ref. It also carries
> the home root so Execute can RECORD each governed write's receipt/transition to the
> canonical event store, keeping the returned ids resolvable.

From `internal/act/act.go:32-35`:

> recordEnvelope persists a validated receipt/transition through the canonical event-store seam.
> A successful return includes a post-write Store.Read proof, so a returned
> receipt_id/transition_id is resolvable through the canonical engine rather
> than inferred from a now-obsolete loose-file path.

From `internal/act/act_test.go:332-337`:

> Assertion 6 (canonical persistence): a governed write does not merely RETURN its receipt and
> transition in memory — it RECORDS them to the home's canonical event store
> (home/events/<id>.json), so a caller's ledger receipt_id/transition_id resolve to real
> envelope files and the event readers (executorlens, eventsource, capgraph, distiller) can see
> the governed action. This fails if Execute leaves the receipt/transition as a dangling
> in-memory reference — the exact P1 the external audit flagged.

### Preflight, rollback and recovery around a write

From `internal/act/act.go:63-66`:

> recordEnvelopeFn indirects recordEnvelope so a test can force the post-write persistence failure
> (the F2 rollback / F3 recovery-finding paths) that the real filesystem will not produce once
> preflight has proven the event store writable. It is unexported and swapped ONLY in tests; the
> production path always calls the real recordEnvelope.

From `internal/act/act.go:69-74`:

> preflightEventStore proves the home's canonical event store is writable BEFORE any target
> mutation by round-tripping a uniquely-named probe through the physical owner. It
> converts the common post-write persistence failures (a missing or unwritable events dir) into a
> pre-write abort, so a governed write cannot leave a mutated-but-unreceipted target. A leftover
> probe cleanup error is non-fatal: writability is already proven, and the probe name never ends in
> ".json" so the event readers ignore it.

From `internal/act/act.go:89-96`:

> afterWriteFailure handles any failure that occurs AFTER a successful adapter.write: it attempts a
> best-effort restore through the adapter's distinct pre-image path, and if that ALSO fails records a durable
> act-recovery finding so an unreceipted, un-rolled-back mutation is never silent.
>
> The rollback is a DIRECT restoreAdapterPreImage call inside THIS admitted action's failure
> path. The original PolicyDecision that authorized the forward write already covers restoring that
> write's own pre-image, so this is NOT a new governed act (it is deliberately not re-gated): it is
> the obligation-bound cleanup of the mutation we just performed under that decision.

From `internal/act/act.go:108-109`:

> RecoveryRequiredError carries evidence of an unresolved external effect. It
> is never permission to retry the write. Callers reconcile the same action.

From `internal/act/act.go:123-127`:

> recordRecoveryFinding lands a durable, operator-visible act-recovery marker when a governed write
> could neither be receipted NOR rolled back — the manual-recovery case. The finding is
> evidence-class (never a ledger byte) and is surfaced by compound doctor's finding counts for
> free. If even the finding cannot be persisted, the returned error itself carries the pre-image
> ref and both error chains, so the manual-recovery material is never swallowed.

From `internal/act/act.go:236-238`:

> PREFLIGHT before any mutation: prove the canonical event store is writable, so a persistence
> failure that would otherwise strand a mutated-but-unreceipted target becomes a pre-write abort.
> On failure the target is byte-identical — the adapter was never touched.

From `internal/act/act.go:307-309`:

> A transport can lose its response after the target accepted the write.
> Only explicitly uncertain errors enter recovery; ordinary pre-write
> refusals retain their existing zero-rollback semantics.

From `internal/act/act.go:312-313`:

> Capture any observation before compensation. For irreversible
> transports it is the only retained response to this exact attempt.

From `internal/act/act.go:333-335`:

> From here the target is MUTATED. Every failure below is routed through afterWriteFailure, which
> rolls the target back to the pre-image (or, if rollback also fails, lands a durable recovery
> finding) — so no path returns an error with the target left silently mutated and unreceipted.

From `internal/act/act_test.go:422-425`:

> wedgeEventStore makes the home's canonical event store (home/events) unwritable by planting a
> regular FILE where the events directory must be — so MkdirAll (and thus any envelope record or
> the preflight probe) fails. It simulates the persistence failure that partial-failure hardening
> must never let escape as an unreceipted mutation.

From `internal/act/act_test.go:433-435`:

> F1 (preflight abort): when the canonical event store is unwritable, Execute must fail BEFORE it
> mutates the target — the target stays byte-identical. This converts the common post-write
> persistence failure into a pre-write abort, so no unreceipted mutation is reachable.

From `internal/act/act_test.go:465-468`:

> F2 (post-write rollback): a persistence failure AFTER a successful write must roll the target
> back to the captured pre-image value, name the rollback + pre-image ref in the returned error,
> and leave NO dangling receipt/transition under events/. recordEnvelopeFn is swapped to force the
> persistence failure the real filesystem will not produce once preflight passes.

From `internal/act/act_test.go:498-499`:

> The pre-image ref (content address of "providerA") must be named in the error, alongside the
> fact that a rollback happened.

From `internal/act/act_test.go:519-521`:

> failingRollbackAdapter succeeds on the forward write but FAILS on the second write (the
> rollback), reaching the F3 recovery-finding path. ReadCurrent returns a stable value so pre/post
> capture and receipt/transition validation succeed up to the (swapped) persistence step.

From `internal/act/act_test.go:536-538`:

> F3 (durable marker): when persistence fails AND rollback also fails, Execute records a durable
> act-recovery finding (pre-image ref in EvidenceRefs, ProducedBy internal/act) and returns an
> error naming that finding id — the unreceipted-and-unreverted mutation is never swallowed.

### The config-key and file-artifact adapters

From `internal/act/adapter.go:47-51`:

> ConfigKeyAdapter reads and writes a single dotted key (Target.ID) inside a YAML
> or JSON config file (Target.Path). It is NOT specific to any system: a switchback
> egress alias and a headroom config key differ only by Target.Path / Target.ID. It
> is reversible by nature — the pre-image is the current value, and a rollback is
> just another Write of that captured value.

From `internal/act/adapter.go:62-64`:

> ReadCurrent returns the current scalar value at Target.ID as its serialized bytes
> (e.g. "providerA", "true"). A missing file, missing key, or non-mapping node on
> the path is an explicit error, never a silent empty read.

From `internal/act/adapter.go:110-111`:

> setLeaf replaces the value at the dotted key. The leaf key must already exist so
> a repoint never silently invents a key on a typo'd path.

From `internal/act/adapter.go:141-142`:

> marshalScalar renders a leaf value as its bare serialized bytes (no trailing
> newline), so "providerA" round-trips to "providerA" and true to "true".

From `internal/act/adapter.go:151-162`:

> FileArtifactAdapter reads and writes a whole file (Target.Path) as opaque
> bytes. It is the staging seam for outbound content that is local-first and
> reversible — e.g. a distribution post written to an outbox, or any artifact
> a later step ships externally. It is NOT specific to any channel: a post
> outbox file and an exported report differ only by Target.Path. Like
> ConfigKeyAdapter it is reversible by nature — the pre-image records whether
> the file existed plus its prior bytes, and the distinct restore path deletes
> a newly created file or restores an existing file byte-for-byte.
>
> The mutating method is UNEXPORTED on purpose: only package act can call it,
> so Execute's PolicyDecision gate is the sole reachable path to a write — no
> external package can stage an artifact without an allowing PolicyDecision.

From `internal/act/adapter.go:172-175`:

> filePreImageSchema tags the encoded pre-image so a rollback can tell a file that
> DID NOT EXIST apart from an empty file. Any bytes without this exact marker are a
> legacy byte-only pre-image and are read back as exists=true (old receipts remain
> readable).

From `internal/act/adapter.go:178-182`:

> filePreImage is the FileArtifactAdapter's first-class pre-image: a captured file
> state carrying whether the target existed plus its content bytes. It travels
> through the content-addressed artifact store as JSON so the exists-bit survives a
> round-trip (afterWriteFailure rollback AND cross-process RevertIntent both restore
> from these bytes). Content marshals as base64, so arbitrary binary round-trips.

From `internal/act/adapter.go:194-197`:

> decodeFilePreImage interprets bytes as a file pre-image. A marker-tagged value
> yields its exists-bit + content; anything else (a legacy byte-only pre-image, or a
> raw forward-write body) is treated as exists=true with the bytes as content, so
> old receipts and plain content writes both keep working.

From `internal/act/adapter.go:206-210`:

> ReadCurrent returns the file's pre-image with a first-class "did not exist" bit. A
> missing file is a real absent pre-image (exists=false), not empty bytes — so a
> rollback of a creation can DELETE the target rather than leave an empty file. An
> existing file is captured as exists=true plus its bytes. It is never an error for
> the target to be missing: staging a brand-new artifact is the normal case.

### How the gate tests are built

From `internal/act/act_test.go:22-27`:

> These tests drive compound's ONE generic governed outbound-write wrapper against
> two SCRATCH configs (never a live config): one shaped like a switchback egress
> alias, one like a headroom config key. The same envelope governs both — only
> Target.Path/Target.ID differ — so proving the switchback shape and re-proving the
> headroom shape demonstrates outbound generality at zero schema cost. Every proof
> mutates only a mktemp file; nothing under a real operator home is touched.

From `internal/act/act_test.go:46-48`:

> mkIntent builds a valid repoint ActionIntent for a config-key write. It depends
> only on the exported envelope contract, so the test pins the PUBLIC shape of a
> governed outbound write, not any wrapper internal.

From `internal/act/act_test.go:81-83`:

> grantConfig returns the built-in policy plus ONE StandingGrant scoped to this
> intent's capability, external_side_effect class, easy reversibility ceiling,
> local blast radius, and exact target path — the D3 "set the envelope" shape.

From `internal/act/act_test.go:225-228`:

> runGovernedRoundTrip exercises assertions 3 + 4 against one scratch config:
> granted forward write flips A->B and emits a valid outward_delta receipt, then a
> revert built from the pre-image restores A with its own valid outward_delta
> receipt.

From `internal/act/act_test.go:415-416`:

> Assertion 5, second consumer: headroom-shaped config key, SAME envelope, only
> Target.Path/Target.ID differ; the value flips true->false and back.

From `internal/act/adapter_test.go:15-19`:

> These tests pin the FileArtifactAdapter's absent-file pre-image semantics (F11).
> A rollback of a CREATION must DELETE the target (restore "no file"), not leave an
> empty file. A rollback of a MODIFICATION must restore the exact prior bytes. Both
> go through the governed Execute seam exactly as an external caller must — the
> adapter's write stays unexported and unreachable outside package act.

From `internal/act/adapter_test.go:21-23`:

> mkFileIntent builds a valid file-artifact write ActionIntent. Only Target.Path is
> load-bearing for FileArtifactAdapter; the class is external_side_effect so the
> grant-envelope shape mirrors act_test.go's config-key intents.

From `internal/act/adapter_test.go:69-72`:

> T6a (F11, afterWriteFailure path): a persistence failure AFTER a successful CREATE
> write must roll the target back to its absent pre-image — DELETING the file, not
> leaving empty bytes. recordEnvelopeFn is forced to fail so the post-write rollback
> path is reached.

From `internal/act/adapter_test.go:106-108`:

> T6b (F11, RevertIntent path): a governed create, then a RevertIntent-driven revert
> (the same forward Execute path a real revert uses) must DELETE the created file,
> because its recorded pre-image is "file absent".

From `internal/act/adapter_test.go:151-152`:

> T7 (F11 regression guard): modifying an EXISTING file then reverting must restore
> the exact prior bytes — the pre-image exists=true path must not delete.

From `internal/act/adapter_test.go:207-209`:

> Legacy read compatibility: a byte-only pre-image (no exists marker), such as an old
> receipt's stored bytes, must be treated as exists=true — restoring it writes those
> bytes back rather than deleting the target.

From `internal/act/adapter_test.go:225-226`:

> A legacy pre-image is raw bytes with no exists marker; restoring it must write
> those bytes, not delete.

## Consequences

The code carries no comment that points here; this record points at the code. A change to the gate, the image capture or the rollback updates the section it changes. No excuse comments were found in this slice, so no issues were filed with this record.
