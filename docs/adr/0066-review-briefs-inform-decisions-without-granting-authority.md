# ADR-0066: Review briefs inform decisions without granting authority

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/reviewartifact/authority_seed.go`, `internal/reviewartifact/brief.go`, `internal/reviewartifact/brief_test.go`, ADR-0008

## Context

These choices explain the behaviour of `internal/reviewartifact` at `15c030566`. ADR-0008 moves the original wording here.

## Decision

### Producers supply the authority for their own actions

From `internal/reviewartifact/authority_seed.go:12-15`

> ActionAuthoritySeedSpec is filled by the domain producer that owns an
> action's exact capability, target, mutation, recovery, and proof semantics.
> The shared review layer supplies no generic review capability and never
> guesses these fields.

From `internal/reviewartifact/authority_seed.go:40-42`

> AuthoritySeedWorkID returns the producer's source work when available, then
> the explicit binding source/fallback. It chooses identity only; liveness and
> terminal fallback selection remain centralized in reviewqueue.

From `internal/reviewartifact/authority_seed.go:56-57`

> SeedActionAuthority attaches a producer-owned ActionIntent and authority
> context. It returns an error instead of attaching a partial seed.

### Briefs carry cited choices for display only

From `internal/reviewartifact/brief.go:12-18`

> DecisionBriefSchemaVersion is the schema for the read-only, propose-only
> decision-brief sidecar (<artifact-id>.brief.json). A brief is a prepared
> TRANSLATION of an underlying review artifact for the operator console — it
> NEVER mutates the artifact's status/band, never applies an option, and is
> never itself counted as a review or adjudication (see queue.go's
> coreReviewJSON suffix list and the propose-only falsifier tests in
> brief_test.go).

From `internal/reviewartifact/brief.go:21-27`

> DecisionBrief is the generic, area-agnostic sidecar payload a preparing
> agent session (claude code / codex / claude-zai / opencode / switchback
> lanes) writes next to a review artifact. Every field here is display
> material for the console; none of it can move the underlying artifact's
> status or band — the queue annotator that attaches a Brief to a QueueItem
> only ever reads these fields, never "status"/"band"/etc, and rejects any
> payload that carries a field outside this schema (see ParseDecisionBrief).

From `internal/reviewartifact/brief.go:40-42`

> DecisionBriefFinding is one cited observation. EvidenceRef is REQUIRED — a
> finding without one makes the whole brief invalid (evidence-ref-required,
> see ParseDecisionBrief).

From `internal/reviewartifact/brief.go:48-51`

> DecisionBriefOption is one operator choice. CommandArgv is copy/display
> material ONLY in this slice — the console never wires it into
> /api/decision/execute; execution stays with the existing decision-registry
> allowlist (see console/src/lib/decide-model.ts).

From `internal/reviewartifact/brief.go:60-61`

> DecisionBriefRecommendation is the preparing session's own lean — never
> auto-applied (decisions-down law: the system prepares, the operator decides).

From `internal/reviewartifact/brief.go:68-75`

> ParseDecisionBrief strictly decodes a `.brief.json` sidecar payload and
> validates it. It rejects any field outside the schema (a brief that injects
> "status"/"band"/anything else is invalid, never silently ignored — the
> first line of defense for the propose-only falsifier) and returns
> human-readable warnings for a well-formed-but-incomplete brief (missing
> evidence refs, missing provenance). The returned *DecisionBrief is non-nil
> ONLY when the brief is fully valid; callers must attach the warnings either
> way so the operator can see why a brief was dropped.

From `internal/reviewartifact/brief.go:119-121`

> loadDecisionBriefSidecar reads and validates the `<stem>.brief.json`
> sidecar next to a review artifact, if any. A missing sidecar is not an
> error — it just means the item has no brief yet.

From `internal/reviewartifact/brief.go:135-139`

> DecisionBriefJSONSchema returns the versioned, inline JSON-Schema-shaped
> description of compound.decision_brief.v0.1 for `compound reviews
> brief-plan` to hand a preparing agent session verbatim. It is the ONE place
> the shape is described so the plan packet and ParseDecisionBrief can never
> drift silently apart.

From `internal/reviewartifact/brief.go:199-202`

> DecisionBriefProposeOnlyWarnings are the propose-only constraints repeated
> verbatim on every brief-plan packet so a preparing agent session cannot
> miss them regardless of harness (claude/codex/opencode/switchback all
> consume the same plain JSON plan).

### Missing briefs leave the queue unchanged

From `internal/reviewartifact/brief_test.go:217-221`

> TestQueueItemWithoutDecisionBriefRendersUnchanged is the no-brief-renders-
> as-today falsifier: an item with NO `.brief.json` sidecar must carry
> neither a "brief" nor a "warnings" key at all (not merely null/empty) —
> the JSON shape for every pre-existing review artifact stays byte-for-byte
> what it was before this packet landed.

## Consequences

A visible recommendation does not authorize execution. Validate the producer action separately.
