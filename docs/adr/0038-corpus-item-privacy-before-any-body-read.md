# ADR-0038: Corpus item privacy is decided from the current authority before any body read

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/corpus/config.go`, `internal/corpus/index.go`, `internal/corpus/query.go`, `internal/corpus/recall_hydration.go`, `internal/corpus/owned_corpus_test.go`, `internal/corpus/source_in_place_privacy_gate_test.go`, `internal/corpus/query_title_test.go`, ADR-0008

## Context

Corpus bodies flow into an embedder and into an agent's context. The code and tests carried, as comments, the reasons for the item-level privacy decision: where it runs, why it reads current privacy at query time, why the source_in_place gate is an explicit opt-in, and why hit titles are gated like text. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from.

### The source_in_place privacy gate is an explicit opt-in

**Changed 2026-12-15 (C-565, issue #78).** The quoted text below records the old default and no longer holds. `source_in_place_privacy_gate` is now three-way. Unset: the gate is on for every lane that is not `privacy: private` with a loopback embedder, so a private in-place item is refused before any read or embedding there. A `privacy: private` loopback lane keeps the old behaviour, because nothing it embeds leaves the machine. `true`: the gate is on in every lane. `false`: an explicit allowance for that one lane, the only way a private in-place item reaches a public lane's embedder. A "local" embedder means a `base_url` whose host is exactly `localhost`, `127.0.0.1` or `::1`, or a unix socket given as `unix:` with no host and an absolute path (`unix:///abs/path`, `unix:/abs/path`) or as a bare absolute path; a `unix:` form with a host, a relative path, or a path starting with `//` (including `unix:////host/socket`) is not local, and the path is judged after `path.Clean`, so `/a/..` (the root) is not local; an empty `base_url` with provider `ollama` or `local` uses the default `localhost` endpoint. `0.0.0.0`, other `127.x` addresses and every other host are not local: a private lane refuses them, and a public lane needs the explicit `false` above. Limit: the check reads the configured address only. A localhost listener that forwards requests to another machine passes it; that case is out of scope and the operator owns it. Tests: `TestProviderIsLocalAcceptsOnlyLoopbackNamesAndUnixSockets`, `TestSourceInPlaceDefaultPrivateItemByEmbedderAddress`, `TestSourceInPlaceDefaultNeverSendsPrivateItemToPublicLaneEmbedder`, `TestSourceInPlaceDefaultKeepsPrivateItemUsableInPrivateLocalLane`, `TestSourceInPlacePrivacyGateExplicitOffAllowsPrivateItemInPublicLane`, `TestSourceInPlacePrivateItemInPublicLaneRefusedByDefault`.


From `internal/corpus/config.go:42-53`:

> SourceInPlacePrivacyGate is an explicit opt-in that tightens the
> corpus resolver's body_policy=source_in_place seam in step with the
> owned_snapshot gate. Default false preserves the documented legacy
> behavior (BuildSourceManifest defaults source_in_place items to
> privacy=private while published quickstarts run public lanes — that
> contract is older than this gate). When true, a privacy=private
> source_in_place item is refused before any body read or embedder
> call unless the lane posture is private + local/loopback embedder,
> mirroring the owned_snapshot predicate. Public items and
> non-private lanes remain unaffected. There is no caller-side
> override: closing the seam is one shape — refuse, never
> widen.

From `internal/corpus/config.go:179-183`:

> SourceInPlacePrivacyGateEnabled reports whether the optional
> body_policy=source_in_place privacy gate is engaged for a lane. The
> check exists so callers (and tests) can phrase intent without poking
> the struct field directly — keeps the off-by-default contract visible
> at every seam.

From `internal/corpus/source_in_place_privacy_gate_test.go:1-24`:

