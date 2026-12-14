# ADR-0024: The operator model is served with its rules whole

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/tooltopology/operator_model.go`, `internal/tooltopology/operator_model_sections_test.go`, `internal/hook/session_pack.go`, ADR-0008, ADR-0023

## Context

The operator model is the private file of standing rules that every harness gets at session start. Its code carried the reasons for its size rules as comments. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from.

### What the operator model is

From `internal/tooltopology/operator_model.go:12-15`:

> Operator model: the operator's standing preferences and decisions, written
> once as private runtime state under COMPOUND_HOME and served to every
> harness at session start beside the door map, so no harness needs its own
> partial copy. It is never tracked in a repository.

### A missing operator model is silent

From `internal/tooltopology/operator_model.go:31-35`:

> ServeOperatorModel returns the operator-model block for a session start, or
> "" when the file is absent, unreadable or blank. Unlike the door map it is
> silent when missing: most installs never write one, so absence is the
> normal state, not a gap to announce. The output is a pure function of the
> file bytes.

### Rules are served whole; background gives way

From `internal/tooltopology/operator_model.go:19-24`:

> MaxOperatorModelBytes is the budget for background sections: past it
> they are left out and named, while every rule section is served whole.
> The hard ceiling on the whole session-start text is not this number: the
> hook composes the text at runtime (ServeOperatorModelWithin gives the
> model the room the ceiling leaves), and only there may late rule
> sections give way.

From `internal/tooltopology/operator_model.go:70-73`:

> backgroundHeadingWords open a section heading that describes rather than
> rules: who he is, background, notes. Every other section, including one
> with a heading this list does not know, is a rule and is always served
> whole, so a miss serves more, never less.

From `internal/tooltopology/operator_model.go:110-116`:

> renderOperatorModel trims trailing whitespace and serves the model whole
> when it fits MaxOperatorModelBytes. When it does not, it keeps every rule
> section (and the text before the first section) whole, adds background
> sections in file order while they fit, and names each section it left
> out, with its size, in one closing line. It never cuts inside a section.
> unread counts file bytes past the read limit; the closing line names them
> too.

From `internal/tooltopology/operator_model_sections_test.go:17-21`:

> The operator's rules reach agents whole. A rule section that sits past the
> old byte cap (as his standing decisions do) is served in full, no rule is
> cut by an "N bytes omitted" line, and only sections that are background,
> not rules, are left out when the budget is short. Each one left out is
> named, so nothing is dropped silently.

### Serving within a smaller room

From `internal/tooltopology/operator_model.go:40-41`:

> ServeOperatorModelWithin is ServeOperatorModel held to room bytes; room <= 0
> means no limit beyond MaxOperatorModelBytes for background sections.

From `internal/tooltopology/operator_model.go:121-124`:

> renderOperatorModelWithin is renderOperatorModel held to room bytes when room
> is positive: the whole block, closing line included, stays within room.
> Past whole sections, every heading stays and each rule is served whole or cut
> ("… [S.R]"); rules leave from the end only below operatorRuleMinOpening.

From `internal/tooltopology/operator_model.go:350-351`:

> One more rule can shorten the "not served" list by more than it costs,
> so the size is not monotonic in the count: try the next few counts too.

### One session-start payload, rules first

From `internal/tooltopology/operator_model.go:194-200`:

> ServeSessionStart is the one session-start payload every harness receives:
> the operator model first, then the door map, one blank line apart when both
> exist. The operator's rules lead because a harness may keep only the start
> of a long hook output. `compound doors serve` and the full-pack session start
> call it, so a lane that only gets `doors serve` (no session hook) still
> receives the operator model; the on-demand session start composes the same
> parts within its ceiling (internal/hook composeSessionStart).

## Consequences

The code carries no comment that points here; this record points at the code. A change to one of these behaviours updates the section it changes. No excuse comments were found in this slice, so no issues were filed with this record.
