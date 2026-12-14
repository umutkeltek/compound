# ADR-0050: Store reports are a data catalog with coverage that never calls a not-final day missing, and exactness checks in the store's own arithmetic

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/product/store_reports.go`, `internal/product/store_reports_catalog.go`, `internal/product/store_reports_checks.go`, `internal/product/store_reports_identity.go`, `internal/product/store_reports_scan.go`, `internal/product/store_reports_test.go`, `internal/product/store_reports_catalog_test.go`, ADR-0008

## Context

`compound product reports` says, per product and store report, what is captured, missing or not final yet, and whether the store's sources agree. The code and tests carried, as comments, the reasons for the catalog format, the coverage states, the four exactness checks and the app identity rules. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from. When the same comment stood in several files, it appears once with every place listed.

### The report catalog is data, and a broken overlay never breaks the reader

From `internal/product/store_reports_catalog.go:23-24`:

> StoreReportCatalogOverlayPath is the operator's optional catalog overlay,
> relative to the Compound home. It merges by report id.

From `internal/product/store_reports_catalog.go:27-31`:

> The store report catalog is data, not code: one row per report a store
> publishes, with where its capture lands and what it can feed. Files load in
> name order.
>
> go:embed store_reports/*.yaml

From `internal/product/store_reports_catalog.go:34`:

> Allowed values. A second store adds a provider value and rows, not code.

From `internal/product/store_reports_catalog.go:52-57`:

> StoreReportSeriesCapture is a JSONL series a collector keeps: one row per
> app and day. DayScope "account" means one row on any app answers the day
> for every app (the store reports all apps at once, and an app with no
> activity has no row); "app" means each app's own rows answer only its days.
> Cells, when set, name row fields whose metric_evidence must say "observed"
> for the row to count.

From `internal/product/store_reports_catalog.go:67-69`:

> StoreReportFilesCapture finds raw report files by glob; PeriodPattern has
> one group that captures the period (YYYY-MM-DD for days, YYYY-MM for
> months and Apple fiscal months) from the file name.

From `internal/product/store_reports_catalog.go:75-76`:

> StoreReportCapture is how a report is found on disk. Neither set means the
> report is not captured (written `capture: none` in the catalog).

From `internal/product/store_reports_catalog.go:162-164`:

> storeReportOverlayRow is an overlay row: every field optional, so an
> overlay can change one field of an embedded row. Capture and feeds replace
> the embedded value when set.

From `internal/product/store_reports_catalog.go:254-256`:

> loadStoreReportCatalog is the embedded catalog with the home's overlay
> merged in. A missing overlay is normal. A broken overlay never breaks the
> reader: the embedded catalog is served and the error is reported.

From `internal/product/store_reports_catalog.go:345-346`:

> withOverlay merges overlay rows by id and validates the result. A known id
> overrides the fields the overlay sets; a new id adds a report.

From `internal/product/store_reports_catalog.go:499-500`:

> validateStoreReportPath accepts a slash path relative to the Compound home
> that stays inside it.

From `internal/product/store_reports_catalog_test.go:10-11`:

> The shipped catalog loads, and every report family the store publishes is
> listed, including the ones nobody captures yet, so "not captured" shows.

From `internal/product/store_reports_catalog_test.go:137-138`:

> An overlay adds a second store's report and changes one field of a shipped
> row; a broken overlay serves the shipped catalog and says why.

### Coverage: a day not final yet is never missing

From `internal/product/store_reports.go:87-89`:

> BuildStoreReports reads the store report captures and, with Check, the raw
> report files, and says per product and report what is present, missing or
> not final yet, and whether the sources agree. It reads only.

From `internal/product/store_reports.go:196-198`:

> appReportCounts is growth's per-app store report summary, from the fast
> path only: coverage from file names and the two series, and the days_final
> check; the raw checks are not run inside growth.

From `internal/product/store_reports.go:220-221`:

> identitySection lists every app id the captures hold with the product it
> belongs to, and products that look like store apps but have no app id.

From `internal/product/store_reports_catalog.go:44-46`:

> StoreReportPublished says when the store publishes a period, in plain words
> and as a number. A day (or period end) is final once more than LagDays have
> passed after it.

From `internal/product/store_reports_scan.go:25-26`:

> storeReportDayGrace is how many days a daily report may lag behind its
> newest due day before it reads as stale rather than late.

From `internal/product/store_reports_scan.go:29-31`:

> StoreReportCoverage is one report's coverage for one product (or for the
> whole account). Day fields hold YYYY-MM-DD for daily reports and the period
> label (YYYY-MM) for monthly and Apple fiscal month reports.

From `internal/product/store_reports_scan.go:35-36`:

> Scope is account (one answer covers every app), app (each app's own
> rows) or none (not captured).

From `internal/product/store_reports_scan.go:40-41`:

> AppNewestDay is the product's own newest row in an account-wide
> report; an app with no activity on a day has no row.

From `internal/product/store_reports_scan.go:45-46`:

> NotFinalDays are days still inside the publishing lag, or older days
> the source itself flags as not final; never counted missing.

From `internal/product/store_reports_scan.go:195-196`:

> markAnswered records the store's answer for a period; a real report wins
> over a no-sales answer (the store can publish a day it first called empty).

From `internal/product/store_reports_scan.go:216-218`:

> readStoreSeries reads a JSONL series generically: the app and day fields
> the catalog names, the row's final flag, and which cells' metric_evidence
> says observed. A missing file is an empty series; bad lines are skipped.

From `internal/product/store_reports_scan.go:348-349`:

> coverage is one report's coverage over appIDs (or the whole account when
> account is true) across the window of days ending on as-of.

From `internal/product/store_reports_test.go:238-240`:

> A day inside the publishing lag is not final, never missing; an older day
> nobody captured is a gap; a no-sales day is answered; a report nobody
> captures says so; a product with no app id does not apply.

From `internal/product/store_reports_test.go:272-273`:

> Reports whose capture holds nothing here are not "unused"; a captured
> report that feeds nothing is.

From `internal/product/store_reports_test.go:284`:

> A captured report no reader uses is listed, from the operator's overlay.

From `internal/product/store_reports_test.go:342-343`:

> Growth carries the fast-path report summary per app and never runs the raw
> checks.

### Exactness checks use the store's own arithmetic

From `internal/product/store_reports_checks.go:26-27`:

> The four exactness checks, in order. Each compares one store source with
> another using its own arithmetic, independent of how a collector did it.

From `internal/product/store_reports_checks.go:30`:

> The catalog rows the checks read. The raw formats are App Store Connect's.

From `internal/product/store_reports_checks.go:37-38`:

> storeCheckCarryDays is how many last days of an Apple fiscal month may land
> in the next month's Finance report.

From `internal/product/store_reports_checks.go:41`:

> Download agreement tolerance per 7-day block: the larger of these.

From `internal/product/store_reports_checks.go:92-94`:

> checkDaysFinal is the fast check: every day older than the Sales report's
> lag, from its first day on, is answered (a report or "no sales"), and a day
> with a report has rows in the series.

From `internal/product/store_reports_checks.go:153`:

> proceeds per unit as Apple prints it

From `internal/product/store_reports_checks.go:166-168`:

> loadRawSales reads the newest raw TSV per day for the Sales report's file
> capture. SKU and parent maps cover every day read, because an in-app sale's
> parent app may have no row of its own that day.

From `internal/product/store_reports_checks.go:265-266`:

> app is the app a raw row belongs to: an in-app row's parent through the
> report's own Parent Identifier, else the row's Apple Identifier.

From `internal/product/store_reports_checks.go:276-277`:

> money is a row's signed proceeds: Apple prints proceeds per unit, and a
> refund row has negative units.

From `internal/product/store_reports_checks.go:343-344`:

> checkSeriesEqualsRaw compares, per app and day in the window, every unit
> kind and proceeds per currency in the series with sums of the raw rows.

From `internal/product/store_reports_checks.go:562-563`:

> paidSums sums raw paid rows (nonzero proceeds) per app|currency over days
> from..to, and per day.

From `internal/product/store_reports_checks.go:592-595`:

> checkSalesEqualsFinance compares, per app, currency and Apple fiscal month,
> the daily Sales sums with the Finance report. The only difference allowed is
> a carry-over: sales in a month's last days that land in the next month's
> Finance report.

From `internal/product/store_reports_checks.go:640`:

> Candidate carry-outs: subsets of this month's last days.

From `internal/product/store_reports_checks.go:648-649`:

> Candidate carry-ins: what the previous month carried out, or,
> when that month was not checked, subsets of its last days.

From `internal/product/store_reports_checks.go:662-663`:

> The fewest days explain it best; between equal sets, the later
> days (the last days of a month are the ones that carry over).

From `internal/product/store_reports_checks.go:714-715`:

> storeDaySubsets lists every subset of days (at most storeCheckCarryDays)
> with its summed units and money, the empty subset first.

From `internal/product/store_reports_checks.go:761-764`:

> checkDownloadsAgree compares, per app and 7-day block of final days, the
> analytics first-time downloads with the Sales report's first downloads, on
> the days analytics observed. Analytics adds noise, so a small difference is
> allowed: the larger of 3 and 10%.

From `internal/product/store_reports_checks.go:845-846`:

> runStoreReportChecks runs the fast check, and the three raw checks when
> full is set; otherwise those report not_run.

From `internal/product/store_reports_checks.go:879-880`:

> sortStoreChecks orders results: failures first, then by check, app and
> period, so the same input gives the same bytes.

From `internal/product/store_reports_checks.go:909-911`:

> countStoreChecks counts, per check, one result for one product: failed if
> any of its results failed, ok if any passed, else not run. Account-wide
> results (no app id) count for every product.

From `internal/product/store_reports_scan.go:300-301`:

> appleFiscalWeeks is the length in weeks of each period of an Apple fiscal
> year; the last period also takes a 53rd week when the year has one.

From `internal/product/store_reports_scan.go:304-305`:

> appleFiscalYearStart is the first day of Apple fiscal year fy: the Sunday
> after the last Saturday of September of the year before.

From `internal/product/store_reports_scan.go:314-315`:

> appleFiscalPeriod returns the days of an Apple fiscal period labelled
> YYYY-PP (fiscal year, period 01..12), as the Finance report uses them.

### Which product a store app id belongs to

From `internal/product/store_reports_identity.go:15-17`:

> StoreAppsMapRel is the operator's private one-to-one map from store app id
> to product, relative to the Compound home. It is read when present and
> never written.

From `internal/product/store_reports_identity.go:20`:

> Identity sources, strongest first.

From `internal/product/store_reports_identity.go:36-40`:

> storeAppIdentity collects every claim that ties a store app id to a product
> group: the release identity on the product contract, the private map, a
> ledger row citing "asc:app:<id>", and an all-digit registry identifier.
> resolve may add a group (a ledger product id is a product); lookup never
> does (the private map may name a product nobody registered).

From `internal/product/store_reports_identity.go:88-89`:

> storeAppGroups maps each app id to the set of known groups that claim it.
> Readers use an id only when the set has exactly one group.

From `internal/product/store_reports_identity.go:120-123`:

> loadStoreAppsMap reads the private app map. It accepts {"apps": [...]} or a
> bare list; each entry names the app id as asc_app_id, app_id or
> apple_identifier (string or number) and the product as product_id or
> product. A missing file is normal; entries without both are skipped.

From `internal/product/store_reports_identity.go:183-184`:

> Status is linked (exactly one product), no_product (no source names
> a known product) or conflict (two or more products claim it).

From `internal/product/store_reports_test.go:308-310`:

> Every app id the captures hold maps to exactly one product or is listed; a
> product that looks like a store app without an app id is listed; two
> products claiming one id is a conflict, and growth uses neither.

### How the store report tests are built

From `internal/product/store_reports.go:17-18`:

> StoreReportsOptions tunes the view. Now and AsOf are injected so tests never
> depend on the wall clock.

From `internal/product/store_reports_test.go:16-25`:

> A synthetic store account, as-of growthAsOf (2026-11-12):
>   - app 900000001 (product:example-app, sku EXAMPLE_SKU) has one update
>     every day from offset 74 to offset 1, except offset 20 (never
>     captured: a gap) and offset 30 (Apple answered "no sales");
>   - its in-app purchase 910000001 sells on 08-30, 09-25, 09-26 and 10-10;
>     the series files the 09-25 sale under the purchase's own id;
>   - app 900000002 (product:second-app) has free first downloads on offsets
>     6..4 and a paid download in EUR on 10-05;
>   - app 900000004 sells with no product; 900000005 is claimed by two
>     products; the private map names 900000003 for an unregistered product.

From `internal/product/store_reports_test.go:74-75`:

> fxSeriesFromRaw builds the series a correct collector writes, then files
> the 09-25 in-app sale under the purchase's own id.

From `internal/product/store_reports_test.go:154-155`:

> Finance: 2026-12 lacks the 09-26 sale, which lands in 2027-01 (a
> carry-over); 2027-01 claims three EUR downloads where Sales has one.

From `internal/product/store_reports_test.go:161-163`:

> Analytics: app 1 shows 10 first-time downloads over offsets 10..6
> where Sales has 4; app 2 agrees with Sales; app 2's discovery cells
> stop at offset 35.

From `internal/product/store_reports_test.go:377`:

> days_final: the never-captured day fails and is named; the no-sales day does not.

From `internal/product/store_reports_test.go:383`:

> series_equals_raw: the in-app sale filed under its own id fails on its day.

From `internal/product/store_reports_test.go:398-399`:

> sales_equals_finance: the 09-26 sale carried into 2027-01 is ok, both
> months; the EUR mismatch fails.

From `internal/product/store_reports_test.go:414`:

> downloads_agree: 10 analytics downloads against 4 in Sales fails; app 2 agrees.

From `internal/product/store_reports_test.go:424`:

> Failures come first, and the per-app summary counts each check once.

From `internal/product/store_reports_test.go:442`:

> Same input, same output, with the raw checks on.

## Consequences

The code carries no comment that points here; this record points at the code. A change to the catalog format, a coverage state, a check or the identity sources updates the section it changes. No excuse comments were found in this part of the slice.
