# ADR-0027: The envelope package is one validated grammar and owns the plain-language glossary

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/envelope/envelope.go`, `internal/envelope/envelope_test.go`, `internal/envelope/glossary.go`, `internal/envelope/glossary_test.go`, ADR-0008

## Context

The envelope package defines the typed runtime objects, their shared header, the host bindings on that header, the task contract value, the round-trip check, and the plain-language glossary that the console repeats. Its code carried the reasons for these choices as comments. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from.

### The envelope package is the typed grammar

From `internal/envelope/envelope.go:1-5`:

> Package envelope is the typed runtime grammar — the spine every harness, hook,
> and run flows through, hung off one root work_id. Every envelope begins with the
> universal Header (which prevents retrieved != relevant != authoritative != current).
> Typed before clever: schemas + validation + round-trip come before behavior.
> See docs/architecture/runtime.md and docs/architecture/contracts/README.md.

### Validation reports every problem at once

From `internal/envelope/envelope.go:181`:

> verr accumulates validation problems so a caller sees all of them at once.

### Host bindings are optional join keys

From `internal/envelope/envelope.go:241-244`:

> HostBindings is the optional per-event provenance of WHERE the event was captured. It is
> additive: empty is valid; non-empty fields are advisory join keys (e.g., for joining
> ActivityWatch events that fragment across hostnames). Fields are NOT used to drive any
> privacy decision — that stays in Privacy/Risk — only to enable cross-host correlation.

From `internal/envelope/envelope.go:246-247`:

> HostID is a stable per-device identifier (AW "device_id", macOS hardware UUID,
> or another vendor's equivalent). Stable across renames.

From `internal/envelope/envelope.go:249`:

> Hostname is the human-readable hostname at capture time. Volatile across renames.

From `internal/envelope/envelope.go:251-252`:

> DeviceID is the sensor/collector-specific identifier. Distinct from HostID so a
> watcher can carry both its own identity and the device identity it runs on.

From `internal/envelope/envelope.go:256-258`:

> Validate enforces a sane pattern on HostBindings fields. Empty is valid (HostBindings is
> optional). Non-empty fields must match a hostname-safe pattern: letters, digits, dot,
> underscore, dash. Length capped at 253 chars (DNS hostname max).

From `internal/envelope/envelope.go:272-274`:

> hostIDPattern matches what a sane hostname / UUID / vendor-specific id might contain.
> No slashes, no control bytes, no whitespace, no `=` or `;` (which would let a smuggled
> field escape a future shell-style parser).

From `internal/envelope/envelope_test.go:712-713`:

> Case 4: legacy Header (Host == nil) marshals WITHOUT host_bindings key — preserves
> the byte-identity contract that existing wire-format consumers depend on.

### The header is embedded and flattens

From `internal/envelope/envelope.go:287`:

> Header is on every envelope. Anonymous-embedded so its JSON fields flatten to top level.

### The task contract is a value, not an envelope

From `internal/envelope/envelope.go:347-349`:

> TaskContract is the provider- and harness-neutral meaning of one task. It is
> a value carried by the existing envelope spine, not a new envelope or source
> of identity; concrete tools, models, and routes remain compiled outputs.

From `internal/envelope/envelope.go:359`:

> IsZero lets additive task contracts remain absent on legacy v0.1 artifacts.

### Round trip proves the schema is lossless

From `internal/envelope/envelope.go:1931-1932`:

> RoundTrip marshals an envelope, decodes it back into a fresh instance, and
> asserts byte-identical re-marshal — proving the schema is lossless.

### The plain-language glossary is owned by Go

From `internal/envelope/glossary.go:3-6`:

> EP-U1 plain-language register — the Go side owns the canonical plain
> register. The console's move-types module (console/src/lib/move-types.ts)
> re-exports the same one-liners, and console/scripts/move-type-drift-smoke.mjs
> guards Go <-> console divergence so neither side can drift silently.

From `internal/envelope/glossary.go:10-11`:

> PlainPlace is one of the five places the runtime is held in (README "What It Is").
> Name is the canonical slug; Plain is the one-line definition an operator reads.

From `internal/envelope/glossary.go:17-21`:

> PlainPlaces is the canonical, ORDERED five places (door / ledger / edge /
> gate / receipt). Wording mirrors README.md "What It Is" so a place one-liner
> shown in the console never drifts from the front-door thesis line. The
> ordering is part of the contract: callers index by position (e.g. "the second
> place is the ledger") and the glossary_test pins the names + order.

From `internal/envelope/glossary.go:45-51`:

> MoveTypePlain is the one-liner per MoveTypes entry. Values MUST stay
> byte-equal to console/src/lib/move-types.ts MOVE_TYPE_GLOSSARY — the drift
> smoke asserts that. Wording is identical to the previous console
> MOVE_TYPE_GLOSSARY so the live transitions ticker shows the same text after
> the refactor. The display label is held separately in MoveTypeLabel so the
> canonical ("Control-plane repair" with a hyphen, not "Control plane
> repair") survives the Go <-> console round-trip.

From `internal/envelope/glossary.go:60-64`:

> MoveTypeLabel is the canonical display label per MoveTypes entry. Values
> MUST stay byte-equal to console/src/lib/move-types.ts MOVE_TYPE_LABELS —
> the drift smoke asserts that. The labels are short headlines used in
> tables and selects; the one-liner in MoveTypePlain is the operator-readable
> line shown in tooltips and rollups.

From `internal/envelope/glossary.go:73-78`:

> TermPlain is the one-liner per typed envelope / object term. Values match
> console/src/lib/glossary.ts TERM_GLOSSARY where entries overlap, so the
> console's client-side glossary stays aligned with the Go owner. The README
> typed-grammar block is the source for the new entries (ContextPack /
> WorkEnvelope / ActionIntent / PolicyDecision); the overlap entries
> (Receipt / Transition) keep the console's longer wording.

From `internal/envelope/glossary.go:98-100`:

> SortedMoveTypes returns MoveTypes in lexical order — a stable, sorted
> iteration surface for callers (tests, the drift smoke) that need to avoid
> map-iteration order.

From `internal/envelope/glossary_test.go:57-60`:

> Pin the five places + their order. The README's "What It Is" thesis line
> orders them door / ledger / edge / gate / receipt; the console's place
> walk-through inherits this order; the test fails if a future edit reorders
> or drops a place, or pads a sixth one.

From `internal/envelope/glossary_test.go:96-97`:

> SortedMoveTypes must be a stable, sorted copy of MoveTypes — the smoke
> depends on a deterministic ordering for byte-equal comparisons.

From `internal/envelope/glossary_test.go:121-124`:

> TermPlain is the per-term one-liner the console renders. The test pins
> exact wording so the byte-equal check in the drift smoke has a single
> source of truth — the false teeth would be a future edit that drops a
> term or rewrites the wording under the console's feet.

Note added 2026-12-15 when these comments moved: `README.md` no longer has a "What It Is" section or a typed-grammar block. The place and term wording now lives only in `internal/envelope/glossary.go`, `console/src/lib/move-types.ts` and `console/src/lib/glossary.ts`.

## Consequences

The code carries no comment that points here; this record points at the code. A change to one of these behaviours updates the section it changes.
