# ADR-0058: Product judgments need a named operator, and reviews commit through the transition owner with exact witnesses

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/product/review_commit.go`, `internal/product/review_history.go`, `internal/product/review_plan.go`, `internal/product/review_queue.go`, `internal/product/action_plan.go`, `internal/product/source_issue_plan.go`, `internal/product/operator_card.go`, `internal/product/results_due.go`, `internal/product/product.go`, `internal/product/*_test.go`, ADR-0008

## Context

Product hypotheses, actions and source issues reach the operator as review artifacts, and the operator's review commits back into the product ledgers. The code and tests carried, as comments, the reasons for the provenance gate, the commit and recovery protocol, the queue actions and the terminal words. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from. When the same comment stood in several files, it appears once with every place listed.

### Product judgments need a named operator to adjudicate

From `internal/product/product.go:453-456`:

> Provenance debt (read-only; existing records are never rewritten).
> unattributed_judgments = product review records with no named actor;
> agent_annotated_judgments = records attributed to an agent lane that
> annotate but never substitute for an operator adjudication.

From `internal/product/product.go:1675-1681`:

> OperatorAdjudicated reports whether a product-judgment actor represents an
> operator adjudication rather than an agent annotation. It mirrors the panel
> sidecar rule (664e1a7 / the 2026-07-02 provenance ruling): an unattributed or
> agent-attributed judgment annotates the record but never clears an
> operator-gated pending/approval state. Only an explicit operator role token
> (or the configured operator identity) adjudicates; every other named actor —
> including agent lanes like codex/claude — is an annotation.

From `internal/product/product.go:1695-1697`:

> operatorActorTokens is the set of actor strings that count as an operator
> adjudication. It stays identity-free for the public repo (role tokens only)
> but honors the same env override the panel lane uses.

From `internal/product/product.go:1708-1711`:

> scanProductJudgmentProvenance reads (never rewrites) the product-review
> records on disk for productID and buckets them by attribution:
> unattributed (no actor) and agent-annotated (a named actor that is not an
> operator adjudication). Records missing/unreadable are skipped, not mutated.

From `internal/product/provenance_gate_test.go:3-7`:

> Falsifiers for the product-review provenance gate (packet
> 2026-07-10-product-review-provenance-gate). Each test fails before its slice
> lands: it asserts that a product judgment record refuses to exist — or to be
> treated as an operator adjudication — without a named actor, mirroring the
> panel verdict provenance rule (664e1a7 / 2026-07-02 ruling).

From `internal/product/provenance_gate_test.go:94-95`:

> Falsifier (d): a provenanced review's actor lands in all three sinks —
> the prr_ record, the evidence entry, and the Transition producer.

From `internal/product/provenance_gate_test.go:103`:

> sourcePath ends in .review.yaml so the prr_ record sink is exercised.

From `internal/product/provenance_gate_test.go:131-132`:

> plantProductReviewRecord writes a byte-stable prr_ record for a product so
> the doctor read-side can be exercised without rewriting it.

From `internal/product/provenance_gate_test.go:161-162`:

> Falsifier (e): an agent-attributed judgment is an annotation, never an
> operator adjudication — it does not clear an operator-gated pending state.

From `internal/product/provenance_gate_test.go:187-188`:

> Falsifier (f): a null-actor record is counted as an unattributed judgment and
> is never rewritten on disk (honest history, no laundering).

### Review and approval commit through the transition owner with exact witnesses

From `internal/product/product.go:336-337`:

> Only the approval CAS appends to this field. Measurement keeps it intact;
> caller-supplied evidence citations cannot establish an approval outcome.

From `internal/product/product.go:339`:

> Only the review CAS appends this witness. Citations cannot prove commitment.

From `internal/product/product.go:694`:

> The parsed request and its fingerprint must describe the same captured read.

From `internal/product/product.go:971-972`:

> JSON may have committed before Markdown failed. Repair the derived
> sibling from the CURRENT plan, without resetting a later plan status.

From `internal/product/review_commit.go:22-23`:

> Review intent and outcomes use the existing transition owner. The private
> artifact freezes one operation; it is not a second hypothesis authority.

From `internal/product/review_commit.go:40-41`:

> Persistence seams retain real storage behavior in production and allow
> deterministic failure/interleaving tests at the actual commit boundaries.

From `internal/product/review_commit.go:47-48`:

> ApplyReviewFile admits the parsed file revision, even if the path is replaced
> afterward. The operator's reviewer override is frozen with that exact input.

From `internal/product/review_commit.go:58-60`:

> ApplyReview accepts a programmatic request. Its source is a provenance label,
> not evidence that a file's bytes produced the typed value. File-backed callers
> use ApplyReviewFile to bind parsing and fingerprinting to one captured read.

From `internal/product/review_commit.go:73-75`:

> A per-operation transient lock prevents concurrent retries from mistaking
> an in-flight CAS for an interrupted one. Contention returns immediately;
> no global review/work lock is held across candidate publication.

From `internal/product/review_commit.go:112-113`:

> Legacy rows remain historical telemetry. Without a frozen operation they
> cannot be replayed as a new write or certified by a generic citation.

From `internal/product/review_commit.go:175-176`:

> Publication may have won before sync/ack failed. Only the surviving
> dedicated witness or exact postimage may settle this ambiguity.

From `internal/product/review_commit.go:271-272`:

> Review IDs are globally unique in the existing review history, even when
> a caller supplies another product/hypothesis under the same ID.

From `internal/product/review_commit.go:437-438`:

> Preserve the established success value; candidate_outcome carries the
> stronger commit evidence independently of downstream completion status.

From `internal/product/review_commit.go:456`:

> The home habitat catalog owns lock/ as transient, placement-allowed state.

From `internal/product/review_commit.go:497-501`:

> Match the existing candidate/run-attempt owners: exclusive creation, then
> open the exact existing regular file if a concurrent creator won. A single
> O_CREATE open returned ENOENT during simultaneous creation in the
> Go 1.27.1 Darwin reproducer; this does not identify a kernel/runtime cause.
> Do not retry missing/replaced authority or classify it as lock contention.

From `internal/product/review_commit_test.go:70`:

> The real reader captures A, then the source changes before admission.

From `internal/product/review_commit_test.go:115-116`:

> On replay, matching parsed fields are insufficient: compare the captured
> bytes, not a later reread of the path restored to A.

From `internal/product/review_commit_test.go:462`:

> A failed child must not leave its siblings writing into a removed fixture.

From `internal/product/review_commit_test.go:602`:

> only the exact empty synthetic obstruction

From `internal/product/review_history.go:14-16`:

> The existing review ledger remains the history owner. A short inode lock
> makes check+append atomic across different review operations and protects
> readers from observing an in-flight partial row. No candidate lock is held.

From `internal/product/review_history.go:56`:

> retain historical bytes, expose one logical immutable row

### Plans and cards are review artifacts that admit no work

From `internal/product/action_plan.go:23-24`:

> ActionPlan turns a projected product loop action card into a review artifact.
> It admits no work and mutates no product loop ledgers.

From `internal/product/action_plan.go:420-421`:

> RefuseUngroundedActionWork stops a reviewed card before a create-plan is
> recorded when its release, route, or outcome gate is red.

From `internal/product/observation_verdict_test.go:182-184` (the second sentence only; the first said a later extraction into `internal/verdictflow` was still to come, and it has landed, so that sentence is dropped as stale):

> The two "recorded file == render func output" equalities are the shared plan-record seam's teeth: a mutation in verdictflow's record path reddens them without touching product's own render code.

From `internal/product/operator_card.go:18-20`:

> ProductName commonly carries a "product:" machine prefix (e.g.
> "product:demo-app"). HumanizeEntity strips it so the sentence and
> context_label read as a plain product name, not a machine ref.

From `internal/product/operator_card_annotate_test.go:10-14`:

> TestAnnotateProductActionReviewItemFillsFallback covers gap #1's
> product-action-cards area: annotateProductActionReviewItem tracked
> readiness/actions/decision-card but never computed the operator card, so a
> legacy recorded plan (written before card injection existed) kept
> rendering the generic fallback sentence.

From `internal/product/review_plan.go:15-17`:

> ReviewPlan turns a pending product hypothesis plus explicit ProductSignal
> evidence into review artifacts. It does not resolve the hypothesis, infer
> causality, create claims, or mutate a product surface.

From `internal/product/source_issue_plan.go:14-16`:

> SourceIssuePlan turns an open product source issue into a reviewed closure
> draft. It does not close the issue, log a durable product change, or mutate a
> product surface.

### The review queue fires the governed approve verb, and terminal words have one owner

From `internal/product/review_queue.go:16-18`:

> productHypothesisReviewArea is the reviews area the product package files
> hypothesis plans under (reviewartifact.Dir "product-hypotheses"; see
> RecordHypothesisPlan).

From `internal/product/review_queue.go:21-23`:

> AnnotateReviewQueue attaches product-review hints to generic review artifacts.
> It does not load product ledgers, mutate artifacts, apply reviews, or change
> hypotheses; it only makes the existing reviewed-result import seam visible.

From `internal/product/review_queue.go:45-51`:

> annotateProductHypothesisItem replaces the product-hypotheses area's
> words-only group fallback ("approve it" with no command) with the governed
> approve verb as the item's queue Action, so `compound reviews` and the
> console can fire it. The action's argv deliberately omits
> --expected-effect — the operator sentence is required input a renderer
> collects (the route-promotions --rationale precedent); running the bare
> argv fails closed with "expected_effect required".

From `internal/product/review_queue.go:74-76`:

> A plan minted before the placeholder gate landed (legacy row): the
> hypothesis literally is the blank. Approval is the repair path —
> re-plan after it succeeds.

From `internal/product/review_queue.go:82-88`:

> productHypothesisApproveAction emits the one clean-argv (argv[0]=="compound",
> no shell) action for a parked hypothesis awaiting the operator's sentence.
> The CLI requires --expected-effect; it is deliberately omitted from Argv —
> a governed renderer appends ["--expected-effect", <operator text>] at
> execution time (the route-promotions --rationale precedent), and the verb
> itself refuses the "OPERATOR MUST WRITE" placeholder, so no placeholder
> sentence can ever run through this action.

From `internal/product/review_queue.go:144-146`:

> Terminal words are owned by reviewartifact.TerminalStatus; the switch
> this replaced listed five of the seven and billed candidate_recorded
> and completed reviews to the operator as missing drafts.

From `internal/product/review_queue.go:198-199`:

> Terminal words are owned by reviewartifact.TerminalStatus; this switch
> carried the same stale five-word copy as the product review annotator.

### Results due is a pure read of the doctor's pending hypotheses

From `internal/product/results_due.go:11-14`:

> ResultDue is one hypothesis the doctor holds as pending review: it waits
> for a verdict (did the change work?). SignalIDs lists the signals that match
> it (ReviewReady); a hypothesis can be due with none, when its window passed
> and no signal matched its metrics.

From `internal/product/results_due.go:27-33`:

> ResultsDue lists every hypothesis across all products that the doctor holds
> as pending review, read through the same doctor and product folding that
> Authority uses. It is a pure read: it writes, approves and reviews nothing,
> and it keeps placeholder drafts in the list (ExpectedEffect tells a caller
> whether anyone wrote the draft; see HypothesisDraftExpectedEffectPlaceholderPrefix).
> A nil store reads no claims: product spellings are then not folded into
> the identity owner's one name, and no memory lock file is taken or created.

From `internal/product/results_due_test.go:10-12`:

> TestResultsDueListsEveryPendingHypothesisOnceWithItsSignals checks the
> read against the doctor counts Authority already reports: one row per
> hypothesis pending review, each carrying the signals that match it.

## Consequences

The code carries no comment that points here; this record points at the code. A change to the provenance rule, the review commit, the queue annotations or results due updates the section it changes. No excuse comments were found in this part of the slice.
