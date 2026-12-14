# ADR-0042: The growth catalog is data; the audit judges each form and ranks the next moves

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/product/growth.go`, `internal/product/growth_catalog.go`, `internal/product/growth_audit.go`, `internal/product/growth_profile.go`, `internal/product/growth_moves.go`, `internal/product/growth_brief.go`, `internal/product/growth_*_test.go`, ADR-0008, ADR-0041

## Context

The growth projection judges every catalog area for each product and ranks what to do next. Its code and tests carried, as comments, the reasons for the catalog format and overlay, the forms per product kind, the profile inference, the score and the order of next moves. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from. When the same comment stood in several files, it appears once with every place listed.

### The projection is deterministic and read-only

From `internal/product/growth.go:40-41`:

> GrowthOptions tunes the projection. Now and AsOf are injected so tests never
> depend on the wall clock.

From `internal/product/growth.go:477-480`:

> BuildGrowth folds the signal ledger, the daily App Store sales and analytics
> series, ads rows, hypotheses, reviews and product registry into the growth
> projection.
> It reads only; it never opens the memory store for writing.

From `internal/product/growth.go:493-495`:

> growthWorld is what the growth projection and the store report view both
> resolve from the home: the catalogs, the product groups with their daily
> signals, the store app identity and what the store captures hold.

From `internal/product/growth.go:1526-1527`:

> growthSortedKeys lists a map's keys in order, so a walk over it does not
> depend on map order.

From `internal/product/growth.go:1537-1538`:

> latestPoint returns the newest reading across periodic and range rows.
> When two metrics share the newest date, the first metric by name wins.

From `internal/product/growth_determinism_test.go:13-17`:

> Same input, same output: the projection built from one home with one
> injected clock is the same bytes every time. Map iteration order is the
> usual way this breaks, so the fixture holds ties a map walk could break
> either way: two activation metrics with the same latest date and
> different values, and two products whose data covers the same areas.

From `internal/product/growth_test.go:19`:

> growthAsOf is injected; no growth test reads the wall clock.

From `internal/product/growth_test.go:544`:

> The projection must never write to the home it reads.

### The catalog is data, with an overlay that never breaks the read

From `internal/product/growth_catalog.go:21-25`:

> The growth catalog is data, not code: one core file with the groups and the
> profile values, then one file per group with its areas. Files load in name
> order, so the core file sorts first.
>
> go:embed growth_catalog/*.yaml

From `internal/product/growth_catalog.go:28-29`:

> growthBranches are the product-pipeline branches an area may route to. A
> test checks this list against the branch files of the pipeline bundle.

From `internal/product/growth_catalog.go:42-43`:

> growthProfileDimensions are the profile dimensions an area may restrict on,
> in contract order. Stage is free text and never restricts an area.

From `internal/product/growth_catalog.go:51-53`:

> GrowthAreaGroup is one catalog group: a broad question and the pipeline
> branch its areas route to by default. It is unrelated to the product group
> that merges spelling variants of one product.

From `internal/product/growth_catalog.go:78-79`:

> growthFormDef is the form an area takes for one product kind. Unset fields
> inherit from the area's base row.

From `internal/product/growth_catalog.go:168-170`:

> loadGrowthCatalog is the embedded catalog with the home's overlay merged in.
> A missing overlay is normal. A broken overlay never breaks the projection:
> the embedded catalog is served and the error is reported on the catalog.

From `internal/product/growth_catalog.go:197-200`:

> withOverlay merges an overlay file by id and validates the result. An
> overlay area with an existing id overrides the fields it sets and appends
> its skills; a new id adds an area. Groups and profile values merge the same
> way.

From `internal/product/growth_catalog.go:332-334`:

> buildGrowthCatalog folds catalog files in order and validates the result.
> Exactly one file declares the schema version and the profile; any file may
> add groups and areas.

### One area, one form per product kind

From `internal/product/growth_audit.go:152-154`:

> forms resolves the area for the product's kinds: one form per kind, the base
> row standing in for a kind without a form, and the base row alone when the
> kind is unknown.

From `internal/product/growth_audit.go:273-285`:

> foldForms drops the forms that add nothing to the area's verdict.
>
> Two forms that rest on the same rows and read the same (status and
> summary) are one form, and the more specific one keeps it: a kind's own
> form over the base row, else the first in profile order. This is the
> phone app and website case for paid advertising: when every ad row is an
> Apple Search Ads row, the base row (the website's form) and the app form
> read the same rows under two metric names.
>
> The base row standing in for a kind without a form is not a missing form
> when it is blind while a kind form has evidence, unless the base row has
> an evidence rule of its own (metrics, a custom evaluator or facts on file)
> that data no kind form reads could meet.

From `internal/product/growth_audit.go:329-331`:

> dataKey names the rows a form result rests on. A metric with rows is keyed
> by its dates and values, not its name, so two names for the same rows
> compare equal; other evidence is keyed by its name, count and date.

From `internal/product/growth_audit.go:356-357`:

> ruleBeyond reports whether the form has an evidence rule that data outside
> inputs could meet.

From `internal/product/growth_catalog.go:615-616`:

> growthAreaSpec is one area resolved to one form: the base row, or the form
> for one product kind. The evaluators read only this.

From `internal/product/growth_catalog.go:624`:

> metric globs that count as full evidence

From `internal/product/growth_catalog.go:625`:

> metric globs that only ever justify "partial"

From `internal/product/growth_catalog.go:626`:

> all of these globs must match something, else partial

From `internal/product/growth_catalog.go:628`:

> noun phrase for "Nothing measures X today"

From `internal/product/growth_catalog.go:630`:

> hypothesis/review text mentioning paywall counts as partial

From `internal/product/growth_catalog.go:631`:

> never better than partial

From `internal/product/growth_catalog.go:636-637`:

> spec resolves the area for one kind; an empty kind or a kind without a form
> is the base row.

### Audit, profile and score

From `internal/product/growth_audit.go:34-35`:

> A partial stage is a window total with days missing: its data is
> current, only incomplete, so it counts as fresh.

From `internal/product/growth_audit.go:478-479`:

> growthCoverage counts statuses. The score is the measured share of the areas
> that apply and that the profile can judge.

From `internal/product/growth_profile.go:58-59`:

> profile builds the product's profile: declared dimensions first, then a
> conservative inference from the data on file, else unknown.

From `internal/product/growth_profile.go:79`:

> audiences are never inferred

From `internal/product/growth_profile.go:115-116`:

> inferKinds reads the product kind from the data on file. Several kinds may
> be true at once.

From `internal/product/growth_profile.go:176-177`:

> isStoreApp reports whether store-only funnel stages can apply: the kind is
> unknown or includes an iPhone app.

From `internal/product/growth_test.go:798-799`:

> A set-aside entry must name a catalog area or group; a typo would
> otherwise be ignored without a word. The error suggests the nearest id.

### Next moves: the order is the whole claim

From `internal/product/growth.go:194`:

> next-move kind for a gap: connect_data, record_answer or assess

From `internal/product/growth.go:217-218`:

> AreaIDs lists every area the move covers, in catalog order: [area_id]
> for one area, all of them for a folded refresh, empty for set_profile.

From `internal/product/growth_audit.go:421`:

> The weakest form decides the next move: it is what is missing.

From `internal/product/growth_audit.go:441-443`:

> growthStaleOf names the sources behind a stale area, newest date per
> source, in source order. It is empty when any form is stale on something
> with no source (an old assessment), so that area keeps its own move.

From `internal/product/growth_brief.go:203-204`:

> dependents lists, in catalog order, the areas that need any of ids directly
> or through other areas. An area in ids that needs another one is listed.

From `internal/product/growth_moves.go:22-24`:

> growthApplies reports whether an area status belongs to an area that
> applies to the product and is judged: measured, partial, stale or blind.
> Unknown, not-applicable and set-aside areas do not.

From `internal/product/growth_moves.go:33-34`:

> unblocks counts, per area, the areas that need it directly or through
> other areas, counting only the areas that apply to the product.

From `internal/product/growth_moves.go:64-66`:

> nextMoves ranks what to do next for one product. Order is the whole claim:
> stale data first, then the missing profile, then open gaps that unblock the
> most areas, then measured areas to test, then gaps that wait on a need.

From `internal/product/growth_moves.go:83`:

> catalog order is group order

From `internal/product/growth_moves.go:107-111`:

> 1. Data that stopped: one move per stopped source, pointing at the first
> area (in catalog order) that reads it and listing every such area in
> area_ids. An area stale on something with no source (an old assessment)
> keeps its own move. Stale data can always be refreshed, so a refresh
> move waits on nothing.

From `internal/product/growth_moves.go:155`:

> 2. The profile, when a missing dimension hides whether areas apply.

From `internal/product/growth_moves.go:159`:

> 3. Open gaps nothing blocks.

From `internal/product/growth_moves.go:174`:

> 4. Measured areas: test what is known.

From `internal/product/growth_moves.go:185`:

> 5. Gaps that wait on a need, naming the need.

From `internal/product/growth_moves.go:206-208`:

> growthMoveTitle names a one-area move as "<what to do>: <area title>", so
> an area title never reads as part of the sentence ("Assess: What people use
> today"). A folded refresh names its source instead ("Refresh Search Console").

From `internal/product/growth_moves.go:221-223`:

> growthRefreshWhy says when a stopped source last sent data and names up to
> three of the areas that read it. When those areas stopped on different
> days it names both ends instead of hiding the newer one.

### Plain words, and no vendor where users were promised none

From `internal/product/growth.go:1960`:

> Name where the rows come from as a plain source, never a metric id.

From `internal/product/growth.go:2015-2017`:

> growthVendorNeutral marks areas whose evidence comes from product-usage
> analytics. Some apps promise users no third-party analytics, so blind text
> for these never names a vendor or prescribes a tool.

### How the catalog, audit and move tests are built

From `internal/product/growth_catalog_test.go:12-14`:

> growthCatalogPublicSkills is the closed list of complement names a tracked
> catalog file may name. Private names arrive only through the operator's
> overlay file.

From `internal/product/growth_catalog_test.go:24-25`:

> growthMigratedAreas are the 25 areas the hardcoded catalog held, under their
> new ids.

From `internal/product/growth_catalog_test.go:79-80`:

> growthPlainTitle checks a title is a short plain label: two to four words,
> no list (no "and", no commas) and no jargon word.

From `internal/product/growth_catalog_test.go:97-98`:

> growthYesNoQuestion checks a question is a plain yes-or-no question under
> 90 characters.

From `internal/product/growth_catalog_test.go:112-113`:

> The 25 areas migrated from the hardcoded catalog use the same short plain
> titles as the seed areas and ask plain yes-or-no questions.

From `internal/product/growth_catalog_test.go:150-151`:

> The branch list in code and the branch files of the pipeline bundle must not
> drift apart.

From `internal/product/growth_catalog_test.go:266`:

> A kind form overrides only what it sets and inherits the rest.

From `internal/product/growth_catalog_test.go:347`:

> The embedded catalog is untouched for the next caller.

From `internal/product/growth_catalog_test.go:375-376`:

> growthSeedFormKinds are the kinds a catalog area may give its own form: the
> kinds where one question can mean a different thing.

From `internal/product/growth_catalog_test.go:379-380`:

> growthJargon are words an owner who does not program should never meet in
> an area question.

From `internal/product/growth_catalog_test.go:388-389`:

> growthStoredPredicates lists every fact predicate a fully filled product
> contract stores, so a record rule can only name a fact that exists.

From `internal/product/growth_catalog_test.go:445-447`:

> Every catalog row follows the writing rule, names only facts a product
> contract stores, keeps the needs graph shallow and gives forms only to kinds
> where the question changes.

From `internal/product/growth_catalog_test.go:523-524`:

> The embedded catalog holds exactly the 120 seed areas, ten per group, and
> every monetization area waits on the core promise and the audience.

From `internal/product/growth_catalog_test.go:555`:

> A phone app has no server health checks to put on file.

From `internal/product/growth_forms_test.go:8-11`:

> A product that is both a phone app and a website judges paid advertising
> with two forms: Apple Search Ads for the app and the base row for the site.
> When every ad row is an Apple Search Ads row, both forms read the same rows
> and say the same thing, so the area reports it once, under the app's form.

From `internal/product/growth_forms_test.go:35-36`:

> One row from another ad platform: the base row now reads rows the app
> form does not, so both forms stay.

From `internal/product/growth_forms_test.go:45-46`:

> growthFormFoldAreas has one area whose base row has no evidence rule and
> one whose base row reads data the phone form does not.

From `internal/product/growth_forms_test.go:69-72`:

> The base row that stands in for a kind without a form is a missing form
> only when it has an evidence rule that data the kind forms do not read
> could meet. A base row with no rule cannot be measured on its own, so it
> does not hold a measured phone form back to partial.

From `internal/product/growth_forms_test.go:88`:

> The summary names the source in plain words, never the metric id.

From `internal/product/growth_moves_test.go:8-9`:

> growthUnblocksCore uses two embedded group ids so a product contract may
> set one aside: deferrals are checked against the embedded catalog.

From `internal/product/growth_moves_test.go:21-22`:

> Root has four dependents: one that applies, one the profile cannot judge
> (audiences are never inferred), one that does not apply and one set aside.

From `internal/product/growth_moves_test.go:31-33`:

> A move unblocks only the areas that apply to this product: measured,
> partial, stale or blind. Unknown, not-applicable and set-aside dependents
> do not count, in the move or in the brief.

From `internal/product/growth_moves_test.go:75-76`:

> Three areas read App Store Connect sales and one reads Search Console. Sales
> three waits on an open gap; Beta one and Beta two wait on stale areas.

From `internal/product/growth_moves_test.go:88-89`:

> One stopped source is one action: stale areas that name the same source
> fold into one refresh move, and the freed slots go to the next moves.

From `internal/product/growth_moves_test.go:113`:

> Sales three stopped on day 40, Sales one and two on day 30: say both ends.

From `internal/product/growth_moves_test.go:118-119`:

> The folded move names every area it covers, in catalog order, so a page
> can mark each one; area_id stays the first.

From `internal/product/growth_moves_test.go:146-147`:

> When every folded area stopped on the same day, the why line keeps the one
> date ("The last data is from ...").

From `internal/product/growth_moves_test.go:166-167`:

> One-area moves read "<what to do>: <area title>"; only a folded refresh
> names its source. Every kind's verb is pinned here.

From `internal/product/growth_test.go:331-332`:

> The App Store forms never judge a website: the store-only areas fall back
> to their base question and never ask for App Store data.

From `internal/product/growth_test.go:339`:

> The score is the measured share of the areas the profile can judge.

From `internal/product/growth_test.go:359-362`:

> No revenue on file hides whether monetization applies, so the profile
> comes first; then the open gap that the most applicable areas need,
> worked out here from the product's own audit and the catalog's needs so
> a catalog edit does not move the expectation.

From `internal/product/growth_test.go:424`:

> fix_data: earned, but the sales feed stopped 25 days ago.

From `internal/product/growth_test.go:426`:

> grow: proceeds in the window, fresh.

From `internal/product/growth_test.go:429`:

> measure: web traffic, no proceeds.

From `internal/product/growth_test.go:431`:

> hold: a lone review count and nothing else.

From `internal/product/growth_test.go:451`:

> ranked by 90-day proceeds (fixme 144, growme 22), then clicks.

From `internal/product/growth_test.go:690-691`:

> Some apps promise users no third-party analytics, so blind text must never
> name or prescribe a vendor.

From `internal/product/growth_test.go:769`:

> Store-only funnel stages do not apply to a product that is not sold in a store.

From `internal/product/growth_test.go:819`:

> A contract without a profile imports exactly as before.

From `internal/product/growth_test.go:987-990`:

> TestGrowthMediumChoiceNeedsAnAssessment guards the embedded catalog: the
> contract's sales surfaces ("app_store") are not a chosen way to reach
> buyers, so a product that only lists them has no medium choice on file.
> A learned fact for the area is the record of the choice.

From `internal/product/growth_test.go:1009-1010`:

> growthTwelveGroupAreas gives every embedded group two areas: one free, one
> that needs a single root area in the last group.

From `internal/product/growth_test.go:1092`:

> No profile and no data: monetization is unknown and the profile move exists.

From `internal/product/growth_test.go:1154-1155`:

> The text brief names at most four of the areas an area unblocks, then
> counts the rest.

## Consequences

The code carries no comment that points here; this record points at the code. A change to the catalog format, the overlay, form folding, the profile, the score or the move order updates the section it changes. No excuse comments were found in this part of the slice.
