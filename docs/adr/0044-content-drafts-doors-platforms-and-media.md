# ADR-0044: A content draft moves only through its doors; posted and scheduled are separate facts

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/product/content_draft.go`, `internal/product/content_draft_test.go`, `internal/product/content_draft_media_test.go`, `internal/product/content_draft_platform_test.go`, ADR-0008

## Context

A content draft is the record of one marketing post: its body, product, platform, media and expiry, and the state it reached. Its code and tests carried, as comments, the reasons for its lifecycle, its closed platform list, its media custody and its separate scheduled and posted doors. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from. When the same comment stood in several files, it appears once with every place listed.

### A draft stays proposed until a door verb moves it, and a stale draft never posts

From `internal/product/content_draft.go:16-31`:

> content_draft.go owns the distribution-loop ContentDraft: an observed-class
> candidate that pairs a content-addressed post body with the product, platform,
> voice pack, and deriving evidence it came from — plus an EXPIRY, because stale
> marketing must never post. It lives in the product package because a draft is a
> product-scoped market-control artifact, not a repo summary; persistence and the
> habitat entry are borrowed from the candidates leaf (one home per kind), and the
> body is custodied in the shared content-addressed ArtifactStore (dedup for free).
>
> The door verbs are record / list / park / operationalize / reject. Three
> invariants are load-bearing and each has a red-capable falsifier in the tests:
>   - a rejected draft is RETAINED on disk with state recorded (keep-all-data law);
>     rejection exhaust trains voice later, so the file is never deleted.
>   - an EXPIRED draft REFUSES operationalize with a clear error but stays stored
>     and listable.
>   - nothing self-promotes: record leaves a draft "proposed"; only an explicit
>     verb moves it to parked / operationalized / rejected.

From `internal/product/content_draft.go:35`:

> ContentDraft lifecycle states. Born "proposed"; only a door verb moves it.

From `internal/product/content_draft.go:210-213`:

> RecordContentDraft intakes a new draft: it custodies the body content-addressed
> (identical bodies dedup to one artifact ref) and mints exactly one observed-class
> candidate in the "proposed" state. It never operationalizes — nothing here
> promotes a draft on its own.

From `internal/product/content_draft.go:246-247`:

> Fold the create-nanosecond into the id so two records of the SAME body are
> distinct drafts (distinct ids) that share one content-addressed body ref.

From `internal/product/content_draft.go:288-290`:

> ListContentDrafts returns every draft, oldest first, optionally scoped to one
> product. Expired and rejected drafts are INCLUDED — both remain listable by
> design (an expired draft stays stored; a rejected one is retained exhaust).

From `internal/product/content_draft.go:333-334`:

> OperationalizeContentDraft records the "operationalized" verdict — but REFUSES,
> without touching the stored record, if the draft has expired.

From `internal/product/content_draft.go:521-522`:

> RejectContentDraft records the "rejected" verdict in place. The file is NEVER
> deleted (keep-all-data law): rejection exhaust trains voice later.

From `internal/product/content_draft.go:527-529`:

> adjudicateContentDraft is the shared read → (expiry gate) → rewrite-in-place path.
> When requireFresh is set it returns an error BEFORE any write if the draft is
> expired, so the stored record and its listability are untouched by a refusal.

### The platform list is closed and has one owner

From `internal/product/content_draft.go:56-58`:

> contentDraftMediaKinds is the closed allowlist of attachable asset kinds, for
> the same reason contentDraftPlatforms is closed: a junk kind a transport cannot
> route must be refused at the door, not discovered at post time.

From `internal/product/content_draft.go:64-73`:

> contentDraftPlatforms is the closed allowlist of distribution targets and the
> ONE owner of these names. An observed candidate must not carry a junk platform
> string a downstream transport cannot route, so the set is validated, not
> free-form. Extending distribution to a new platform is one edit here —
> deliberately a decision, not an accident.
>
> tiktok is present even though its developer terms refuse a third-party upload
> tool for accounts you manage: such a draft is written, approved, posted BY HAND,
> and then marked posted with the real post id. Only the transport differs;
> excluding the platform would lose the record of a post that actually happened.

From `internal/product/content_draft.go:84-87`:

> contentDraftPlatformAliases maps other names for a platform onto its canonical
> one. "twitter" and "x" are one destination; storing both would split every
> per-platform count, account lookup, and transport route in half. Callers may say
> either — the stored value is always canonical.

From `internal/product/content_draft.go:92-96`:

> ContentDraftPlatforms returns the canonical platform names, sorted. The refusal
> message and the CLI usage string derive from this rather than restating it: the
> names used to live in three places, two of them literals, so widening the set
> would have shipped six platforms while still telling the operator there were
> three.

### Media and prompts are kept like the body

From `internal/product/content_draft.go:124-125`:

> Media are generated assets to attach. Raw bytes in, content-addressed refs
> out — the same custody path the body already takes.

From `internal/product/content_draft.go:129-132`:

> ContentDraftMediaInput is one generated asset offered to a draft, with the
> provenance of the generator that produced it. Provenance is not decoration: an
> asset whose adapter/model/prompt is unknown cannot be reproduced, compared, or
> attributed when a variant outperforms another.

From `internal/product/content_draft.go:141-144`:

> Params are the generation parameters (seed, steps, size). They are persisted
> because an asset whose seed was sent to the generator but never recorded
> cannot be reproduced from its own record — the reproducibility claim outran
> the data until this was added.

From `internal/product/content_draft.go:339-341`:

> custodyContentDraftMedia validates each offered asset and stores its bytes (and
> its prompt) content-addressed, so identical assets dedup to one artifact exactly
> as identical bodies already do.

### Posted and scheduled are different facts, each with one door

From `internal/product/content_draft.go:41-45`:

> ContentDraftStatePosted is terminal and means a remote platform ACCEPTED
> this draft and returned an id for it. It is deliberately not reachable by
> adjudication: "approved for use" (operationalized) and "a human outside
> this machine can see it" (posted) are different facts, and a distribution
> measure built on the first can report success forever while nothing ships.

From `internal/product/content_draft.go:47-52`:

> ContentDraftStateScheduled means a transport's scheduler ACCEPTED the
> publication request and returned its own reservation id. It is NOT a
> publication: "the scheduler holds the job" and "a platform published it"
> are different facts, and recording an acceptance as posted was the first
> audited distribution gap (2026-09-01). Reached only through
> MarkContentDraftScheduled; the posted door is the only way out.

From `internal/product/content_draft.go:167-169`:

> ContentDraftPost is the evidence that a draft actually reached a platform.
> RemoteID is required by MarkContentDraftPosted precisely because a "posted"
> flag that can be set without it is a claim, not a fact.

From `internal/product/content_draft.go:192-195`:

> Schedule is the transport scheduler's own acceptance record, set only
> when a scheduler took the publication job. Distinct from Post on
> purpose: a scheduled draft has no remote post id yet, and the posted
> door is the only writer of Post.

From `internal/product/content_draft.go:389-392`:

> ContentDraftSchedule is a scheduler's own acceptance, persisted on the
> draft. It is distinct from ContentDraftPost because "the transport's
> scheduler took the job" and "a platform published the draft" are different
> facts (2026-09-01 audit gap; state + door landed 2026-09-15).

From `internal/product/content_draft.go:401-414`:

> MarkContentDraftScheduled records that a transport's scheduler accepted the
> publication request and returned its own reservation id. This is the ONLY
> door to the "scheduled" state, and it is a different door from posted on
> purpose:
>
>   - it refuses any draft that is not "operationalized", so unreviewed
>     content cannot reach a transport's queue through this path;
>   - it refuses an empty ScheduleID — a scheduler acceptance without the
>     scheduler's own reservation id cannot be observed, cancelled, or
>     de-duplicated, so it is not a fact this ledger should record;
>   - it refuses an already-scheduled draft, because overwriting the first
>     reservation id would hide an accepted job; a reschedule needs an
>     explicit withdraw (not built in v0.1), not a silent replace;
>   - it refuses an already-posted draft, because a public post is terminal.

From `internal/product/content_draft.go:464-479`:

> MarkContentDraftPosted records that a platform accepted this draft and returned
> an id for it. This is the ONLY door to the terminal "posted" state, and it is
> separate from adjudication on purpose:
>
>   - it refuses any draft that is not "operationalized" or "scheduled", so
>     unreviewed generated content cannot reach the public through this path;
>   - it refuses an empty RemoteID, because a posted record without the platform's
>     own answer is indistinguishable from a draft that never went out — the exact
>     false-green that let the weekly driver report success while nothing shipped;
>   - it refuses an already-posted draft, because overwriting the first remote id
>     would hide a post that is already public.
>
> A scheduled draft reaching posted is the normal flow: the scheduler accepted
> at request time, the platform published at its own time, and the real remote
> id arrives later. The schedule record is kept (it is the provenance of the
> reservation) while Post carries the publication.

From `internal/product/content_draft.go:542-544`:

> A posted draft is public. Re-adjudicating it (park/reject/re-approve) would
> make the ledger disagree with the world, and the world is the one we cannot
> edit. Posted is terminal to every verb, including this one.

From `internal/product/content_draft.go:548-551`:

> A scheduled draft holds an accepted transport reservation. Re-adjudicating
> it here would make the ledger claim a state the transport still intends to
> publish; the reservation must be withdrawn (no withdraw door in v0.1)
> before the local verdict may move. Fail loud, name the reservation.

### How the draft tests are built

From `internal/product/content_draft_media_test.go:28-39`:

> TestContentDraftCarriesContentAddressedMedia is the red-first falsifier for the
> seam that makes a distribution machine possible at all.
>
> Before this, a ContentDraft was text-only: product, platform, body, voice pack,
> evidence. Every image and video generator in the capability graph — chatgpt-image,
> hermes image_generate, the imagegen skills, OpenMontage — produced assets with
> nowhere to attach, so the pipeline ended at text by construction. It also made the
> image-first platforms unreachable regardless of any transport work.
>
> Media rides the SAME content-addressed artifact store the body already uses, so an
> identical asset generated twice dedups to one ref, and provenance (which adapter,
> which model/LoRA, which prompt) travels with the asset rather than being lost.

From `internal/product/content_draft_media_test.go:82`:

> Identical bytes dedup to one artifact, exactly as identical bodies already do.

From `internal/product/content_draft_media_test.go:98-100`:

> TestContentDraftRefusesUnknownMediaKind pins the closed allowlist. The platform
> allowlist already exists for the same reason: an unroutable junk value must be
> refused at the door, not discovered by a transport at post time.

From `internal/product/content_draft_media_test.go:118-120`:

> TestContentDraftMediaRequiresBytes pins that a media entry cannot be a promise.
> An entry with no bytes would mint a draft claiming an asset that does not exist —
> the same false-green shape as a "posted" flag with no remote id.

From `internal/product/content_draft_media_test.go:135-138`:

> TestContentDraftCannotPostBeforeOperationalized is the expensive-failure guard.
> Posting is an irreversible outward act. The lifecycle already requires an explicit
> operator verdict (operationalize) before a draft is usable; reaching "posted" from
> "proposed" would let unreviewed generated content reach the public.

From `internal/product/content_draft_media_test.go:161-168`:

> TestContentDraftPostedRequiresRemoteID is the anti-false-green falsifier, and the
> whole reason this state exists.
>
> The weekly distribution driver reported `weekly_floor_met` every day while zero
> posts had ever been published, because the only question the data could answer was
> "was a draft written". A "posted" state that could be set without evidence from the
> platform would recreate exactly that lie one layer up. Posted means: a remote
> system accepted this and gave us an id.

From `internal/product/content_draft_media_test.go:207-209`:

> TestOperationalizedIsNotPosted pins the distinction the whole slice exists to make.
> "Approved for use" and "a human saw it" are different facts, and a measure built on
> the first one can report success forever while nothing ships.

From `internal/product/content_draft_media_test.go:242-244`:

> TestContentDraftPostedIsTerminal pins that a published post cannot be quietly
> re-adjudicated. Once it is public, rejecting or re-approving the record would make
> the ledger disagree with the world.

From `internal/product/content_draft_platform_test.go:21-29`:

> TestContentDraftAcceptsEveryOperatorApprovedPlatform pins the set the operator
> actually distributes on. The draft door was born with x/bluesky/threads, which
> made the image-first platforms unreachable no matter what the media seam or any
> transport could do.
>
> TikTok is in the set even though its developer terms refuse a third-party upload
> tool for accounts you manage: a draft is written, approved, posted BY HAND, and
> then marked posted with the real post id. The lifecycle is the same; only the
> transport differs. Excluding it would lose the record of a post that happened.

From `internal/product/content_draft_platform_test.go:45-51`:

> TestContentDraftNormalizesTwitterToX is the one-meaning-one-name falsifier.
>
> The operator asked for "twitter" alongside "x". They are the same platform, and
> admitting both as distinct values would let two drafts for one destination be
> stored under two names — splitting any per-platform count, any account lookup,
> and any transport route in half. The alias is accepted at the door (nobody should
> have to remember which name this system prefers) and stored canonically.

From `internal/product/content_draft_platform_test.go:66-67`:

> TestContentDraftStillRefusesUnknownPlatform keeps the allowlist closed. Widening
> the set must not turn it into a free-form string field a transport cannot route.

From `internal/product/content_draft_platform_test.go:79-85`:

> TestPlatformRefusalListsTheLiveAllowlist is the anti-drift falsifier.
>
> Before this change the platform names existed in THREE places: the map, the
> refusal message ("(x|bluesky|threads)"), and the CLI usage string. Two of them
> were literals, so this very edit would have shipped a set of six platforms while
> still telling the operator there were three. The message must be derived from the
> map, so a future platform edit cannot leave a stale list behind.

From `internal/product/content_draft_platform_test.go:100`:

> Sorted, so the usage string and refusal never reorder between builds.

From `internal/product/content_draft_test.go:32-35`:

> RED capable: if OperationalizeContentDraft ever skips the expiry gate, the state
> becomes "operationalized" and this fails; if a refused operationalize rewrites or
> removes the record, the re-read / list assertions fail. Stale marketing posting is
> exactly the failure this guards.

From `internal/product/content_draft_test.go:65-66`:

> RED capable: if RejectContentDraft ever deletes the file (violating keep-all-data)
> or fails to persist state=rejected, one of these assertions fails.

From `internal/product/content_draft_test.go:92-93`:

> RED capable: if RecordContentDraft ever sets a promoted/operationalized state or
> writes an adjudication with no verb call, the re-read from disk fails here.

From `internal/product/content_draft_test.go:112-114`:

> RED capable: if the body stops being content-addressed (two identical bodies get
> different refs) or the two records collapse into one draft, this fails. Also proves
> the ref round-trips to the exact post text.

From `internal/product/content_draft_test.go:147-148`:

> A fresh draft must actually operationalize — proves the expiry gate is a real
> window, not a blanket refusal.

From `internal/product/content_draft_test.go:161-162`:

> RED capable: if a junk platform is accepted, an unroutable draft reaches the
> distribution loop.

From `internal/product/content_draft_test.go:176`:

> RED capable: expiry is mandatory — a draft with no expiry could post forever.

## Consequences

The code carries no comment that points here; this record points at the code. A change to a draft state, a door, the platform list or media custody updates the section it changes. A scheduled draft has no withdraw door yet; that gap is issue #84.