> source_in_place_privacy_gate_test.go covers the explicit opt-in
> SourceInPlacePrivacyGate on LaneConfig. The default posture is off so
> documented legacy behavior — BuildSourceManifest emits source_in_place
> items with privacy=private while the published quickstart runs public
> lanes — keeps working unchanged. When the operator flips the gate on,
> the corpus resolver refuses a privacy=private source_in_place item
> unless the lane posture is privacy=private + local/loopback embedder,
> matching the predicate the owned_snapshot path already uses. The
> refusal happens BEFORE readItemBody is called, which is the load-bearing
> claim this evidence packet makes: zero private source_in_place bytes
> ever reach the rented embedder.
>
> Red-first falsifiers below are written against the unpatched semantics
> and the patched semantics in the same file. Each named scenario's
> "before / after" pair is explicit so a future change to the gate
> surface — widening, narrowing, or relocating — fails the falsifier
> that proves the contract it removed.
>
> Note on layering: a lane with privacy=private + non-local embedder is
> already refused by ValidateLaneConfig before our gate ever runs —
> that is a lane-level invariant. The gate's per-item job is the second
> layer, catching private source_in_place items inside a public lane
> posture that the lane validator admitted. Tests below stay inside the
> gate's jurisdiction so each can pin a single layer's contract.

From `internal/corpus/source_in_place_privacy_gate_test.go:40-46`:

> seedSourceInPlaceLaneForGate builds a single-item corpus lane over a
> body_policy=source_in_place manifest so each gate test can pin its
> own lane posture and embedder. Returns the lane, the embedder (so
> tests can assert the embedder was never invoked), and the body path
> (so a test can prove the gate ran before any read by removing it).
> itemPrivacy overrides BuildSourceManifest's default privacy=private
> so tests can pin both halves of the contract.

From `internal/corpus/source_in_place_privacy_gate_test.go:84-90`:

> TestSourceInPlacePrivacyGateDefaultOffAllowsLegacyQuickstart pins the
> load-bearing default-off contract: BuildSourceManifest defaults
> source_in_place items to privacy=private, and the published quickstart
> runs public lanes. With the gate off, indexing MUST succeed so the
> documented legacy behavior is preserved bit-for-bit. Any future change
> that flips the default to engaged would break this falsifier and
> therefore the quickstart — exactly what the audit packet forbids.

From `internal/corpus/source_in_place_privacy_gate_test.go:113-117`:

> TestSourceInPlacePrivacyGateEnabledRefusesPrivateInPublicLane is the
> load-bearing refusal canary: gate on, item privacy=private, lane
> privacy=public — the index MUST refuse and the embedder MUST NOT be
> called. This is the exact shape that would leak private bytes to a
> rented embedder under a public lane.

From `internal/corpus/source_in_place_privacy_gate_test.go:141-148`:

> TestSourceInPlacePrivacyGateEnabledRefusesPrivateInPublicRemoteLane
> closes the remote-embedder half of the leak: gate on, lane privacy
> stays PUBLIC (so the lane validator admits the lane), but embedder is
> remote. ProviderIsLocal returns false and laneIsPrivateLocal is also
> false (lane is public), so the gate refuses — proving the per-item
> predicate honors the embedder half independent of the lane-privacy
> half. A successful index here would prove the gate ran with a partial
> predicate.

From `internal/corpus/source_in_place_privacy_gate_test.go:172-177`:

> TestSourceInPlacePrivacyGateEnabledAllowsPrivateInPrivateLocalLane
> proves the admitted posture: gate on, lane privacy=private, local
> embedder — the only configuration where a private source_in_place
> item is allowed past the gate. Removing this positive case would
> silently make the gate always-on, which the default-off contract
> forbids.

From `internal/corpus/source_in_place_privacy_gate_test.go:201-207`:

> TestSourceInPlacePrivacyGateEnabledAllowsPublicItemInAnyLane keeps
> the public half of the contract visible: gate on, item privacy=public
> must succeed regardless of lane posture. This is the negative-control
> partner to the refusal canary — if it ever flips to refuse, the gate
> widened silently and the operator's opt-in is meaningless. Lane
> privacy is held public in every subcase so the lane validator admits
> the lane; the gate's per-item check is what we want to prove.

From `internal/corpus/source_in_place_privacy_gate_test.go:239-245`:

