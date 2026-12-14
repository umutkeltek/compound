# ADR-0049: A platform change signal proposes a form and work for every product on its surface and runs nothing

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/product/signal_platform.go`, `internal/product/signal_platform_test.go`, ADR-0008

## Context

A platform change signal records an outside fact about a platform surface, such as a new device or a store rule. Intake turns it into proposed forms and work plans. The code and tests carried, as comments, the reasons for surface matching, idempotent intake and the contents of the work plan. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from. When the same comment stood in several files, it appears once with every place listed.

### A platform change names a surface, not a product, and only proposes

From `internal/product/signal_platform.go:26-31`:

> A platform_change signal is an external fact about a platform surface (a new
> device form factor, an SDK requirement, a store rule) with a date and its
> sources. Unlike a metric signal it names no product: intake finds every
> product on the surface and turns the signal into, per product, one proposed
> Form and one proposed work plan, plus one shared work plan for the machine
> prerequisites. Nothing executes; routing admits and assigns the work.

From `internal/product/signal_platform.go:139-141`:

> LoadPlatformChange reads path as a platform_change signal document. ok is
> false when the file is not one (unreadable, or another signal kind), so the
> caller can hand it to the metric-signal path unchanged.

From `internal/product/signal_platform.go:163-164`:

> ValidatePlatformChange refuses a document intake could not key or cite. The
> id becomes a form surface key, so it shares the form key alphabet.

From `internal/product/signal_platform.go:205-211`:

> IntakePlatformSignal turns a platform_change signal into a proposed Form and
> a proposed work plan for every product whose channels or surfaces name the
> signal's surface, and one shared work plan for its machine prerequisites. It
> is idempotent: an unchanged form is left alone, and a work plan whose
> contract is already recorded is not recorded again. A changed form delta
> supersedes the form (same fact slots, keyed by the signal id) and re-plans
> the product work. dryRun computes the same plan and writes nothing.

From `internal/product/signal_platform.go:394-396`:

> platformFormStatus compares the form the signal proposes with the form
> slots the product already holds. The status slot is not compared: a form a
> person moved past "proposed" stays where they put it until its delta changes.

From `internal/product/signal_platform.go:415-417`:

> recordPlatformForm writes the form.<signal id>.<stage>.* facts through the
> same capture and promote path the product registry uses; a changed value
> supersedes its own prior slot.

From `internal/product/signal_platform.go:583-585`:

> withPlatformContractRef binds the item to a digest of its contract, so a
> re-intake can tell an already-recorded plan from a changed one without
> comparing timestamps.

From `internal/product/signal_platform.go:614`:

> another writer's unreadable plan is not this intake's to judge

From `internal/product/signal_platform.go:621-623`:

> planPlatformWork records item as a proposed work create-plan through the
> work store's own writer (the one action-work-plan and release-work-plan
> use), unless the same contract is already recorded or the work was admitted.

From `internal/product/signal_platform.go:716-718`:

> RunPlatformSignalCLI is `compound product signal <platform_change.yaml>
> [--dry-run] [--json]`. handled is false when the arguments are not a
> platform_change document, so the metric-signal path keeps them.

From `internal/product/signal_platform.go:783-785`:

> TrySignalKinds handles the `product signal` inputs this package owns: a
> platform_change document, then a PostHog report export. It keeps
> cmd/compound a thin dispatcher; usage is productUsage() from the caller.

From `internal/product/signal_platform_test.go:394-396`:

> TestPlatformSignalCLILeavesOtherSignalDocumentsAlone: a metric signal
> document and flag-driven sources are not this door's; it declines them so
> the existing `product signal` path still owns them.

### An App Store product is on the ios surface

From `internal/product/signal_platform.go:323-328`:

> platformSurfaceAliases are the channel and surface-ref spellings that put a
> product on a signal surface besides the surface's own name. The ledger
> records channels and refs, not surface kinds, and this portfolio's App
> Store apps are iPhone apps, so the App Store channel and an App Store ref
> are what put a product on ios. No product field declares a platform (such
> as macOS-only) today, so nothing can exclude an App Store product from ios.

From `internal/product/signal_platform.go:333-337`:

> platformMatch reports which member of a product carries the surface, and
> the exact channel or surface ref that matched — or, with an empty entity,
> why none does. A product is on surface s when a channel is s or a surface
> ref is s or s:<id>; failing that, when a channel or ref is one of s's
> aliases. An exact match outranks an alias, so the reason is the strongest.

From `internal/product/signal_platform_test.go:464-469`:

> TestPlatformSignalCountsAppStoreAsIOS: the ledger records channels, not
> surface kinds, and this portfolio's App Store apps are iPhone apps, so an
> app_store channel or an appstore:/app_store: surface ref puts a product on
> the ios surface. The reason names the exact channel or ref that matched, an
> exact ios match outranks the App Store alias, and a web-only product is
> still skipped.

### The work plan carries the whole task contract

From `internal/product/signal_platform.go:448-450`:

> productRecipe is the product checkout's verified recipe: the commands its
> compound-proof.json declares, accepted only if the canonical proof gate's
> own parser accepts the declaration.

From `internal/product/signal_platform_test.go:279-283`:

> TestPlatformSignalWorkContractCarriesEssenceAcceptanceRecipeAndSources is the
> depth test for the task contract: the recorded plan (not the report) must
> carry the product id, the orient essence block, every acceptance line, the
> checkout's compound-proof.json command, the signal sources, and the shared
> prerequisite work id; a product without a checkout says so.

### How the platform signal tests are built

From `internal/product/signal_platform_test.go:26-27`:

> platformTestDocument is a platform_change signal for the ios surface with
> one machine prerequisite list, shaped like the iPhone Duo record.

From `internal/product/signal_platform_test.go:68-70`:

> seedPlatformProducts imports three products into a throwaway home: harbor
> (ios channel, declared essence, a checkout with compound-proof.json), beacon
> (an ios: surface ref, no essence, no checkout), and webby (web only).

From `internal/product/signal_platform_test.go:160-164`:

> TestPlatformSignalIntakeProposesOneFormAndWorkPerMatchingProduct is the
> acceptance test for S6: a platform_change signal for surface ios yields one
> proposed Form and one proposed work plan per product whose channels or
> surfaces name ios, exactly one shared prerequisite work plan, and a skipped
> row (with a reason) for the web-only product.

From `internal/product/signal_platform_test.go:227-229`:

> TestPlatformSignalIntakeIsIdempotentAndSupersedesAChangedDelta: re-running
> the same signal files nothing new; a changed form_delta supersedes the form
> in place (still one form per signal) and re-plans only the product work.

From `internal/product/signal_platform_test.go:352-355`:

> TestPlatformSignalCLIDryRunPrintsThePlanAndWritesNothing drives the
> `compound product signal <yaml> --dry-run` door: the JSON names matched,
> skipped (with reason), forms, and work items, and the home gains no plan
> and no form fact.

From `internal/product/signal_platform_test.go:411-412`:

> TestPlatformChangeDocumentValidation: the kind is strict — unknown fields
> and a delta without acceptance are refused before anything is read.

## Consequences

The code carries no comment that points here; this record points at the code. A change to surface matching, intake idempotence or the work plan contract updates the section it changes. No product field can keep an App Store product off the ios surface yet; that gap is issue #85.
