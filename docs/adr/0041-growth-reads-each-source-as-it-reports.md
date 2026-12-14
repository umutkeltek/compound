# ADR-0041: Growth reads each source as it reports: store windows, zero days and stopped feeds

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/product/growth.go`, `internal/product/growth_asc_sales.go`, `internal/product/growth_asc_funnel.go`, `internal/product/growth_ads.go`, `internal/product/growth_*_test.go`, ADR-0008

## Context

`compound product growth` folds the App Store Sales and analytics series, ads rows and the signal ledger into one growth projection per product. Its code and tests carried, as comments, the reasons for its windows, its zero-day rule, its download count and its judgement of when a feed stopped. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from. When the same comment stood in several files, it appears once with every place listed.

### Store KPI windows end on the Sales report's newest final day

From `internal/product/growth.go:94-96`:

> WindowStart and WindowEnd are the first and last day Value sums (a
> store KPI's window ends on the Sales report's newest final day), so a
> reader can print the dates instead of only "N days".

From `internal/product/growth.go:161-165`:

> WindowStart and WindowEnd are the days Value sums when it is a window
> total. Every such stage uses the same window, the store KPIs' window,
> so stages compare with each other and with the tiles. Both are empty
> when Value is one reading on AsOf; DaysReported counts the window's
> days that had a value.

From `internal/product/growth.go:260-262`:

> WindowStart and WindowEnd are the days the window_days proceeds in
> Reason cover: the same window as the proceeds_usd KPI, so the sentence
> and the tile give one amount. Reason's 90-day proceeds end on the same day.

From `internal/product/growth.go:329-330`:

> growthStoreKpis are the KPIs the Sales report feeds. Their window ends on
> the report's newest final day (see growthStoreWindowEnd).

From `internal/product/growth.go:1056-1057`:

> storeEnd is how many days before as-of the store KPI window ends: the
> Sales report's newest final day, or 0.

From `internal/product/growth.go:1065-1067`:

> proceeds30 (window_days long) and proceeds90 end on the proceeds KPI's
> window end, so the allocation sentence restates the tile's amount;
> proceedsFrom and proceedsTo are proceeds30's first and last day.

From `internal/product/growth.go:1096`:

> offsets are days before as-of, inclusive; from >= to.

From `internal/product/growth.go:1116-1120`:

> windowEnd is how many days before as-of the window for a KPI key ends. A
> store KPI's window ends on the Sales report's newest final day, so a day
> Apple has not published (or may still correct) is neither counted nor read
> as a missing day; every other window ends on as-of. Every number that
> restates a store KPI (the allocation reason, the funnel) uses this end too.

From `internal/product/growth.go:1151`:

> The previous window shifts with the current one.

From `internal/product/growth.go:1563-1564`:

> growthFunnelRead is the number behind one funnel stage: a total over the
> funnel window, or, when the window has no data, the newest single reading.

From `internal/product/growth.go:1573-1576`:

> funnelWindow returns how many days before as-of the funnel window ends and
> its first and last day. It is the store KPIs' window (window_days long,
> ending on the Sales report's newest final day), so every stage summed over
> it compares with the others and with the tiles.

From `internal/product/growth.go:1594`:

> funnelReading is the newest single reading of the metrics, never a sum.

From `internal/product/growth_asc_sales.go:247-249`:

> growthStoreFinalLookback is how far behind as-of the newest final sales
> day may be for store KPIs to end their window on it. Apple publishes a day
> about one day late and can still correct it for a few days.

From `internal/product/growth_asc_sales.go:252-256`:

> growthStoreWindowEnd returns how many days before as-of the store KPI
> window ends: on the source's newest final day when that day is at most
> growthStoreFinalLookback days old. A source with no final day, or whose
> newest final day is older, keeps the window ending on as-of (and so reads
> stale the usual way).

### Downloads mean new downloads, and estimates say so

From `internal/product/growth.go:90-91`:

> Estimate marks a number that is not the source's own figure (proceeds
> in US dollars are converted by the collector); Note says how.

From `internal/product/growth.go:152-154`:

> Label names what Value counts; for the downloads stage it follows the
> source ("New downloads" from the Sales report, else "First-time
> downloads" from analytics) while ID stays first_time_downloads.

From `internal/product/growth.go:294-297`:

> GrowthKpiKeys lists the KPI keys in contract order. "units" is new
> downloads from the Sales report (first-time downloads and paid first
> purchases); redownloads, updates and in-app purchases have their own keys
> and never count toward it. "first_time_downloads" is the analytics number.

From `internal/product/growth.go:1980-1981`:

> Analytics downloads are noised; where the Sales report has the exact
> count, say which number to trust.

From `internal/product/growth_ads.go:8-9`:

> This marker carries missing currency through daily and portfolio aggregation.
> It is not a public KPI or a money amount.

From `internal/product/growth_asc_sales.go:186-188`:

> growthSalesFirstDownloads is the metric for new downloads in the Sales
> report: first-time downloads and paid first purchases, never redownloads,
> updates or in-app purchases.

### The sales series is the source; the ledger holds an old copy

From `internal/product/growth.go:247-248`:

> Reports is the store report coverage for the app's linked store app
> ids, from the fast path only (file names and the two series).

From `internal/product/growth_asc_sales.go:13-17`:

> The daily App Store sales capture appends one row per app and reported day
> to this file under the Compound home. Earlier ledger rows were copied from
> it by a one-time import, so the ledger stopped where that import stopped
> while the capture kept running. The growth projection reads the series
> directly; it never writes the ledger.

From `internal/product/growth_asc_sales.go:20-23`:

> The collector writes one line per day Apple answered next to the series:
> "reported" or "no_sales", and whether the day is final. A day Apple
> answered with no sales has no series rows, so only this file tells it apart
> from a day nobody fetched.

From `internal/product/growth_asc_sales.go:28-30`:

> growthSalesRow is a sales series row as growth reads it. Every number is a
> pointer, so a field the row does not carry stays unknown instead of
> becoming zero: an older series has no download kinds, a newer one has them.

From `internal/product/growth_asc_sales.go:134-135`:

> growthASCSalesValues names the ledger metric each series field feeds. A
> field the row lacks feeds nothing.

From `internal/product/growth_asc_sales.go:191-193`:

> loadGrowthASCSalesSeries reads the series. A missing file means no sales
> source, not an error. Lines that do not parse or lack an app id or date are
> skipped, the same way the signal ledger reader skips them.

From `internal/product/growth_asc_sales.go:225-226`:

> loadASCSalesDaysIndex reads the days index. A missing file is normal (an
> older collector does not write one); bad lines are skipped.

From `internal/product/growth_asc_sales.go:443-447`:

> applyGrowthASCSales folds series rows into the groups' periodic signals.
> Only an app id that maps to exactly one app is used; an unknown or
> ambiguous id is skipped rather than guessed. The series is the source the
> ledger rows were copied from, so for the same app and day it wins. Days the
> series does not report stay missing, and a field a row lacks stays missing.

### A day with no Sales row is zero only when the report proves it

From `internal/product/growth.go:423-427`:

> salesUnlisted is the newest Sales report day when every store id of
> the app names it alone but no Sales report has ever listed it (no
> series row, no ledger value above zero); else empty. Its sales
> evidence then reads as not on sale in this account, not as a feed
> to refresh.

From `internal/product/growth.go:1772-1773`:

> unlisted is sales evidence of an app no Sales report lists: its old
> rows did not stop arriving, they were never the store's report.

From `internal/product/growth_asc_sales.go:281-283`:

> growthSalesDayExists names the days index statuses that mean Apple's Sales
> report for the whole account exists for the day. Any other status says
> nothing about the day.

From `internal/product/growth_asc_sales.go:286-287`:

> growthSalesSoleApps lists, in a stable order, the apps whose every store
> app id names them alone. An app that a shared id also names is left out.

From `internal/product/growth_asc_sales.go:313-318`:

> growthSalesDayComplete reports whether the series holds every row of the
> day's Sales report. A reported day needs the index to count its series rows
> and the series to hold exactly that many: a row without the count does not
> show the series is complete. A no-sales day is complete when the series has
> no row for it, since Apple said the whole account sold nothing; a count, if
> given, must be zero.

From `internal/product/growth_asc_sales.go:329-360`:

> applyGrowthASCSalesZeroDays writes a zero for an app on a day the Sales
> report exists but holds no sales data for the app. Apple's Sales report
> lists every app that had a unit or proceeds that day, so no row means
> nothing happened: the day is zero, not missing. Only a day nobody fetched
> stays missing.
>
> The rule holds within these limits, and outside them a day stays missing:
>   - the days index must list the day as reported or no sales, on or before
>     as-of, and the series must be complete for it (growthSalesDayComplete);
>   - every store app id that names the app must name it alone: rows of an
>     id two apps share are not applied to either, so the app may have sold
>     under it on a day it has no row of its own;
>   - the Sales report must have listed the app: zeros start on its first
>     series row, or on its first older ledger row with a value above zero.
>     Apple's report never holds a zero row, so a zero ledger row was written
>     by an import, not read from the report, and proves nothing. Before the
>     first listing the app may not have been on sale;
>   - a day on which the app has any sales data on file (a series row, or a
>     ledger copy) is left as it is, so a row that lacks a field keeps that
>     field unknown;
>   - a field is filled only where the series carries it: on a day with rows,
>     some row of that day must carry the field; on a day with no rows at all,
>     the series must carry it on an earlier day. An older series without
>     download kinds therefore never turns new downloads into zero.
>
> An app that passes the id rule but that no Sales report ever listed gets
> no zero; g.salesUnlisted records the newest report day, so its sales
> evidence reads as "not in any Sales report" rather than a feed to refresh.
>
> The index, the series and the ledger rows describe one account's report;
> an app from an account the index does not cover must have no sales data
> here.

From `internal/product/growth_asc_sales.go:395-396`:

> The first day the Sales report listed the app: its first series
> row under any of its ids, or its first ledger value above zero.

### The analytics series, and what an unpublished value means

From `internal/product/growth_asc_funnel.go:9-12`:

> The App Store analytics capture keeps one row per app and day in this file
> under the Compound home. Each cell carries its own state; only a cell whose
> evidence says "observed" is a number. The growth projection reads the
> series directly, beside the sales series; it never writes the ledger.

From `internal/product/growth_asc_funnel.go:15-21`:

> growthASCFunnelCells are the analytics cells growth reads, each with the
> ledger metric it feeds. The names are the ones the growth catalog already
> judges, so the areas they feed need no catalog change.
>
> report names the Apple report each cell is published in. Apple publishes
> each report for the whole account, so an observed cell of any app shows
> the report exists for that day (see applyGrowthASCFunnel).

From `internal/product/growth_asc_funnel.go:43-44`:

> growthASCFunnelPoint is one observed analytics cell. A point with no metric
> only says the series has a row for the app that day.

From `internal/product/growth_asc_funnel.go:50-54`:

> loadGrowthASCFunnelSeries reads the analytics series and keeps only
> observed cells, plus one row marker per app and day. A missing file means no analytics source, not an error. A
> line that does not parse or lacks an app id or date is skipped. Two rows for
> one app and day are both dropped: the day is not known, so it stays missing
> rather than guessed.

From `internal/product/growth_asc_funnel.go:98-108`:

> applyGrowthASCFunnel folds observed analytics cells into the groups'
> periodic signals, under the same app id rule as the sales series: only an
> id that maps to exactly one app counts. The series wins over a ledger copy
> on a day it observed; ledger rows stay only on days it did not.
>
> It also records how far each report covered the app (g.reported): through
> the newest day the app has a row while some app has an observed cell from
> that report. Apple publishes each report for the whole account, so on such
> a day a cell the app lacks is a value Apple did not publish (too small, or
> none), not a report that stopped; refreshing would not bring it. The rule
> assumes the series covers one account, as the sales days index does.

### A feed is stale on its own newest report, not on its newest value

From `internal/product/growth.go:417-421`:

> reported maps a metric to the newest day its feed is known to have
> covered this app, when that is later than its newest value: the
> analytics report listed the app, or the ads import for the same
> account kept running. A feed is judged stale on this day, not on its
> newest value.

From `internal/product/growth.go:1222-1223`:

> reported is the newest day the metric's feed covered the app when that
> is later than LatestDate (see growthGroup.reported); else empty.

From `internal/product/growth.go:1227-1229`:

> fed is the newest day the evidence's feed is known to have covered the app:
> its newest value, or a later day its report listed the app. Freshness is
> judged on it, so a feed that still reports never reads as stopped.

From `internal/product/growth.go:1307-1308`:

> Ratings and review counts come from their own feed, which can stop
> while the analytics reports keep arriving.

From `internal/product/growth.go:1654-1656`:

> gap overrides the next-move kind growthGapKind derives from the
> form, when the form's gap is not missing data: a feed that still
> reports while its values stopped asks to assess, not to connect.

From `internal/product/growth.go:1760-1765`:

> metricStatus judges one form's metric evidence. A feed is stale when the
> newest day it covered the app is old (growthEv.fed), not when its newest
> value is; a stale entry carries that day as its date, so "Refresh X" names
> the feed's own last report. When values stopped while the feed still
> covers the app, the status is partial and quiet is true: the missing text
> says what stopped, and nothing needs a refresh.

From `internal/product/growth.go:1880-1883`:

> quietNote says that a feed still covers the app while its values stopped:
> the newest value and the newest covered day across the quiet evidence of
> the first one's feed. For ads that means the campaign stopped spending,
> not that the import did.

From `internal/product/growth.go:2011-2012`:

> staleSummary names the stale input and its own date, never the newest date
> across inputs.

### Ads: a stopped campaign is not a stopped import

From `internal/product/growth.go:429-430`:

> adsLast holds, per ad platform ("" for all of them), the newest day
> with an ad row and the newest day a row had spend or impressions.

From `internal/product/growth.go:1789-1790`:

> Currency coverage and report freshness are different questions.
> USD and unconverted observations belong to one ads source.

From `internal/product/growth_ads.go:14-15`:

> growthAdsLast is how far a product's ad rows reach: row is the newest day
> with a row, ran the newest day a row had spend or impressions above zero.

From `internal/product/growth_ads.go:24-27`:

> Reuse the ledger's identity fold and currency-aware totals. A USD subtotal
> must never masquerade as all advertising spend or divide all conversions.
> imports are the import receipts; they tell how far each platform and
> account's import reached (see growthAdsFeedReach).

From `internal/product/growth_ads.go:50-51`:

> A receipt for this product, or one for the whole account, can
> show this product's import kept running.

From `internal/product/growth_ads.go:57`:

> This existing source-presence metric is used only for coverage.

From `internal/product/growth_ads.go:93-108`:

> growthAdsFeedReach tells a campaign that stopped from an import that
> stopped. A product's ad rows end either way, but only a stopped import
> needs a refresh. Its ads metrics count as reported through the newest day
> an import that covers it reached (g.reported) only when both hold:
>   - its newest rows show no spend and no impressions: it had stopped
>     running before its rows ended;
>   - an import of the same platform and account that covers this product
>     (one imported for it, or one for the whole account, without a product)
>     reached a later day than its newest row: the import kept running and
>     no longer had rows for it.
>
> Another product's import on the same account says nothing about this
> product's: its imports can stop while the other's go on. Rows that end on a
> day the campaign still ran, or imports that all end with the product's
> rows, leave the metrics judged on their rows, so a stopped import reads
> stale and asks for a refresh.

From `internal/product/growth_ads.go:136-140`:

> adsStopContext adds, to the refresh advice for stopped ads data, what the
> product's last rows showed when they had no spend or impressions: then the
> campaign may simply be paused, and nothing is missing. It is empty when the
> stale evidence holds no ads metric, or the last row had spend or
> impressions.

### How the source tests are built

From `internal/product/growth_ads_test.go:17`:

> A newer ledger generation may have an older source timestamp and a new ID.

From `internal/product/growth_asc_funnel_test.go:60-61`:

> Only an observed cell becomes a number. A cell marked unknown, a legacy row
> without cell state, and an app and day listed twice all stay missing.

From `internal/product/growth_asc_funnel_test.go:87`:

> An app id that maps to no app, or to two, takes nothing.

From `internal/product/growth_asc_funnel_test.go:95-97`:

> The analytics ledger copy stopped 25 days ago, so the two areas analytics
> feeds read as stale. Reading the analytics series turns them measured, and
> the series wins on the one day both hold.

From `internal/product/growth_asc_funnel_test.go:122`:

> A fresher day whose downloads cell is not observed must not count.

From `internal/product/growth_asc_funnel_test.go:132`:

> Window days 0..29: ledger days 28, 27, 26 (1 each), day 25 from the series (99), days 10..3 (2 each).

From `internal/product/growth_asc_funnel_test.go:137`:

> 13 of 30 window days have impressions: a current but partial total.

From `internal/product/growth_asc_sales_test.go:67-69`:

> The ledger holds a one-time copy that ends 25 days ago; the daily series
> keeps going. The projection must follow the series, let it win on a shared
> day, and leave unreported days missing.

From `internal/product/growth_asc_sales_test.go:118`:

> 30-day window: ledger-only day 26 (4) + shared day 25 (series 2) + days 3 and 2 (5, 7).

From `internal/product/growth_asc_sales_test.go:122-123`:

> This series predates download kinds: its "units" add downloads,
> updates and purchases together, so new downloads are not known.

From `internal/product/growth_asc_sales_test.go:142-143`:

> An app id nobody cites must not invent an app, and an id two apps cite must
> not be guessed.

From `internal/product/growth_feed_refresh_test.go:38-42`:

> "Refresh X" must name the feed that stopped, judged by that feed's own
> newest report: a stopped ratings feed is not the analytics feed, and an
> analytics report that still covers the account is current for an app even
> when Apple has published no product page views or downloads for it for
> weeks. Only a report that stopped for everyone asks for a refresh.

From `internal/product/growth_feed_refresh_test.go:48`:

> The only ratings rows are 200 days old; they also link the store app ids.

From `internal/product/growth_feed_refresh_test.go:60-61`:

> The small app: impressions every day, page views and downloads
> published only until day 30.

From `internal/product/growth_feed_refresh_test.go:89`:

> Current, not stale; it has one day of data in the window, so it is a lower bound.

From `internal/product/growth_feed_refresh_test.go:95`:

> Analytics stopped on day 30 for every app: that is a stopped feed.

From `internal/product/growth_feed_refresh_test.go:102-110`:

> An ads campaign that stopped spending is not a stopped import, and a
> stopped import is not a stopped campaign. Only an import that covers this
> product (its own receipts, or an account-wide receipt without a product)
> and reached past its last row shows the import kept running: then the
> advice is to confirm the campaign stopped, never to refresh. When the
> product's own import stopped, it is a refresh, even if another product's
> import on the same account kept going; if its last rows had no spend or
> impressions, the advice says so, so a paused campaign is not mistaken for
> missing spend.

From `internal/product/growth_feed_refresh_test.go:125`:

> Still spending on its last row: the import for it stopped.

From `internal/product/growth_feed_refresh_test.go:136`:

> An account-wide import with no product kept running for acct-2.

From `internal/product/growth_feed_refresh_test.go:141-142`:

> Its own import stopped with its rows; another product's import on the
> same account kept running, which says nothing about this product.

From `internal/product/growth_funnel_window_test.go:8-10`:

> Every counted funnel stage sums the same days, the store KPIs' window, so a
> later stage cannot outgrow an earlier one because it covers more days. The
> downloads stage is named after what it counts and equals its tile.

From `internal/product/growth_funnel_window_test.go:14`:

> a rate: summing it would change its meaning

From `internal/product/growth_funnel_window_test.go:22`, `internal/product/growth_store_kpi_test.go:107` (the same text in each):

> not final yet

From `internal/product/growth_funnel_window_test.go:38`:

> Newest final sales day is day 3: the window is days 3..32 for every stage.

From `internal/product/growth_funnel_window_test.go:61-62`:

> Without the Sales report's download kinds the stage falls back to analytics,
> sums the same window, and says it is the analytics count.

From `internal/product/growth_funnel_window_test.go:82-85`:

> A stage that has data on only some days of the window is a lower bound:
> Apple leaves small daily values out of its analytics, so its total can be
> lower than the next stage's. It reads partial and says so; it still counts
> as a fresh stage, because its data is current.

From `internal/product/growth_funnel_window_test.go:94`:

> page views published on 4 of the 30 window days

From `internal/product/growth_proceeds_window_test.go:8-10`:

> The ranking sentence and the proceeds tile restate one number, so they must
> sum the same days: the window that ends on the Sales report's newest final
> day. Days Apple has not finished are in neither, and both carry the dates.

From `internal/product/growth_proceeds_window_test.go:18`:

> newest days: not final yet, and large

From `internal/product/growth_proceeds_window_test.go:27`:

> Newest final day is day 3, so the window is days 3..32: 30 x 1.

From `internal/product/growth_proceeds_window_test.go:40`:

> 90 days to day 3 are all final days of 1.

From `internal/product/growth_sales_zero_days_test.go:16-19`:

> A small app has no Sales row on a day it sold nothing, while the report for
> that day exists. Such a day is zero, not missing. A day the report does not
> cover, a day whose series is incomplete, and days before the app's first
> row stay missing.

From `internal/product/growth_sales_zero_days_test.go:30`:

> the small app's first row is day 35

From `internal/product/growth_sales_zero_days_test.go:39`:

> the index does not list this day: nobody knows it

From `internal/product/growth_sales_zero_days_test.go:41`:

> the index counts more rows than the series holds: incomplete

From `internal/product/growth_sales_zero_days_test.go:51`:

> Window days 1..30 (newest final day is day 1): 30 days less day 15 and day 25.

From `internal/product/growth_sales_zero_days_test.go:69`:

> The busy app has a row every day; nothing changes for it.

From `internal/product/growth_sales_zero_days_test.go:75-77`:

> A series written before the collector split download kinds carries no
> new-download count. A day without a row then fills only what the series
> carries, so new downloads stay unknown instead of turning into zeros.

From `internal/product/growth_sales_zero_days_test.go:103-107`:

> The Sales report never holds a zero row, so a zero row in the ledger was
> written by an older import and does not show the report lists the app. An
> app known only from such rows stays unknown, and its advice says no Sales
> report lists it, never "refresh". A ledger row above zero does show the
> report listed the app: its quiet days from then on are zero.

From `internal/product/growth_sales_zero_days_test.go:114`:

> an older import wrote rows until day 50

From `internal/product/growth_sales_zero_days_test.go:118`:

> one real sale

From `internal/product/growth_sales_zero_days_test.go:166-167`:

> A days index row that does not count the day's series rows cannot show the
> series is complete for that day, so the day stays missing, never zero.

From `internal/product/growth_sales_zero_days_test.go:181`:

> this row does not say how many series rows the day has

From `internal/product/growth_sales_zero_days_test.go:201-202`:

> An app that a shared store id also names may have sold under that id, whose
> rows nobody can attribute. Its days without a row of its own are not zero.

From `internal/product/growth_sales_zero_days_test.go:216`:

> only the shared id sold

From `internal/product/growth_store_kpi_test.go:48-50`:

> "units" is new downloads only. Updates, redownloads and in-app purchases
> have their own keys and never add to it; a series without download kinds
> gives "not known", never a sum of the other kinds.

From `internal/product/growth_store_kpi_test.go:56`:

> older series row: no download kinds

From `internal/product/growth_store_kpi_test.go:91-93`:

> Store KPIs end their window on the Sales report's newest final day, so days
> Apple has not published or may still correct are neither summed nor read as
> missing, and the previous window shifts the same way.

From `internal/product/growth_store_kpi_test.go:117`:

> Window days 3..32 (30 x 1); previous days 33..62 (27 x 1 + 3 x 10).

From `internal/product/growth_store_kpi_test.go:128-129`:

> A source whose newest final day is more than 4 days old keeps today's
> behaviour: the window ends on as-of.

From `internal/product/growth_store_kpi_test.go:144`:

> A no-sales day in the days index is final too, even with no series row.

From `internal/product/growth_store_kpi_test.go:149`:

> The no-sales day is a known zero, so it counts as reported: day 6 (1) and day 4 (0).

From `internal/product/growth_test.go:189-190`:

> A feed that stops must read as missing, never as zero revenue. This test
> fails if the series were zero-filled.

From `internal/product/growth_test.go:230`:

> window (offsets 0..29): rows on offsets 1, 3, 5 worth 10 each

From `internal/product/growth_test.go:234`:

> previous window (offsets 30..59): two rows worth 4

From `internal/product/growth_test.go:238`:

> re-import of offset 1: the later import wins, not a double count

From `internal/product/growth_test.go:255`:

> narrower window changes the math

From `internal/product/growth_test.go:270`:

> exact re-import

From `internal/product/growth_test.go:290`:

> ios app: units fresh and plenty, impressions absent, redownloads stale.

From `internal/product/growth_test.go:294`:

> web app: search console rows, fresh for web_traffic.

From `internal/product/growth_test.go:297`:

> stale web: last row 20 days ago.

From `internal/product/growth_test.go:592-593`:

> Mixed-source areas: the summary and next move must name the input that is
> actually stale, with its own date, never the newest date across inputs.

From `internal/product/growth_test.go:623`:

> Redownloads come from the Sales report, so the stopped input is the sales feed.

From `internal/product/growth_test.go:642`:

> units alone count free downloads: blind, value withheld.

From `internal/product/growth_test.go:649`:

> IAP units are real purchases.

From `internal/product/growth_test.go:655`:

> One day of in-app purchases in the window: a current lower bound.

## Consequences

The code carries no comment that points here; this record points at the code. A change to a window, the zero-day rule, the series readers or the freshness rule updates the section it changes. The zero-day and report-coverage rules assume the series and the days index describe one App Store account; that limit is tracked in issue #81.
