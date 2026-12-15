# ADR-0054: The product loop view keeps release problems visible without hiding other content, and shows one review card per hypothesis

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/product/loops.go`, `internal/product/loops_review_ready_test.go`, `internal/product/loops_review_ready_measure_test.go`, ADR-0008, ADR-0047

## Context

The product loop view reduces signals, hypotheses, reviews and release observations into one report and its action cards. The code and tests carried, as comments, the reasons for how release custody failures show, where the ads platform lives, and the one-card-per-hypothesis rule. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from. When the same comment stood in several files, it appears once with every place listed.

### Release custody problems never hide unrelated product content

From `internal/product/loops.go:46-49`:

> ReleaseAwareness is the additive evidence-only release-reconciliation
> surface. It distinguishes candidate/submitted/live observations per
> channel+platform with provenance and never auto-claims current-live.
> Absent when no sourceobs release observation has been imported yet.

From `internal/product/loops.go:184-186`:

> Incomplete release custody cannot certify any partial observations,
> but must not hide unrelated product signals, hypotheses, or reviews.
> Replace the whole report with visible, portfolio-wide invalidity.

From `internal/product/loops.go:351-353`:

> Reduce the shared read-only release snapshot. Invalid evidence remains
> visible in the view; an unreadable inventory invalidates release awareness
> for the portfolio without suppressing unrelated product-loop content.

From `internal/product/loops.go:377-379`:

> loopProductMetadata is the recalled name and release contract, loaded in
> one claims pass for the portfolio. Missing claims mean an empty identity;
> unreadable claims are an error, never silently ignored.

From `internal/product/loops.go:409-410`:

> Partition the snapshot once; product reducers never scan the home or the
> other products' evidence. Unattributable malformed evidence remains visible.

### Bridged ads signals keep the platform in the evidence refs

From `internal/product/loops.go:474-476`:

> Bridged ads signals share one metric family (ads_*) across every ad
> platform, so the platform lives in the evidence refs (ads:<platform>:…),
> exactly as the ads bridge writes them.

### One review card per hypothesis

From `internal/product/loops.go:937-954`:

> loopReviewReadyActionCards collapses the (hypothesis, signal)-per-pair
> ReviewReady list into ONE action card per (product, hypothesis). The
> matcher that produces ReviewReady is unchanged — a single hypothesis can
> legitimately match many signals (same metric, different observation),
> but the operator only needs to start one review plan per hypothesis; which
> signal it pairs with is a choice inside that plan, not a reason to mint
> another card. Without this dedupe the hourly director mints N identical
> "Create product review plan" candidates for one starved product and crowds
> every other product-loop candidate out of the 5-proposal budget.
>
> Deterministic representative signal rule: we group ready by HypothesisID,
> then within each group sort by SignalID ascending and take the FIRST.
> Signal IDs are stable identifiers assigned when the signal lands, so the
> smallest one is a reproducible pick regardless of input order. The
> representative signal is the one passed to the runnable review-plan
> command; the matched-signal count and the full sorted list are surfaced
> in RequiredInputs so the operator can see the fan-out without being
> buried by N copies of the same card.

From `internal/product/loops_review_ready_measure_test.go:10-16`:

> TestLoopReviewReadyActionCardsMeasureLiveShape captures the before/after
> candidate counts on a fixture sized like the live regression
> (hypothesis matching 50 signals of the same metric, plus the second
> hypothesis with 30 signals, and a third single-signal case as control).
> The output is JSON written to the path the executor passes in
> WORK_533BB16C1426_MEASURE_OUT so the report can quote identical before/after
> numbers without re-deriving them.

From `internal/product/loops_review_ready_measure_test.go:23`:

> mirrors the live "50 signals matched one hypothesis" shape

From `internal/product/loops_review_ready_test.go:9-13`:

> W5 J9-R3G fan-out regression: a hypothesis that matches N signals must yield
> exactly ONE "Create product review plan" action card — today the loop emits
> one per (hypothesis, signal) pair, which flood the director's proposal
> budget with identical-titled cards. These tests pin the contract directly
> against loopReviewReadyActionCards so the dedupe cannot regress unnoticed.

From `internal/product/loops_review_ready_test.go:58`:

> smallest signal id == first

From `internal/product/loops_review_ready_test.go:129-131`:

> The new contract collapses the id to (product, hypothesis); even with
> one signal the id is the same shape — that's intentional and proves the
> dedupe does not change for the single-signal corner case.

## Consequences

The code carries no comment that points here; this record points at the code. A change to release awareness or the review cards updates the section it changes. No excuse comments were found in this part of the slice.
