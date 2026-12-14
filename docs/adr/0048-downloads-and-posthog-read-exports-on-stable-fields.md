# ADR-0048: App Store download and PostHog signals read exported reports and attribute only on stable fields

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/product/asc_acquisition.go`, `internal/product/asc_acquisition_test.go`, `internal/product/asc_funnel_series.go`, `internal/product/asc_funnel_series_evidence.go`, `internal/product/posthog_cli.go`, `internal/product/posthog_signals.go`, `internal/product/posthog_signals_test.go`, ADR-0008

## Context

Three adapters turn exported reports into product signals: App Store download sources, the App Store funnel series and PostHog reports. The code and tests carried, as comments, the reasons for which rows count, which field decides paid, how an app is matched and why an empty window is an error. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from. When the same comment stood in several files, it appears once with every place listed.

### Read the exported report, never fetch

From `internal/product/asc_acquisition.go:11-20`:

> App Store Connect's "App Downloads Detailed" analytics report is the only
> first-party surface that attributes a download to where it came from. It is
> produced by the Analytics Reports API (an ONGOING or ONE_TIME_SNAPSHOT
> request), downloaded as a gzipped TSV, and carries one row per
> date x download type x version x device x source x territory combination.
>
> This adapter reads that already-exported TSV. Like every other adapter in
> this family it never fetches from App Store Connect itself: fetching is the
> report owner's job, and duplicating it here would create a second fetcher
> competing with the existing export path.

From `internal/product/asc_funnel_series.go:32-35`:

> LoadASCFunnelSeriesSignal reads an existing ASC funnel daily-app-series JSONL
> export (already produced upstream; this never fetches ASC data itself) and
> turns a before/after window comparison for one product/app/metric into a
> ProductSignal. It is the funnel-schema sibling of LoadASCSalesSeriesSignal.

### Only first-time downloads are acquisition

From `internal/product/asc_acquisition.go:22-30`:

> ascAcquisitionFirstTimeDownloadType is the only Download Type value that
> represents acquisition. The report also carries "Redownload",
> "Auto-update" and "Manual update" rows, which are retention/maintenance
> events for an install that already happened.
>
> This constant is load-bearing rather than cosmetic: on real report days
> the auto-update rows routinely outnumber the acquisition rows, so an
> adapter that summed Counts without filtering would report update traffic
> as growth and would move whenever a release shipped.

From `internal/product/asc_acquisition_test.go:40-42`:

> Redownloads, auto-updates and manual updates describe installs that already
> happened. If they were summed as acquisition the before window would read
> 169 instead of 19, and every release would look like a growth spike.

### Match by Apple identifier, never by name

From `internal/product/asc_acquisition.go:52-59`:

> ascAcquisitionRow is one parsed report row, reduced to the fields this
> adapter is allowed to reason about.
>
> There is deliberately no AppName field. The report carries one, and matching
> on it would be the easy mistake: display names are localized, change with
> metadata edits, and are not identity. AppleIdentifier is the only identifier
> the report owner treats as stable, so it is the only one representable here
> and the adapter is structurally unable to match on anything else.

From `internal/product/asc_acquisition_test.go:74-76`:

> The fixture's second app has 999 campaign-bearing first-time downloads
> inside the before window. If matching ever fell back to App Name or leaked
> across identifiers, the totals above would move.

### Paid is decided by Campaign, not Source Type

From `internal/product/asc_acquisition.go:33-35`:

> ascAcquisitionPaidShareMetric is the derived ratio metric: paid
> first-time downloads over all first-time downloads, computed within one
> window rather than stored per row.

From `internal/product/asc_acquisition.go:74-86`:

> isPaid reports whether the row is attributable to a paid campaign.
>
> Paid attribution is decided by the Campaign column carrying a value, NOT by
> Source Type. This is the distinction the report's shape forces and it is
> easy to get backwards: Apple Search Ads installs are reported under the same
> "App Store search" source type as organic search installs, and are separated
> from them only by Campaign. An adapter that split paid from organic on
> Source Type would therefore classify every paid install as organic and
> report a paid share of exactly zero no matter how much was spent.
>
> Reading Campaign also degrades in the safe direction: if the report ever
> grows a distinct paid source type, campaign-bearing rows are still counted
> as paid.

From `internal/product/asc_acquisition.go:101-104`:

> Source Type and Campaign are deliberately NOT required. A reduced export
> still parses, but a report without Campaign can only answer total-download
> questions: paid and organic metrics fail closed against it rather than
> reporting everything as organic.

From `internal/product/asc_acquisition.go:127-129`:

> parseASCAcquisitionRows parses the tab-separated report body. It returns the
> rows and whether the export carried a Campaign column, because that fact
> decides which metrics are answerable at all.

From `internal/product/asc_acquisition_test.go:49-51`:

> The paid and organic rows in the fixture share the same Source Type
> ("App Store search") and differ only by Campaign. A split on Source Type
> would return 0 or 19 here; only reading Campaign returns 5.

From `internal/product/asc_acquisition_test.go:61-62`:

> Paid and organic must partition the total exactly; a row counted in
> neither or both would break this without failing the tests above.

From `internal/product/asc_acquisition_test.go:111-112`:

> An export without a Campaign column cannot answer paid/organic questions.
> Reporting everything as organic would be the silent-wrong-answer failure.

From `internal/product/asc_acquisition_test.go:129`:

> The total metric remains answerable from the same reduced export.

### No qualifying rows is an error, never a zero

From `internal/product/asc_acquisition.go:91-93`:

> ascAcquisitionRequiredColumns are the report headers this adapter cannot
> operate without. A report missing any of them is rejected at parse time
> rather than silently contributing zeros.

From `internal/product/asc_acquisition.go:258-271`:

> aggregateASCAcquisitionWindow sums one acquisition metric for exactly one
> App Apple Identifier across one date window.
>
> Four invariants are load-bearing here, each covered by a test that fails if
> it is dropped:
>
>  1. Only rows whose Download Type is a first-time download contribute. Every
>     other row describes an install that already existed.
>  2. Matching is by App Apple Identifier only; the row type carries no name.
>  3. Paid/organic is split on Campaign, never on Source Type.
>  4. A window with no qualifying rows is an error, never a zero. Zero
>     downloads and "this window was not covered by the export" are different
>     facts, and collapsing them would let a truncated report read as a
>     collapse in acquisition.

From `internal/product/asc_acquisition_test.go:97-98`:

> "No qualifying rows" and "zero downloads" are different facts. Collapsing
> them would let a truncated export read as a collapse in acquisition.

From `internal/product/asc_funnel_series.go:156-157`:

> aggregateFunnelWindow requires one observed selected-metric row per inclusive
> calendar day. It never drops unknown days or derives a conversion population.

From `internal/product/asc_funnel_series_evidence.go:15`:

> Nullable values distinguish a published zero from absent or suppressed data.

### The adapters share one command shape

From `internal/product/asc_acquisition.go:39-42`:

> ASCAcquisitionSignalOptions configures LoadASCAcquisitionSignal. It mirrors
> ASCFunnelSeriesSignalOptions field for field on purpose: three adapters in
> this family now read one CLI shape, so a caller who has learned one has
> learned all of them.

From `internal/product/asc_funnel_series.go:12-15`:

> ASCFunnelSeriesSignalOptions configures LoadASCFunnelSeriesSignal. It mirrors
> ASCSalesSeriesSignalOptions deliberately: same explicit before/after window
> shape, same required fields, so the two adapters read as one family from the
> CLI down.

### PostHog carries a real before and after

From `internal/product/posthog_cli.go:12-20`:

> TryPostHogSignal handles `product signal --posthog-report <json>`. It is
> the distribution loop's measurement ingest: a raw PostHog report export becomes
> ProductSignals (with a real before -> after delta) that join the actuator-minted
> distribution hypotheses and close the loop. Mirrors the Google report path.
>
> The command body lives with its organ (matching lanematrix.Run / schedule.Run)
> so cmd/compound stays a thin dispatch layer under its ratcheting size budget.
> usage is passed in rather than owned here because productUsage() covers every
> `compound product ...` verb, not just this one.

From `internal/product/posthog_signals.go:11-18`:

> PostHog is the distribution loop's own measurement source: a distribution post
> is minted as a hypothesis waiting on a PostHog metric (default posthog_signups),
> and this adapter turns a raw PostHog report export into the ProductSignal shape
> the loop already consumes — so the loop closes from a real export, not hand-fed
> YAML. It mirrors the Google report adapters, but where those record a single
> snapshot, PostHog carries a genuine before -> after delta across the two latest
> dates in the report, which is exactly the movement the distribution hypothesis
> is waiting to confirm.

From `internal/product/posthog_signals.go:92-96`:

> posthogBeforeAfter collapses the report rows into a single before -> after
> movement: after is the metric on the latest date, before is the metric on the
> date immediately preceding it. With a single date there is no prior baseline,
> so the signal degrades to a snapshot (before == after) rather than implying a
> movement that was never measured.

From `internal/product/posthog_signals.go:143-144`:

> posthogAggregate sums a date's rows for count metrics and averages them for the
> rate metric, so multiple rows on one date collapse sensibly.

From `internal/product/posthog_signals_test.go:27`:

> The distribution loop watches posthog_signups; the fallback canonical name must land there.

## Consequences

The code carries no comment that points here; this record points at the code. A change to the rows that count as acquisition, the paid rule, app matching or the PostHog before and after updates the section it changes. No excuse comments were found in this part of the slice.
