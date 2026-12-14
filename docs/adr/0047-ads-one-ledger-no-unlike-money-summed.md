# ADR-0047: Paid ads come from the platforms' own exports into one ledger, and unlike money is never summed

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/product/ads.go`, `internal/product/ads_cli.go`, `internal/product/ads_projection.go`, `internal/product/ads_signal.go`, `internal/product/ads_test.go`, `internal/product/ads_audit_20260916_test.go`, `internal/product/ads_completeness_20260919_test.go`, `internal/product/ads_projection_active_test.go`, ADR-0008

## Context

The ads panel, the loop bridge and the sources page read paid campaign results that the operator exports from each ad platform. The code and tests carried, as comments, the reasons for the single ledger, the row identity, the currency rules, the revenue coverage rule and the active or quiet status. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from. When the same comment stood in several files, it appears once with every place listed.

### One ledger from the platforms' own exports, and no fetcher

From `internal/product/ads.go:19-29`:

> Paid acquisition ("ads") is one more rented edge: Compound never talks to an
> ad platform. Each platform's own campaign report export (CSV/TSV) is
> normalized into ONE ledger of daily campaign rows, and every reader — the
> console's ads panel, the loop bridge, the sources page — projects from that
> ledger. The export is the operator's evidence; the ledger keeps every
> observation (a re-import appends a newer version of a row, never rewrites
> one) and the projection folds to the latest observation per row identity.
>
> This mirrors the ASC / Search Console / GA4 / AdSense adapters in this
> package on purpose: one CLI shape (`--platform`, `--product`, a report
> file), fail-closed parsing, and no fetcher.

From `internal/product/ads.go:52-54`:

> AdPlatform is one entry of the platform registry. The registry is the
> "all platforms" the panel renders: a platform with no rows is shown as
> not connected, with the exact import command, rather than being absent.

From `internal/product/ads.go:204-207`:

> Every registry platform (except the catch-all) is a signal provider: the
> bridge emits ads_<metric> ProductSignals with Source.Kind = platform, and a
> hand-written SignalExportDocument with that source kind normalizes the same
> way. Registering from the registry keeps the two tables from drifting.

From `internal/product/ads.go:282-283`:

> AdsImport is the receipt of one report import. It is recorded even when
> every row was already known: that the operator re-imported is evidence too.

From `internal/product/ads.go:324-326`:

> ImportAdsReport reads one exported campaign report and appends its rows to
> the ads ledger. It never fetches, never rewrites a ledger line, and refuses
> a report it cannot parse rather than importing zeros.

From `internal/product/ads.go:355-357`:

> The receipt id must be unique per import event, not per report: the same
> file re-imported twice within one second is two receipts, and the console
> keys its import trail by this id.

From `internal/product/ads_cli.go:14-22`:

> RunAdsCLI is the `compound product ads ...` verb family. It lives here
> rather than in cmd/compound because that package sits on its file-count
> ratchet; cmd/compound only dispatches. Returns the process exit code and
> writes to the supplied streams so it is testable without os.Exit.
>
> compound product ads [--json] [--window 7d|30d|90d] [--product <id>] [--platform <id>] [--as-of YYYY-MM-DD]
> compound product ads import --platform <id> --product <id> --report <export.csv> [--account <label>] [--currency <code>] [--json]
> compound product ads signal --platform <id> --product <id> --before <range> --after <range> [--metric spend,conversions,cpa] [--change-event <text>] [--account <label>]
> compound product ads platforms [--json]

From `internal/product/ads_projection.go:10-12`:

> The ads projection is the read model behind the console's ads panel and
> the `compound product ads --json` verb. It is a fold over the ads ledger:
> no ledger write, no fetch, every number traceable to imported rows.

From `internal/product/ads_projection.go:305`:

> Platforms: the whole registry, so "not connected" is a rendered state.

From `internal/product/ads_signal.go:8-12`:

> The ads → loop bridge. Ad rows are acquisition evidence, and the product
> loop only moves on ProductSignals (signal → hypothesis → review). This
> turns two windows of imported rows into before/after signals through the
> SAME ApplySignal door every other adapter uses, so an ads window can be
> reviewed against a hypothesis like any App Store or Search Console change.

From `internal/product/ads_signal.go:14-15`:

> adsSignalMetrics lists the bridgeable aggregates. The ledger stays the
> source; a signal is a reviewed reading of it, never a second store.

From `internal/product/ads_signal.go:28-31`:

> BuildAdsSignals compares two date windows of the ads ledger for one
> platform × product and returns one SignalDocument per requested metric.
> The source ref names the ledger, the windows, and the metric, so the
> signal is reproducible from the rows it summarises.

### Report dialects are matched by header, date and number rules

From `internal/product/ads.go:62-66`:

> adColumnAliases lists the report headers each platform is known to emit
> for a canonical column. Matching is case-insensitive and ignores a
> trailing parenthesised qualifier such as "(USD)". The canonical names
> (date, campaign_id, spend, ...) are accepted for every platform, so any
> export can be hand-mapped without teaching the adapter a new dialect.

From `internal/product/ads.go:689-690`:

> adsRequiredColumns names what a report cannot be imported without. A
> report missing any of them is refused rather than contributing zeros.

From `internal/product/ads.go:787-789`:

> findAdsHeader scans the first lines for the row that names the required
> columns. Google Ads exports carry two title lines before the header, so the
> header is searched for rather than assumed to be line one.

From `internal/product/ads.go:873-876`:

> normalizeAdHeader lower-cases and collapses a header cell, returning the
> full normalized text, the text before any parenthesised qualifier, and the
> qualifier itself ("amount spent (usd)" → "amount spent (usd)", "amount
> spent", "usd").

From `internal/product/ads.go:917-920`:

> parseAdDate normalizes the many date spellings ad exports use to
> YYYY-MM-DD. Slash dates are read as US month/day (every listed platform's
> export defaults to that); dotted dates are read as day.month. A cell that
> is not a date (a "Total" line) reports !ok and the caller skips the row.

From `internal/product/ads.go:937-938`:

> parseAdNumber reads a report number that may carry a currency symbol,
> thousands separators, a percent sign, or a locale decimal comma.

From `internal/product/ads.go:966`:

> "1,234" / "1,234,567" are thousands groups; "12,5" is a decimal comma.

### Row identity includes currency, and the ledger upgrades in place

From `internal/product/ads.go:246-254`:

> AdRow is one campaign × day observation, as reported by the platform.
> Identity is (platform, product, account, campaign_id, date, currency);
> several report rows that share that identity (an export split by device or
> country) are summed at import so the ledger row is the campaign's day.
>
> Summing loses which contributions carried what, so the row also keeps the
> counts: a row folded from two contributions where only one reported revenue
> is NOT revenue-complete, and only the counts can still say so once the
> numbers are summed (review 2026-09-19).

From `internal/product/ads.go:271-274`:

> Contributions is how many report rows were summed into this row, and
> RevenueContributions how many of those reported revenue. Additive and
> omitempty: a row written before the counts existed reads as one
> contribution, so an older ledger keeps its current meaning.

From `internal/product/ads.go:310-311`:

> Account labels the ad account when one product runs on several
> accounts of the same platform; it is part of row identity.

From `internal/product/ads.go:372-381`:

> Row identity INCLUDES currency. Two distinct currencies for the
> same (platform, product, account, campaign, date) are NOT
> collapsed into one row — folding them numerically and labelling
> the row with the first-seen currency made a 100 USD + 100 EUR
> spend total look like a single 200 USD figure (audit
> 2026-09-16 finding 3). An empty currency falls back to a
> shared sentinel so two un-currency-tagged rows still fold
> (preserving the existing split-rows contract), but a
> currency-tagged row NEVER folds with an un-currency-tagged
> row — the distinction is the data.

From `internal/product/ads.go:455-458`:

> Look the previous observation up by its natural identity, not by
> the stored id: a ledger written before the currency joined the
> identity holds the same observation under an older id, and
> keying on the id would file the re-import as a second live row.

From `internal/product/ads.go:515-517`:

> The contribution counts are compared through the same fallback the
> readers use, so an older row without them still reads as unchanged
> against a re-import of the same single-contribution observation.

From `internal/product/ads.go:532-536`:

> adRowIdentity is the observation a row records: the same tuple the row id
> hashes. Readers fold on it rather than on the stored id, so a ledger
> written before the currency became part of the identity upgrades in place
> — a re-import supersedes the old-id generation instead of standing beside
> it and doubling the spend (review 2026-09-19).

From `internal/product/ads.go:541-544`:

> adRowContributions reports how many report rows were summed into this row
> and how many of them carried revenue. A row stored before the counts
> existed reads as a single contribution whose revenue completeness is its
> HasRevenue flag — exactly the meaning it had then.

From `internal/product/ads.go:612-616`:

> latestAdRowsByIdentity folds history to the newest observation per row
> identity. Append order is the tie-break, so a later import always wins.
> Keying on the identity rather than the stored id is what makes the ledger
> upgradeable: two generations of the same observation, written under
> different id schemes, collapse to the newer one instead of both counting.

From `internal/product/ads_audit_20260916_test.go:12-23`:

> Audit 2026-09-16, finding 3 (ads panel): currency disagreement was collapsed
> into one row. The auditor's reading of the committed source was that
> ImportAdsReport groups by (platform, product, account, campaign, date)
> and sums later rows without checking their currency. The audit asks for
> a regression that fails when two distinct currencies contribute to the
> same identity, before the fix is applied.
>
> TestAdsImportRefusesCurrencyCollapseInsideOneRow is the red falsifier: a
> campaign on the same day reported in two currencies MUST land as two
> distinct rows. A single combined row labelled with the first-seen
> currency and a numerically-summed Spend is the failure mode the audit
> named.

From `internal/product/ads_completeness_20260919_test.go:165-168`:

> TestAdsLedgerUpgradeLeavesOneActiveGeneration is case 3: the reader folded
> history by the stored row id, and the currency-qualified id is newer than
> some ledgers. Re-importing an observation already stored under the old id
> must supersede it, not leave both generations active and double the spend.

From `internal/product/ads_completeness_20260919_test.go:174`:

> The pre-currency identity: (platform, product, account, campaign, date).

From `internal/product/ads_completeness_20260919_test.go:225-226`:

> A changed re-import still versions the observation: one active
> generation, and it is the newer one.

### Unlike or unnamed money is never one total

From `internal/product/ads.go:42-43`:

> adsCurrencyMixed marks totals that would otherwise sum unlike
> currencies. Summing them would be a number that is not evidence.

From `internal/product/ads.go:45-48`:

> adsCurrencyUnknown is the bucket for spend whose report never named a
> currency. It is not an ISO code and cannot collide with one. Without
> an explicit bucket, unnamed spend silently borrowed whichever code the
> other rows in the window carried (review 2026-09-19).

From `internal/product/ads.go:474-475`:

> Part of the money named a currency and part named none, so the
> receipt cannot claim the named one for the whole report.

From `internal/product/ads_audit_20260916_test.go:54-55`:

> The projection's MixedCurrency flag must be set: SpendByCurrency
> will not collapse two currencies into one sum.

From `internal/product/ads_cli.go:111-113`:

> A withheld ratio must read as "—", never as "0.00": a rendered zero is
> a number the reducer refused to state. The "defined" tests mirror the
> reducer's own guards rather than restating them.

From `internal/product/ads_completeness_20260919_test.go:26-31`:

> TestAdsTotalsRefuseToLabelUnknownCurrencySpend is case 1: spend was summed
> for every row but only a non-empty currency entered the currency set, so
> 100 USD next to 900 with no currency read as "1000 USD" — 900 of it
> borrowed a code it was never given. The unknown spend must be its own
> bucket, the total must not carry the known code, and ROAS must not be
> reported as if the window were one currency.

From `internal/product/ads_completeness_20260919_test.go:82-83`:

> The whole spend is still reported — the rows are real, only the label
> is missing.

From `internal/product/ads_completeness_20260919_test.go:266-271`:

> TestAdsMoneyRatiosNeedOneResolvedCurrency is the follow-up to the currency
> partition: CPM, CPC and CPA divide spend by a count, so they inherit
> whatever the spend total is. When the window is not one resolved currency
> the numerator is not a currency's number, and neither is the quotient —
> the same reason ROAS is already withheld. CTR has no money in it and must
> survive, which is what keeps this from becoming over-withholding.

From `internal/product/ads_completeness_20260919_test.go:306-309`:

> Not "mixed" — nothing disagrees — but still unresolved: two
> un-currency-tagged reports can be two different currencies and
> the ledger cannot tell. This is the half of the condition a
> MixedCurrency-only guard would miss.

From `internal/product/ads_completeness_20260919_test.go:337-341`:

> The campaign view groups by (platform, product, account, campaign) and
> NOT by currency, so one campaign reported in two currencies on two days
> is one grouped view over unlike money. It reduces through the same
> adsTotals, so the guard reaches it — this proves that rather than
> assuming it.

From `internal/product/ads_completeness_20260919_test.go:357-358`:

> The text CLI must not print a withheld ratio as "0.00"; it already has
> a dash for undefined, and an unresolved currency is undefined.

From `internal/product/ads_projection.go:67-84`:

> AdsTotals is the one aggregate grammar reused at every level. Ratios are
> 0 when their denominator is 0; readers test the denominator, never the
> ratio, before rendering. Currency is the single currency of the rows,
> "MIXED" when they disagree (spend is then NOT a meaningful sum and
> SpendByCurrency is the honest figure), or "" when no row carried one.
> Spend that named NO currency next to spend that named one also reads as
> "MIXED": borrowing the named code for the unnamed part would relabel money
> nobody labelled, so the unnamed part gets its own SpendByCurrency bucket
> and a gap instead (review 2026-09-19).
>
> RevenueCoverage is the fraction of rows in the window that actually
> reported a revenue value (0 when none did, 1 when every row did). A row
> folded from several report rows counts the fraction of those that carried
> revenue, so a partially-covered group cannot read as complete. The
> HasRevenue flag is kept for backwards compatibility; a partial
> coverage MUST NOT be reported as a complete ROAS — RevenueCoverage
> below 1 means ROAS is "matched-population revenue over total spend",
> not "platform total revenue over total spend" (audit 2026-09-16).

From `internal/product/ads_projection.go:106-109`:

> SpendUnknownCurrency is how much of Spend came from rows whose report
> never named a currency, and RowsUnknownCurrency how many such rows
> there were. Additive and omitempty; they are what makes the
> unresolved part of a total visible instead of silently absorbed.

From `internal/product/ads_projection.go:528-532`:

> Cross-cutting gaps. A window can be un-summable for two different
> reasons, and they need two different remedies: more than one named
> currency, or money that named none at all. Naming only the first
> would send the operator looking for a second currency that is not
> there (review 2026-09-19).

From `internal/product/ads_projection.go:590-591`:

> Money whose report never named a currency. It is real spend,
> so it stays in the total, but it cannot join a named bucket.

From `internal/product/ads_projection.go:601-602`:

> Nothing named a currency: the total stays unlabelled rather than
> borrowing a code it was never given.

From `internal/product/ads_projection.go:609-611`:

> Either several named currencies, or a named currency standing
> next to money that named none. Both mean Spend is not one
> currency's number, so it is not labelled with one.

From `internal/product/ads_projection.go:619-622`:

> CTR is clicks over impressions — no money in it, so it survives any
> currency state. CPM, CPC and CPA divide Spend, so each of them is a
> currency figure only when Spend is one, and they are withheld exactly
> the way ROAS is when it is not (review 2026-09-19 follow-up).

From `internal/product/ads_projection.go:642-647`:

> adsSpendIsOneCurrency reports whether Spend is a single resolved currency's
> number. Every money-derived ratio inherits the spend total, so none of them
> is a currency figure unless this holds: no disagreement between named
> currencies, AND no money whose report named no currency at all — two
> un-tagged reports can be two different currencies and the ledger has no way
> to tell. One predicate for all four ratios, so they cannot drift apart.

From `internal/product/ads_projection.go:665-666`:

> adsDaily returns one point per day of the window. Counts are zero-filled;
> monetary values are nullable unless the window has one known currency.

From `internal/product/ads_projection.go:683-684`:

> A trend needs one resolved currency across the entire window, even
> when different currencies appeared on different days. Counts survive.

From `internal/product/ads_signal.go:169-171`:

> adsMetricValue reads one aggregate; ok is false when the metric is
> undefined on these rows (a ratio with a zero denominator, revenue with no
> revenue column) so the caller can refuse to record a fabricated zero.

From `internal/product/ads_signal.go:187-189`:

> The money ratios are defined only where the reducer computed
> them; reading 0 back out as a value would bridge a number the
> projection deliberately withheld.

### Revenue coverage counts contributions, and ROAS needs all of it

From `internal/product/ads.go:666-667`:

> HasRevenue is per row: a report can carry a conversion-value column
> whose cells are empty, and an empty cell is "not reported", not 0.

From `internal/product/ads.go:676-677`:

> hasRevenueColumn: the header exists. hasRevenue: at least one row
> carried a value. Only the latter makes ROAS defined.

From `internal/product/ads_audit_20260916_test.go:70-78`:

> Audit 2026-09-16, finding 3 (ads panel): revenue completeness was
> represented by an "any revenue exists" flag, so a window with one row
> reporting revenue and many rows with empty revenue cells looked as
> observed-and-complete as a window where every row reported revenue.
>
> TestAdsImportRevenueCoverageCannotPretendToBeComplete is the red
> falsifier: the projection must tell the consumer what fraction of the
> contributing rows actually reported revenue, not collapse the
> distinction into a boolean.

From `internal/product/ads_audit_20260916_test.go:109`:

> 3 of 3 days reporting revenue IS the complete case: ROAS defined.

From `internal/product/ads_audit_20260916_test.go:138-141`:

> TestAdsImportRevenueCoverageJSONShape pins the projection JSON contract:
> a consumer reading projection JSON must see a RevenueCoverage field that
> tells it how complete the revenue evidence is, in addition to the boolean
> HasRevenue kept for backwards compatibility.

From `internal/product/ads_completeness_20260919_test.go:89-94`:

> TestAdsRevenueCoverageCountsContributionsNotGroupedRows is case 2: the
> importer merges same campaign/day/currency contributions and set
> HasRevenue when ANY of them reported revenue, so a row built from
> "spend 100 rev 200" plus "spend 900 rev unknown" read as fully
> revenue-covered. Coverage must be computed from the contributions the
> stored row folded, not from the folded row.

From `internal/product/ads_completeness_20260919_test.go:120`:

> The counts have to survive the ledger, not just the in-memory row.

From `internal/product/ads_completeness_20260919_test.go:141-142`:

> Teeth in the other direction: when every contribution reports
> revenue the window is complete and ROAS is defined again.

From `internal/product/ads_projection.go:92-96`:

> RevenueCoverage: revenue-reporting contributions / contributions in
> the window, expressed per row so a row counts at most 1.
> 0 when no rows reported revenue; 1 when every contribution did; a
> fractional value is partial coverage and the projection must NOT
> render ROAS as a "complete" ratio in that case.

From `internal/product/ads_projection.go:576-579`:

> Coverage is per contribution, not per stored row: a row folded
> from "spend 100 revenue 200" and "spend 900 revenue unknown" is
> half covered, and counting it as one covered row would make an
> unmeasured 900 of spend read as revenue-complete.

From `internal/product/ads_projection.go:652-660`:

> adsROASIsComplete is the whole condition for reporting ROAS as the
> platform-total ratio: EVERY contribution in the window reported revenue AND
> the spend it divides is one resolved currency. Partial coverage means we
> have matched-population revenue over total spend, which is NOT the same
> number; an unresolved currency means the divisor is not a currency figure,
> so the quotient is not the ratio it looks like. Either way ROAS stays 0 and
> the consumer reads RevenueCoverage and the currency buckets instead (audit
> 2026-09-16 finding 3; review 2026-09-19). Renderers ask this rather than
> re-deriving it, so "defined" has one owner.

From `internal/product/ads_test.go:152-154`:

> TestAdsImportEmptyRevenueColumnDoesNotClaimRevenue would FAIL if a
> conversion-value header with empty cells made ROAS read as 0.00× instead of
> undefined — the exact shape Apple Search Ads exports produce.

From `internal/product/ads_test.go:187-189`:

> 1 of 3 rows in the window reports revenue: coverage is partial,
> so ROAS is gated to 0 (audit 2026-09-16 finding 3). The
> consumer reads RevenueCoverage and HasRevenue together.

### A campaign that shows ads without taps is still running

From `internal/product/ads.go:39-40`:

> adsDefaultStaleAfter: ad platforms report daily, so a platform whose
> newest row is older than this reads as stale rather than connected.

From `internal/product/ads_projection.go:171-173`:

> Status is "active" when a row on or after the active cutoff has spend
> or impressions above zero, else "quiet": rows of zeros mean the
> report is current but the campaign is not running.

From `internal/product/ads_projection.go:177-179`:

> LastActiveDate is the newest day any row had spend or impressions
> above zero; empty when none ever did. A quiet campaign has had no
> spend and no impressions since this day.

From `internal/product/ads_projection.go:187-189`:

> adRowRan reports whether the campaign ran on the row's day: it spent
> money or its ads were shown. A pay-per-tap campaign can show ads that
> nobody taps, so impressions alone count.

From `internal/product/ads_projection.go:319-320`:

> Each campaign maps to the newest day it ran ("" when it never
> did), so a campaign reporting only zeros is counted but not active.

From `internal/product/ads_projection_active_test.go:8-11`:

> A campaign whose rows keep arriving with zero spend and zero impressions is
> not running: it is quiet, and the projection says since when. Impressions
> without spend still count as running, because a pay-per-tap campaign can
> show ads that nobody taps.

From `internal/product/ads_projection_active_test.go:20`:

> Stopped on 09-04: rows still arrive, every number zero.

From `internal/product/ads_projection_active_test.go:26`:

> Shown but never tapped: no spend, still running.

From `internal/product/ads_test.go:292-293`:

> A week later nothing new was imported: both platforms read stale, the
> window is quiet, and every campaign is quiet.

### How the ads tests are built

From `internal/product/ads_completeness_20260919_test.go:12-15`:

> Review 2026-09-19 (ads): aggregation still lost completeness in three
> places after the 2026-09-16 currency partition landed. Each test below is
> the falsifier for one of them; each would pass on a reducer that invents
> a number where the evidence is missing.

From `internal/product/ads_completeness_20260919_test.go:246-247`:

> adsRatioWindow imports one report into a fresh home and projects the days
> it covers, so each ratio case below is one CSV and one assertion block.

From `internal/product/ads_test.go:46-50`:

> TestAdsImportParsesEveryPlatformDialect would FAIL if any platform's real
> export headers stopped matching, if Google's title lines or Total row
> leaked into rows, if "(USD)" stopped supplying a currency, if US slash dates
> or Turkish "1.250,40" numbers were misread, or if taps/results/installs
> stopped mapping onto clicks/conversions.

From `internal/product/ads_test.go:113-115`:

> TestAdsImportIsIdempotentAndVersionsChangedRows would FAIL if a re-import
> duplicated ledger lines, if a changed value were silently ignored, or if the
> projection read the older observation instead of the newest.

From `internal/product/ads_test.go:221-224`:

> TestAdsProjectionWindowsStatusesAndGaps would FAIL if the window cut the
> wrong days, if a platform with no rows disappeared instead of reading
> not_connected, if stale/connected flipped at the wrong age, if unlike
> currencies were summed, or if the filter leaked other products' rows.

From `internal/product/ads_test.go:305`:

> Product filter: only that product's rows, but still the whole registry.

From `internal/product/ads_test.go:322-324`:

> TestAdsSignalBridgeAppliesThroughProductSignalDoor would FAIL if the bridge
> bypassed ApplySignal, fabricated a metric whose denominator is zero, lost
> the platform in the evidence refs, or produced unstable signal ids.

From `internal/product/ads_test.go:371`:

> Replay is idempotent through the same door.

From `internal/product/ads_test.go:391-392`:

> TestRunAdsCLIImportProjectionAndPlatforms drives the verb family the way
> cmd/compound does, proving the JSON doors the console reads.

## Consequences

The code carries no comment that points here; this record points at the code. A change to row identity, the currency rules, revenue coverage or campaign status updates the section it changes. No excuse comments were found in this part of the slice.
