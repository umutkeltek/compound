# ADR-0037: Corpus chunk text is re-derived from one verified body, and owned bodies never fall back

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/corpus/chunk.go`, `internal/corpus/index.go`, `internal/corpus/chunk_text_test.go`, `internal/corpus/owned_corpus_test.go`, ADR-0008

## Context

The corpus index keeps vectors and chunk identities, never chunk text. Its code and tests carried, as comments, the reasons for how text is recovered from the body, which statuses a hit can carry, the one integrity check that indexing and querying share, and why an owned body never falls back to its original path. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from.

### Chunk text statuses: a bad body degrades one hit

From `internal/corpus/chunk.go:301-303`:

> ChunkTextStaleSource means the live source file no longer matches the file_hash
> recorded at index time. Returning text derived from a re-chunk in this state
> would silently diverge from what was actually embedded, so no text is returned.

From `internal/corpus/chunk.go:305-307`:

> ChunkTextSuppressedPrivate means the manifest item is privacy=private and the
> caller did not opt in (includeText=false). Text flows into an agent's context and
> onward to a model provider; a path does not — that is why suppression is the default.

From `internal/corpus/chunk.go:309-313`:

> ChunkTextSourceUnavailable means the source file could not be read. Items are
> body_policy=source_in_place: the body lives OUTSIDE COMPOUND_HOME and can be moved
> or deleted at any time without the index knowing. That is an expected state of the
> world, not a query failure — one unreadable body must degrade its own hit, never
> abort the whole search.

From `internal/corpus/chunk.go:315-319`:

> ChunkTextStaleIndex means the index was written under a different chunk schema
> than this binary produces. The file_hash gate cannot see this drift: the source
> can be byte-identical while the chunker that split it has changed, so ordinal N
> today need not be the ordinal N that was embedded. Re-derived text would then be
> text that was never indexed — a wrong answer that looks right.

From `internal/corpus/chunk_text_test.go:120-123`:

> TestCorpusChunkTextStaleIndexIsRefused covers the drift the file_hash gate cannot
> see: the source is byte-identical, but the index was written by a different chunk
> schema. Re-chunking with today's chunker would then hand back text for an ordinal
> that was never embedded under that ordinal — a plausible-looking wrong answer.

From `internal/corpus/chunk_text_test.go:252-256`:

> TestCorpusMissingSourceDegradesOneHit guards a regression this feature could reintroduce.
> Items are body_policy=source_in_place: the body lives OUTSIDE COMPOUND_HOME and can be
> moved or deleted without the index knowing. Resolving text must therefore degrade the
> single affected hit, never abort the search — before this guard, one deleted file made
> the whole query return an error and the lane became unsearchable.

From `internal/corpus/owned_corpus_test.go:834-837`:

> TestOwnedSnapshotStatusesRemainClosedEnum keeps the corpus failure surface
> closed and named: the resolver exposes exactly the statuses the wire
> contract advertises, no more, no fewer. Lifted out of the resolver
> because a regression here is silent on the happy path.

### Resolving a chunk id back to its text

From `internal/corpus/chunk.go:329-358`:

> ResolveChunkText re-derives a chunk's text from its source. The corpus index never
> persists chunk text (vectors.json is chunk_id -> floats only), so recovering it means
> re-reading the file named in the manifest and re-chunking it with the manifest's
> deterministic chunk config — the same config that produced the indexed chunk.
>
> chunkID is "<item_id>#<ordinal>" as produced by ChunkItem/Query. Resolution:
>  1. Split chunkID into item_id + ordinal.
>  2. Find the manifest item by item_id.
>  3. Schema gate: if the manifest's prefix_schema_version is not this binary's, the
>     chunker has changed under the index — return ChunkTextStaleIndex with no text.
>  4. Current-item privacy gate: when a lane is supplied, apply the same
>     predicate used by index and query before any body access. Governed private
>     text is suppressed before a read unless includeText is explicit; malformed
>     labels fail closed. Omitted lane keeps the legacy source_in_place posture.
>  5. Body source dispatch (the new seam):
>     - body_policy=source_in_place: read the file at item.source_ref. The body lives
>     OUTSIDE COMPOUND_HOME and can be moved/deleted; that is expected and degrades
>     this hit to ChunkTextSourceUnavailable.
>     - body_policy=owned_snapshot: read the artifact bytes via home.ArtifactStore.
>     The artifact is the source — fall-back to SourceRef would hide custody
>     corruption, so missing/corrupt/wrong-size/wrong-hash artifacts each fail
>     closed (no text, never silent).
>  6. Drift gate: sha256 the resolved bytes and compare to item.file_hash. On mismatch,
>     return ChunkTextStaleSource with no text.
>  7. Re-chunk with the manifest's chunk config; bounds-check ordinal against the result.
>
> homePath is the COMPOUND_HOME that owns the artifact store. It is REQUIRED for
> body_policy=owned_snapshot (the resolver fails closed if it is empty); for
> body_policy=source_in_place it is ignored, so legacy call sites that build a Manifest
> directly (and have no home) keep working unchanged.

From `internal/corpus/chunk.go:368-370`:

> Checked before any source read: chunk-schema drift is a property of the manifest
> alone and invalidates every re-derivation below, so reporting a per-file state
> (unreadable, changed) first would send the operator after the wrong repair.

From `internal/corpus/chunk.go:405-407`:

> Degrade this hit, do not fail the query — see ChunkTextSourceUnavailable /
> ChunkTextStaleSource. The FileHash half of the three-way invariant was
> already enforced inside readItemBodyBytes (shared with the index path).

From `internal/corpus/chunk.go:417-418`:

> Preserve the legacy source_in_place ordering and degradation contract:
> its body availability/integrity state is observed before suppression.

### One body seam and the three-way invariant

From `internal/corpus/chunk.go:425-446`:

> readItemBodyBytes is the production body-resolution seam. It returns the
> raw bytes (one source of truth for both indexing and query) plus a per-hit
> refusal status when the body cannot be served verbatim. It never falls
> back across body_policy: an owned_snapshot item never reads from SourceRef,
> and a source_in_place item never reads from the artifact store.
>
> All owned-body consumers MUST enforce the same three-way invariant before
> any byte reaches the embedder (index path) or the body resolver (query
> path): BodyRef digest == sha256(bytes), sha256(bytes) == FileHash, and
> BodyBytes <= 0 || len(bytes) == BodyBytes. The previous index path only
> checked the first two, which let a BodyRef-valid artifact whose FileHash
> disagreed with the actual bytes still produce chunk hashes that no
> manifest would later recognize. FileHash is enforced here for both
> body_policies so the index path and the query path share one gate.
>
> The status value returned here is what the caller (index or query) maps
> onto its own failure surface — ChunkTextSourceUnavailable / ChunkTextStaleSource
> for the corpus query path; an error for the index path, where missing body
> bytes cannot be embedded.
> readSourceInPlaceBody is the narrow source-byte seam used by the resolver.
> Keeping it distinct from artifact reads makes the privacy boundary directly
> falsifiable without weakening artifact-store integrity checks.

From `internal/corpus/chunk.go:476-480`:

> Map the artifact-store failure mode to the corpus failure surface:
>   - file gone at the artifact path → source_unavailable
>   - bytes at the path don't match the ref's claimed hash → stale_source
> Both close; neither widens to SourceRef. The "manifest is corrupt"
> gate is the sourceobs doctor's job; the resolver just refuses the hit.

From `internal/corpus/chunk.go:486-487`:

> BodyBytes, when present in the manifest, must match the artifact's
> exact byte length — the same invariant sourceobs's doctor enforces.

From `internal/corpus/chunk.go:500-512`:

> matchRecordedBodyHash enforces the FileHash half of the three-way
> invariant shared by every owned-body consumer: sha256(bytes) must equal
> the recorded FileHash. BodyRef digest is already verified upstream
> (artifact store for owned_snapshot; nothing in source_in_place) and
> BodyBytes is checked in the calling branch. This is the single gate the
> index and query paths share — centralizing it here prevents a future
> caller from forgetting one half and silently embedding drift.
>
> A blank/empty FileHash ALWAYS fails closed (stale_source). The corpus
> layer never trusts a hashless manifest half — a missing hash either
> signals a malformed manifest on the sourceobs side or a previously
> trusted body policy that has since tightened. Either way the resolver
> must refuse, never widen by accepting "no claim".

From `internal/corpus/index.go:370-373`:

> Indexing must surface missing/corrupt/wrong-size bodies as a hard error
> rather than a per-hit refusal: the embedder cannot chunk empty bytes,
> and a silent skip would leave a partial index behind. The corpus query
> path keeps using readItemBodyBytes' refusal statuses directly.

From `internal/corpus/owned_corpus_test.go:172-174`:

> TestOwnedSnapshotIndexRefusesBodyBytesMismatch proves the positive-size
> half of the owned-body invariant is enforced before the index calls its
> rented embedder, not only when query later rehydrates text.

From `internal/corpus/owned_corpus_test.go:193-195`:

> TestOwnedSnapshotNonPositiveBodyBytesStaysCompatible pins the manifest
> compatibility rule: older writers without a positive byte count still rely
> on BodyRef and FileHash integrity and must remain indexable.

From `internal/corpus/owned_corpus_test.go:339-345`:

> TestOwnedSnapshotBodyHashAndSizeMismatchFailClosed proves the manifest
> triplet (BodyRef/BodyBytes/FileHash) gates the resolver: a recorded
> BodyBytes that disagrees with the actual artifact bytes fails closed
> (matching the doctor sourceobs rule), and a BodyRef whose stored bytes
> don't match the declared FileHash fails closed the same way. A missing
> artifact inside that mismatch path is reported as source_unavailable
> rather than silently producing text from anywhere else.

From `internal/corpus/owned_corpus_test.go:377-379`:

> Mutate the corpus manifest in the index dir directly — the query path
> resolves body via the CORPUS manifest's item (not the sourceobs
> manifest), so the persisted triplet is what the resolver audits.

From `internal/corpus/owned_corpus_test.go:406-421`:

> TestOwnedSnapshotIndexRefusesFileHashMismatch closes the gap the index
> path left open: readItemBodyBytes (used by Index) previously validated
> only BodyRef-digest + BodyBytes, so a manifest whose FileHash disagreed
> with the actual artifact bytes would silently embed a hash-less chunk
> stream the doctor would later call out as drift. The same three-way
> invariant (BodyRef digest == sha256(bytes) == FileHash, plus BodyBytes)
> must hold on the indexing path too — otherwise the chunk hashes
> persisted under source_manifest_ref carry no provenance guarantee.
>
> Falsifier: a BodyRef that is VALID (store.Get returns the artifact
> bytes cleanly because ref's hex digest matches the file's sha256) but
> whose FileHash disagrees with those same bytes. Index MUST refuse —
> the embedder must not see bytes the manifest refuses to claim. The
> Query path is covered by the existing TestOwnedSnapshotBodyHashAndSizeMismatchFailClosed
> (this fixture's failed Index leaves the previous valid persisted
> manifest intact, so an additional Query assertion would test nothing new).

From `internal/corpus/owned_corpus_test.go:437-439`:

> Mutate FileHash only — the artifact at the path is still byte-identical
> to what BuildOwnedSourceManifest captured, so store.Get will succeed and
> BodyBytes still matches. ONLY the FileHash disagrees with sha256(bytes).

From `internal/corpus/owned_corpus_test.go:465-469`:

> TestOwnedSnapshotIndexRefusesEmptyFileHash is the second half of the
> three-way invariant: an owned manifest whose FileHash is blank cannot
> be indexed either. The corpus resolver never trusts a hashless manifest
> half — a missing FileHash is malformed (BuildSourceManifest always sets
> one) and must fail closed on both the index and query paths.

### An owned body is the source; no fallback to SourceRef

From `internal/corpus/owned_corpus_test.go:1-12`:

> owned_corpus_test.go covers the corpus ↔ sourceobs seam for
> body_policy=owned_snapshot. The half-change required by the packet:
> compound-owned SourceManifest bodies (held under COMPOUND_HOME/artifacts)
> must feed hash-verified corpus chunks, survive the original SourceRef
> disappearing, and fail closed on missing / corrupt / wrong-hash / wrong-size
> artifacts. The other body_policy=source_in_place behavior must remain
> untouched. Item-level privacy stays the final gate, so a private
> owned_snapshot is suppressed by default just like a private source_in_place.
>
> Red-first falsifiers named in the packet, all expected to fail against
> the untouched base (readItemBody refuses any body_policy other than
> source_in_place; ResolveChunkText reads from item.SourceRef).

From `internal/corpus/owned_corpus_test.go:27-31`:

> seedOwnedSnapshotLane builds a corpus lane over a single
> body_policy=owned_snapshot manifest item (id=item_owned). The original
> source file is written into a private temp dir and survives the function
> return — tests that want to prove source-loss resilience call
> removeOwnedSource(fixture) after seeding.

From `internal/corpus/owned_corpus_test.go:99-104`:

> TestIndexOwnedSnapshotAfterOriginalDeleted is the load-bearing seam test:
> once the SourceRef is gone, indexing must still succeed because the body
> is held in COMPOUND_HOME's artifact store, not the original path. The
> resulting manifest must cite the existing SourceManifest authority ref
> (no identity drift) and the embedder must receive the exact owned bytes
> (same chunk hashes as a same-body source_in_place index would have).

From `internal/corpus/owned_corpus_test.go:126-128`:

> Identity is unchanged: the corpus manifest still cites the SourceManifest
> authority ref recorded when the owned manifest was written. Owned body
> custody is a content-addressed augment, not a new meaning owner.

From `internal/corpus/owned_corpus_test.go:214-216`:

> TestOwnedSnapshotQueryRehydratesAfterOriginalDeleted proves the query
> path resolves chunk text from the owned body alone — the SourceRef may
> be gone forever and we still get exact chunk text with text_status=ok.

From `internal/corpus/owned_corpus_test.go:239-249`:

> TestOwnedSnapshotMissingOrCorruptArtifactFailsClosed nails the fail-closed
> invariant: completed custody means the owned body IS the source. A missing
> or corrupt artifact must surface a per-hit status (source_unavailable on
> the query path; the index path must error out), never a silent fallback to
> the SourceRef — that fallback would hide custody corruption.
>
> One subcase ("source_still_readable") deliberately leaves the SourceRef on
> disk AND pointing at the ORIGINAL body bytes, then corrupts the artifact.
> If a future change ever wired owned_snapshot to fall back to SourceRef,
> this case would silently succeed and surface the canary text. Today it
> refuses: the SourceRef is unreachable from the corpus resolver.

From `internal/corpus/owned_corpus_test.go:281-282`:

> SourceRef still readable AND the original body bytes are on disk
> — a future fallback would silently surface fallbackCanary text here.

From `internal/corpus/owned_corpus_test.go:299-302`:

> KEEP the SourceRef readable in all cases — this is the load-bearing
> property that proves the resolver never falls back to it. The
> "source_still_readable" subcase asserts the canary text never
> appears on the wire; the others assert refusal too.

From `internal/corpus/owned_corpus_test.go:308-311`:

> Indexing over a missing or corrupt artifact MUST fail closed —
> the manifest claims body_bytes that no longer match the artifact,
> so re-embedding would either drop the item or rewrite it. Silent
> fall-through would hide custody corruption.

From `internal/corpus/owned_corpus_test.go:317-320`:

> Query path: the pre-existing manifest still points at the
> (now-missing/corrupt) artifact. Hit text must NOT be served; the
> status must report the right refusal reason; the fallback canary
> must never appear on the wire (no SourceRef fallback).

From `internal/corpus/owned_corpus_test.go:487-493`:

> TestBlankOrUnknownBodyPolicyRefusesSourceRefRead proves the corpus
> resolver does not silently widen BodyPolicy=="" or any unknown policy
> to source_in_place. The prior seam treated "" as a synonym (the legacy
> default), which let a malformed or omitted BodyPolicy field read
> SourceRef bytes — exactly the kind of drift the owned-body fix should
> not regress. Blank / unknown policies must fail closed: no read of
> SourceRef, no embed, no chunk hash produced.

From `internal/corpus/owned_corpus_test.go:537-538`:

> Indexing MUST refuse — a blank/unknown policy must not reach the
> embedder. Refusal here proves SourceRef is never read.

### source_in_place reading stays as it was

From `internal/corpus/owned_corpus_test.go:742-745`:

> the seam widening source_in_place's contract: a body_policy=source_in_place
> item must continue to read from its SourceRef (NOT from any artifact
> store), and the existing source-loss + drift semantics must hold byte-for-byte.
> Owned body is additive — it does not replace or constrain in-place.

From `internal/corpus/owned_corpus_test.go:783-785`:

> Source deletion: must keep the current source_unavailable behavior —
> the corpus layer does NOT promote in-place items to owned_snapshot
> just because the index succeeded once.

From `internal/corpus/owned_corpus_test.go:804-806`:

> Byte-identity of FileHash gate: an in-place body whose live bytes
> diverge from the recorded hash must still return stale_source, exactly
> as before — no behavioral drift.

## Consequences

The code carries no comment that points here; this record points at the code. A change to one of these decisions updates the section it changes.
