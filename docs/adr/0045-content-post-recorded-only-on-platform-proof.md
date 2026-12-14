# ADR-0045: A content post is recorded only on the platform's own proof

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/product/content_post_result.go`, `internal/product/content_outbound.go`, `internal/product/content_observation.go`, `internal/product/content_package.go`, `internal/product/content_post_transport.go`, `internal/product/content_post_*_test.go`, `internal/product/content_b2_test.go`, ADR-0008, ADR-0044

## Context

After a governed outbound post, the transport's answer decides whether the draft becomes posted, scheduled, or stays where it was. Its code and tests carried, as comments, the reasons for each gate on that answer and for the outbound attempt record. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from. When the same comment stood in several files, it appears once with every place listed.

### A post is recorded only on the platform's own proof

From `internal/product/content_post_result.go:12-23`:

> content_post_result.go closes the loop between a governed outbound post and the
> draft it came from.
>
> Before this, `act post --draft` executed the transport, printed a receipt, and
> left the draft sitting at "operationalized" forever. Nothing in the system could
> answer "did it actually go out?", so the weekly distribution driver measured the
> only thing it could see — whether a draft had been WRITTEN — and reported
> `weekly_floor_met` every day while zero posts had ever been published.
>
> The transport's own stdout is the post-image: the remote platform's answer. That
> answer is where a real post id lives, and a post id is the only evidence that
> separates "we sent it" from "we think we sent it".

From `internal/product/content_post_result.go:25-27`:

> contentPostRemoteIDKeys are the field names a post transport may use for the
> remote object id, in priority order. The set is small and explicit rather than
> a loose search: a transport that returns none of these has not proven a post.

From `internal/product/content_post_result.go:30-33`:

> contentScheduleAckKeys are the field names a transport's scheduler may use
> for its own RESERVATION id — an identity for the accepted job, never a
> platform post id (2026-09-15: the scheduling-ack gap closed with a distinct
> scheduled state).

From `internal/product/content_post_result.go:44-46`:

> contentPostURLKeys are the field names a post transport may use for the public
> permalink. A URL is useful for a human but is NOT accepted as proof of posting —
> only a remote id is.

From `internal/product/content_post_result.go:49-51`:

> contentPostImageKind tells RecordContentPostResult which door the transport
> answer opens. A scheduling acceptance opens the scheduled door; only a
> platform publication answer opens the terminal posted door.

From `internal/product/content_post_result.go:68-75`:

> RecordContentPostResult reads a transport's post-image and moves the draft to
> the state the answer PROVES. A platform answer carrying a real remote id
> records the terminal "posted" state; a scheduler's explicit acceptance
> records the distinct non-terminal "scheduled" state with the scheduler's own
> reservation id. Both doors fail LOUDLY when their evidence is missing. The
> post may well have gone out, and the caller must surface that rather than
> swallow it: a silent failure here would leave the draft looking unpublished
> forever, which is the same measurement lie this state was added to end.

From `internal/product/content_post_result.go:95-109`:

> parseContentPostImage extracts the classified answer from a transport's
> stdout. The transport contract is a single JSON object; anything else cannot
> prove a post OR a scheduling acceptance.
>
> The schedule/post discrimination is explicit, never a guess:
>   - an explicit marker (type/status naming schedule/scheduled/queued), or
>   - a publish `date` strictly in the future (a publication has already
>     happened; a reservation names a time that has not come yet),
>
> makes an id-shaped field a SCHEDULER RESERVATION, and the answer routes to
> the scheduled door. An id-shaped field with NO such marker routes to the
> posted door exactly as before. A payload carrying an id-shaped field AND a
> schedule marker is refused as ambiguous: guessing across a publication
> boundary is how a scheduling acknowledgement became a "post" in the first
> place.

From `internal/product/content_post_result.go:163-166`:

> A future publish date is the scheduler's own claim about when the post
> will happen; a publication has already happened, so its date cannot be
> in the future. Two minutes of skew tolerance keeps a clock drift from
> misreading an immediate post as a reservation.

From `internal/product/content_post_result.go:276-278`:

> payloadStatusSummary renders the human-readable subset of a post-image
> payload that names what happened, so the refusal error tells the
> caller what the platform said rather than only "refused".

### The transport answer is one JSON object, read through the end of input

From `internal/product/content_post_result.go:116-118`:

> UseNumber, not the default float64: a snowflake-style id like
> 1730000000000000123 does not survive a float64 round trip, and an id that
> lost its last digits is worse than no id — it looks provable and is not.

From `internal/product/content_post_result.go:125-133`:

> The single-object contract is enforced through EOF (audit
> 2026-09-16 finding 4; review 2026-09-19). Anything after the object
> means the transport wrapper or logging layer corrupted the boundary;
> the caller must learn "this transport is broken", not "the post
> happened". `decoder.More()` answered the WRONG question — "is there
> another element in the array or object being parsed" — so a stray `}`
> or `]` after the object read as the end of a container and the
> trailing input was dropped. Decode again and require io.EOF: only an
> ended stream proves there was one object.

From `internal/product/content_post_result.go:292-294`:

> firstStringField returns the first non-empty string value among keys. Numeric ids
> are accepted too — platforms return them both ways — but only via a lossless
> integer rendering, never a float that could mangle a large id.

From `internal/product/content_post_result.go:303-304`:

> A fractional "id" is not an id. json.Number keeps every digit of a
> large integer id verbatim, which float64 would silently round off.

### Negative, positive and unreadable outcome claims

From `internal/product/content_post_result.go:154-159`:

> Negative-evidence gate (audit 2026-09-16 finding 4). A
> platform that returns an id-shaped field AND a
> status/type naming failure, error, or rejection is NOT a
> publication — the remote id names the failed attempt, not a
> post. Refuse the post-image outright and surface the platform's
> own negative status so the caller can name what happened.

From `internal/product/content_post_result.go:173-180`:

> Positive-evidence gate (review 2026-09-19). An id alone used to reach
> the publication branch by DEFAULT — "no scheduling marker and no
> negative status" was treated as proof of a post, so an intermediate
> answer like status="processing" was recorded as terminal. An outcome
> claim the parser cannot read is ambiguous, not positive: refuse it and
> leave the draft in its non-terminal state for reconciliation. An answer
> that makes NO outcome claim at all (the shape a bare `{"remote_id":…}`
> transport line takes) is unchanged — there is nothing to misread.

From `internal/product/content_post_result.go:213-217`:

> contentPostNegativeStatusValues names the values a transport's status
> or type field uses to say the post DID NOT happen (audit 2026-09-16
> finding 4). A platform that returns such a value alongside a remote id
> is naming the failed attempt's reservation id, NOT a publication — the
> post-image is refused outright.

From `internal/product/content_post_result.go:220-224`:

> negativeContentPostImageStatus reports whether the transport post-image
> payload carries an explicit negative status/type and, if so, the
> first reason value it saw. The check looks at the same `type` and
> `status` keys the schedule-marker path uses, so a single field does
> not flip between "scheduled" and "failed" semantics.

From `internal/product/content_post_result.go:240-249`:

> contentPostPositiveStatusValues names the values a transport's status
> or type field uses to say the post DID happen. The set is closed and
> holds ONLY words a real transport answer proves — nothing that merely
> sounds successful. A plausible-looking word rebuilds the exact defect
> this gate closes: "sent" can mean sent to the scheduler's queue and
> "complete" can mean the request completed, either of which would record
> a publication the platform never made. The asymmetry is deliberate: a
> missing word costs a loud refusal the operator reconciles, while a wrong
> word costs a false post nobody can see. Adding one means citing the
> transport answer or contract that uses it — a decision, not a guess.

From `internal/product/content_post_result.go:252-257`:

> contentPostImageOutcomeClaim reads the same `type` and `status` keys the
> schedule-marker and negative paths use, and reports (a) whether the
> payload makes an explicit POSITIVE publication claim and (b) the first
> claim it could not read at all. An unreadable claim only decides the
> outcome when no sibling field states success, so a descriptive value next
> to an explicit `status=ok` does not manufacture a refusal.

### Outbound attempts, approvals and the transport request

From `internal/product/content_observation.go:94-96`:

> A same-object positive publication may omit its schedule ID. A fully
> bound attempt-only UNKNOWN may carry no remote identity assertion.
> Both retain the saved schedule; different IDs still need an explicit link.

From `internal/product/content_outbound.go:19-21`:

> ContentOutboundAttempt is the exclusive outbound owner on one draft. It is
> published with candidate CAS BEFORE invoking the adapter. Even a crash in
> the next instruction leaves a durable barrier against another create.

From `internal/product/content_outbound.go:45-46`:

> DiagnosticObservationRef custodies complete observe bytes as evidence, including rejected responses.
> It does not certify publication or replace the draft's accepted response.

From `internal/product/content_outbound.go:51-52`:

> contentPostExecute permits failure injection after reservation; production
> always reaches act.Execute, the sole outbound mutation owner.

From `internal/product/content_outbound.go:80-83`:

> A crash after recording the intent but before reserving the candidate
> must not collide with a timestamp-derived retry of the same identity.
> Reuse only an otherwise byte-equivalent owner record, then evaluate
> policy afresh below; the old PolicyDecision is never reused as a grant.

From `internal/product/content_outbound.go:190-191`:

> A receipted invocation still needs a positive domain observation. The
> persisted reservation survives a parser, artifact, or candidate failure.

From `internal/product/content_package.go:15-17`:

> ContentApproval is an owner-written witness, not a generic evidence citation.
> Freezing the authorization inside the winning candidate lets a fresh process
> finish publication of that same approval after an interrupted local write.

From `internal/product/content_post_transport.go:21-22`:

> SocialAccount is the distribution-facing subset of the private social-account registry.
> Authentication material is deliberately absent; the transport owns its credential handle.

From `internal/product/content_post_transport.go:37-38`:

> ContentPostTransportRequest is the complete body a transport receives. The request is
> vendor-neutral: IntegrationID is the selected transport's enrolled channel identity.

From `internal/product/content_post_transport.go:41-43`:

> BuildContentPostTransportRequest joins the operator-reviewed draft authorization to the
> currently enrolled account and exact body bytes. It is read-only and refuses before an
> ActionIntent is minted when any join is missing, stale, duplicated, or inconsistent.

### How the post tests are built

From `internal/product/content_b2_test.go:343-344`:

> Same request at a later wall clock must pass immutable intent recording,
> reserve once and reach the transport. Its untyped result remains unknown.

From `internal/product/content_observation_recovery_test.go:19-20`:

> The provider keeps one object ID when its scheduled object becomes published.
> Publication responses omit schedule_id, unlike the older combined fixture.

From `internal/product/content_outbound_absent_record_test.go:11-13`:

> Falsifier: once a home's event migration is complete, the event store reports
> a genuinely absent record as a %w-wrapped os.ErrNotExist (no *PathError).
> A first-time dry-run must treat that as "no prior intent", not a hard error.

From `internal/product/content_post_audit_20260916_test.go:8-18`:

> Audit 2026-09-16, finding 4 (publication-result classification): the
> parser treated "remote_id present" as proof of publication. A transport
> response like {"id":"request-123","status":"failed"} had a remote id
> and so reached the publication branch — MarkContentDraftPosted recorded
> a posted state that the platform itself rejected.
>
> TestParseContentPostImageRefusesNegativeStatus is the red falsifier: any
> status string the platform sends that names failure, error, or rejection
> (and the matching type field) MUST refuse the post-image outright,
> regardless of whether an id-shaped field is present. A refusal must
> surface the explicit status so the caller can name what the platform said.

From `internal/product/content_post_audit_20260916_test.go:41-43`:

> And the refusal must NOT route to scheduled either — that
> would invent a future reservation id where the platform said
> no.

From `internal/product/content_post_audit_20260916_test.go:52-56`:

> TestParseContentPostImageAcceptsPositiveStatus pins the symmetric rule:
> a transport that returns {"id":"r-1","status":"ok"} (or "published",
> "succeeded") with an id-shaped field IS a publication. The status field
> narrows the publication branch — it does not invent refusals where the
> platform answered positively.

From `internal/product/content_post_audit_20260916_test.go:79-88`:

> Audit 2026-09-16, finding 4 (publication-result classification): the
> single-object contract was not enforced through EOF. A transport that
> returned two JSON objects back-to-back (the second often a status line
> from a wrapper or a stray newline from a logging layer) had only the
> first decoded, and the second silently dropped. A transport protocol
> that allows trailing JSON is a contract the caller cannot trust.
>
> TestParseContentPostImageRefusesTrailingJSON is the red falsifier: two
> JSON objects in the same stream MUST be refused as a contract violation.
> The caller learns "this transport is broken", not "the post happened".

From `internal/product/content_post_audit_20260916_test.go:100`:

> And the refusal must leave the draft untouched.

From `internal/product/content_post_result_evidence_test.go:8-18`:

> Review 2026-09-19 (publication evidence): the classifier still DEFAULTED to
> published. An id-shaped field that carried neither a scheduling marker nor a
> recognized negative status reached the publication branch, so a transport
> answer like {"id":"r-1","status":"processing"} — an intermediate state the
> platform has not finished — was recorded as a terminal post. "Nothing said
> no" is not evidence that a post exists; only the platform's own positive
> answer is.
>
> TestParseContentPostImageRefusesUnreadableOutcomeClaim is the red falsifier:
> an id-bearing image whose outcome claim the parser cannot read is AMBIGUOUS
> and must be refused by name, never routed to the posted door.

From `internal/product/content_post_result_evidence_test.go:50-57`:

> TestParseContentPostImageRefusesUnprovenSuccessVocabulary keeps the positive
> set honest. Every value in it must be a word a real transport answer or a
> documented transport contract actually uses for "this is out"; a word that
> merely sounds successful recreates the very failure the positive gate closes,
> because "sent" can mean sent-to-the-queue and "complete" can mean the request
> completed. None of the words below are proven by any fixture or contract in
> this repo, so each must refuse. Earning one back means citing where a
> transport documents it AND editing this table — a decision, not an accident.

From `internal/product/content_post_result_evidence_test.go:76-80`:

> TestRecordContentPostResultLeavesAmbiguousImageForReconciliation pins where an
> ambiguous outcome lands. The post may well have gone out, so the draft must
> NOT move to posted and must NOT be invented into a scheduler reservation: it
> stays at the non-terminal operationalized state the reconciliation path
> already understands, and the refusal is loud.

From `internal/product/content_post_result_evidence_test.go:101-105`:

> TestParseContentPostImageKeepsProvenAnswersGreen is the other half of the
> invariant: tightening the publication gate must not refuse the shapes the
> legacy explicit-positive reader accepts. Identity-only legacy answers are
> refused; the production outbound path additionally requires the request-bound
> v0.2 observation contract.

From `internal/product/content_post_result_evidence_test.go:134-138`:

> TestParseContentPostImageKeepsSchedulingAcceptancesGreen guards the other
> live door. The outbound request asks for `type: schedule` with a future
> date, so the scheduler's acceptance must keep routing to the distinct
> non-terminal scheduled state rather than being caught by the tightened
> publication gate.

From `internal/product/content_post_result_evidence_test.go:164-171`:

> Review 2026-09-19 (end of input): the single-object contract was checked with
> `decoder.More()`, which answers "is there another element in the array or
> object I am parsing" — so a stray `}` or `]` after the object read as the end
> of a container and the trailing bytes were silently dropped. The only
> question worth asking is whether the STREAM ended.
>
> TestParseContentPostImageRefusesAnyTrailingInput is the red falsifier: the
> closing-bracket cases below are accepted on the pre-fix parser.

From `internal/product/content_post_result_test.go:28-34`:

> TestRecordContentPostResultClosesTheLoop is the falsifier for the seam between a
> governed outbound post and the draft it came from.
>
> `act post --draft` used to execute the transport, print a receipt, and leave the
> draft at "operationalized" forever — so no measure could ever distinguish a post
> that shipped from one that did not. The transport's stdout is the platform's own
> answer, and the id inside it is the only proof a post exists.

From `internal/product/content_post_result_test.go:59-62`:

> TestRecordContentPostResultRefusesUnprovablePostImage pins the loud-failure rule.
> A transport answer with no id may still mean the post went out — so this must
> FAIL, visibly, rather than record a posted state nothing supports or silently
> leave the draft looking unpublished.

From `internal/product/content_post_result_test.go:91-93`:

> TestRecordContentPostResultAcceptsNumericRemoteID pins that a platform returning
> a large integer id keeps every digit. Rendering through a float would silently
> corrupt real snowflake-style ids.

From `internal/product/content_post_result_test.go:106-107`:

> TestParseContentPostImageNamesWhatItLookedFor keeps the refusal actionable: an
> operator reading it must learn which field a transport is expected to return.

## Consequences

The code carries no comment that points here; this record points at the code. A change to the post-image contract, the outcome vocabulary or the outbound attempt updates the section it changes. No excuse comments were found in this part of the slice.
