# ADR-0059: Release awareness is evidence only, judged per channel and platform, and never claims live or schedules a release

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/product/release_awareness.go`, `internal/product/release_awareness_summary.go`, `internal/product/release_flow.go`, `internal/product/release_*_test.go`, ADR-0008

## Context

Each product loop carries a release-awareness view built from admitted release observations, and release work is drafted from an exact recorded authorization. The code and tests carried, as comments, the reasons for the status set, per-channel freshness, how invalid evidence is shown, and what a release draft may carry. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from. When the same comment stood in several files, it appears once with every place listed.

### Release awareness is evidence only and never claims live

From `internal/product/release_awareness.go:12-15`:

> ReleaseAwarenessSchemaVersion is the JSON schema for the additive
> release-awareness surface included in ProductLoop. It is
> evidence-only and never auto-claims current-live, never schedules
> release execution, and never promotes memory.

From `internal/product/release_awareness.go:18-20`:

> ReleaseAwarenessStatus is the closed enum for the per-product
> release-awareness summary. Anything outside this list is a programming
> error; callers should treat unknown statuses as "unknown".

From `internal/product/release_awareness.go:22`:

> no external release observation has been admitted for this product

From `internal/product/release_awareness.go:23`:

> incomplete inventory or observations that failed strict re-validation

From `internal/product/release_awareness.go:24`:

> observations exist but every channel is older than StaleAfter

From `internal/product/release_awareness.go:25`:

> some channels observed, others not, no same-channel+platform conflict

From `internal/product/release_awareness.go:26`:

> same channel+platform has multiple equally-current incompatible observations

From `internal/product/release_awareness.go:27`:

> at least one observation reports a live version with valid provenance

From `internal/product/release_awareness.go:30-33`:

> ReleaseChannelPlatformView is the per (channel, platform) slice of
> release awareness for one product. Different channels/platforms are
> not contradictions: e.g. an App Store Connect candidate entry for iOS
> and a direct-mac live dmg are two independent views, never a conflict.

From `internal/product/release_awareness.go:47-57`:

> ReleaseAwareness is the additive evidence-only per-product release
> reconciliation view. It surfaces candidate/submitted/live observations
> per channel+platform with provenance, never auto-claiming current-live
> or contradicting fresh metrics. ContractVersion is the recalled
> ReleaseIdentity from the product registry (adjudicated identity), not
> the deployed version; the gap between ContractVersion and the latest
> observed version is reported as OutdatedContract, never as a fix.
>
> NextAction is a bounded safe move: import more observations, resolve
> a conflict through operator review, or wait — never "ship" or
> "promote to live".

From `internal/product/release_awareness.go:275-277`:

> sameReleaseVersion is the contract-side equality check: normalize the
> version string (trim, lowercase) and compare. Build numbers are
> compared separately by callers when needed.

From `internal/product/release_awareness_test.go:83`:

> candidate must never render live: it surfaces as its own state.

### Freshness and conflicts are judged per channel and platform

From `internal/product/release_awareness.go:79-82`:

> ReleaseAwarenessOptions controls the per-product aggregation. Now is
> injected (Law 10 — tests must not compare wall-clock against fixed
> fixture dates). StaleAfter is the freshness window; defaults to 7
> days, matching the product-loop default.

From `internal/product/release_awareness.go:88-92`:

> BuildReleaseAwareness reads one evidence snapshot for a direct caller.
> Portfolio projections load once and call the same pure reducer below.
> Observation time orders a channel's history; only disagreeing observations
> at the same newest instant conflict. Freshness is checked per channel,
> never borrowed from a newer observation on another channel.

From `internal/product/release_awareness_test.go:35-37`:

> Falsifier 1: Synthetic product alpha with recalled contract version 1.0.0
> and a fresh public-live observation reporting 1.2.0 -> status="current",
> OutdatedContract=true, both provenance refs preserved.

From `internal/product/release_awareness_test.go:66-67`:

> Falsifier 2: same product with direct-mac-live1.0.2 and App Store iOS
> candidate1.0.0 -> two ChannelPlatforms, no conflict (different channel+platform).

From `internal/product/release_awareness_test.go:101-102`:

> Falsifier 3: same channel+platform, equally-current conflicting live
> versions -> status="conflicting", Conflict[] populated, bounded next action.

From `internal/product/release_awareness_test.go:106`:

> Same observation instant: incompatible live versions must remain unresolved.

From `internal/product/release_awareness_test.go:183-186`:

> Falsifier 5: fresh metrics do NOT inflate stale release awareness. We
> import only an old observation (8 days ago) and verify status=stale
> even though we don't import any signal at all (the point is that
> release awareness is computed independently of any signal freshness).

### Invalid and future evidence is reported, not hidden

From `internal/product/release_awareness_test.go:127-130`:

> Falsifier 4: malformed observations (future timestamps, bad RFC3339)
> must be rejected at intake (carrier Validate), so BuildReleaseAwareness
> sees none. We prove the end-to-end: the loader does not surface
> observations whose timestamps fail strict re-validation.

From `internal/product/release_awareness_test.go:170`:

> Apply may reject; either way the LOADER must skip future timestamps.

From `internal/product/release_portfolio_snapshot_test.go:129`:

> The seam must discard even valid records returned with a read error.

From `internal/product/release_truth_test.go:122-123`:

> Shape-valid future evidence can exist in historical intake. It must be
> reported as invalid, not disappear into an unobserved/current summary.

From `internal/product/release_truth_test.go:145`:

> Deliberately corrupt persisted bytes; the intake door cannot create this.

### The compact summary and the loop JSON stay backward compatible

From `internal/product/release_awareness_summary.go:3-5`:

> ReleaseAwarenessSummary is the compact evidence-only JSON view consumed by
> operator orientation. The product owner keeps the wire shape and copying rules. Status is one of: unobserved,
> invalid, stale, partial, conflicting, current.

From `internal/product/release_awareness_summary.go:41-43`:

> Summary returns the compact release-evidence view for operator orientation.
> A nil receiver remains nil, so callers can omit absent awareness. Slices are
> copied: changing the returned view cannot mutate the source evidence model.

From `internal/product/release_awareness_summary_test.go:13-16`:

> ReleaseAwareness.Summary adapts an internal ReleaseAwareness into the
> orient-only JSON shape. It must:
>   - return nil for nil input (so orient omits the field)
>   - keep all fields intact in the orient-side projection

From `internal/product/release_awareness_summary_test.go:70-71`:

> nil must produce nil; orient uses this to omit the field for products
> without release observations.

From `internal/product/release_awareness_test.go:203-204`:

> Falsifier 6: SourceObservation intake -> persisted evidence -> product
> loops JSON production path. BuildLoopModel must surface ReleaseAwareness.

From `internal/product/release_awareness_test.go:250-252`:

> Falsifier 7: backward compatibility — a product with NO release
> observations returns Status="unobserved" and the loop JSON omits the
> field (omitempty). Existing product JSON consumers see no diff.

From `internal/product/release_awareness_test.go:271-272`:

> Direct-call product filtering. The counted real-reader proof is
> TestReleaseTruthPortfolioReadsOneFreshSnapshot; no cross-call cache exists.

From `internal/product/release_awareness_test.go:290-292`:

> Helper: the product LoopModel also has to compile with the new field
> and produce valid JSON. We round-trip the model through DecodeLoopModel
> to confirm.

From `internal/product/release_portfolio_snapshot_test.go:41`:

> Count the actual inventory reader, not a canned result.

### Release work drafts are bound to an exact authorization

From `internal/product/release_continuation_test.go:544-546`:

> public is a dangerous mutation class (E5): the pre-evaluated decision
> must carry the standing-grant authority the operator review minted,
> not merely an "allow" outcome the caller asserts.

From `internal/product/release_flow.go:121-122`:

> ProductReleaseWorkDraft is the exact, authorization-bound release action
> handed to WorkEnvelope planning. It carries no external authority itself.

From `internal/product/release_flow.go:542-544`:

> BuildReleaseWorkDraft turns an exact recorded authorization into bounded
> work semantics. It refuses held/rejected reviews and never creates work or
> performs the release.

From `internal/product/release_flow.go:712-713`:

> ObserveProductRelease closes signal -> authorized action -> governed release
> -> returned signal only when every identity and time edge is proven.

From `internal/product/release_flow.go:832-834`:

> releaseObservationWindowMature reads the plan's "Nd before vs Nd after" label.
> The loop is mature when now reaches executedAt plus the after-days. The
> endpoint is mature. An unparseable label fails closed.

## Consequences

The code carries no comment that points here; this record points at the code. A change to the status set, freshness, conflict rules, the summary shape or release drafts updates the section it changes. No excuse comments were found in this part of the slice.
