# ADR-0070: Review files preserve owner formats and bind to exact content

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/reviewartifact/reviewartifact.go`, `internal/reviewartifact/reviewartifact_test.go`, `internal/reviewartifact/revision.go`, `internal/reviewartifact/work_binding.go`, ADR-0008

## Context

These choices explain the behaviour of `internal/reviewartifact` at `15c030566`. ADR-0008 moves the original wording here.

## Decision

### Centralize file handling while preserving owner formats

From `internal/reviewartifact/reviewartifact.go:1-24`

> Package reviewartifact is the one deep module behind every owner-review
> artifact compound writes under COMPOUND_HOME/reviews/<area>/.
>
> Across the tree, ~17 commands turn a candidate (or a doctor/snapshot finding)
> into a reviewed JSON+Markdown artifact that mutates no owner file and promotes
> no claim. Before this module each of those sites re-implemented the identical
> mechanism — target hashing, id derivation, slugging, ref de-duplication, and
> the MkdirAll+marshal+write pair — under renamed private helpers. That is the
> shallow-family shape: the interface (a Record* call) was nearly as wide as the
> implementation, and a change to the artifact format meant editing up to 17
> files.
>
> reviewartifact gives that mechanism a single home so each call site keeps only
> what genuinely varies: the area, the domain payload, the markdown body, and any
> extra draft files (.review.yaml, manifests) it writes alongside the core pair.
> It mirrors the already-deep internal/sourceobs + internal/writeback shape:
> many thin callers, one shared core.
>
> Scope discipline: this module owns only the artifact mechanism. It performs no
> gating, candidate adjudication, or promotion — those remain with internal/policy,
> internal/writeback, and the domain packages. It centralizes the core JSON/Markdown
> artifact writers and their shared id/slug/dedupe/hash helpers; a few callers keep
> specialized hashing that produces deliberately different output (e.g. product's
> sha256:-prefixed target hash), which stays with that caller by design.

From `internal/reviewartifact/reviewartifact.go:41-43`

> Paths is the core json+md pair a review artifact always writes. Callers that
> emit extra drafts (a .review.yaml, a manifest) carry their own wider Paths
> type, but still route those writes through WriteRaw or WriteJSON.

From `internal/reviewartifact/reviewartifact.go:49-50`

> validArea rejects an area that is empty, absolute, or escapes reviews/ via
> "..". A nested area such as "distiller-eval/proofs" is allowed.

From `internal/reviewartifact/reviewartifact.go:66-69`

> validName rejects an id/filename that is empty or path-shaped (contains a
> directory component, is "." / "..", or holds a path separator). Review ids and
> names are often derived from edited or generated YAML, so this keeps a crafted
> value from escaping reviews/<area>/.

From `internal/reviewartifact/reviewartifact.go:95-99`

> Write persists the json+md core pair of an owner-review artifact:
> reviews/<area>/<id>.json (payload marshaled with the given indent plus a
> trailing newline) and reviews/<area>/<id>.md (markdown verbatim). The indent
> is a caller parameter on purpose — different artifact families historically
> serialize with " " or "  ", and Write preserves each one exactly.

From `internal/reviewartifact/reviewartifact.go:122-125`

> No authored card and no provider: derive the plain-language card
> (what/why/one action) from the payload itself — never a generic
> placeholder. "fallback" stays the source stamp so queue debt
> counters still track cards the writer did not author.

From `internal/reviewartifact/reviewartifact.go:154-158`

> WriteJSON persists a single reviews/<area>/<name> JSON artifact with no
> markdown sibling — for the review-record / apply-record / proof writers that
> emit one custom-suffixed file (e.g. "<id>.reviewed.json", "<id>.apply.json").
> name is the full filename; payload is MarshalIndent'd with indent plus a
> trailing newline. Returns the written path.

From `internal/reviewartifact/reviewartifact.go:178-180`

> WriteRaw persists a single reviews/<area>/<name> file with verbatim bytes (no
> trailing newline added) — for non-JSON drafts such as a reviewed YAML manifest.
> Returns the written path.

From `internal/reviewartifact/reviewartifact.go:214-218`

> HashFileTarget reports whether a file owner target exists and its content
> hash. A missing or empty path is the no-op (false, "", nil); a directory is an
> error, so a review artifact that means to hash one file fails fast instead of
> recursively walking a mistaken repo root. This is the file-only behaviour the
> per-package hashers originally had.

From `internal/reviewartifact/reviewartifact.go:235-239`

> HashTreeTarget reports whether a target exists and its content hash, hashing a
> file by its bytes or a directory by the sorted set of relative-path:hash
> entries (stable regardless of walk order). Use it only where the target is
> legitimately a tree (e.g. an eval corpus); for a single file use
> HashFileTarget so a mistaken directory errors instead of triggering a walk.

From `internal/reviewartifact/reviewartifact.go:287-288`

> Digest12 is the stable short digest used in artifact ids: the first 12 hex
> chars of sha256(value).

From `internal/reviewartifact/reviewartifact.go:294-295`

> ID derives a deterministic artifact id: prefix + Digest12 of the parts joined
> by "|". Replaying the same inputs yields the same id.

From `internal/reviewartifact/reviewartifact.go:300-302`

> Slugify lowercases value and collapses every run of non-[a-z0-9] into a single
> dash, trimming leading/trailing dashes. A maxLen <= 0 means no limit; otherwise
> the result is truncated to maxLen and re-trimmed so it never ends in a dash.

From `internal/reviewartifact/reviewartifact.go:326-327`

> Timestamp formats t as a UTC RFC3339 string — the created_at value on every
> artifact.

From `internal/reviewartifact/reviewartifact.go:332-333`

> UniqueSorted trims, de-duplicates, and sorts a list of refs. Use it where the
> artifact records refs in a canonical (order-independent) order.

From `internal/reviewartifact/reviewartifact.go:340-341`

> Unique trims and de-duplicates while preserving first-seen order. Use it where
> the artifact's ref order is meaningful.

### Protect output paths and serialized bytes

From `internal/reviewartifact/reviewartifact_test.go:16-19`

> These tests pin the exact behaviour every migrated call site relied on. They
> are written to FAIL if the shared mechanism ever drifts from the per-package
> helpers it replaced — that drift is the only way collapsing 17 writers into
> one module could change a persisted artifact.

From `internal/reviewartifact/reviewartifact_test.go:142-144`

> Finding 1: review ids/names and areas are joined into paths, and some come
> from edited/generated YAML — a path-shaped value must be rejected, not allowed
> to escape reviews/<area>/.

From `internal/reviewartifact/reviewartifact_test.go:195`

> JSON is indented with the caller's indent and ends in exactly one newline.

### Compute opaque revisions after rendering

From `internal/reviewartifact/revision.go:11-13`

> ReviewResolutionRevision fingerprints the complete owner-rendered item and
> its scoped area. The revision field itself is cleared to avoid recursion.
> Only Go computes this token; other runtimes treat it as an opaque value.

From `internal/reviewartifact/revision.go:31-33`

> stampReviewResolutionRevisions runs after annotation, grouping, and recount
> so every token binds the state the operator actually sees. Group samples are
> copies, so propagate the matching item's token into those copies as well.

### Distinguish the structural head from a binding to current bytes

From `internal/reviewartifact/work_binding.go:20-22`

> ReviewSourceRun preserves the typed execution provenance that produced a
> review artifact. WorkID is empty for a legitimately unbound source run. When
> it is present, it must equal ReviewWorkBinding.SourceWorkID.

From `internal/reviewartifact/work_binding.go:29-33`

> ReviewWorkBinding is an immutable companion to a sealed core review
> artifact. SourceWorkID is provenance first: a terminal source remains
> recorded here but can never become executable authority. FallbackWorkID is
> the explicit per-area owner that may supply current authority when the source
> is absent or terminal.

From `internal/reviewartifact/work_binding.go:66-68`

> PlanWorkBinding validates and materializes the exact immutable binding bytes
> without writing them. Work liveness and fallback-area ownership are checked
> by reviewqueue at the authority-resolution seam, not by this artifact owner.

From `internal/reviewartifact/work_binding.go:117-119`

> RecordWorkBinding appends one immutable sidecar. Repeating the same semantic
> record is idempotent. Changing a current binding requires naming its exact
> head in SupersedesBindingID, preventing last-writer-wins authority drift.

From `internal/reviewartifact/work_binding.go:176-180`

> LoadCurrentWorkBinding validates the complete append-only chain and returns
> its single unsuperseded head only when that head binds the current core
> review bytes. Historical bindings retain the digest of the review version
> they bound. Any corrupt member, fork, head digest drift, or path drift fails
> closed.

From `internal/reviewartifact/work_binding.go:185-186`

> loadCurrentWorkBinding is LoadCurrentWorkBinding with the binding-file glob
> injected, so the queue can answer it from one directory listing per call.

From `internal/reviewartifact/work_binding.go:198-203`

> LoadWorkBindingHead validates the complete append-only chain and returns its
> single unsuperseded structural head without requiring that head to bind the
> current core review bytes. Record and planning callers use this seam to name
> the exact stale head when a regenerated review needs explicit supersession.
> Queue authority must use LoadCurrentWorkBinding and remain fail closed until
> the superseding head exists.

## Consequences

Changing serialized bytes can invalidate bindings. Verify the full chain before accepting a head.
