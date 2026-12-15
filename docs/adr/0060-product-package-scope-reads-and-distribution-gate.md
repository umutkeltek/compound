# ADR-0060: The product package owns the feedback loop, reads its ledgers narrowly through read-only memos, and gates distribution behind an explicit opt-in

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/product/product.go`, `internal/product/distribution_gate.go`, `internal/product/distribution_gate_test.go`, ADR-0008

## Context

`internal/product` owns product registry facts, market signals and hypothesis candidates. The code carried, as comments, the reasons for its scope, its signal append and replay rules, the read-side memos that keep large homes fast, and the opt-in gate on the distribution loop. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from. When the same comment stood in several files, it appears once with every place listed.

### What the product package owns

From `internal/product/product.go:1-3`:

> Package product owns the first product-feedback loop: product registry facts,
> market signals, and hypothesis candidates. Product pages are market-control
> surfaces, not repo summaries; signals are evidence, not truth.

From `internal/product/product.go:47-49`:

> Paid acquisition platforms (see ads.go); the ads ledger bridges into
> ProductSignals through the same door, so a hand-written export with
> one of these source kinds validates too.

From `internal/product/product.go:59-61`:

> canonicalSignalMetricNames is the conservative alias table for source-export
> metrics. Keys are normalized "<source_kind>:<metric_name>"; values are the
> ProductSignal metric names stored in the ledger.

From `internal/product/product.go:107-109`:

> Essence, Forms, and Learned are the curated product record every stage
> reads (essence.go). They are recorded as essence.*, form.*, and learned.*
> facts and read back from the folded current view.

### Signal appends are durable and replay-stable

From `internal/product/product.go:896-898`:

> A replay with no source observed_at receives the original ingestion time
> from the persisted signal. That keeps the stable transition id paired with
> byte-identical transition content across legitimate retries.

From `internal/product/product.go:2146-2147`:

> A prior append may have returned a sync failure. Retrying the
> same immutable row must finish its durability, not append again.

### Read paths are narrow, and process-local memos never become authority

From `internal/product/product.go:2191-2196`:

> LoadProductSignals reads ONLY the product-signal ledger, filtered to one product
> (or all products when productID is empty). It is the lightweight path for
> consumers that need signals but not the full Timeline — the full timeline also
> scans the entire event store and source-issue log, which is expensive on a large
> home. The actuator loop-closer uses this so "did my move land?" answers in
> milliseconds instead of hanging on a full-home scan.

From `internal/product/product.go:2260-2267`:

> productTransitionsMemo memoizes ONE scan of the transition family, grouped by
> product, for the lifetime of a single process. Authority/BuildLoopModel call
> LoadTimeline once per product; without this each call re-scanned the entire
> (large) transition family — an N-products × full-scan amplification that is what
> made `product loops`/`authority` hang on a big home. The scan now runs once per
> (home, transition-segment fingerprint). The event store stays the sole authority:
> this is a process-local read cache, never persisted, and any segment change
> (append/seal/rotate) shifts the fingerprint and converges back to a real scan.

From `internal/product/product.go:2275-2283`:

> transitionFamilyFingerprint asks the event store for an opaque token over exactly
> the content a transition Scan reads — the transition family's segments plus the
> loose layer while the migration gate is open — so the memo invalidates the instant
> any of it changes. The store is the sole physical owner of the events layout, so
> product never touches it directly: it compares tokens only. Segments are
> append-only and immutable once sealed, so an identical token means identical
> content; any append/seal/rotate shifts it and converges the memo back to a real
> scan. A store we cannot open fingerprints with the error so the memo can never
> serve a stale hit (the subsequent scan surfaces the real error).

From `internal/product/product.go:2297`:

> Read-only: callers (LoadTimeline/Authority) never mutate the returned slice.

From `internal/product/product.go:2326-2331`:

> scanProductTransitions scans the transition family ("tr_" prefix — a pure I/O
> restriction: scanFamilyRestriction skips other families without even a readdir,
> while the in-scan matchesPrefix post-filter keeps results byte-for-byte identical
> to an unrestricted scan) and groups each transition by every product it
> references (Scope.ProductID and each Projections.Product), preserving the exact
> filter and CreatedAt/ID ordering the per-product scan produced.

From `internal/product/product.go:2398-2404`:

> noPromoteMemo memoizes ONE parse of the shared no-promote decision ledger per
> process. The loop/doctor path reads this ledger once per product (to find that
> product's source issues), so without the memo a large home re-reads the same
> multi-MB file N times. Like productTransitionsMemo it is a pure read-side cache:
> the fingerprint covers the ledger file (size+mtime), a miss re-reads, and a hit
> returns the parsed slice read-only. Malformed/empty lines are skipped exactly as
> the old per-call readJSONL did, so output is byte-identical.

From `internal/product/product.go:2412-2413`:

> noPromoteFingerprint fingerprints the single no-promote ledger file so the memo
> invalidates if it changes. An absent file fingerprints distinctly, never "".

From `internal/product/product.go:2422-2424`:

> loadNoPromoteDecisions parses the shared no-promote ledger once per process,
> memoized by file fingerprint. Callers filter the returned slice (read-only) by
> product instead of each re-reading the file.

### The distribution loop is gated behind an explicit opt-in

From `internal/product/distribution_gate.go:9-12`:

> distribution_gate.go marks the distribution loop as EXPERIMENTAL at its doors.
>
> The v0.2 path proves one synthetic package-to-measurement vertical. Live
> transport enrollment and external provider acceptance remain explicit gates.

From `internal/product/distribution_gate.go:15-17`:

> KnownDistributionGaps are the remaining support limits at the opt-in door.
> The exact package, durable attempt and typed observation contracts are owned
> by docs/architecture/contracts/content-transport.md.

From `internal/product/distribution_gate.go:25-27`:

> RequireDistributionExperiment refuses a distribution door unless the operator has
> explicitly opted in. The refusal names the gaps rather than just the flag: an
> opt-in nobody understands is not consent.

From `internal/product/distribution_gate_test.go:8-10`:

> TestDistributionGateRefusesWithoutExplicitOptIn pins that the distribution loop
> cannot be reached by accident. The audit's point was that a comment saying
> "experimental" gates nothing — only a refusal does.

From `internal/product/distribution_gate_test.go:20-21`:

> An opt-in nobody understands is not consent: the refusal must show what is
> still broken, not merely how to bypass itself.

From `internal/product/distribution_gate_test.go:29-30`:

> TestDistributionGateAllowsExplicitOptIn keeps the work reachable — the decision
> was to gate the distribution loop, not to archive it.

From `internal/product/distribution_gate_test.go:38-39`:

> TestDistributionGateRejectsNearMisses pins that only an exact "1" opts in, so a
> stray or truthy-looking value cannot silently enable an unsupported surface.

## Consequences

The code carries no comment that points here; this record points at the code. A change to the package scope, signal durability, the memos or the distribution gate updates the section it changes. No excuse comments were found in this part of the slice.