> TestSourceInPlacePrivacyGateEnabledRefusesMalformedPrivacy closes
> the validation half of the gate. The owned_snapshot gate already
> refuses a blank/garbage privacy field; the source_in_place gate must
> do the same so a rented projection can never widen a malformed item
> to "public" by accident. Body must not be read on the way to refusal.
> Inputs are chosen so neither case-insensitive match resolves to
> "public" or "private" — only the malformed-default branch can fire.

From `internal/corpus/source_in_place_privacy_gate_test.go:273-279`:

> TestSourceInPlacePrivacyGateEnabledBodyReaderNotInvokedForRefused
> is the strongest falsifier the packet makes: the gate MUST refuse
> before readItemBody touches the on-disk source. The canary deletes
> the source file between seeding and indexing — if the gate ran
> after body read, the index would surface a "source_unavailable" /
> "source missing" error rather than the gate's refusal error. A green
> run here proves the gate is structural, ahead of any body read.

From `internal/corpus/source_in_place_privacy_gate_test.go:309-314`:

> TestSourceInPlacePrivacyGateEnabledEmbedderNotCalledForRefused pins
> the second half of the canary: even with the source file present (so
> body read would succeed), the gate refusal must reach the index
> driver without ever invoking the embedder. The fake embedder records
> `embedded` calls; a non-zero count is unambiguous evidence the gate
> is positioned wrong.

### One item-access decision, before body and embedder, at every seam

From `internal/corpus/config.go:188-193`:

> validateCurrentItemAccess is the single item-level privacy decision used by
> indexing, querying an existing index, and body resolution. owned_snapshot is
> always governed. source_in_place is governed only after the lane's explicit
> compatibility gate is enabled; omission/false preserves legacy behavior.
> Governed malformed labels fail closed, and private bodies require the same
> private + local/loopback lane posture at every access point.

From `internal/corpus/config.go:214-217`:

> itemAccessIsGoverned reports whether absence from the current source
> manifest must itself fail closed. It uses the indexed item only to identify
> a seam whose current privacy must remain verifiable; the access decision is
> always made from the current item when one exists.

From `internal/corpus/index.go:284-286`:

> The shared current-item predicate is deliberately before body access:
> rebuilds and incremental indexing have the same zero-read/zero-embedder
> refusal boundary as query and body resolution.

From `internal/corpus/index.go:579-588`:

> laneIsPrivateLocal reports whether the configured lane posture is a
> private-lane + local-embedder pair. It composes the existing
> ProviderIsLocal helper (loopback host check) with the lane's privacy
> string so no new config authority is introduced — the gate re-uses the
> same predicate the lane-validator already relies on for private lanes.
>
> A "private" lane string is necessary but not sufficient — the embedder
> must also resolve to a loopback/local provider so the bytes never leave
> the host. This is the same posture ValidateLaneConfig requires for any
> privacy=private lane to load at all.

From `internal/corpus/owned_corpus_test.go:546-556`:

> TestOwnedSnapshotPrivateTextSuppressedByDefault proves the item-level
> privacy gate stays the final filter regardless of body_policy: a
> privacy=private owned_snapshot is suppressed at the corpus layer
> (suppressed_private) unless the caller passes QueryOptions.IncludeText.
> BodyPolicy must NEVER widen or narrow privacy.
>
> The lane MUST be private+local here — the index privacy guard refuses a
> privacy=private owned_snapshot item in a public/remote lane BEFORE any
> body read. That's the closed-circuit canary the production guard exists
> to provide; this test exercises the post-index query-time suppression
> path, not the pre-index refusal.

From `internal/corpus/owned_corpus_test.go:565-566`:

> Lane is private + local so the index privacy guard admits the item
> (private-on-private is the only admitted posture for owned_snapshot).

From `internal/corpus/owned_corpus_test.go:602-604`:

> Privacy suppression has precedence over body availability. Once a caller
> has not opted into private text, the resolver must not probe the artifact
> and reveal whether its bytes are present, missing, or corrupt.

