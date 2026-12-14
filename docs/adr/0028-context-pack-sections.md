# ADR-0028: ContextPack sections are additive, display-only and keep the ledger as the authority

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/envelope/effective_contract_schema.go`, `internal/envelope/envelope.go`, ADR-0008

## Context

A ContextPack and an EffectiveContract carry optional sections: retrieval posture, active positions, negatives, peers and the body pack. Their code carried the reasons for the shape and the limits of each section as comments. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from.

### Retrieval posture names the ledger as authority

From `internal/envelope/envelope.go:104-108`:

> ContextPack retrieval posture uses the same bounded outcome and error
> vocabulary as the runtime breadth-dependency trace. Compound's ledger remains
> authority in every state; the rented breadth dependency can only sharpen
> ranking. Non-used outcomes therefore name the existing ledger ranker as the
> fallback rather than suggesting a retry or a second retrieval path.

From `internal/envelope/envelope.go:151-153`:

> Retrieval engine identities are opaque bounded slugs, not locations or
> provider payloads. The first character cannot be punctuation; the remaining
> grammar mirrors the runtime trace sanitizer.

From `internal/envelope/envelope.go:646-648`:

> RetrievalPosture is bounded, machine-readable observability for the single
> breadth dependency used while assembling a ContextPack. It deliberately has
> no room for queries, raw errors, provider payloads, endpoints, or retry advice.

### The effective contract's context key

From `internal/envelope/envelope.go:421`:

> ContextKey identifies the canonical orientation request, not its mutable contents.

From `internal/envelope/effective_contract_schema.go:9-11`:

> ValidateSchemaVersion classifies the digest codec before a caller hashes an
> EffectiveContract. Older unbound envelopes remain historical evidence; the
> instruction-pack reader separately requires a nonempty current context key.

### Active positions, negatives and peers are display-only sections

From `internal/envelope/envelope.go:521-525`:

> ActivePosition is the folded current stance digest rendered into ContextPack
> active memory. Line is the canonical compact shape hooks display:
> position-id [predicate=P, claim_type=T] → stance (since-seq N, chain-length L)
> [contested]. Ref carries narrow fact-slot identity while Topic remains the
> broad aggregation axis.

From `internal/envelope/envelope.go:537-543`:

> NegativeCard is one already-tried-and-failed approach surfaced at orient time,
> scoped to the incoming task (compound.negatives.v0.1 projection —
> internal/negatives, joined over inbox/failure-patterns + reviews/route-remorse).
> Display-only: read by ContextPack consumers, never by route/dispatch/claim
> decisions. WhatWasTried/WhyItFailed are reduced to "" at build time when the
> source free text looked operator-personal — ApproachKey and Ref remain so the
> card still cites its source.

From `internal/envelope/envelope.go:545`:

> "failure_pattern" | "route_remorse"

From `internal/envelope/envelope.go:606-613`:

> PeersSection is the CONTEXTUAL team-of-lanes view attached to a ContextPack at
> orient time: the active leases (who is holding which work, with deterministic
> staleness) and capped agent-lane cards read from the capability graph. It is
> DISPLAY-ONLY (ratified agent-lane-beliefs Q4): it never influences routing,
> dispatch, or pack-assembly weighting, and building it never writes a capability
> graph or memory byte. It renders ONLY in the orient-time pack — never ambient,
> never a console/doctor dump of its contents (ratified Q2). v1 carries leases +
> lane cards; belief-claim cards join here in slice B (agent-lane beliefs).

From `internal/envelope/envelope.go:616-619`:

> ActiveLeasesOmitted counts the leases the cap dropped from ActiveLeases. The
> list is bounded (a home accumulates leases without bound), so the count is what
> keeps the truncation honest: a reader can tell "these are all the leases" from
> "these are the newest N of M" instead of silently reading a capped list as total.

From `internal/envelope/envelope.go:635-638`:

> PeerLaneCard is one agent-lane's evidence-only capability card: its lane identity,
> aliased harness, top capability domains, and tendency slugs — all read from slice
> A's capability-graph edges. Display-only; carries no reputation score and drives
> no routing.

### The body pack section and its laws

From `internal/envelope/envelope.go:553-577`:

> BodyPackSection is the additive, OPTIONAL body-delivery section of a ContextPack
> (compound.context_pack.v0.1): task-ranked full content for candidates a body
> resolver could materialize, packed greedily by rank under a token budget, with
> per-item provenance and an explicit omitted ledger. Mirrors the Peers *PeersSection
> precedent: pointer-typed with omitempty, so a pack WITHOUT a body_pack key is
> byte-identical to today (feature off when --body-budget is absent or 0).
>
> LAWS the section carries (load-bearing, pinned by internal/contract materialize
> falsifiers + internal/hook injection-blindness test):
>
>   - A ref in the pack's Excluded list NEVER materializes a body.
>   - A private-overlay IncludedRef (SourceClass == "private_overlay") NEVER
>     materializes a body, regardless of budget — the existing private-overlay law
>     stands verbatim ("refs only, no private body injection").
>   - Whole-item-or-omit: no truncation; an item larger than remaining budget lands
>     in omitted with reason budget_exhausted. Admission is strict greedy-by-rank:
>     each item is independently admitted if it fits the REMAINING budget.
>   - Hook injection NEVER carries bodies. renderInjection
>     (internal/hook/hook.go) ignores this section entirely; bodies are for direct
>     pack consumers (pack JSON under $COMPOUND_HOME/context/packs/, orient stdout,
>     dispatch prompts).
>
> Schema shape: { budget_tokens, estimated_used_tokens, bodies: [{ref, source, rank,
> estimated_tokens, sha256, status, text}], omitted: [{ref, rank, estimated_tokens,
> reason}] }. Validation does NOT require the section (F4).

From `internal/envelope/envelope.go:596-598`:

> BodyPackOmission records one candidate NOT packed and why. The reason set is an
> open enum; v1 values emitted by the materializer: budget_exhausted,
> suppressed_private, unresolvable, excluded.

From `internal/envelope/envelope.go:696-698`:

> Present sections are shape-checked (the admission LAWS — no private
> bodies, excluded refs never materialize — stay in the materializer; the
> schema owns only that a hand-written pack cannot claim empty refs).

### The excluded list is always present

From `internal/envelope/envelope.go:724-725`:

> the excluded list (what was NOT loaded, and why) is the whole point of replaceability;
> require its presence (may be empty) so it's never silently dropped.

## Consequences

The code carries no comment that points here; this record points at the code. A change to one of these behaviours updates the section it changes. One excuse comment in this slice became issue #71: the peers section shows a lease holder that died as active until its lease expires.
