# ADR-0057: A project contract is imported additively; it owns where a product runs and how it is released, never how it is positioned

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/product/project_contract.go`, `internal/product/product.go`, `internal/product/contract_additive_test.go`, `internal/product/deployment_test.go`, `internal/product/product_test.go`, ADR-0008

## Context

A source-in-place project contract is read from a product's checkout and imported into the product registry. The code and tests carried, as comments, the reasons for what the contract may write, where deployment facts land, and why an unknown place stays unknown. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from. When the same comment stood in several files, it appears once with every place listed.

### A project contract owns place and release, not positioning

From `internal/product/contract_additive_test.go:36-38`:

> curatedRegistryBundle is the market-facing record a person curates: the
> positioning and privacy posture a product is sold on, and the store identity
> other readers resolve it by.

From `internal/product/contract_additive_test.go:68-74`:

> TestContractImportNeverOverridesCuratedProductFacts is the depth test for the
> contract importer's authority. A project contract is the authority for where a
> product runs and how it is released, not for how it is positioned: its notes
> are a repo summary and data.classification is a storage class. Importing it
> onto a curated product must add the deployment and the new identifiers while
> leaving every curated fact — positioning, privacy posture, and each surface,
> channel, alias, and identifier already recorded — exactly as it was.

From `internal/product/contract_additive_test.go:133-137`:

> TestContractImportLeavesAContestedFactUnderReview: a fact with an open review
> is hidden from the current claims, so an importer that only reads those sees
> an empty slot and supersedes it with the contract's narrower value — dropping
> recorded refs and closing the review without anyone deciding it. The contract
> must leave a contested slot alone and still add what it owns.

From `internal/product/contract_additive_test.go:206-208`:

> TestContractImportSeedsMarketFactsForANewProduct keeps the contract useful on
> its own: a product nothing else describes still gets a positioning and
> privacy posture from its contract.

From `internal/product/contract_additive_test.go:230-232`:

> TestCuratedImportStillReplacesItsOwnFacts: the additive rule belongs to the
> contract source only. A curated registry import remains the owner of market
> facts and replaces them, or a correction could never land.

From `internal/product/product.go:87-88`:

> contractSourced marks a bundle built from a source-in-place project
> contract. Apply imports such a bundle additively; see additiveContractBundle.

From `internal/product/product.go:798-808`:

> additiveContractBundle folds a contract-sourced bundle onto what the ledger
> already records for its product. A project contract is the authority for
> where a product runs and how it is released. It is not the authority for how
> the product is positioned — its notes are a repository summary and
> data.classification is a storage class — and it does not know the surfaces,
> channels, aliases, identifiers, or owner other writers recorded. So its import
> adds and never removes: those sets are unioned with the current record, the
> recorded owner is kept, a contested fact is left under review, and
> positioning and privacy posture are seeded only when nothing records them yet.
> It returns the merged bundle, the predicates to leave untouched, and the
> entity identifiers already registered.

From `internal/product/product.go:830-832`:

> A fact under review is hidden from Claims(), so its slot reads empty here.
> Superseding it would drop the recorded value and close the review with no
> one deciding it; the contract leaves every contested slot untouched.

From `internal/product/project_contract.go:291-293`:

> No TasteProfile, Essence, Forms, or Learned: a project contract
> declares where a product runs, not its taste or market essence, so
> its import never writes or supersedes taste.* or essence.* facts.

### Deployment comes only from the contract and keys on the product entity

From `internal/product/deployment_test.go:49-52`:

> TestProjectContractCarriesDeployment is the depth test for the import seam:
> the contract's deployment block must survive into the bundle. Before this
> slice the struct had no deployment field at all, so the block parsed and was
> silently discarded — a green import that taught an agent nothing.

From `internal/product/deployment_test.go:79-82`:

> TestDeploymentClaimsKeyOnProductEntity is the namespace-join test. Deployment
> facts used to land on a bare-slug entity written by internal/authority while
> product facts landed on product:<slug>, so no reader could join them. Every
> deployment claim must key on the product entity.

From `internal/product/product.go:118-123`:

> Deployment is where a product actually runs and how it gets there. Surfaces
> answer "where is it sold"; Deployment answers "where does it run" — the
> question an agent asks before touching a release. It is imported from the
> source-in-place project contract only: Compound never infers a place or a
> deploy command, because an invented place aims a real command at the wrong
> machine. An empty Place means unknown, and unknown is the useful answer.

From `internal/product/product.go:133-135`:

> ReleaseIdentity is the product-owned destination identity used by release
> planning. It is imported into Compound claims; release planning never reads
> a legacy registry or product repository to reconstruct these fields.

From `internal/product/product.go:1999-2002`:

> Deployment claims key on p.ID like every other product claim. That is the
> whole point: these facts previously landed on a bare-slug entity written by
> internal/authority, so `product:<slug>` and a bare `<slug>` were two entities
> and no reader could join them. A product with no known place emits nothing.

From `internal/product/product_test.go:363-364`:

> Deployment reaches the store under the product entity, not a parallel
> bare-slug one — the join that lets a reader answer "where does this run".

### Unknown stays unknown: no fabricated place, no placeholder command

From `internal/product/deployment_test.go:133-136`:

> TestUnknownDeploymentStaysUnknown is the honesty test. A product with no
> resolvable place must report nothing rather than inherit a plausible host: a
> fabricated place hands an agent a deploy command aimed at the wrong machine,
> which is strictly worse than an absent answer.

From `internal/product/deployment_test.go:166-169`:

> TestPlaceholderDeploymentFieldsAreDropped covers contracts that fill the
> deployment block with "unknown". The place is real, so the product is still
> reported as deployed, but a placeholder must never reach an agent as though
> it were a method or a command to run.

From `internal/product/project_contract.go:389-395`:

> projectDeployment derives where the product runs. The place is the runtime
> authority, falling back to the source host — the same resolution
> internal/runtimebinding already performs on this contract shape, kept
> identical so the two readers cannot disagree about one product's host. When
> neither resolves to a real name the deployment stays empty; the method and
> command are carried only alongside a place, since a command without a
> machine is an invitation to run it on the wrong one.

From `internal/product/project_contract.go:414-416`:

> concreteValue drops placeholder text real contracts carry ("unknown", "tbd",
> "none"). An absent field reads as "not known here, go ask"; a field that says
> "unknown" reads as an answer, and an agent can act on an answer.

### The place falls back to the source host and keeps its host syntax

From `internal/product/deployment_test.go:152-154`:

> TestDeploymentPlaceFallsBackToSourceHost covers the common contract shape
> where runtime authority is absent but the source host is the machine that
> actually runs the thing — the same fallback internal/runtimebinding uses.

From `internal/product/deployment_test.go:192-196`:

> TestDeploymentPlacePreservesHostSyntax guards the join key with
> the services registry (compound://registries/services), which addresses
> hosts by dotted name such as `edge.example`. Running
> the place through the product-id normalizer would yield `edge_example` and
> silently break that join.

From `internal/product/project_contract.go:424-429`:

> normalizePlaceID lowercases a host or platform name while preserving the
> punctuation that makes it addressable. It deliberately does not reuse
> normalizeIDPart: that collapses `.` to `_`, which would turn a dotted host
> such as `edge.example` into `edge_example` and break the join with the
> services registry (compound://registries/services). A generic value
> ("unknown", "none") yields "".

### Contract intake reads the checkout and the author's aliases

From `internal/product/project_contract.go:75-77`:

> LoadProjectContractBundle adapts infra-os-style project/release contracts into
> the existing Product registry bundle. It is source-in-place intake only:
> analytics and causality still enter through ProductSignal.

From `internal/product/project_contract.go:110-113`:

> The directory the contract was read from is the product's checkout on
> this machine. source.authority.path names the authority host's path,
> which is often a different machine, so only this one lets an agent
> standing in the checkout ask "which product is this?".

From `internal/product/project_contract.go:338-341`:

> projectAliases renders the contract's project.aliases as names. Contracts
> write them as plain strings, and a name containing ": " arrives from YAML as a
> one-entry map ("Bar Exam: State Law Reference"); both are the author's alias,
> so the map is joined back into the text they typed rather than dropped.

## Consequences

The code carries no comment that points here; this record points at the code. A change to the additive import, the deployment fields or the place resolution updates the section it changes. No excuse comments were found in this part of the slice.
