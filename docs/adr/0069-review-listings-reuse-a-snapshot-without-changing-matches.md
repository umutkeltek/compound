# ADR-0069: Review listings reuse a snapshot without changing matches

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/reviewartifact/queue_equivalence_test.go`, `internal/reviewartifact/queue_hypothesis_legibility_test.go`, `internal/reviewartifact/queue_listing.go`, `internal/reviewartifact/queue_malformed_test.go`, `internal/reviewartifact/queue_systemic_test.go`, ADR-0008

## Context

These choices explain the behaviour of `internal/reviewartifact` at `15c030566`. ADR-0008 moves the original wording here.

## Decision

### Check directory snapshots against independent reads

From `internal/reviewartifact/queue_equivalence_test.go:18-23`

> buildQueueEquivalenceFixture plants one crowded review area (the shape that
> made the per-item directory re-reads quadratic) plus a small second area and
> a nested area. Items carry every sidecar the queue reads (markdown, extras,
> owner results, briefs, resolutions) and every work-binding shape: none, one,
> a superseded chain, a digest drift, a name with glob meta characters, and a
> malformed glob pattern.

From `internal/reviewartifact/queue_equivalence_test.go:77-78`

> Rewrite the core review after binding: the head no longer binds
> the current bytes, so the queue must report digest drift.

From `internal/reviewartifact/queue_equivalence_test.go:96-97`

> Names that are glob patterns: "[x]" matches only the letter x, so its
> binding is never found by the glob; "bad[" is a malformed pattern.

From `internal/reviewartifact/queue_equivalence_test.go:113-116`

> TestQueueDirectoryListingMatchesPerItemReads compares Queue (one directory
> listing per call) with the reference path (every item re-reads its
> directory) byte for byte. Losing an extra path, a binding, a binding error,
> a warning or a row fails it.

From `internal/reviewartifact/queue_equivalence_test.go:171-172`

> TestQueueReadsEachReviewDirectoryOnce proves the cost cut: the listing holds
> one entry per directory that holds a queued item, however many items it has.

From `internal/reviewartifact/queue_equivalence_test.go:189-191`

> TestArchivedExtraPathsByDirectoryMatchesFullScan compares the grouped lookup
> with the full archive-index scan for items in several directories, with
> archived siblings, look-alike stems, other kinds and duplicate originals.

From `internal/reviewartifact/queue_equivalence_test.go:218`

> Duplicate original paths: byOriginal keeps the last, the scan sees both.

### Explain blocked hypotheses in plain language

From `internal/reviewartifact/queue_hypothesis_legibility_test.go:8-13`

> TestQueueGroupActionProductHypothesisLegibility is the W5 J9-R3G
> read-for-the-operator red falsifier: when a queue group is the
> product-hypothesis area, the generic "owner has not exposed a safe action
> for this decision group" copy is illegible. The queue must surface a plain
> "approve to give the loop real evidence" sentence instead.
> Other areas keep the original fail-closed copy so we don't drift.

From `internal/reviewartifact/queue_hypothesis_legibility_test.go:32-33`

> The product-hypotheses line is the one a tired operator sees on a
> starved loop; it must read as plain language, not jargon.

### Cache directory results only where glob behaviour is preserved

From `internal/reviewartifact/queue_listing.go:10-17`

> queueDirListing remembers each review directory's listing for one Queue
> call. Without it every queued item re-read its own directory twice (once for
> sidecar extras, once for its work-binding glob), so an area with n files cost
> O(n^2) directory entries. One listing per directory per call is also a more
> consistent snapshot: every item in a directory sees the same files.
>
> A nil listing is the reference path: it reads the directory every time, as
> the queue did before, so tests can compare both on the same home.

From `internal/reviewartifact/queue_listing.go:31-32`

> readDir is os.ReadDir, answered once per directory per listing. The error is
> remembered too, so a failing directory fails every caller the same way.

From `internal/reviewartifact/queue_listing.go:45-49`

> glob is filepath.Glob answered from the remembered listing when it can be
> answered exactly: the pattern is well formed, only its last element has
> meta characters, and the directory listed without error. It then matches
> the same names with the same filepath.Match in the same sorted order Glob
> uses. Every other case is delegated to filepath.Glob itself.

From `internal/reviewartifact/queue_listing.go:79`

> cleanQueueGlobDir mirrors path/filepath's cleanGlobPath on non-Windows hosts.

From `internal/reviewartifact/queue_listing.go:91`

> queueGlobHasMeta mirrors path/filepath's hasMeta on non-Windows hosts.

### Keep malformed evidence visible without hiding other items

From `internal/reviewartifact/queue_malformed_test.go:15-28`

> TestQueueSkipsMalformedArtifactWithWarning is the red-first falsifier for
> one foreign file taking down the whole review queue.
>
> The queue walks every `*.json` under COMPOUND_HOME/reviews and decodes each
> into a JSON object. A lane that preserves evidence next to a review (here a
> checksum list written as a top-level JSON array, inside a nested evidence
> directory) put a file the queue cannot decode into that tree. Before the
> fix, Queue returned that one parse error for the whole walk, so every
> command that loads reviews (attention, reviews, narrate, the console's
> Decide panel) exited 1 and showed the operator nothing.
>
> The contract pinned here: a file that is not a JSON object is skipped, the
> report carries exactly one warning per skipped file naming its path, and
> every well-formed review is still listed with its fields intact.

From `internal/reviewartifact/queue_malformed_test.go:112-114`

> TestQueueSkipsMalformedArchivedArtifactWithWarning covers the same contract
> for `--include-archived`: an archived copy that no longer decodes must not
> fail the listing of every live review.

### Summarize a blocker only when all groups agree

From `internal/reviewartifact/queue_systemic_test.go:43-46`

> (b) A group whose member carries a partial (invalid-identity) bundle exposes
> no group action; queueGroupAction preserves the exact fail-closed reason on
> the group, and the console gate reads the partial bundle as authority-
> unavailable.

From `internal/reviewartifact/queue_systemic_test.go:70-73`

> (c) When every group in the queue is blocked for one identical reason (here:
> no producer seeded an owner authority bundle), the projection surfaces one
> systemic blocker with the affected group count, while each group keeps its
> legacy action for non-authority consumers.

From `internal/reviewartifact/queue_systemic_test.go:99-102`

> (d) When the groups do not all share one reason -- here one group is
> actionable (a signed, current, allowed bundle) while another is authority-
> blocked -- no single banner can stand in for them, so the systemic blocker
> stays absent.

## Consequences

Compare cached results with independent reads, including unusual filenames and archived evidence.
