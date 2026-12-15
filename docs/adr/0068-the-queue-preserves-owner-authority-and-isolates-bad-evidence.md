# ADR-0068: The queue preserves owner authority and isolates bad evidence

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/reviewartifact/completed_status_test.go`, `internal/reviewartifact/owner_result_fold_test.go`, `internal/reviewartifact/queue.go`, ADR-0008

## Context

These choices explain the behaviour of `internal/reviewartifact` at `15c030566`. ADR-0008 moves the original wording here.

## Decision

### Check every terminal word

From `internal/reviewartifact/completed_status_test.go:66-69`

> TestQueueOKStatusSetCoversEveryTerminalWord pins the whole OK set, so a
> future status word cannot be added to the writers while the queue silently
> keeps billing it to the operator. Each entry here is a status some producer
> in this repo actually writes to mean "finished".

### Only terminal owner results close a plan

From `internal/reviewartifact/owner_result_fold_test.go:84-86`

> TestQueueKeepsPlanOpenWithoutTerminalOwnerResult pins the other edge: a
> result that is not terminal (still running) and a plan with no result at all
> both stay open. The fold must never hide a retirement that has not happened.

### Keep queue grouping and warnings separate from permission to act

From `internal/reviewartifact/queue.go:40-43`

> Warnings names files under the review root that were skipped because
> they are not a JSON object (foreign evidence, a truncated write). One
> such file must not hide every valid review; each warning carries the
> path and the parse error. Additive and optional, like SystemicBlocker.

From `internal/reviewartifact/queue.go:48-50`

> SystemicBlocker names one reason that blocks the whole decide surface at once.
> It is a projection convenience, not a new authority: the per-group blocked
> reason it summarizes is still computed the same fail-closed way.

From `internal/reviewartifact/queue.go:56-61`

> systemicNoAuthorityReason is the fail-closed reason a group carries no owner
> authority bundle an authority-aware surface can act on: none was seeded, the
> action is unsigned, the bundle is partial, or it is no longer current. All of
> these parse to nothing on the console and stamp one identical face, so this
> string matches the console's wording exactly and one banner can stand in for
> many identical cards.

From `internal/reviewartifact/queue.go:83-84`

> QueueGroup is the operator-level review projection: one card per decision
> shape, with item details still available through Items/member_ids.

From `internal/reviewartifact/queue.go:151-154`

> ReviewResolutionRevision is an opaque owner-computed fingerprint of the
> complete rendered QueueItem plus its area. Clients carry it back when
> recording a synthetic Park/Dismiss disposition; they never reconstruct
> it from a selective subset of fields.

From `internal/reviewartifact/queue.go:157-161`

> Brief is the generic, propose-only decision-brief translation attached
> from the `<id>.brief.json` sidecar, if one exists and is valid — for
> EVERY area (see loadDecisionBriefSidecar in brief.go). It never affects
> Status/Band/Readiness above; a brief that tries to inject those fields
> is rejected outright (see ParseDecisionBrief's strict decode).

From `internal/reviewartifact/queue.go:163-165`

> Warnings carries item-level problems that do not block the item itself
> from queueing (e.g. an invalid `.brief.json` sidecar) — distinct from
> BlockedReason, which explains why the ITEM's own action is blocked.

From `internal/reviewartifact/queue.go:167-169`

> WorkBinding is the current append-only owner-work companion for this
> sealed review artifact. The queue only loads provenance here; active work
> authority is resolved later by reviewqueue against the current work store.

From `internal/reviewartifact/queue.go:176-177`

> Action is a non-mutating operator hint attached by the domain owner that
> knows how a review artifact is safely consumed.

From `internal/reviewartifact/queue.go:191-192`

> DecisionCard is a read-only, operator-facing explanation of a review item.
> It is deliberately generic so renderers do not parse owner-specific payloads.

From `internal/reviewartifact/queue.go:220-221`

> Queue scans COMPOUND_HOME/reviews for review artifacts. It never mutates
> artifacts, owner files, ledgers, or promotion state.

From `internal/reviewartifact/queue.go:226-228`

> queue builds the report. A nil listing re-reads a directory for every item
> that asks (the reference path the same-output tests compare against);
> Queue passes a fresh per-call listing so each review directory is read once.

From `internal/reviewartifact/queue.go:290`

> Sidecars and historical rows must use one fresh archive snapshot per queue.

From `internal/reviewartifact/queue.go:319-320`

> Recount refreshes queue counters after domain annotators adjust item status or
> readiness. The queue is read-only; this mutates only the projection.

From `internal/reviewartifact/queue.go:376-377`

> RefreshSystemicBlocker recomputes only the authority-aware group blocker
> after a caller stamps post-Recount domain batch actions.

From `internal/reviewartifact/queue.go:494-500`

> emptyGroupActionReason is the W5 J9-R3G plain-language fallback the queue
> surfaces when a group has no owner-side safe action. Most areas keep the
> exact legacy wording; the product-hypotheses area — the one a tired operator
> sees when a starved product's draft is waiting on their review — gets a
> sentence that says what the operator is being asked to review and what
> concrete move gets the loop evidence-shaped. The replacement stays below the
> shared eighth-grade readability ceiling (see internal/reviewartifact/readability_test.go).

From `internal/reviewartifact/queue.go:508-517`

> groupConsoleBlockedReason returns the reason an authority-aware surface (the
> operator console) cannot act on a group, or "" when the group carries a
> complete, current owner authority bundle (allowed → act now, held → decide
> now: both are operator-decidable). It mirrors the console's fail-closed gate
> so one systemic reason can summarize many identical cards. queueGroupAction
> still exposes an unsigned legacy SafeBatchAction for non-authority consumers,
> so the authority requirement is read back here rather than from the
> batch-construction TerminalReason: a missing action, an unsigned action, a
> partial bundle, and a non-current bundle all parse to nothing on the console
> (authorityIdentity fails closed on the last three) and share one reason.

From `internal/reviewartifact/queue.go:529-532`

> computeSystemicBlocker returns a non-nil summary only when every group in the
> queue is blocked for one identical reason. A single decidable group, or two
> groups blocked for different reasons, leaves it nil so the console keeps
> rendering per-card reasons. It never fabricates an actionable state.

From `internal/reviewartifact/queue.go:793-797`

> BatchAction, when set, overrides the default per-item-action-derived
> SafeBatchAction with a real run/area-scoped batch verb. Domain
> packages set this only when they can prove the underlying batch
> command is safe for every member of the group (e.g. a panel run
> whose status already permits apply).

From `internal/reviewartifact/queue.go:801-805`

> GroupSummaryFunc composes a group's operator-facing sentence from the
> already-built QueueGroup (area, count, band, sample). Domain packages
> register one per area whose template documents a distinct "group:"
> line. Grouping several items must not just repeat the first item's
> singular sentence.

From `internal/reviewartifact/queue.go:810-811`

> RegisterGroupSummary wires an area's group-sentence template into the
> shared queue projection. Call it from a domain package's init().

From `internal/reviewartifact/queue.go:950-955`

> Missing, invalid, or retired-generic card: derive the plain-language
> card (what/why/one action) from the payload so every queued item —
> including artifacts written before derivation existed — reads
> specifically. The card the operator sees is projection-derived, so
> summary_source says so; the debt counters keep tracking cards the
> writer did not author.

From `internal/reviewartifact/queue.go:982-983`

> The owner already ran this plan to completion; the plan's frozen birth
> status is not a decision the operator still owes.

From `internal/reviewartifact/queue.go:1007-1010`

> malformedReviewArtifactError marks a `*.json` file under the review root
> that does not decode into a JSON object: foreign evidence (a checksum list
> written as a top-level array) or a truncated write. It is the only loader
> error the queue tolerates; every other read or sidecar error still fails.

From `internal/reviewartifact/queue.go:1092-1097`

> attachArchivedReviewExtraPathsByDir is attachArchivedReviewExtraPaths with
> the archive entries grouped by review directory first, so each item scans
> only the archived reviews of its own directory instead of the whole index.
> archivedReviewExtraPaths keeps only review entries whose directory equals
> the item's directory and sorts its result, so handing it just that group
> returns the same paths.

### SystemicBlocker never changes the schema version

From `internal/reviewartifact/queue.go:34-38`

> SystemicBlocker is set only when EVERY group in the queue is blocked for
> the exact same reason (e.g. no producer currently seeds an owner authority
> bundle). It lets a console render one banner instead of stamping the same
> jargon on every card. It is additive and optional: it never changes
> SchemaVersion, and consumers that ignore it see the unchanged projection.

### A bad file outside the requested area is skipped silently

From `internal/reviewartifact/queue.go:1023-1025`

> skippedMalformedArtifact reports whether err is a malformed review artifact
> the queue must skip, and the warning to record for it. A file outside the
> requested area is skipped silently: that listing would not show it anyway.

## Consequences

Keep warnings visible while processing valid reviews. A shared blocker is a summary and grants no authority.
