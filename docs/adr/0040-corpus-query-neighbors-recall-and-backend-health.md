# ADR-0040: Corpus queries: neighbors are context, recall interleaves, backend health only reads

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/corpus/query.go`, `internal/corpus/recall.go`, `internal/corpus/recall_context.go`, `internal/corpus/backend_coverage.go`, `internal/corpus/backend_health.go`, `internal/corpus/embedder.go`, `internal/corpus/query_neighbor_test.go`, `internal/corpus/backend_coverage_test.go`, ADR-0008

## Context

A corpus query returns ranked hits, optional neighbor context, and a cross-lane recall report; backend checks say whether the embedder can answer. The code and tests carried, as comments, the reasons for how neighbors are bounded and kept apart from results, how recall shares its budget, and why health checks never change anything. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from.

### Neighbors are context, not results

From `internal/corpus/query.go:33-38`:

> Neighbors are the chunks adjacent to this hit inside the same item,
> populated only when QueryOptions.NeighborRadius > 0. They hang off the
> hit (not in QueryReport.Hits) because they were never ranked against
> the query — splicing them into the ranked list would let a downstream
> consumer sort context against results. The intent is the chunk before
> and after, not new answers.

From `internal/corpus/query.go:42-44`:

> QueryNeighbor is an adjacent chunk attached to a hit as context. There is
> deliberately NO Score field: a neighbor was not ranked, and any placeholder
> score invites sorting context against results.

From `internal/corpus/query.go:52-54`:

> MaxNeighborRadius bounds context expansion. At radius r a k-hit query asks
> for up to k*(2r+1) chunks; an unbounded radius turns one query into a
> whole-corpus read.

From `internal/corpus/query.go:60-64`:

> NeighborRadius expands each hit with up to this many chunks on each
> side, within the same item. 0 (the zero value) disables expansion, so
> every caller predating this option is byte-identical. A negative radius
> is REJECTED, not clamped — clamping would silently turn a caller's bug
> into "expansion is off", which looks exactly like success.

From `internal/corpus/query.go:195-202`:

> expandNeighbors returns the chunks adjacent to anchorChunkID within its
> item, dropping any neighbor whose chunk resolves to a non-OK status.
> "Dropped, not degraded" is the rule — a withheld or stale neighbor is part
> of what the gate hides, so a private-bodies-fetch flag carrying a
> suppressed neighbor would leak the existence of an item the caller is
> supposed not to know about. Cross-item bleed is closed by construction:
> candidate ordinals live inside anchorItem's slice and the chunk id is
> rebuilt from the same item id, so expansion cannot address another item.

From `internal/corpus/query.go:228-235`:

> neighborOrdinalsFor returns the ordinals adjacent to anchorChunkID within
> its item, after clamping the radius against the item's chunk count. The
> anchor's own ordinal is excluded. Item boundaries are the only clamp
> sources, so an expansion cannot address another item: the chunk id is
> rebuilt from the same item id as the anchor.
>
> Extracted from expandNeighbors so the bounding/clamping logic is
> unit-testable without spinning up ResolveChunkText's body chunker.

From `internal/corpus/query_neighbor_test.go:9-11`:

> TestQueryWithOptionsRadiusZeroIsByteIdenticalDefault pins the off-by-default
> invariant. NeighborRadius=0 must not populate QueryHit.Neighbors at all —
> the omitempty JSON tag carries that through to wire format.

From `internal/corpus/query_neighbor_test.go:19-21`:

> TestQueryOptionsNegativeRadiusIsRejected — clamping to 0 would silently
> turn a caller's bug into "expansion is off", which looks exactly like
> success. The right move is to refuse and let the caller see the bug.

From `internal/corpus/query_neighbor_test.go:28-30`:

> TestQueryOptionsRadiusBeyondMaxIsRejected — the cap is the only thing that
> keeps a single query from becoming a whole-corpus read. A radius above the
> cap is refused, not clamped.

From `internal/corpus/query_neighbor_test.go:37-39`:

> TestQueryOptionsRadiusZeroAndCapAccept — radius 0 (the default) and radius
> equal to the cap must validate cleanly. Off-by-default is the load-bearing
> rule, so we name it.

From `internal/corpus/query_neighbor_test.go:90-92`:

> TestNeighborOrdinalsItemNotInManifest — anchor for an item that does not
> appear in the manifest returns no ordinals and no error. Expansion against
> an unknown chunk id is a no-op rather than a hard fail.

From `internal/corpus/query_neighbor_test.go:104-107`:

> TestBuildChunkIDIsInverseOfSplit proves the construction round-trips
> through the existing chunk-id parser — same shape, same fields, same
> failure modes. If this diverges, every chunk id ResolveChunkText gets is
> malformed and the resolver silently degrades to a per-item rejection.

### Recall across lanes

From `internal/corpus/recall.go:26`:

> FileHash is a deduplication key, not source text or a source path.

From `internal/corpus/recall.go:40-42`:

> Search is the common explicit-recall consumer. It neither captures nor promotes.
> Ranks from distinct embedding identities are interleaved; scores from unlike models are never
> compared. A hit is evidence to inspect, never proof the question is answered.

From `internal/corpus/recall.go:172-173`:

> One best chunk per distinct body keeps duplicate exports and long sessions
> from consuming every slot. Requested adjacent context remains attached.

From `internal/corpus/recall_context.go:12`:

> CurrentClaim is a bounded view of an adjudicated claim, not a rewritten Claim.

From `internal/corpus/recall_context.go:86`:

> Reserve an anchor excerpt for every selected evidence item.

From `internal/corpus/recall_context.go:99`:

> Neighbor context cannot consume the anchor reservations for later hits.

### Backend health and coverage are read-only projections

From `internal/corpus/backend_coverage.go:11-12`:

> IndexingHealth is a cheap projection of the last refresh attempt. It never
> opens source bodies, manifests or vectors, and never changes backend readiness.

From `internal/corpus/backend_coverage.go:75-76`:

> Lane identity and the meaning of age are owned by this projection rather
> than mutable report bytes. Missing timestamps stay unknown rather than zero.

From `internal/corpus/backend_coverage_test.go:45`:

> Invalid vector/manifest bytes cannot affect this metadata-only projection.

From `internal/corpus/backend_health.go:20-21`:

> BackendHealth is a read-only readiness probe. Recovery belongs to the admitted
> memory-service child, never to search or embedder construction.

From `internal/corpus/backend_health.go:94-95`:

> Readiness and service ownership are independent. Generic local APIs,
> including HTTPS with ordinary certificate verification, are probeable.

From `internal/corpus/backend_health.go:106-108`:

> An accepted connection that stalls before sending headers is unhealthy,
> whereas a failed dial is unavailable. HTTP status alone cannot tell them
> apart. Trace callbacks may run on transport goroutines.

From `internal/corpus/backend_health.go:138-139`:

> A generic OpenAI-compatible local server need not implement Ollama's
> inventory. Unsupported inventory never attests a restart owner.

From `internal/corpus/embedder.go:13-14`:

> Ingestion includes cold model load and long document batches. The caller's
> earlier deadline still bounds every request; interactive breadth keeps its own default.

From `internal/corpus/query.go:125-126`:

> The generic capability probe collapses transport failures. Preserve the
> exact model refusal recorded by this transport instead of reporting outage.

## Consequences

The code carries no comment that points here; this record points at the code. A change to one of these decisions updates the section it changes.