From `internal/corpus/owned_corpus_test.go:627-630`:

> TestOwnedSnapshotQueryRejectsMalformedPrivacy proves persisted corpus
> metadata cannot widen an owned body into public text. Index rejects malformed
> labels at creation time; query must repeat that fail-closed check because the
> rented projection can be corrupted or replaced after indexing.

From `internal/corpus/owned_corpus_test.go:652-665`:

> TestOwnedSnapshotPrivateItemInPublicLaneRefusesIndex is the load-bearing
> privacy guard for the slice: a privacy=private owned_snapshot item placed
> in a PUBLIC lane must refuse indexing — the embedder must NEVER see private
> bytes. The lane posture (privacy=public) is the gate; there is no caller
> opt-in for private-on-public, no override flag, no fallback. This is the
> closed-circuit canary that proves the new seam cannot leak private
> owned_snapshot text to a remote embedder.
>
> The fakeEmbedder is the remote-side stand-in: assertion is on
> embedder.embedded == 0, which proves zero private bytes reached the
> embedder interface. The test deliberately stops at Index refusal — Query
> coverage of the private-suppression path is exercised by
> TestOwnedSnapshotPrivateTextSuppressedByDefault on the admitted (private
> + local) lane posture.

From `internal/corpus/owned_corpus_test.go:675-677`:

> Lane stays PUBLIC. The privacy gate must trip here, before any body
> read or embedder call. A remote/loopback public lane would otherwise
> hand private bytes to the embedder.

From `internal/corpus/query.go:81-82`:

> runCorpusEngineQuery is the narrow engine-call seam used to prove privacy
> preflight happens before both ProtocolEngine.Query and its embedder work.

From `internal/corpus/query.go:95-96`:

> Rank-only queries retain the privacy preflight and defer body reads until
> the cross-source caller selects the evidence it will return.

### Query reads current privacy and keeps the indexed body policy

From `internal/corpus/query.go:136-145`:

> Metadata (and therefore QueryHit.Title) is derived from the manifest
> returned by validateQueryItemAccess, NOT from a fresh read of the
> indexed manifest on disk. The indexed privacy snapshot is stale by
> definition once the current SourceManifest is allowed to reclassify
> an item; re-reading the indexed manifest would render chunkTitle against
> the stale indexed privacy and could publish a private basename on a hit
> whose body the same query correctly suppresses. The validated
> manifest already carries current privacy propagated across every
> governed item, so deriving meta here keeps title and body text in
> lock-step on the same privacy decision.

From `internal/corpus/query.go:276-301`:

> validateQueryItemAccess refreshes item privacy from the current source
> manifest before constructing/calling the query engine. This prevents an
> index built while the source_in_place gate was off (or before a privacy
> change) from becoming a bypass after the gate is enabled. Only index
> metadata and source-manifest metadata are read here; source body bytes and
> the query embedder remain behind the decision.
>
> The returned manifest carries the current privacy classification on every
> item so that the downstream body-resolution seam (ResolveChunkText) sees
> the authority's current stance, not the indexed snapshot. Body policy stays
> sourced from the indexed item — a current body-policy edit cannot disguise a
> legacy indexed source_in_place body and bypass its newly enabled gate.
>
> Projection-integrity guard: before the indexed privacy label is overwritten
> by the current authority, every governed indexed item must already carry a
> well-formed privacy value (public/private). A corrupted or replaced
> projection cannot be widened back into a valid read posture just because
> the current authority is benign — the fail-closed check runs on the input
> the resolver would otherwise observe.
>
> Legacy default-off compatibility: the current SourceManifest is loaded only
> when at least one indexed item is governed (owned_snapshot, or source_in_place
> with the explicit gate enabled). A lane whose every indexed item is
> source_in_place with gate=false never consults the canonical manifest, so a
> published quickstart running a public lane does not gain a new dependency on
> a current SourceManifest being present at query time.

From `internal/corpus/query.go:311-314`:

