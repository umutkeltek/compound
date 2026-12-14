# ADR-0043: A product's record is its identity owner's record; aliases fill only what it leaves blank

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/product/growth.go`, `internal/product/growth_alias_positioning_test.go`, `internal/product/growth_test.go`, ADR-0008

## Context

One product can sit in the ledger under several spellings, each holding part of its record. The growth projection merges them into one group. Its code and tests carried, as comments, the rule for which member's record stands. ADR-0008 removes comments from code, so this record keeps that rule.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from. When the same comment stood in several files, it appears once with every place listed.

### One product, one identity owner

From `internal/product/growth.go:580-581`:

> lookup finds a known group without adding one, for sources that may
> name a product Compound does not know.

From `internal/product/growth.go:908-909`:

> growthGroups seeds one group per where-registry product (its members are the
> spelling variants of one product).

From `internal/product/growth.go:947-948`:

> The identity owner's rule, so app pages, `product where` and the work
> a piece of work records all use one name per app.

From `internal/product/growth.go:950-962`:

> A product's contract facts are read from the member the identity owner
> names, not from whichever member sorts first. The aliases of one product
> each hold part of its record — the registry bundle on one, a scratch
> project contract on another — and a first-wins merge over sorted slugs
> decides which record stands by how a name happens to be spelled.
>
> The canonical member's own record wins, because that member is the
> product's identity: its record is the product's record, and an alias's
> record never overrides it. When the canonical member records nothing
> for a predicate, another member's record is used, and the most recently
> recorded one wins, because a later record supersedes an earlier one.
> A predicate no member records stays absent, so the reader says nothing
> is on file instead of inventing an answer.

From `internal/product/growth.go:1000-1009`:

> claimWins reports whether candidate beats prior for one predicate of one
> product. The canonical member's record stands over an alias's; between two
> aliases the more recently recorded one stands. The canonical member is the
> product's identity, so its record is the product's record.
>
> A record that answers nothing is no record: "unknown" is how the ledger
> spells a field nobody filled in, and the reader treats it as missing
> evidence. Such a record must not stand over a member that does answer the
> question, or the product's own silence would hide a fact another member
> holds.

From `internal/product/growth.go:1014-1015`:

> The member that answers the question stands over the one that does
> not, whatever the identity order says.

From `internal/product/growth.go:1019-1020`:

> Neither answers; the canonical member's slot still stands, so the
> merge stays deterministic.

### How the identity tests are built

From `internal/product/growth_alias_positioning_test.go:11-15`:

> growthAliasFixture registers one product under two spellings: the canonical
> member carries the product's registry record, the alias member carries a
> scratch contract seed. It mirrors the shape a renamed product leaves in the
> ledger: two entity spellings of one product, each holding part of its
> record.

From `internal/product/growth_alias_positioning_test.go:22`:

> The alias member: a scratch contract seed, imported first.

From `internal/product/growth_alias_positioning_test.go:26`:

> The canonical member: the product's own registry record, imported later.

From `internal/product/growth_alias_positioning_test.go:32`:

> One alias declares the other as an alias, so the two join into one group.

From `internal/product/growth_alias_positioning_test.go:45-46`:

> The canonical member is the one the signal ledger names most, so the
> identity owner picks it.

From `internal/product/growth_alias_positioning_test.go:54-57`:

> A product's contract facts are read from the member the identity owner
> names. When the canonical member holds the product's record and an alias
> holds a generated contract seed, the canonical record is what the reader
> sees, however the two spellings sort.

From `internal/product/growth_alias_positioning_test.go:79-80`:

> The other spelling order must give the same answer: the fix cannot depend
> on which alias sorts first.

From `internal/product/growth_alias_positioning_test.go:83`:

> The canonical member sorts last, the alias first.

From `internal/product/growth_alias_positioning_test.go:100-101`:

> The canonical member's record stands even when it was recorded BEFORE the
> alias member's. Identity authority is not a recency contest.

From `internal/product/growth_alias_positioning_test.go:108`:

> The canonical member is imported first, so it holds the older seq.

From `internal/product/growth_alias_positioning_test.go:138-139`:

> When no member records a positioning, the reader says nothing is on file. It
> must not fall back to a neighbour product or invent an answer.

From `internal/product/growth_alias_positioning_test.go:147-148`:

> "unknown" is the recorded answer for a field nobody answered, so the
> reader must treat it as missing evidence, not as a positioning.

From `internal/product/growth_alias_positioning_test.go:165-166`:

> When the canonical member records no positioning of its own but an alias
> does, the alias record is used: the canonical's silence is not a veto.

From `internal/product/growth_alias_positioning_test.go:173`:

> The alias member records the positioning; the canonical member does not.

From `internal/product/growth_alias_positioning_test.go:205-206`:

> A product with no alias member at all reads its own record: the fix must
> not disturb the single-member case.

From `internal/product/growth_alias_positioning_test.go:221-223`:

> The canonical member's record stands for every contract fact, not only
> positioning. A product's essence read from the canonical member must not be
> replaced by an alias's.

From `internal/product/growth_test.go:144`:

> The hyphen spelling carries more rows, but the registry id still wins.

## Consequences

The code carries no comment that points here; this record points at the code. A change to how product groups form or which record stands updates this record. No excuse comments were found in this part of the slice.
