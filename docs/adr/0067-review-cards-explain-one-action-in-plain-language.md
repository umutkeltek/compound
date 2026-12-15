# ADR-0067: Review cards explain one action in plain language

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/reviewartifact/band_terminal_status_test.go`, `internal/reviewartifact/derived_card_test.go`, `internal/reviewartifact/operator_card.go`, `internal/reviewartifact/operator_card_test.go`, ADR-0008

## Context

These choices explain the behaviour of `internal/reviewartifact` at `15c030566`. ADR-0008 moves the original wording here.

## Decision

### Readiness must not hide status drift

From `internal/reviewartifact/band_terminal_status_test.go:30-32`

> TestBandForStatusCompletedWithReadiness pins the masked path as a control:
> readiness "no_action" must keep banding filed after the status switch is
> retired to the owner.

### Replace generic text while keeping one action

From `internal/reviewartifact/derived_card_test.go:66-68`

> TestDerivedOperatorCardDegradesPastMachineSyntax feeds free-text fields
> full of banned machine syntax and unreadable jargon: the ladder must still
> return a validating, eighth-grade card that never echoes the syntax.

From `internal/reviewartifact/derived_card_test.go:129-130`

> TestDerivedOperatorCardActionLadder pins the one-concrete-action ladder:
> next_action wins, then the first exposed action label, then the review verb.

From `internal/reviewartifact/derived_card_test.go:197-200`

> TestQueueReplacesLegacyGenericSummaryOnLoad is the operator-visible
> regression test for artifacts already on disk: a record whose stored card
> is the retired generic sentence is re-derived at load, so the queue, the
> attention report, and the daily digest all show a specific card.

### Prefer owner language and degrade to a valid sentence

From `internal/reviewartifact/operator_card.go:26-31`

> SanitizeFragment is the shared sentence-hygiene pass every operator-card
> template funnels through (via ShortLabel/PlainLabel): it strips
> [bracketed] machine tags (e.g. "[synthetic]", "[session PRIVACY...]") that
> leak into free-text fields such as a target's raw summary, then collapses
> whitespace. It never truncates; ShortLabel owns truncation, at a word
> boundary, so an ellipsis never lands mid-token.

From `internal/reviewartifact/operator_card.go:37-38`

> OperatorCard is the plain-language surface every core review artifact must
> carry for operator queues and console projections.

From `internal/reviewartifact/operator_card.go:55-56`

> ValidateOperatorCard enforces the S1 operator sentence grammar checks that
> can be validated mechanically at the writer seam.

From `internal/reviewartifact/operator_card.go:173-174`

> SetOperatorCard applies a validated card to a queue item. Annotators use it
> when they refine lifecycle state after the writer-created card is loaded.

From `internal/reviewartifact/operator_card.go:192-193`

> BandForStatus gives queue readers a deterministic fallback band. Domain
> writers and annotators should set a more specific band for hold/report cases.

From `internal/reviewartifact/operator_card.go:221-228`

> DerivedOperatorCard composes the plain-language card for a core review
> artifact whose writer authored none: it states WHAT the record is, WHY it
> sits in front of the operator, and ONE concrete action — derived from the
> record's own payload, never a generic placeholder. Every candidate is gated
> by ValidateOperatorCard and the eighth-grade readability ceiling, degrading
> deterministically (record title → plain area → "review record") until one
> passes, so the returned card always validates and always reads at or below
> the ceiling.

From `internal/reviewartifact/operator_card.go:250-252`

> Terminal rung: constant prose that passes both gates by construction.
> Reachable only when the area itself is pathological; it still states
> what, why, and one action.

From `internal/reviewartifact/operator_card.go:261-262`

> derivedContextLabel plain-language-izes the area, degrading to "Review"
> when the label would carry banned machine syntax.

From `internal/reviewartifact/operator_card.go:271-273`

> derivedTitleClause lifts the record's own title-ish first clause to name
> WHAT the artifact is, capped at 90 runes so the fused sentence stays inside
> the 160-rune summary cap.

From `internal/reviewartifact/operator_card.go:297`

> derivedReasonClause reduces blocked_reason to a short plain clause.

From `internal/reviewartifact/operator_card.go:305-308`

> derivedSummaries fuses WHAT and WHY into one sentence per (what × why)
> candidate, ordered most specific first. The why clause comes from the
> record's own status/readiness/blocked_reason; each why has a shorter
> fallback that drops the free-text clause.

From `internal/reviewartifact/operator_card.go:326`

> review_required, unknown, and anything unclassified: the honest ask.

From `internal/reviewartifact/operator_card.go:334-335`

> derivedUnlocks names ONE concrete action, most specific first: the record's
> own next_action, then its first exposed action label, then the review verb.

From `internal/reviewartifact/operator_card.go:350-351`

> plainUnlockText scrubs free text into unlock grammar: one line, no question,
> at most 90 runes.

From `internal/reviewartifact/operator_card.go:371-375`

> LegacyGenericCardSummary reports whether summary is the retired generic
> fallback sentence ("…: a new record needs your read.") that pre-derivation
> writers stamped on cardless records. Queue loads re-derive those cards from
> the payload so the operator never sees the placeholder again — including on
> artifacts already written to disk.

From `internal/reviewartifact/operator_card.go:409-410`

> no whitespace within the limit (one long token), fall back to a
> hard cut rather than exceed max.

### Keep machine syntax and broken words out of cards

From `internal/reviewartifact/operator_card_test.go:9-11`

> grammarBanlist mirrors the exact regex ValidateOperatorCard enforces (S1
> falsifier, spec console-legibility-design-spec.md section 2 G3): no raw ids,
> key=value pairs, paths, or file extensions in operator-facing text.

From `internal/reviewartifact/operator_card_test.go:32-34`

> This is the exact input shape that produced the "clas…" mid-word bug:
> a long free-text summary carrying a bracket tag, truncated to 34 runes
> (the surface field's cap in the panel comparison template).

From `internal/reviewartifact/operator_card_test.go:65-67`

> TestOperatorCardGrammarFalsifier is the shared falsifier every fixed/new
> template must pass: no template output may match the banlist regex, and
> none may exceed the 160-char sentence cap (spec section 2 G1/G3).

### Why the derived card must always validate

From `internal/reviewartifact/derived_card_test.go:94-96`

> TestDerivedOperatorCardAlwaysValidates sweeps hostile payload shapes: the
> composer may never hand back a card that fails ValidateOperatorCard, or
> Write would refuse to persist records it previously accepted.

## Consequences

Fallback text must pass the same grammar as an authored card. Check both readiness and terminal status.
