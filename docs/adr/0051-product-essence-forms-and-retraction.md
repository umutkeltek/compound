# ADR-0051: A product's essence is its invariant, recorded as folded facts, and a dropped entry is retracted by a new version

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/product/essence.go`, `internal/product/essence_retract.go`, `internal/product/essence_test.go`, `internal/product/essence_retract_test.go`, ADR-0008

## Context

A product's essence (audience, problem, value, goal, constraints, stage), its forms, its learned facts, its taste and its profile are recorded as product facts and served to agents and to the marketing skills. The code and tests carried, as comments, the reasons for how these facts are written, read back and retracted. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from. When the same comment stood in several files, it appears once with every place listed.

### Essence is the invariant, and a form is its contract for one surface and stage

From `internal/product/essence.go:19-21`:

> Essence is the product's invariant: who it is for, the problem it solves, the
> value it gives, the goal it is run toward, what it must never do, and the
> stage it is in. It changes rarely; a Form changes whenever a signal arrives.

From `internal/product/essence.go:32`:

> Goal is what the product is run toward. A zero income target is unknown.

From `internal/product/essence.go:38-39`:

> Form is the essence contracted for one (surface, stage): what must be true of
> the product on that surface at that stage, and how to tell that it is.

From `internal/product/essence.go:49-50`:

> LearnedFact is something a stage measured about the product, with the date
> and the evidence that carries it.

From `internal/product/essence.go:56`:

> Area is the growth catalog area this fact assesses, when it assesses one.

From `internal/product/essence.go:552-553`:

> EssenceSummary is the short form served to agents: audience, problem, goal,
> stage, and constraints — the invariant a change must not break.

### Profile values come from the growth catalog

From `internal/product/essence.go:60-62`:

> ProductProfile says what kind of product this is, for whom, how it earns,
> and what it is run for. The growth catalog reads it to decide which areas
> apply. Values must be ones the growth catalog declares.

From `internal/product/essence.go:71-72`:

> ProfileDeferral is an owner's "not now" for one growth area or a whole
> group. Until, when set, is the date (YYYY-MM-DD) the deferral lapses.

From `internal/product/essence.go:134-136`:

> profileFacts are the profile.* facts for a declared profile. Like essence, a
> declared profile records every field and writes EssenceUnknown for a blank
> one, so dropping a value supersedes the old fact.

From `internal/product/essence.go:164-166`:

> profileFromFacts rebuilds a product profile from its current facts. declared
> names the dimensions (and "deferred") that carry a real value, not the
> EssenceUnknown placeholder.

### Unknown is an answer, and a declared essence records every field

From `internal/product/essence.go:205-206`:

> EssenceUnknown is the recorded answer for a declared essence field nobody
> could source. It is an answer ("asked; unknown"), unlike an absent fact.

From `internal/product/essence.go:262-264`:

> essenceFacts are the essence.*, form.*, learned.*, taste.*, and profile.*
> facts the product registry records for p. A declared essence records every field,
> writing EssenceUnknown for a blank one; an undeclared essence records none.

From `internal/product/essence_test.go:113-115`:

> TestEssenceUnknownIsRecordedLiterally: a declared essence with a field nobody
> could source records the literal answer "unknown" rather than leaving the
> slot empty, so a reader can tell "asked and unknown" from "never declared".

From `internal/product/essence_test.go:137-138`:

> TestEssenceReimportSupersedesThroughTheCurrentView: a changed essence is a
> new version of the same fact slot, so the reader sees only the newest value.

### Fact keys stay addressable and lists round-trip

From `internal/product/essence.go:229-231`:

> formKey is the alphabet of a form's surface and stage. Both are segments of
> the form.<surface>.<stage>.<field> predicate, so a dot would make the fact
> unaddressable.

From `internal/product/essence.go:321-322`:

> jsonList encodes a list fact. Items are sentences that may hold commas, so
> the comma-joined form other product facts use would not round-trip.

From `internal/product/essence_test.go:190-192`:

> TestValidateRejectsUnaddressableFormsAndUnsourcedLearning: a form key with a
> dot would break the form.<surface>.<stage>.<field> predicate, and a learned
> fact without evidence or a date is an assertion, not something learned.

### The record is read back from the folded current view

From `internal/product/essence.go:216-217`:

> EssenceRecord is the essence as the ledger currently holds it: rebuilt from
> the folded essence.*, form.*, learned.*, and taste.* facts of one product.

From `internal/product/essence.go:343-345`:

> EssenceFromView rebuilds one product's essence record from the folded
> current view. ok reports whether an essence (not just forms or learned facts)
> is recorded for it.

From `internal/product/essence.go:464-467`:

> LoadEssence resolves query the way `compound product where` does (id, slug,
> name, alias, identifier, or checkout path) and returns that product's essence
> as the ledger currently holds it. When the product folds several entities
> (an app and its backend), the one carrying the essence answers.

From `internal/product/essence_test.go:59-62`:

> TestEssenceFormLearnedAndTasteBecomeFoldedFacts is the depth test for the
> essence record: every declared field must land as a promoted product fact
> under its documented predicate, and the reader must rebuild the same record
> from the folded current view — not from the YAML it was imported from.

### An entry the declaration drops is retracted by a superseding version

From `internal/product/essence_retract.go:11-26`:

> essenceRetractions are the candidates that retract the form.*, learned.*, and
> taste.* facts the ledger currently holds for the bundle's product but its
> declaration no longer emits, with the retracted predicates in sorted order.
>
> A list-valued product fact such as `channels` stops naming a dropped item
> because the re-import promotes a new value into the same slot, superseding
> the old one. These facts are one slot per entry, so a dropped entry has no
> new value to promote; it gets the same supersession with a retired version
> instead. That version goes through the same capture and promotion as every
> other product claim, in the same slot (same entity, predicate, claim type,
> and qualifiers, copied from a declared candidate), so the current view stops
> serving the slot while the ledger keeps the old value as superseded history.
>
> A contract-sourced bundle retracts nothing: a project contract is not the
> authority for forms, learned facts, or taste. A slot under review is hidden
> from the current view and is left for its reviewer.

From `internal/product/essence_retract.go:64-66`:

> retractable reports whether predicate is a per-entry essence fact that a
> declaration retracts by omission. essence.* is recorded field by field
> whenever an essence is declared, so it has no entries to drop.

From `internal/product/essence_retract_test.go:48-52`:

> TestReimportRetractsFormsLearnedAndTasteNoLongerDeclared is the depth test
> for retraction. The registry bundle is the one authority for a product's
> forms, learned facts, and taste, so an entry it stops declaring must stop
> being current — the same way a channel dropped from `channels` does — while
> the ledger keeps the old value as superseded history, not a deletion.

From `internal/product/essence_retract_test.go:65-66`:

> Drop the foldable form, the older learned fact (so learned.2's value
> moves to learned.1 and learned.2 is no longer declared), and red lines.

From `internal/product/essence_retract_test.go:118-119`:

> Evidence, not deletion: the old value is still in the ledger, superseded
> by a retired version that names where the retraction came from.

From `internal/product/essence_retract_test.go:168-169`:

> TestRestatedDeclarationRetractsNothing: re-importing the same declaration is
> a no-op for retraction, so a scheduled re-import cannot churn the ledger.

From `internal/product/essence_retract_test.go:188-189`:

> TestRetractedFormIsCurrentAgainWhenRedeclared: retraction is a version, not
> a ban; declaring the form again supersedes the retired version.

### A project contract is not the authority for forms, learned facts or taste

From `internal/product/essence_retract_test.go:215-217`:

> TestContractImportNeverRetractsEssenceFacts: a project contract declares no
> forms, learned facts, or taste, and it is not their authority, so its import
> must leave every one of them current.

From `internal/product/essence_test.go:159-161`:

> TestContractImportNeverRecordsImporterTaste: a project contract has no taste
> section; the importer's boilerplate taste profile is provenance text, not a
> product standard, so a contract import must never write or override taste.*.

### Marketing context renders from the record and never invents copy

From `internal/product/essence.go:742-743`:

> productCheckout is the product's local checkout: the first recorded surface
> that is an existing directory on this machine.

From `internal/product/essence.go:757-761`:

> RenderMarketing renders .agents/product-marketing.md — the context file the
> marketing skills read first — from the product's recorded essence, under the
> section headings the product-marketing skill defines. A section the record
> cannot fill says "unknown" rather than inventing copy; local checkout paths
> are never rendered.

From `internal/product/essence_test.go:285-286`:

> markerHeadings are the sections the product-marketing skill populates and the
> marketing skills read from .agents/product-marketing.md.

From `internal/product/essence_test.go:343`:

> A re-render replaces its own output; a hand-written file is refused.

From `internal/product/essence_test.go:368-370`:

> TestRenderMarketingDefaultsToTheProductCheckout: without --out the file goes
> to <product checkout>/.agents/product-marketing.md, the path the marketing
> skills read. The checkout here is a temp dir standing in for a product repo.

### How the essence tests are built

From `internal/product/essence_retract_test.go:12-13`:

> twoOfEachBundle declares two forms, two learned facts, and both taste lists,
> so a re-import can drop one of each and keep the other.

From `internal/product/essence_test.go:15-16`:

> essenceBundle is a synthetic curated product that declares its essence, one
> form, one learned fact, and a taste profile.

## Consequences

The code carries no comment that points here; this record points at the code. A change to the essence fields, the fact keys, retraction or the marketing render updates the section it changes. No excuse comments were found in this part of the slice.
