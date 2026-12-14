# ADR-0046: Content drafts are reviewed in one weekly queue; a superseded model name is flagged, never refused

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/product/content_queue.go`, `internal/product/content_staleness.go`, `internal/product/content_queue_test.go`, `internal/product/content_staleness_test.go`, ADR-0008, ADR-0044

## Context

The content queue renders every reviewable draft in one review file and applies one verdict per draft. The staleness flag marks a draft whose body names a model the installed catalog marks superseded. Their code and tests carried, as comments, the reasons for both. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from. When the same comment stood in several files, it appears once with every place listed.

### One weekly review for every draft

From `internal/product/content_queue.go:20-42`:

> content_queue.go is the distribution-loop batch adjudication surface for
> ContentDrafts: ONE review artifact that renders EVERY reviewable draft
> (proposed + parked, across products) so a weekly review is a single edit-and-
> apply, not one ceremony per post. It mirrors the verdictflow bridge grammar
> (plan -> record -> load -> apply -> annotate) the panel-verdict and outbound
> bridges use, so the operator sees the SAME review shape everywhere.
>
> The apply verdicts are approve | reject | hold, one per draft:
>   - approve mints a governed post ActionIntent + PolicyDecision BOUND to the
>     draft (the S4 `act post` adapter consumes them) and moves the draft to
>     operationalized THROUGH the S1 door (OperationalizeContentDraft), which
>     itself refuses an expired draft. Approve on an expired draft fails closed
>     BEFORE any mint — no ActionIntent/PolicyDecision ever appears.
>   - reject retains the draft with state=rejected (keep-all-data; rejection
>     exhaust trains voice later).
>   - hold leaves the draft byte-identical.
>
> The mints are recorded to the canonical event store (resolvable by id) AND a
> ContentPostAuthorization is written under COMPOUND_HOME/content-post-
> authorizations/<draft_id>.json, so S4 can go draft_id -> authorization ->
> {action_intent, policy_decision, body_ref} and post through internal/act. This
> bridge NEVER posts publicly, authenticates an account, or mutates a product
> signal ledger.

From `internal/product/content_queue.go:51-53`:

> ContentPostCapability scopes the minted post ActionIntent. A standing grant
> for this capability + external_side_effect class is what a later S4 post
> step needs to actually publish; the S3 approval only mints the governed pair.

From `internal/product/content_queue.go:64-66`:

> ContentQueuePlan is the recorded batch surface: one row per reviewable draft,
> each carrying the RESOLVED body text (the operator reads the actual post, not
> a ref) and the prescribed per-draft apply guidance.

From `internal/product/content_queue.go:176-178`:

> ContentPostAuthorization is the S4-facing record keyed by draft id: it embeds
> the full minted ActionIntent + PolicyDecision plus the body ref, so `act post`
> can reconstruct and govern the actual publish without re-deriving anything.

From `internal/product/content_queue.go:195-197`:

> BuildContentQueuePlan scans every content draft, keeps the reviewable ones
> (proposed + parked), resolves each body's TEXT from the artifact store, marks
> the expired ones, and returns the batch plan. It performs no terminal effect.

From `internal/product/content_queue.go:350-352`:

> RenderContentQueueReviewYAML renders the editable per-draft verdict skeleton.
> A fresh draft carries a TODO verdict; an expired draft is pre-set to hold and
> marked expired (it is not approvable).

From `internal/product/content_queue.go:384-386`:

> ValidateContentQueueReview checks the schema and that no row carries a junk
> verdict (a still-TODO or empty verdict is treated as an undecided hold, not a
> hard error, so a partly-reviewed batch does not block the decided rows).

From `internal/product/content_queue.go:405-407`:

> ApplyContentQueueReview executes the per-draft verdicts. Each row is applied
> independently so an expired-approve refusal never blocks the decided rows; the
> refused draft stays byte-identical and no ActionIntent/PolicyDecision is minted.

From `internal/product/content_queue.go:448-449`:

> Best-effort reviewed marker + plan status flip, so a reviewed batch drops
> off the workbench needs-review surface. Never fails the apply.

From `internal/product/content_queue.go:458-460`:

> applyContentQueueRow applies one verdict. On approve it fails closed on expiry
> BEFORE any mint, operationalizes through the S1 door, then mints + records the
> governed post pair.

From `internal/product/content_queue.go:498`:

> Fail closed on expiry BEFORE any mint or state move.

From `internal/product/content_queue.go:504`:

> Move state THROUGH the S1 door (never bypassed); it re-checks expiry.

From `internal/product/content_queue.go:582-585`:

> contentPostIntent builds the external_side_effect / easy / local ActionIntent
> for one approved draft, mirroring the governed act-repoint intent shape. It
> carries the body ref in evidence so the S4 post adapter resolves the exact
> bytes, and a rollback_plan (required by the act gate for outbound writes).

From `internal/product/content_queue.go:854-856`:

> resolveContentDraftBody reads the draft's body TEXT from the artifact store so
> the operator reviews the actual post, not just a ref. A missing/corrupt body
> yields an empty text and a warning rather than failing the whole batch.

From `internal/product/content_queue.go:868-870`:

> contentDraftExpired reports whether the draft's expiry is at or before now. An
> unparseable expiry is treated as expired (fail closed): stale marketing must
> never post.

### The staleness flag informs and never refuses

From `internal/product/content_draft.go:201-206`:

> Warnings is the additive set of content-staleness flags. Slice 2 of
> the model-catalog envelope adds a check: a body naming a model the
> installed catalog marks superseded gets a visible flag here. The
> flag is INFORMATIONAL — the operator still owns the post; the gate
> never refuses a draft. Empty when the installed catalog has no
> superseded models, or when the body names no models at all.

From `internal/product/content_draft.go:262-265`:

> Content-staleness gate: surface a visible flag when the body
> names a model the installed catalog marks superseded. Slice 2 of
> the model-catalog envelope — read-only, no refusal, no
> mutation; the operator still owns the post.

From `internal/product/content_queue.go:96-102`:

> Warnings is the additive content-staleness flag set. Slice 2 of
> the model-catalog envelope adds a check: a draft body naming a
> model the installed catalog marks superseded surfaces a visible
> flag here so the operator adjudicating the weekly review sees
> the staleness signal next to the post text, not behind a
> separate verb. The flag is INFORMATIONAL — the operator still
> owns the post; the gate never refuses a draft.

From `internal/product/content_queue.go:258-262`:

> Content-staleness gate: surface the per-draft warnings
> computed at record time, so the operator adjudicating the
> weekly review sees the staleness signal next to the post
> text. Slice 2 of the model-catalog envelope — read-only,
> no refusal, the operator still owns the post.

From `internal/product/content_queue.go:319-322`:

> Surface a plan-level staleness summary so the operator sees the
> count at a glance (each per-row warning remains the per-draft
> detail). The slice-2 gate is INFORMATIONAL — never refuses, never
> overrides the queue's own status; the operator still owns the post.

From `internal/product/content_staleness.go:9-16`:

> content_staleness.go owns the slice-2 content-staleness gate: a draft
> body naming a model the installed catalog marks SUPERSEDED gets a
> visible flag. The flag is informational — the operator still owns the
> post; the gate NEVER refuses a draft and NEVER mutates home state.
>
> Lives in the product package (not internal/authority) because the
> consumer is the distribution-loop artifact, not the catalog itself.
> The catalog is the input, the draft is the output.

From `internal/product/content_staleness.go:18-29`:

> modelCatalogStalenessWarnings inspects a draft body against the
> INSTALLED provider+model catalog under $COMPOUND_HOME and returns a
> stable, sorted set of warnings naming any model the catalog marks
> superseded that the body mentions. The function is the read-only
> helper behind both RecordContentDraft and BuildContentQueuePlan so
> the gate behavior is byte-identical between the two call sites.
>
> Returns nil (empty slice) when:
>   - the installed catalog is missing (cold-start path; the gate
>     must NEVER hard-require the catalog),
>   - the catalog has no deprecated rows, or
>   - the body mentions no superseded models.

From `internal/product/content_staleness.go:39-44`:

> Lazy import: pull the deprecated model ids straight off the
> installed provider-catalog.json. We use the LOW-LEVEL catalog
> read here (not QueryModelCatalog) so the gate stays a thin
> reader and never depends on a query-result struct it doesn't
> otherwise need. The catalog file is the only artifact the gate
> needs to consult.

From `internal/product/content_staleness.go:48`:

> Cold-start / no-catalog path: gate is silent, never crash.

From `internal/product/content_staleness.go:146-159`:

> extractDeprecatedModelNames parses the installed provider-catalog.json
> at the minimal depth needed: the top-level "deprecated" list and each
> entry's "model" string. Fields we don't care about (providers, status,
> note) are intentionally ignored — the gate is a model-name presence
> check, not a structured catalog query.
>
> Returns a sorted, de-duped list of model ids. The list is the
> authoritative set of "models the installed catalog marks
> superseded", scoped to the model's presence in the top-level
> "deprecated" array; the per-provider scope that lives in each
> entry's "providers" array is consulted by the catalog query path,
> not the gate (a draft body that says "the legacy-model is gone" is
> still flagging real staleness even if only ONE provider marked it
> deprecated, so the gate is intentionally broader here).

### How a model name is matched in the body

From `internal/product/content_staleness.go:59-64`:

> Build a haystack token stream from the body so "alpha-flash"
> and "examplecorp/alpha-flash" and "the alpha-flash model" all
> match the same way. The token boundary guards against false
> positives like "alpha-flash-2" or "xalpha-flashx" — but
> provider/prefix matches ("examplecorp/alpha-flash") are
> explicitly supported per the F3 falsifier.

From `internal/product/content_staleness.go:83-88`:

> matchesBodyModelID returns true when the lower-cased body mentions the
> given model_id either bare, with a provider prefix ("provider/model"),
> or as a substring flanked by non-alphanumeric chars (so "xalpha-flash"
> doesn't accidentally hit "alpha-flash" but a sentence with a comma
> after the model name still matches). Whitespace and punctuation
> count as boundaries.

From `internal/product/content_staleness.go:94-96`:

> Provider-prefixed match: "<provider>/<modelID>" — the operator's
> preferred reference form per the F3 falsifier's "switching off
> examplecorp/legacy-model" case.

From `internal/product/content_staleness.go:110-111`:

> next char must be a non-alphanumeric boundary so
> "legacy-model-2" doesn't match "legacy-model".

From `internal/product/content_staleness.go:140-141`:

> isAlnumByte is a tiny ASCII alphanumeric check (digits + ASCII letters);
> intentionally narrow so a hyphen, dot, or slash is a model-name boundary.

### How the queue and staleness tests are built

From `internal/product/content_queue_test.go:54-55`:

> RED if the plan carries only the body ref: the operator would review a hash,
> not the post. Proves the batch resolves the actual body TEXT from the store.

From `internal/product/content_queue_test.go:83-85`:

> RED if approve fails to mint the governed pair, or does not operationalize the
> draft, or S4 cannot find the mints from the draft id. This is the core S3->S4
> contract: one ActionIntent + one PolicyDecision, bound to and findable by the draft.

From `internal/product/content_queue_test.go:156-158`:

> RED if approve on an expired draft mints anything or moves the draft. The mint
> must be strictly downstream of the expiry gate: no ActionIntent/PolicyDecision
> file may appear, and the draft must stay byte-identical.

From `internal/product/content_queue_test.go:197`:

> RED if reject drops the record: rejection is retained exhaust (keep-all-data).

From `internal/product/content_queue_test.go:223`:

> RED if hold has any side effect on the draft record.

From `internal/product/content_staleness_test.go:15-16`:

> contentStalenessTestNow is the deterministic clock the F3 falsifier uses
> so timestamp-derived ids don't drift across runs.

From `internal/product/content_staleness_test.go:19-23`:

> writeContentStalenessModelCatalog installs a small synthetic provider
> catalog into a fresh test home, with a deprecated model
> ("legacy-model", superseded by "alpha-flash") the F3 draft body will name.
> The fixture mirrors the slice-1/2 query test so the staleness gate
> speaks the SAME source authority the doctor speaks.

From `internal/product/content_staleness_test.go:77-85`:

> TestContentStalenessGateFlagsSupersededModelName is F3's red side: a
> content draft body that NAMES a model the installed catalog marks
> deprecated must surface a visible warning. The packet calls this out
> as a flag (NOT a hard refusal) so the operator still owns the post.
>
> RED at base: ContentDraftWarning and ContentQueueRow.Warnings do not
> exist; the staleness check is absent; the draft body is happily
> accepted without a flag. Green requires a visible warning on the
> draft AND on the corresponding queue plan row.

From `internal/product/content_staleness_test.go:93-95`:

> The body names the deprecated model by model_id; the staleness gate
> must look at the BODY (not the evidence_refs or voice pack) because
> the operator's post text is what we want to flag.

From `internal/product/content_staleness_test.go:115-117`:

> Re-read from disk to prove the flag was persisted, not just returned
> in memory (the falsifier guards against an in-memory-only check that
> the persisted record fails to carry).

From `internal/product/content_staleness_test.go:129-131`:

> The content-queue plan row must ALSO carry the flag, because the
> operator reads the plan, not the underlying draft, when adjudicating
> weekly posts.

From `internal/product/content_staleness_test.go:145-147`:

> The plan must NOT refuse the draft — staleness is a flag, not a
> hard refusal. The status remains "review_required" so the operator
> can still approve/reject/hold.

From `internal/product/content_staleness_test.go:153-157`:

> TestContentStalenessGateIsSilentOnCurrentModelName is F3's green side:
> a content draft body that NAMES a current model must NOT carry a
> staleness warning. A red result here means the gate is misfiring on
> legitimate posts and would flood the operator's review queue with
> false positives.

From `internal/product/content_staleness_test.go:194-199`:

> TestContentStalenessGateFlagsProviderPrefixMatch is a stronger version
> of F3: the body names a model with its provider prefix
> ("examplecorp/legacy-model"), the gate must still catch it. A red
> result here means the gate's name-matching regex/token logic is too
> narrow and operators who follow the "provider/model" convention slip
> through the flag.

From `internal/product/content_staleness_test.go:224-228`:

> TestContentStalenessGateIsSilentWhenNoCatalogInstalled is the
> no-installed-catalog edge: a draft recorded before any
> import-model-catalog run must NOT crash and must NOT spuriously flag.
> A red result here means the gate hard-requires the catalog, breaking
> the cold-start path.

From `internal/product/content_staleness_test.go:234-236`:

> No install. The body STILL names a model the operator wants to talk
> about; the gate must be silent because it has no installed truth
> to consult.

## Consequences

The code carries no comment that points here; this record points at the code. A change to the queue verdicts, the minted post pair or the staleness flag updates the section it changes. The comments that defended the hand-written catalog scanner and an unused-import guard were excuses; they are issues #82 and #83.
