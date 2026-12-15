# ADR-0052: A hypothesis draft never invents an effect, and only a receipted approval on the exact generation writes the operator's sentence

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/product/hypothesis_draft.go`, `internal/product/hypothesis_approve.go`, `internal/product/hypothesis_approval_recovery.go`, `internal/product/hypothesis_plan.go`, `internal/product/hypothesis_*_test.go`, ADR-0008

## Context

The director drafts a product hypothesis when a product has signals but no hypothesis. The operator approves it by writing the expected effect, and the plan door refuses an unfilled draft. The code and tests carried, as comments, the reasons for the placeholder, the dedupe rules, the approval intent and outcome, and recovery. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from. When the same comment stood in several files, it appears once with every place listed.

### A draft never invents an effect

From `internal/product/hypothesis_draft.go:13-16`:

> HypothesisDraftExpectedEffectPlaceholder is the literal, non-invented
> expected_effect a draft carries into BuildHypothesisPlan. The literal text is
> the package-level guarantee: a draft never invents a number or a causal
> claim. Operators replace it before review.

From `internal/product/hypothesis_draft.go:19-22`:

> HypothesisDraftScopePlaceholder is the literal observation_window a draft
> carries when the supplied signal ids carry no parseable observed_at span.
> It forces a human to fill the actual review window; the loop model no longer
> matches the candidate to a signal until then.

From `internal/product/hypothesis_draft.go:25-52`:

> MintHypothesisDraftCandidate writes a `product_hypothesis` candidate that
> captures "this product has signals but no hypothesis yet" in the form
> `compound product hypothesis-plan --candidate <id>` accepts. The
> expected_effect is a LITERAL placeholder the human MUST replace with a real,
> evidence-shaped claim before review; the writer never invents numbers, lift,
> or causality.
>
> Idempotency: the candidate id is a deterministic digest of (productID,
> changeEvent) so re-running with the same pair never files a second record
> (WriteCandidate rejects overwrite). A second guard short-circuits the write
> when an EXISTING candidate for the same (productID, changeEvent) is already
> open or parked — the loop already sees it, and minting again would only
> confuse the operator.
>
> Inputs:
>   - homePath: COMPOUND_HOME.
>   - productID: the starved product (e.g. "product:alpha-app").
>   - changeEvent: the human sentence grouping the signals.
>   - metrics: signal metric names; the first is the placeholder metric.
>   - signalIDs: the signal ids the draft hangs from (one product_signal:<id>
>     per entry in evidence_refs).
>   - evidenceRefs: extra refs the director chose to attach (always merged
>     with per-signal refs, then unique-sorted).
>   - now: stamped onto the candidate.
>
> Returns the deterministic candidate id (so the director can compose the
> `compound product hypothesis-plan --candidate <id>` command on the same
> pass) and the write error, if any.

From `internal/product/hypothesis_draft.go:157-159`:

> observationWindowForDraft reads the signal JSONL and returns
> "<earliest>..<latest>" when at least one signal id resolves to a recorded
> observed_at, falling back to HypothesisDraftScopePlaceholder otherwise.

From `internal/product/hypothesis_draft_test.go:102-105`:

> TestHypothesisDraftNeverInventsExpectedEffect pins the packet's
> "never invented number or effect" guarantee. The placeholder contains the
> literal "OPERATOR MUST WRITE" string, never a parsed metric number, never a
> falsifiable claim.

From `internal/product/hypothesis_draft_test.go:245-249`:

> TestHypothesisDraftFallsBackWhenSignalsMissingObservedAt pins the safe
> "review window required" fallback when no signal id resolves to a parseable
> observed_at — the draft still has the two required fields BuildHypothesisPlan
> reads (product_id, expected_effect), and BuildHypothesisPlan supplies its
> own observation_window default downstream.

### Draft minting is idempotent and points at the real record

From `internal/product/hypothesis_draft.go:74-78`:

> Dedupe returns the ACTUAL existing candidate's id (2026-09-15): the
> matched candidate may have been minted by another source under a
> different id, and the director must compose the plan command against
> the record that is really on disk — never a freshly calculated id
> that names nothing.

From `internal/product/hypothesis_draft.go:113-119`:

> hypothesisDraftAlreadyExists reports whether ANY product_hypothesis candidate
> under the home already targets this (productID, changeEvent) pair AND is in a
> recognized verdict state. Parked and open candidates are both
> already-on-the-radar; minting another on top would race the existing one.
> It returns the MATCHED candidate's actual id so the caller can point at the
> real record instead of re-deriving an id the existing candidate may not
> carry (dedupe contract 2026-09-15).

From `internal/product/hypothesis_draft.go:145-148`:

> hypothesisDraftVerdictRecognized reports whether the verdict is one the
> product_hypothesis spec admits. An unrecognized verdict means the existing
> record was never a real candidate (it is inbox noise from a different
> producer) and should NOT block us from drafting a fresh one.

From `internal/product/hypothesis_draft.go:197-200`:

> hypothesisDraftCandidateID is the deterministic id minted from
> (productID, changeEvent). Re-running for the same pair reuses the same id
> (WriteCandidate's overwrite guard is the first idempotency layer; the
> "already exists" guard above is the second, content-aware layer).

From `internal/product/hypothesis_draft_test.go:137-139`:

> TestHypothesisDraftIsIdempotent: the second call with the same (productID,
> changeEvent) returns the SAME id and does NOT mint a duplicate. The on-disk
> record stays byte-identical.

From `internal/product/hypothesis_draft_test.go:170-173`:

> TestHypothesisDraftSkipsProductWithOpenOrParkedHypothesis: a parked
> hypothesis already exists for the same (product, change_event) — the writer
> must NOT add a second one. The function returns the same id without
> re-minting.

From `internal/product/hypothesis_draft_test.go:186-187`:

> Mutate the first candidate so a second mint would be detectable even
> if the deterministic id collided silently.

From `internal/product/hypothesis_draft_test.go:208-210`:

> TestHypothesisDraftProducesOnePerSignalEvidenceRef: the writer attaches one
> product_signal:<id> per signal, plus any extras the caller passed in, then
> unique-sorts. Stops "the director forgot a signal" regressions.

From `internal/product/hypothesis_draft_test.go:337-340`:

> Dedupe contract 2026-09-15: when an equivalent hypothesis candidate
> already exists under a DIFFERENT id (minted by another source), the draft
> writer returns that ACTUAL id — never a freshly calculated id that names
> nothing on disk.

From `internal/product/hypothesis_draft_test.go:371`:

> And no second candidate was written.

### The placeholder gate has one door

From `internal/product/hypothesis_approve.go:18-20`:

> HypothesisDraftExpectedEffectPlaceholder is declared by the producer, in
> hypothesis_draft.go — one owner for the shared string. The gates below match
> on the prefix constant instead of restating that template.

From `internal/product/hypothesis_approve.go:22-28`:

> HypothesisDraftExpectedEffectPlaceholderPrefix is the fixed head every
> placeholder-formatted expected_effect starts with. Gates match on this
> prefix rather than the full template so the refusal also catches hand-typed
> variants of the same placeholder. The coupling test in
> hypothesis_approve_test.go asserts the prefix still heads the template:
> renaming the template literal without moving this prefix turns that test red
> instead of silently unlocking the gates.

From `internal/product/hypothesis_approve.go:31-34`:

> HypothesisApproveInput is the operator's approval write for one parked
> product_hypothesis draft. ExpectedEffect is the sentence the operator owes;
> Metrics and ObservationWindow are optional refinements of the draft's own
> fields; ReviewedBy names the approving human (empty defaults to "operator").

From `internal/product/hypothesis_approve.go:60-80`:

> HypothesisApprove is the governed door around the placeholder gate: the one
> verb that receives the operator's expected_effect sentence and writes it
> onto a parked hypothesis draft, receipted by an approval intent and exactly
> one outcome transition instead of a silent hand-edit of the candidate JSON.
>
> Three refusals are load-bearing (falsifiers 3, 4, and the verdict gate):
>   - an expected_effect that still starts with the operator placeholder is
>     refused — approving a draft by handing back its own blank is a no-op
>     wearing a receipt;
>   - a candidate whose verdict is not `park` is refused — only a parked draft
>     awaits this door; operationalize/reject are other verbs' words;
>   - a candidate whose result is already recorded is refused — the loop is
>     closed and the review verdict (not approval) is its door.
>
> The verdict deliberately STAYS `park` and the result stays `unknown`:
> `verdict == park && result == unknown` is the predicate that keeps a
> hypothesis in PendingReview (DoctorWithOptions), which feeds review-ready
> matching, and isOpenLoopHypothesis closes on a recorded result — flipping to
> `operationalize` here would silently drop the approved hypothesis OUT of the
> measurement path. Approval writes the sentence; measurement and the review
> verdict remain the loop's own later steps.

From `internal/product/hypothesis_approve_test.go:105-107`:

> TestHypothesisApproveRefusesPlaceholderSentence is falsifier 3: passing the
> placeholder text as --expected-effect must error. Handing the draft's own
> blank back to it would be a no-op wearing a receipt.

From `internal/product/hypothesis_approve_test.go:132-135`:

> TestHypothesisApproveRefusesResultedAndNonParkedCandidates is falsifier 4:
> an already-resulted candidate (the price-step-2499 shape) must error — the
> loop is closed and the review verdict, not approval, is its door. The
> non-parked variant refuses for the same reason from the other side.

From `internal/product/hypothesis_approve_test.go:170-172`:

> TestHypothesisApproveThenPlanBuildsOperatorSentence is falsifier 5: after the
> approval, BuildHypothesisPlan succeeds and the plan's ExpectedEffect is
> exactly the operator's sentence.

From `internal/product/hypothesis_approve_test.go:193-196`:

> TestHypothesisPlaceholderPrefixHeadsTemplate is the coupling falsifier: the
> gate prefix must remain the head of the placeholder template, so renaming
> the template without moving the prefix turns this red instead of silently
> unlocking the gates.

From `internal/product/hypothesis_draft_test.go:54-63`:

> TestHypothesisDraftProducesCandidateAcceptedByBuildHypothesisPlan pins the
> packet's "the existing hypothesis-plan door accepts the drafted candidate"
> invariant: the minted draft carries every field the plan door reads, and the
> window it derives spans the signals.
>
> The draft is approved first on purpose. The placeholder gate
> (BuildHypothesisPlan refusing an unfilled expected_effect) is the whole point
> of hypothesis_approve.go, so "accepted" now means "accepted once the operator
> has written the sentence" — proving the SHAPE is plan-valid without also
> asserting that an unfilled draft may be planned, which must stay refused.

From `internal/product/hypothesis_plan.go:107-113`:

> Fail-closed twin gate (work_6ede073fe356 falsifier 1): a director-drafted
> candidate parks with the literal operator placeholder as its
> expected_effect. Planning it anyway mints a review_required plan whose
> hypothesis literally IS "OPERATOR MUST WRITE: ...", making an unfilled
> draft indistinguishable from an approved one. The governed door around
> this gate is `compound product hypothesis-approve`, the only verb that
> writes the operator's real sentence.

From `internal/product/hypothesis_plan_test.go:174-181`:

> TestHypothesisPlanRefusesOperatorPlaceholderExpectedEffect is falsifier 1 of
> the hypothesis-approve packet (work_6ede073fe356): BuildHypothesisPlan must
> REFUSE a director-drafted candidate whose expected_effect still starts with
> the "OPERATOR MUST WRITE" placeholder, and the error must name the
> placeholder. Before the gate, the placeholder sailed straight through and
> minted a review_required plan whose hypothesis_key literally contained
> "operator_must_write_what_should..." — an unfilled draft was from that
> point indistinguishable from an approved one.

### Approval keeps the hypothesis in pending review

From `internal/product/hypothesis_approve_test.go:26-32`:

> TestHypothesisApproveRewritesDraftAndKeepsPendingReview is falsifier 2: the
> approval rewrites the candidate in place (placeholder gone, verdict STILL
> park, NextAction forward), records one loop transition, and the hypothesis
> stays in PendingReview (product doctor still counts pending_review: 1). A
> verdict flip to operationalize here is the regression this test exists to
> catch: it would silently drop the approved hypothesis out of the
> measurement path.

From `internal/product/hypothesis_approve_test.go:92`:

> The doctor assertion from the packet: still pending_review: 1.

From `internal/product/hypothesis_approve_test.go:212-217`:

> TestProductHypothesisQueueItemExposesApproveAction is packet item 3: the
> product-hypotheses review queue item must carry the approve verb as its
> Action — replacing the words-only "owner has not exposed a safe action"
> fallback — so `compound reviews` and the console can actually fire it. Also
> covers the legacy pre-gate plan (expected_effect still the placeholder):
> same action, plus a blocked reason that names the repair path.

From `internal/product/hypothesis_approve_test.go:280-281`:

> Legacy pre-gate shape: a plan whose expected_effect is still the
> placeholder. The action stays, and the blocked reason names the repair.

### Approval records an intent, then one outcome, on the exact generation it read

From `internal/product/hypothesis_approve.go:55-57`:

> recordLoopTransition is the transition-recording seam the approval door
> uses (tests inject failures and concurrent-writer wins at exactly the
> step the approval-integrity contract cares about).

From `internal/product/hypothesis_approve.go:114-118`:

> Exact-generation guard (2026-09-15): the approval CASes on the exact
> candidate record the gates just read, so a concurrent writer cannot win
> between the gate checks and the candidate write. ReadRecord is the
> descriptor-rooted read; ReplaceCandidateIfCurrent refuses a newer
> generation instead of overwriting it.

From `internal/product/hypothesis_approve.go:166`:

> Freeze the request before its intent; neither record claims the CAS won.

From `internal/product/hypothesis_approve.go:218-219`:

> approvalTransitionInput names the three approval records one act can produce:
> the intent, and the committed or refused outcome that settles it.

From `internal/product/hypothesis_approve.go:225-228`:

> Committed is the only thing that puts the approval act into after_refs.
> An intent and a refusal both leave the hypothesis where they found it, so
> neither may name an approval among the refs that describe the state after
> the move.

From `internal/product/hypothesis_approve.go:243-244`:

> One source trace across all three kinds: intent and outcome are two
> records of the same approval act, joinable by any reader.

From `internal/product/hypothesis_approve_intent_test.go:15-18`:

> approvalTransitionTrail returns every recorded transition that belongs to
> one candidate's approval act, so a test can read the whole receipt trail
> instead of only the id the call handed back. A refused approval returns no
> id at all, and an id-only assertion would therefore prove nothing.

From `internal/product/hypothesis_approve_intent_test.go:47-50`:

> claimsCommittedApproval reports whether a transition tells a reader that the
> approval actually landed: either it names the approval act among the refs
> that describe the state AFTER the move, or its summary speaks in the
> committed voice the happy path uses.

From `internal/product/hypothesis_approve_intent_test.go:61-69`:

> TestHypothesisApproveRefusedGenerationRecordsNoCommittedApproval is the
> approval-intent falsifier, and it asserts BOTH halves of one invariant: when
> a concurrent writer wins the candidate generation, (a) that writer's row
> survives byte-for-byte and (b) nothing in the recorded trail reports a
> committed approval. Half (a) alone was already true before the intent split:
> the candidate bytes were protected while a success-shaped transition —
> "approved ... expected_effect written" — stayed on the record for an approval
> the CAS had refused. Protecting bytes is half the invariant; the receipt has
> to be honest too.

From `internal/product/hypothesis_approve_intent_test.go:77-78`:

> The concurrent writer lands exactly once, inside the window the approval
> opens between its gate read and its candidate write.

From `internal/product/hypothesis_approve_intent_test.go:123`:

> Half (a): the concurrent writer's row stands, byte-for-byte.

From `internal/product/hypothesis_approve_intent_test.go:132-133`:

> Half (b): the receipt trail reads "intent, then refusal" and never
> reports a committed approval.

From `internal/product/hypothesis_approve_intent_test.go:152-155`:

> TestHypothesisApproveRecordsIntentThenCommittedOutcome keeps the uncontended
> path honest in the other direction: the intent is recorded first and the
> committed outcome — the transition the result hands back — is recorded only
> after the CAS actually replaced the candidate.

From `internal/product/hypothesis_approve_test.go:310-315`:

> Approval-integrity contract 2026-09-15: the transition evidence — since the
> intent split, the approval INTENT — is recorded BEFORE the candidate state
> changes. A transition-recording failure must leave the candidate
> byte-identical — no approval sentence, no NextAction rewrite — instead of an
> approved-looking candidate with no receipt (the pre-2026-09-15 order wrote
> the candidate first).

From `internal/product/hypothesis_approve_test.go:358-360`:

> The exact-generation guard: a concurrent writer who changes the candidate
> between the gate read and the write wins, and the approval refuses instead
> of silently overwriting their state (2026-09-15).

From `internal/product/hypothesis_approve_test.go:371-372`:

> The concurrent writer records its transition, then flips the candidate
> (a review verdict landing in the same window).

From `internal/product/hypothesis_approve_test.go:398`:

> The concurrent writer's state stands — never overwritten.

### Approval recovery replays the frozen operation

From `internal/product/hypothesis_approval_recovery.go:23-25`:

> The intent's content-addressed body freezes one operation, not another
> transaction registry. Byte images retain the exact candidate generations;
> the custody token records which gate-read generation authorized the CAS.

From `internal/product/hypothesis_approval_recovery.go:55-56`:

> The dedicated witness becomes visible in the SAME replacement as the
> sentence. ApplyReview preserves it; its input can only append citations.

From `internal/product/hypothesis_approval_recovery.go:63-64`:

> Match candidates' canonical payload encoding; recovery tests compare the
> frozen image with the actual descriptor-rooted committed record.

From `internal/product/hypothesis_approval_recovery.go:99-101`:

> Every replay builds the same terminal bytes from the frozen operation,
> including its original clock and evidence. A measurement is never used to
> reconstruct or replace the old approval payload.

From `internal/product/hypothesis_approval_recovery.go:134-135`:

> ActionRefs names the one frozen payload; EvidenceRefs also carries its
> direct artifact reference for existing transition consumers.

From `internal/product/hypothesis_approval_recovery.go:314-315`:

> PutJSON is immutable and idempotent: a raced or retried outcome must
> have these exact original bytes. Recovery NEVER replaces the candidate.

From `internal/product/hypothesis_approval_recovery.go:377`:

> Approval history and the current measured candidate are separate facts.

From `internal/product/hypothesis_approve_recovery_test.go:202-203`:

> A replacement without the witness is ambiguous, even if it looks like a
> later measurement. Recovery cannot infer that the earlier CAS lost.

### A plan candidate is read safely

From `internal/product/hypothesis_plan.go:16-19`:

> HypothesisPlan is a reviewed product experiment/review proposal from a
> product_hypothesis candidate. It keeps product learning evidence-shaped
> without silently editing product strategy, analytics sources, store assets,
> or promoted memory truth.

From `internal/product/hypothesis_plan_test.go:239-245`:

> TestReadHypothesisPlanCandidateRejectsPathTraversalID is the S3 red
> falsifier: readHypothesisPlanCandidate must reject a path-traversal-shaped
> candidate id before it ever touches disk. A candidate file with no "id"
> field is planted OUTSIDE inbox/product-hypotheses/ so a pre-fix reader
> (bare filepath.Join, id equality checked only AFTER reading) succeeds and
> defaults the empty id to the traversal string — proving the escape rather
> than a coincidental not-exist error.

### How the hypothesis tests are built

From `internal/product/hypothesis_approve_test.go:19-22`:

> The five falsifiers of the hypothesis-approve packet (work_6ede073fe356,
> recon work_76974eb65f88 §4). Falsifier 1 (the BuildHypothesisPlan gate)
> lives in hypothesis_plan_test.go. Synthetic product ids and metric names
> only.

From `internal/product/hypothesis_draft.go:208-210`:

> ReadHypothesisDraftCandidate reads the candidate the writer left so tests
> can verify the writer (production code keeps calling
> MintHypothesisDraftCandidate and the downstream BuildHypothesisPlan).

From `internal/product/hypothesis_draft_test.go:16-21`:

> harnessDraftHome seeds a COMPOUND_HOME with a signals log carrying one or
> more ProductSignal rows the tests can cite by id (MintHypothesisDraftCandidate
> looks the observed_at range up in loadSignals). The signal rows are the
> bare minimum schema LoadSignal accepts; richer fields do not change
> observationWindowForDraft. The log lands at ledger/product-signals.jsonl,
> the path signalsLog resolves to (not the package root).

## Consequences

The code carries no comment that points here; this record points at the code. A change to the placeholder gate, draft dedupe, the approval records or recovery updates the section it changes. The tests copy the draft minter and keep import guards; that is issue #86.
