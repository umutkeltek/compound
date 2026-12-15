# ADR-0055: Visual campaigns are work artifacts checked against exact bytes, and their measurement never pools strata

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/product/visual_campaign.go`, `internal/product/visual_campaign_check.go`, `internal/product/visual_campaign_cli.go`, `internal/product/visual_campaign_measure.go`, `internal/product/visual_campaign_view.go`, `internal/product/visual_campaign_test.go`, ADR-0008

## Context

A visual campaign compiles store pictures from dated platform requirements, checks the rendered files and measures picture experiments. The code and tests carried, as comments, the reasons for keeping campaigns as work artifacts, binding evidence to bytes and keeping each measured stratum apart. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from. When the same comment stood in several files, it appears once with every place listed.

### Campaigns are work artifacts and the compiler is pure

From `internal/product/visual_campaign.go:3-5`:

> Campaigns are work artifacts, not another work queue or product registry. The
> compiler is deliberately pure: a rented executor chooses scenes and renders;
> Compound checks exact inputs/outputs and imports observations through Signal.

From `internal/product/visual_campaign_cli.go:15-16`:

> RunCampaignCLI is read-only. JSON results are work artifacts; preparation does
> not create a second campaign authority in COMPOUND_HOME or publish anything.

From `internal/product/visual_campaign_view.go:31-32`:

> CampaignView contains no filesystem locator. Indices resolve against the
> requested WorkEnvelope's attachments again for every image request.

From `internal/product/visual_campaign_view.go:98-99`:

> Read through a pinned root descriptor. Every component must be clean and
> non-symlink; Root also enforces containment during traversal and races.

### Requirements and attestations are evidence bound to exact bytes

From `internal/product/visual_campaign.go:61-62`:

> Requirements are supplied from dated platform evidence, never guessed from
> an app name or a permanent hardcoded phone-size table.

From `internal/product/visual_campaign.go:117-118`:

> These are explicit evidence-backed attestations, not machine-computed taste
> scores. The checker reports who supplied them and binds them to exact bytes.

From `internal/product/visual_campaign.go:165`:

> all callers use validated, finite JSON values

From `internal/product/visual_campaign_check.go:64`:

> Decode pixels as well: a valid header is not evidence of a complete file.

From `internal/product/visual_campaign_check.go:70`:

> Inspect channel/transparency metadata, even if all alpha values are opaque.

From `internal/product/visual_campaign_test.go:302-303`:

> Compile directly: checking old assets would already fail on a changed
> prompt hash, hiding a missing metric admission guard.

### Measurement keeps strata apart and evidence bound to the export

From `internal/product/visual_campaign_measure.go:19-20`:

> One report is one locale/target stratum. Deliberately do not pool locales,
> acquisition channels or unrelated platform experiments into a fake A/B test.

From `internal/product/visual_campaign_measure.go:35`:

> unique randomized users; one Bernoulli outcome each

From `internal/product/visual_campaign_measure.go:51-53`:

> Platform adapters normalize their export into this evidence document before
> measurement. Counts and assignment identity must agree with the observed row;
> callers cannot cite arbitrary bytes while supplying different counts.

From `internal/product/visual_campaign_measure.go:56`:

> source must be empty here

From `internal/product/visual_campaign_measure.go:74-76`:

> Frozen experiments use their registered launch snapshot. Expiry today
> must not rewrite history, and checks after assignment cannot prove launch
> readiness retroactively.

From `internal/product/visual_campaign_measure.go:112-113`:

> Preserve the actual export bytes' identity; an evidence URL alone cannot
> detect a report replaced in place. Intake remains evidence, not promotion.

From `internal/product/visual_campaign_measure.go:144`:

> Newcombe independent proportions interval, using Wilson score bounds.

From `internal/product/visual_campaign_measure.go:172`:

> descriptive input confidence is not posterior P(winner)

## Consequences

The code carries no comment that points here; this record points at the code. A change to campaign inputs, checks or measurement updates the section it changes. No excuse comments were found in this part of the slice.