> Indexed-projection well-formedness check runs first: it is independent of
> whether the current SourceManifest is reachable, and it prevents a
> malformed projection from being silently corrected by a benign current
> authority before the body read posture is decided.

From `internal/corpus/query.go:353-356`:

> A governed sibling can require loading current authority for the
> whole lane. That must not silently opt a legacy, gate-off
> source_in_place item into current-privacy semantics: preserving
> its indexed label is the documented default-off contract.

From `internal/corpus/query.go:361-364`:

> The indexed body policy identifies the bytes this query could resolve;
> only mutable privacy metadata comes from the current authority item.
> A current body-policy edit therefore cannot disguise a legacy indexed
> source_in_place body and bypass its newly enabled gate.

From `internal/corpus/query.go:369-373`:

> Propagate the current privacy classification into the manifest that
> downstream body resolution will read. Indexed privacy can be stale;
> the body's read posture must reflect the authority's current
> stance, so an index-public item reclassified to private suppresses
> body text (and never reads source bytes) on the very next query.

From `internal/corpus/query.go:587-590`:

> metaFromManifest projects a Manifest into per-chunk metadata.
> QueryWithOptions uses this directly off the validateQueryItemAccess result
> so chunkTitle sees the current privacy classification rather than the stale
> indexed privacy snapshot.

From `internal/corpus/recall_hydration.go:5`:

> Resolve only selected evidence, rechecking current privacy after ranking.

From `internal/corpus/source_in_place_privacy_gate_test.go:335-337`:

> TestSourceInPlacePrivacyGateClosesLegacyIndexAtQuery is the red-first
> falsifier for the review finding: an index built under the legacy default
> cannot become a privacy bypass when the lane gate is enabled later.

From `internal/corpus/source_in_place_privacy_gate_test.go:518-535`:

> TestSourceInPlacePrivacyGateQueryPropagatesCurrentPrivacyToBodyResolution
> is the red-first falsifier for the residual privacy defect: an item
> indexed while its privacy was public is reclassified to private in the
> current SourceManifest after indexing. With the gate enabled, the
> permitted private/local lane posture, and IncludeText=false, the very
> next query must:
>   - reflect the current (private) classification in its hit text status,
>   - emit zero body text on the returned hit, and
>   - never touch the on-disk source body.
>
> This test reaches the production-default path (QueryWithOptions) end to
> end so the bug being pinned is "the indexed privacy snapshot is leaking
> into body resolution", not "the per-call resolver is correctly gated
> when fed a fresh manifest". A patched validateQueryItemAccess must
> propagate the current privacy classification into the manifest the
> resolver reads; otherwise the indexed item's stale privacy=public
> would silently pass the governed switch and the source read would
> proceed.

From `internal/corpus/source_in_place_privacy_gate_test.go:589-597`:

> TestSourceInPlacePrivacyGateDefaultOffQueryWithoutCurrentManifest is
> the regression for the residual compatibility defect: with the
> source_in_place privacy gate disabled (the documented default), the
> query path must not gain a new dependency on the current SourceManifest
> being present at query time. A published quickstart running a public
> lane indexes a privacy=private source_in_place item successfully, then
> the canonical manifest file is removed (or never published), and the
> same query still resolves with full body text. The body-read seam must
> stay on the legacy path: read source, re-chunk, return text.

From `internal/corpus/source_in_place_privacy_gate_test.go:612-614`:

> Remove BOTH the canonical and legacy compatibility paths so a refreshed
> loader returns os.ErrNotExist. Legacy quickstarts that never wrote a
> canonical manifest are exactly this shape.

From `internal/corpus/source_in_place_privacy_gate_test.go:900-911`:

> TestSourceInPlacePrivacyGateMissingCurrentManifestZeroReads is the
> dedicated counter canary for the gate=true missing-current-manifest
> path. Other tests prove the body and title behavior when current
> privacy is reachable; this one proves the gate fails closed BEFORE
> any embedder, engine, or source read happens when the current
> SourceManifest is absent. Every owned-consumption side effect must
> remain at zero — a regression that lets the engine run would leak
> vectors to a rented embedder before the manifest absence was caught.
>
> Shape: gate on, allowed private/local lane, current SourceManifest
> removed from disk entirely. validateQueryItemAccess MUST refuse with
> the missing-current-manifest error before any byte leaves the host.

