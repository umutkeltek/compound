# ADR-0039: The corpus index commits through its manifest; shards, model pins, refresh and sources

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/corpus/incremental_index.go`, `internal/corpus/index.go`, `internal/corpus/shard_access.go`, `internal/corpus/shard_compaction.go`, `internal/corpus/model_revision.go`, `internal/corpus/refresh.go`, `internal/corpus/source_roots.go`, `internal/corpus/configure.go`, `internal/corpus/conversation.go`, `internal/corpus/*_test.go`, ADR-0008

## Context

The corpus index is written incrementally into immutable vector shards and refreshed on a schedule from approved sources. Its code and tests carried, as comments, the reasons for the commit order, the shard read gate, model digest pins, the refresh outcome rules and the source boundaries. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from.

### The manifest is the commit point; vector shards are immutable

From `internal/corpus/incremental_index.go:23-25`:

> The manifest is the commit point. Immutable hash-addressed vector shards are
> published first; interrupted writes cannot change an already visible index.
> Legacy vectors.json stays available for rollback and is migrated only once.

From `internal/corpus/incremental_index.go:28-29`:

> Injectable only at the filesystem durability boundary: a failed directory
> sync must prevent a manifest from acknowledging new vector storage.

From `internal/corpus/incremental_index.go:86-87`:

> Include every input used by body resolution and the embedding prefix.
> Source paths themselves are provenance; only their title affects embedding.

From `internal/corpus/incremental_index.go:113-114`:

> Empty normalized transcripts must be explicitly attested; a legacy
> missing chunk record is not an ingestion checkpoint.

From `internal/corpus/incremental_index.go:137`:

> In-place bodies are mutable and have no immutable custody identity.

From `internal/corpus/incremental_index.go:243-244`:

> Metadata inventory is reconciled on every pass. No vector or body reads
> and no index writes are needed when the committed generation is complete.

From `internal/corpus/incremental_index.go:260-261`:

> Each shard has at most 1/256 of the vector hash space. Only changed
> shards are replaced, and duplicates address the same semantic vector.

From `internal/corpus/incremental_index.go:347-348`:

> Cached metadata can come from an interrupted legacy partial build.
> Rehydrate only that item's body when its vector is actually missing.

From `internal/corpus/incremental_index.go:397`:

> identity is configuration, manifest atomically commits the shard set.

From `internal/corpus/incremental_index.go:637-638`:

> The embedder's identity includes dimensions, but the manifest also
> carries the explicit embedding record on each item.

From `internal/corpus/index.go:467-468`:

> The caller owns either the writer lease or a short snapshot-reader lease.
> Never sample another mutable manifest after selecting the generation.

### The shard access gate and compaction

From `internal/corpus/shard_access.go:15-17`:

> The writer's long refresh lease serializes producers. This independent gate
> protects only manifest-to-shard loading and short collection, so queries can
> keep reading the committed generation while a provider call is in flight.

From `internal/corpus/shard_access.go:43-45`:

> Read-only consumers never create a lock. An absent gate is a legacy layout:
> compaction must remain disabled until a disabled writer has initialized the
> gate and all old/unleased consumers have been reloaded and independently read back.

From `internal/corpus/shard_access.go:83-84`:

> Collection never waits behind readers. A busy read is retained debt, not an
> invitation to unlink a path that the sampled manifest still needs.

From `internal/corpus/shard_compaction.go:15-17`:

> This is configuration, not an attestation that old readers are gone. Enabling
> requires the existing Work Action/Receipt and RuntimeBinding/native readback
> path plus an independent consumer census. Unknown/old readers keep it false.

From `internal/corpus/shard_compaction.go:46-48`:

> Called only by the existing index writer, after successful complete durable
> publication (including unchanged complete generations). No source body,
> manifest, vectors.json rollback file, or vector entry is removed.

From `internal/corpus/shard_compaction_test.go:318`:

> The long writer/inference lease must not exclude snapshot queries.

### Model digest pins

From `internal/corpus/model_revision.go:21-31`:

> ModelDigest pins model weights without changing the historical embedding
> identity or index directory. Legacy vectors can only be bound prospectively.
> model_digest_binding=prospective does not attest the weights that produced old
> cached vectors. Only an explicit rebuild replaces them with guarded requests.
> Pinned writes use the existing immutable vector shards, including one-time
> legacy migration without re-embedding. Queries validate the exact loaded
> identity and manifest, then consume only the shard map from that manifest.
> Before/after inventory checks detect observed model swaps, not an atomic or
> cryptographic attestation of provider internals (including a swap back between
> the two checks). Metadata belongs to the existing operator config and index;
> no new service, registry or recovery authority is introduced.

From `internal/corpus/model_revision.go:126-127`:

> A genuinely absent unbound legacy identity is handled by the existing
> index/probe path. A configured pin may not masquerade as a bound query.

From `internal/corpus/model_revision.go:133`:

> Validate the exact metadata whose immutable shards the reader will consume.

### Refresh: deadline, hard failures and fair order

From `internal/corpus/recall_flow_test.go:58-59`:

> A new reader must use owned snapshots after loss of the original file,
> while refresh reports loss instead of claiming up-to-date coverage.

From `internal/corpus/refresh.go:16-17`:

> RefreshTimeout is the native refresh deadline and the age beyond which an
> unfinished attempt cannot be reported as still refreshing.

From `internal/corpus/refresh.go:79-85`:

> hardRefreshStatuses are lane outcomes where a refresh could not do its job:
> the configuration is invalid, nothing could be captured, the captured bodies
> could not be indexed, the status could not be written, or the run was cut
> short. Every other non-ok lane status (capture_incomplete from refused
> symlinks, sources deleted after capture, oversized or deferred files;
> backfilling; empty) means the lane captured and indexed everything it is
> allowed to, and the report carries that limit in the open.

From `internal/corpus/refresh.go:96-100`:

> Failed reports whether a scheduled refresh must exit non-zero: a lane hit a
> hard failure, or no lane is configured. A degraded report whose lanes are
> only partial captures is a successful run with visible limits, not a failed
> one; treating it as failed made every unattended cycle red in a home where a
> source root holds a symlink or a transcript was deleted after capture.

From `internal/corpus/refresh.go:117-119`:

> readRefreshCoverage preserves the last observed coverage while distinguishing
> an unfinished attempt whose native deadline passed. This is a read-only
> projection: a killed writer cannot finalize its own receipt.

From `internal/corpus/refresh.go:152-154`:

> refreshLanesByAge gives skipped and newly configured sources their turn after
> a bounded pass. Failed sources win ties with completed sources from the same
> pass; older unattempted sources still retain their turn. The caller's order is unchanged.

From `internal/corpus/refresh.go:197-198`:

> This source was not attempted. Keep its previous receipt and age
> instead of marking skipped work freshly checked.

From `internal/corpus/refresh.go:201-202`:

> Retain observed coverage while recording the attempt before any
> expensive capture. A crash cannot monopolize the next pass.

From `internal/corpus/refresh.go:306-307`:

> Costs and partial progress are observed even when preparation,
> a later provider batch, or publication fails.

From `internal/corpus/refresh.go:387-388`:

> RefreshDue is read-only and cheap enough for a post-tool hook. Errors do not
> authorize work. A stopped or failed refresh remains visibly stale.

From `internal/corpus/refresh.go:398-400`:

> RefreshTrigger reports both general readiness and a change to an exact
> terminal source since its last non-failed coverage. One failed or overdue
> lane can make a normal refresh due but cannot qualify another source for handoff.

From `internal/corpus/refresh_exit_test.go:5-9`:

> A scheduled refresh is judged by Failed(), not by the headline status: a
> refused symlink or a source deleted after capture leaves a lane
> capture_incomplete and the report degraded, yet the lane captured and indexed
> everything it may, so the run succeeded. Only hard lane failures (or no lanes
> at all) make the run fail.

### Approved sources and conversation views

From `internal/corpus/configure.go:11-12`:

> Configure merges an explicit approved-source inventory into the existing
> engine configuration. Call through governed execution, as for corpus index.

From `internal/corpus/conversation.go:13-14`:

> conversationText is a derived retrieval view, never a replacement for custody.
> Keep speaker/time attribution; exclude reasoning, system prompts and tool payloads.

From `internal/corpus/conversation.go:168-169`:

> Metadata belongs to its native record family. A foreign context/source shape
> must not make an otherwise valid visible message unreadable.

From `internal/corpus/conversation.go:185-187`:

> The native adapter declares custody views in stable SQLite provenance. Keep
> their owned source bodies outside the retrieval cache; normalization remains
> empty if a caller explicitly inspects one through ChunkItem.

From `internal/corpus/ingestion_recovery_test.go:172`:

> Metadata shapes are intentionally unlike the native SQL projection header.

From `internal/corpus/native_conversation_test.go:280-281`:

> An explicitly approved second account/archive copy has the same native
> IDs/text but a distinct database namespace, even with a different name.

From `internal/corpus/source_roots.go:23-24`:

> This explicitly approved inventory command supplies paths only; bodies
> still pass the source snapshot, symlink, privacy and custody boundaries.

From `internal/corpus/source_roots.go:53-54`:

> A root nested under another would observe the same path twice using
> different source namespaces. Refuse ambiguity rather than duplicate it.

From `internal/corpus/source_roots_test.go:111-114`:

> WaitDelay bounds the caller, but the intentionally inherited-pipe fixture
> must also observe its own bounded child exit before returning to a runner.
> Signal 0 is read-only; no process is terminated and a recycled PID can
> only make this cleanup fail closed, never signal unrelated work.

## Consequences

The code carries no comment that points here; this record points at the code. A change to one of these decisions updates the section it changes. One test comment stood in for an assertion that is not there; it was deleted and filed as issue #77 (https://github.com/umutkeltek/compound-private/issues/77).
