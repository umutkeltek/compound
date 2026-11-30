# ADR-0018 Typed knowledge notes live in the finding home

Accepted.

## Context

Agents saved private notes with `compound finding record`, but no agent was
ever shown them: a finding is evidence, never ambient recall. Work that spans
products, channels and campaigns needs the opposite for a small, typed subset
of notes: what the operator said, what was tried, what failed, and what an
agent only guessed, shown to the next agent when related work starts.

## Decision

A finding may carry an optional `knowledge` block: the kind of statement
(objective, instruction, decision, idea, suggestion, assumption, observation,
result), who said it (`operator` with his exact words and a source, or
`agent:<name>`), how sure it is, when the thing happened, a review date, an
outcome for results, links (`contradicts`, `supports`, `supersedes` with a
correction) and facets (product, problem, audience, offer, channel,
experiment, moment, competitor, area, pipeline, objective, campaign).
Dimensions, weights, aliases and staleness defaults are data
(`internal/finding/knowledge_facets.yaml`, overlay
`COMPOUND_HOME/config/knowledge-facets.yaml`).

The record stays in the finding home. No new store and no new package:
`internal/finding` validates who may say what, writes a derived index
(`indexes/finding-knowledge.jsonl`, rebuildable at any time) and reads an
optional read-only outside feed (`state/knowledge-projection.jsonl`) written by
private tools. `internal/contract` owns one recall function used by
`compound orient --brief`, `compound memory prompt-check`, the record
acknowledgement and `compound finding recall`. It scores facets (with rarity),
words, meaning (`knowledge:<id>` in the brief's meaning index) and one hop
through a shared non-product facet, then time and kind. It keeps a campaign or
experiment note inside its scope, hides superseded notes, flags stale, disputed
and conflicting notes, flags notes from another product, and mixes the result
so his statements cannot crowd out evidence.

The brief shows these notes in their own section with a reason per line,
inside their own 1,500-byte room; the brief cap rises from 6,000 to 7,500
bytes by exactly that room. With no matching note the brief is byte-for-byte
what it was. Each brief logs which notes it showed, why, the recall time and
the bytes added.

## Consequences

A typed note is shown as labelled evidence with its source. It is still never
a promoted Claim and never a ledger byte; promotion stays the governed memory
door. A finding without the block behaves exactly as before and is never shown
in a brief. The index is a projection: losing it costs one rebuild, and
`compound finding doctor` reports parity between the home and the index.