### Hit titles never leak a local path

From `internal/corpus/query.go:559-561`:

> privateChunkTitle stands in for a private item that has no page_slug. Even the
> basename of a private file can name a client, product, or person, so the label
> is opaque; the hit still carries item_id for identification.

From `internal/corpus/query.go:567-572`:

> chunkTitle picks the title a hit carries out through `memory search --json`, the
> console, and ContextPack materialization. Chunk text is privacy-gated in
> ResolveChunkText; the title travels the same surfaces and must be gated too — it
> previously fell back to the raw source_ref, publishing a full local path even while
> the text beside it was correctly suppressed. The decision reads the manifest's
> privacy field rather than inspecting the shape of the path string.

From `internal/corpus/query_title_test.go:10-15`:

> TestChunkTitleNeverLeaksLocalPath pins the title rule directly. Chunk text is
> privacy-gated at ResolveChunkText, but the title travels the same surfaces
> (`memory search --json`, the console, ContextPack materialization) and was
> falling back to the raw source_ref — a full local path — whenever an item had no
> page_slug. A private basename is itself sensitive, so private items get an opaque
> label rather than a trimmed path.

From `internal/corpus/query_title_test.go:81-83`:

> TestQueryHitTitleDoesNotLeakPrivateSourcePath proves the rule end-to-end through
> Query: a private item with no page_slug must not put any part of its local path in
> the hit title, and the text gate must stay closed at the same time.

From `internal/corpus/query_title_test.go:114-115`:

> TestQueryHitTitleUsesBasenameForPublicItems keeps public items legible without
> shipping the directory tree they were indexed from.

From `internal/corpus/source_in_place_privacy_gate_test.go:783-806`:

> TestSourceInPlacePrivacyGateQueryTitleRespectsCurrentPrivacy is the
> regression for the residual title privacy leak. Body-suppression and
> default-off/missing-manifest blockers are green, but the indexed
> privacy snapshot was still flowing through loadChunkMeta after
> validateQueryItemAccess had propagated the current SourceManifest
> privacy — so a public item later reclassified private could still
> publish its basename on the hit while the body beside it was
> correctly suppressed. The fix derives QueryHit metadata from the
> validated manifest, not from a fresh indexed-manifest re-read.
>
> Shape: indexed privacy=public, empty PageSlug, recognizable basename
> in SourceRef, then current manifest reclassified private on a
> permitted private/local lane with IncludeText=false. Assertions:
>   - body text empty
>   - zero source_in_place body reads
>   - Title == privateChunkTitle (so an opaque private label travels)
>   - basename AND its parent directory are NOT in the title
>   - text status reports suppression, not ok
>
> Existing TestSourceInPlacePrivacyGateQueryPropagatesCurrentPrivacyToBodyResolution
> proves the body half of the same shape, but the seed fixture forces
> a non-empty PageSlug and never inspects Title — so the title leak
> survives it. This test deliberately uses an empty PageSlug so
> chunkTitle must reach the privacy branch.

From `internal/corpus/source_in_place_privacy_gate_test.go:846-848`:

> Reclassify at the current authority: indexed snapshot stays public,
> but the SourceManifest now says private. The query path must use the
> current privacy for both body suppression AND title rendering.

From `internal/corpus/source_in_place_privacy_gate_test.go:857-860`:

> Counter: prove suppression runs BEFORE any body read on the query path.
> (Engine + embedder must run — the query is legitimate, just the body
> is suppressed — so the strict zero canary belongs to the
> missing-current-manifest test below.)

## Consequences

The code carries no comment that points here; this record points at the code. A change to one of these decisions updates the section it changes. One test comment defended the off-by-default source_in_place gate as a step before a follow-on change; it was deleted and filed as issue #78 (https://github.com/umutkeltek/compound-private/issues/78).
