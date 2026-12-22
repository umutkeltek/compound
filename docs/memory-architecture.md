# Memory Architecture

> Scope note: in the substrate, **memory is one slice, not the whole system** — see
> `architecture/substrate.md` (one meaning owner) and `architecture/transition.md` (the apex object is
> `Transition`, not a memory record). This doc details the memory slice (built at roadmap **P6**); promoted
> claims/positions are durable ledger authority, not rebuildable views.

Memory's differentiator is not storage or summarization. Distillation produces
candidates; memory decides what survives, why it survives, and how it is recalled.

The moat is:

```text
deterministic scope
+ temporal authority
+ promotion discipline
+ typed recall
+ evidence-backed assembly
```

## Object Model

`Entity` is the routing backbone. Typed `Edge` records evolution. `Claim` is the
smallest promotable durable memory object.

- **EvidenceItem**: immutable, citable raw material. Evidence supports claims; it
  is never truth by itself.
- **Entity**: routed thing such as a project, product, repo, server, person,
  concept, topic, doctrine, or tool.
- **Claim**: smallest durable statement Compound can reason about. A claim can be
  candidate, promoted, superseded, retired, or rejected. Current recall and positions
  honor named retirements from accepted, operator-reviewed decisions at the requested
  ledger sequence. A retired ruling remains available in decision history and in
  recall at a sequence before its replacement.
- **Position**: current stance for one fact slot (`entity + topic/domain +
  predicate + claim_type`), derived from promoted claims and
  supersession/review edges. For a decision carrying an explicit `decision_id`,
  that named identity is stronger than predicate: predicate aliases inside the
  same topic/domain intentionally share one slot. Topic remains the broader
  aggregation axis used by Patterns and exact-object echo detection; it is not
  version identity.
  Position rows are rebuildable materialized folds; claims and edges remain
  authority. Current truth is a position, not the newest note or highest-ranked
  search hit. Fold schema v0.2 stamps each row and ignores an older checkpoint
  until a global `compound memory fold` rebuilds it.
- **Pattern**: repeated through-line across claims or positions.
- **Edge**: relation such as supersedes, contradicts, refines, supports,
  mentions, owns, part_of, or narrows_to. Relation hints are structural ledger
  edges, not a `relation` candidate kind or inbox.

## Ledger Is Authority; Engine Is View

The append-only ledger owns canonical derived knowledge objects:

```text
evidence.jsonl
entities.jsonl
claims.jsonl
positions.jsonl
patterns.jsonl
edges.jsonl
```

Layered scope currently rides typed topic/entity edges such as `part_of` and
`narrows_to`; a separate `scope_assignments.jsonl` ledger is not implemented.
Claims may carry optional `topic_refs[]`. Rows that predate `topic_refs[]`
remain valid and recallable; topic-scoped recall simply excludes them when a
topic subtree filter is requested.

Topic narrowing now has a live work-path consumer, not just the `memory recall
--topic` / `memory position --topic` CLI. The ContextPack builder threads an
optional topic (`Input.Topic`, surfaced as `compound orient --topic <slug>` and
`hook.Fixture.topic`): when set, ambient recall resolves the topic subtree once
via `TopicSubtree` and keeps only claims/positions whose `topic_refs[]` intersect
it, using the same exported `mem.ClaimHasTopicRef` gate the recall/position paths
use. Out-of-topic claims that would otherwise have surfaced are recorded in the
pack's `excluded` list with a topic reason, and the pack summary stamps the
narrowing so the artifact shows recall was topic-scoped. An empty topic is a
guaranteed no-op: the gate is skipped, ids are byte-identical, and ambient recall
behaves exactly as before.

Retrieval engines are rebuildable views. They may own indexes, ranking, embeddings,
and low-level query execution, but they must not own visibility, promotion,
supersession, source identity, or canonical IDs.

## Scope Resolution

Compound must not trust cwd. Symlinks, shells, agent launchers, and generated
workspaces make cwd a weak operational hint.

Scope is resolved from deterministic signals:

1. Explicit identifiers.
2. Registered aliases.
3. Source metadata.
4. Human decision-turn mentions.
5. Agent mentions.
6. Session title.
7. Cwd only as a future weak hint, never as authority.

When attribution is unclear, Compound should return `unresolved` or `multi_scope`
instead of guessing.

## Recall Planning

Recall starts with hard filters before any engine breadth:

- visibility;
- permissions;
- source trust;
- retired/superseded status;
- explicit time bounds.

Soft ranking can then use entity, topic, source, confidence, recency, and last
retrieved signals.

Modes:

- entity-anchored precision;
- hybrid breadth through an optional engine;
- temporal evolution through positions and supersession edges;
- conservative ambient injection from operational/world-visible promoted memory.

Operational repository snapshots, including `current_branch`, HEAD and dirty/ahead counts,
never enter ambient ContextPacks or generated harness memory digests. Explicit
historical recall still returns these claims; decisions about current Git state
require a fresh source-control snapshot.

Raw evidence and private evidence quotes are not ambient by default. This is a
statement about evidence bodies, not about claim visibility: a promoted claim
with `visibility: private` still passes the orient ambient gate by design
(`memoryVisibilityAllowedForOrient` in `internal/contract`), subject to the
per-repo-kind `MemoryRule`, which can mark `personal-corpus`/`self-model`
claims explicit-only or forbidden.

Admission happens before operator review: deterministic source metadata
(`source=knowledge_import`) enters the source-index tier and knowledge extraction
outputs (`source=knowledge_extraction`) enter the annotated-evidence tier. Both
are parked, not `proposed` operator approval rows. Durable memory candidates,
decisions, principles, conflicts, and other canon-changing claims remain
`proposed` and operator-gated unless a later class-tier automation rule
explicitly proves a clean audit window.

Annotated knowledge-class candidates are evidence, not ambient memory. When a
panel verdict for a knowledge candidate (`knowledge:*` entity or
`source=knowledge_extraction`) asks for `needs_human` / `needs_trial`, Compound
records that panel finding as a candidate annotation and keeps the candidate
parked. Default recall remains promoted-claim-only; `memory recall <entity>
--include-evidence` may surface annotated candidates as opt-in evidence. A panel
`promote` verdict still requires a valid promotion basis and reviewed provenance;
annotation is not an adjudication verdict and never widens the memory verdict set.

The pending-adjudication sweep acts only on an explicit `proposed` state. It skips
records with a missing or blank state, including source-candidate records, without
rewriting them or freezing a promotion operation for them.

After recovery abandons a frozen promotion pass, the next pass validates that
terminal frame's provenance, frozen intent, planned summaries, recorded partial
results and any recorded finalization before planning fresh work from current
candidate generations.

## Nine Questions

Every durable object should answer:

```text
what was claimed
who said it
when it was true
which entity it is about
why it is believed
how it can be cited
whether it is active/superseded/retired/candidate
whether it is safe to recall ambiently
when it was last useful
```

## Memory Health Is Per-Transition

A memory miss is a *failed transition*, not just "missing memory." A health check (`memory doctor`,
P6) reports WHICH hop failed, because the fix differs per hop:

```text
source capture → promotion → sync → embedding → retrieval → authority framing
```

The recurring legacy-index anchor drift was a failed `promotion/sync → retrieval` hop — curated
facts never became retrieval facts — not absent memory. Reporting "memory missing" sends the fix to
the wrong owner; reporting the failed hop sends it to the right one.

## Distillation Is A Transition Format, Not A Memory Format

Mining raw generated artifacts (session scratch, product-repo outputs) must not turn scratch into
canon. The discipline, learned under execution pressure:

- **Classify metadata before reading content.** Path/owner/size metadata routes most artifacts into
  review lanes (promote-candidate, durable-mining, stale-compare, source-control, archive/ignore)
  *without* opening their bodies — content is read only inside a bounded owner step.
- **Emit bounded snippets, not copies.** Mining output is hashes + owner targets + short snippets +
  `no_promote` rows — enough to route the next move, not enough to make the source's scratch into
  canon. The source stays source.
- **Owner writeback is a gate, not a write.** Before any canon mutation, a writeback gate maps each
  candidate to its current owner surface, proves upstream status unchanged, and names the later apply
  step as the *only* write path. Canon promotion happens at the owner, never in the mining artifact.
- **Checkpoint long mines.** A rolling distillation checkpoints evidence at each bounded stage and
  supports finalize/resume from those checkpoints — never re-pay upstream chunk calls when a late
  synthesis step fails or exceeds context.

## Adopted Patterns (external-systems synthesis, 2026-06-28)

A blind audit of eight memory/storage systems (mem0, mempalace, agentmemory, OpenViking, tidb,
turbovec, a Postgres brain-layer, graphify/codegraph) converged on a small set of mechanisms. They validated
this architecture (owned ledger + rented engine + relevance-gated recall + candidate-first adjudication)
and sharpen it. The patterns, by the axis they improve:

**ALIVE (delta / temporal) — MVCC-by-fold.** The append-only ledger carries a monotonic `seq` (a logical
version clock). A supersession edge *is* the version chain; a claim/edge carries `valid_from` / `valid_to`
(`current = valid_to is null`) and supersedes by stamping `valid_to`, never by deleting. "As of T" recall
is a deterministic **fold** of the ledger bounded by `seq ≤ T`; "what changed from X to Y" is fold-to-X vs
fold-to-Y diffed. Compaction is a periodic **materialized checkpoint snapshot** of folded Positions/Patterns
at `seq N` — so `now` reads are fast — but claims are **never garbage-collected**: history is the product.

**ACCURATE — provenance everywhere, contradiction over deletion.** Every Evidence→Claim and Claim→Claim
edge is tagged with how it was derived (`deterministic | extracted | inferred | ambiguous`) and a
confidence; `ambiguous` auto-surfaces for review, and unresolved claims sit in a queue awaiting evidence.
A contradicted claim gets a **contradiction edge** and supersession, never a hard delete (retire by
visibility). Adjudication is **LLM-extracts / code-decides**: the model proposes facts only — it may not
update or delete — with relative dates resolved to absolute at extraction (observation date ≠ current date),
and existing claim ids remapped to small integers before the model sees them (it cannot invent ids).

**SMART — task-shaped recall, not flat top-k.** Hard filters (visibility/retired/scope/time) run before any
engine breadth. Recall then seed-matches, walks **bounded typed edges** (BFS/DFS) around the seeds, and
returns a **token-budget-trimmed subgraph** plus a **coverage verdict** — on a gap it names the missing
claim rather than fabricating a trace. Runtime context uses the same rule: `ContextPack.active_memory[]` contains
only current `claim://...` refs from the owned ledger that match repo/task context and repo-kind memory policy.
Session-start hooks may render those compact claim lines, but rented source stores and MemoryEngine indexes remain
evidence/adapters, never authority. `compound memory candidates --json` is the read-only candidate inbox
door for renderers/agents: it reports counts and filtered candidate rows without evidence refs by default;
`--include-evidence` is the explicit gate. Patterns are computed **structurally** (high-degree claims =
load-bearing positions; high-betweenness cross-cluster bridges = contradiction/cross-domain candidates),
no LLM required. Temperature is a **derived** score (`salience·decay + reinforcement-on-access`), not a
hand-assigned tier, with `salience` driven by evidence-count and position-strength. Built as the
`compound://projections/memory-temperature` projection (`compound memory temperature --rebuild`): a
build-time, recency-decayed join of the capability-usage projection's injected/consumed/ignored signal
against current claims, fed into ambient recall as a bounded (±0.25) additive rank term. That
`ignored` requires an exact `skills.explicit_non_use` declaration bound to a work, actor,
and receipt proof. An absent transcript match, including a readable scan with no match,
is unknown and neutral. A transcript mention enters `skills.referenced`; only an explicit
application method may warm a claim. Historical `used_declared` alone supplies neither
negative nor positive claim evidence because its writer was ambiguous.
Capability usage itself is a rebuildable view: v0.2 joins task-scoped `ContextPack.capability_offers[]`
with bounded `PostToolUse` Skill metadata and later close receipts. Each immediate row carries capability,
harness/lane, work/session, trigger explanation, and outcome; per-capability `fired_count` / `last_fired`
become visible before SessionEnd without writing observations back into the capability authority.

Temperature RANKS; the **volatile** visibility EXPIRES. A volatile claim is the ladder's "useful now,
expires unless reinforced" made real: promoted and recallable under matching scope, never ambient, and
carrying a mandatory `expires_at` clock (a clockless volatile write is refused at every door; doctrine-class
claims — canon `operator_permanent` — may never be volatile at all). The `volatile` synthesis-sweep stage
reads the temperature projection as data: net consumption (consumed − ignored > 0) within one half-life
extends the clock to `last_injected+30d` (deterministic target + strictly-later guard = idempotent re-runs);
an expired, unreinforced volatile claim supersedes to a cooled version (`visibility: retired`,
`cooled_reason: volatile_expired_unreinforced`) — decay, never delete — with a receipt row carrying the
one-line undo, `compound memory volatile-restore <cooled_claim_id>`, which re-arms with a FRESH `now+30d`
clock so a restore never instantly re-cools. Gated-tier (product_fact/unclassified) expiries are carded for
the operator, not silently cooled: only low-risk classes are authorized for silent state change.

**EFFICIENT — the engine rents, and is cheap.** The `MemoryEngine` advertises a `capabilities` set
(unsupported ops raise, never silently no-op) and holds only vectors/ids/metadata — zero authoritative
state. Vector rows are stamped `<provider:model>:<dims>` + a corpus-generation hash, so a model/prompt/dim
swap is detected as stale and only drifted rows re-embed; opening a store with a different embedder is a
hard error. Claims carry tiered summaries (abstract / overview / detail) so recall returns the cheap tier
and drills down on demand. The default engine is a no-op/local one (the ledger alone answers exact and
delta queries); a quantized ANN engine (turbovec) is the breadth `Query` adapter — its allowlist is honored
in-kernel, so "hard filters before breadth" stays cheap rather than a recall-losing post-filter.

**Mechanical invariants (so the patterns are true, not just phrases).** `seq` is allocated under an
exclusive advisory file lock (`COMPOUND_HOME/lock`) that wraps the prior-lookup + seq-bump + claim/edge
append — so monotonic-unique holds even across concurrent writers (single-writer is the norm; the lock
makes it correct), and the lock releases on fd close so a crash can't wedge the ledger. An engine that
lacks a capability returns an explicit `ErrUnsupported` — never a silent `nil` — so a missing index can
never masquerade as "no results"; the default no-op engine raises, and recall stays answerable from the
ledger alone.

> Rationale, per-system attribution, the turbovec integration decision, and the rejected anti-patterns
> (LLM-as-memory-manager, lexical contradiction, post-engine filtering, graph-RAG, hyperscale machinery)
> are recorded in the private audit synthesis. Engines stay swappable; the typed Claim/Position/Pattern
> edge graph with provenance is the part compound owns.

## The breadth-engine protocol (how a real ANN engine plugs in)

The default engine is in-process and lexical; a real semantic engine (turbovec) is rented as a
**sidecar** behind one compound-owned wire protocol — chosen over cgo because cgo can't be tested
without the native toolchain and shares a crash domain with the core, while a sidecar keeps the
core a single pure-Go binary and the engine genuinely swappable.

- **compound owns the protocol; the engine is rented behind it.** Newline-framed JSON, schema-
  versioned, on stdout (logs to stderr only): `capabilities` · `index` · `query` · typed error
  envelope. Defined in `internal/mem/protocol.go`; the pure-Go reference engine
  (`RunReferenceEngine`, shipped as `compound-mock-engine`) is the executable conformance baseline
  the real turbovec sidecar must match — so the whole adapter is proven with **zero Rust**.
- **Transport-pluggable.** A `Transport` interface carries one round-trip; the default is a **held
  coprocess** (spawn once, keep the index warm — no reload per query), with a per-op exec and a
  socket as alternate impls behind the same client.
- **The embedder lives in the sidecar.** Only claim *text* crosses the wire; the core never holds
  model weights or serializes vectors, and stays a single cross-compilable binary.
- **The relevance gate crosses explicitly.** The ledger computes the allowlist and sends it under
  `gate:list`; an empty allowlist matches **nothing** (fail-closed — it can never leak retired or
  superseded claims). `gate:all` is admin-only and the core never emits it.
- **Index is idempotent on the corpus generation** (= ledger max seq), so the engine never
  re-embeds the whole corpus per query.
- **Engine ownership is mechanically checked.** `compound memory engine-doctor <query>` hashes
  `COMPOUND_HOME/ledger` before/after a breadth query, reports engine/ledger generation, and fails if
  a rented engine mutates owned ledger bytes. A generation-correlated owned-ledger advance during
  the probe gets one stable retry instead of being blamed on the engine; an engine generation truly
  ahead of the ledger is refused and is never rebuilt backward.
- **Configured engine health is part of the normal memory chain.** `compound memory doctor` leaves
  `sync/embedding` skipped when no sidecar is configured; when `COMPOUND_MEM_ENGINE_BIN` is set, the
  same hop probes the configured sidecar, reports engine generation/hits and ledger immutability, and
  fails degraded/unhealthy configured engines instead of treating them as absent.
- **Engine swap parity mechanically checked.** `compound memory engine-compare <query>` requires
`COMPOUND_MEM_ENGINE_BIN`, runs the owned lexical reference and configured sidecar over the same
ledger-gated query, and fails if ledger bytes change. Exact mode fails if hydrated claim ids diverge.
`--allow-expansion` is explicit for semantic/legacy-memory sidecars: every reference hit must remain
covered, degraded sidecars still fail, and extra allowlisted current claims are reported as
`expansion`, not `match` or authority. This is the acceptance gate for legacy/vector sidecar adapters
before they are trusted as rented breadth.
- **Bake-off misses are clinic evidence, not one undifferentiated failure.** `compound memory bakeoff
  run` records every miss as one of `absent_claim`, `held_by_review_gate`, `duplicate_twin`,
  `wrong_entity`, `synonym_alias_missing`, `semantic_lane_inactive`, `rank_miss`, `privacy_filter`,
  `stale_or_volatile_claim`, `expected_id_wrong`, or `noisy_claim_pollution`, then emits the measured
  top three with query/claim evidence refs and bounded owner fixes.
- **Identity guard, fail-closed.** compound records the embedder it indexed with; if the sidecar
  reports a different one, breadth is **refused** (`ErrEmbedderMismatch`), never silently degraded —
  a silent model swap would wreck recall invisibly. A down sidecar degrades to `ErrEngineUnavailable`
  (the ledger still answers exact/as-of); the two are distinct on purpose.

Config (overlay): `COMPOUND_HOME/config/memory-engine.yaml` can persist the default
rented sidecar profile, while `--engine-profile`, `COMPOUND_MEM_ENGINE_BIN`, and
`COMPOUND_MEM_ENGINE_EMBEDDER` stay explicit overrides. Older `COMPOUND_ENGINE_BIN`
adapters speak a different protocol and are not part of the spine memory engine seam.
`compound-memory-cli-engine` is a read-only external memory CLI sidecar: it uses a
configured query command as expansion context over claim text that compound just
indexed, returns only allowed claim ids, maps a broken backend to `ErrEngineUnavailable`,
and rejects mutating command templates before the external CLI is invoked. The real
`COMPOUND_MEMORY_CLI_PROFILE` is an opt-in profile selector for built-in
read-only local memory CLI presets. Bin, template, and embedder remain explicit
environment overrides, so these profiles are adapter convenience rather than spine
dependencies. A real vector sidecar
(Rust plus its embedder) is an **external artifact**, never vendored
into the public core.

## Target doctrine (operator-ratified 2026-07-09): quiet memory, conflict-only questions

The end-state this architecture serves, stated once so every agent aims at the same thing:
**memory should be so smooth the operator does not notice it, and the system may ask the
operator a question only when evidence genuinely conflicts.** The operator's decision load
must trend down over time; per-item "is this memory correct?" review is a design failure,
not a workflow. Four pillars, each with a deterministic floor so the whole layer works with
zero models available and gets richer — never merely functional — as models attach:

1. **Embedder-agnostic by structure.** Every embedder (local or hosted) is an identity-stamped
   adapter behind the engine seam — swappable, never authority, never load-bearing. Named
   defaults per lane are configuration (private lanes default local; hosted embedders are
   legitimate for non-private lanes). With no embedder at all, lexical + graph lanes still
   answer correctly. The identity guard refuses mixed-embedder indexes; an unreachable engine
   degrades, never breaks.
2. **Queries are enriched before retrieval.** A deterministic expansion stage (aliases and
   entity/term bridges mined from the capability graph and the ledger's own vocabulary) maps
   casual phrasing onto system terms — boost-never-gate, byte-identical when disabled. An
   optional local-model rewrite lane (vocabulary-constrained to the corpus's real tokens) may
   sit on top, behind the same fail-open discipline; it is never required for correctness.
3. **The system reconciles itself in the background.** Maintenance runs compare what memory
   claims against what receipts and transitions show actually happened; parked, un-corroborated
   candidates decay on schedule; corroborated ones raise themselves; usage warms what sessions
   actually consume and cools what they ignore. All of it acts through receipts with one-line
   undo — propose-only where a surface is governed, silent where evidence is decisive.
4. **The operator sees exactly two surfaces.** A weekly digest (what promoted, reopened,
   decayed, and how to undo any of it) and a conflict card that appears only when evidence is
   genuinely split — "in this project, in this context, memory holds A but evidence shows B;
   which representation is correct?" Everything else is the system's job.

The standing invariants are unchanged by this doctrine: the ledger gates and the engine ranks;
adjudication is the only birthplace of a claim; privacy classes never cross silently; and a
claim promoted by evidence reopens the moment evidence turns.

## Lessons and status (operator ruling 2026-11-03)

Eight collect -> propose -> review loops stopped at one review step that nobody
staffed: tens of thousands of parked candidates, four adjudications ever. The
learning that worked bypassed the machinery: the agent that tripped on a
problem wrote a dated why/how note and edited the skill it tripped on. It works
because the writer is the adjudicator and the consumer is known. The rules
below make that the governed path. Humans gate by setting this envelope, not by
being paged per item.

1. **Lessons promote on write.** `compound memory lesson --why W --how H --by A
   [--skill S] [--trigger TOOL:REGEX] [--evidence REF]... [--slot entity::predicate]`
   appends one claim with `claim_type: lesson`, `valid_from` = now,
   `promotion_basis: lesson_on_write`, and provenance qualifiers (`why`,
   `written_by`, `written_on`, `harness`, `skill`, `trigger`). It emits the
   usual `memory_delta` Transition. No candidate, no adjudication step. Why,
   how and actor are required; each text is one line (detail goes behind
   `--evidence`). Bounds: why and how at most 600 bytes, the how of a lesson
   with a trigger at most 300 (it is the injected line), `--by` at most 64.
   `--by` is cleaned before it is checked and stored, on the door and every
   lesson verb: invisible characters (control and format characters, such as
   a zero-width space) are removed, and only plain ASCII letters, digits and
   `: . _ - @ /` are accepted. The stored author is then exactly what the hook
   shows, and a look-alike owner name (a zero-width space inside `operator:`,
   a Cyrillic letter) cannot pass the owner-name check. `lesson` is not in the candidate `ClaimTypes`, and
   `lesson_on_write` is not a candidate promotion basis, so no other path can
   mint a lesson.
   - **Slot.** Default slot is `skill:<name>` (or `lessons`) `::
     lesson.<hash of the normalized why>`; pass `--slot` to target an existing
     slot on purpose. Positions read `<entity>::lesson::slot-<hash>`.
   - **Skill line.** With `--skill`, the door resolves `<repo>/skills/<name>/SKILL.md`,
     then each `--skills-dir`, then each dir in `$COMPOUND_SKILLS_DIRS`, and
     appends one dated line (why + how + claim id) to the file's `## Lessons`
     section (created at the end when absent), and, when the lesson has a
     trigger, a hook-index line
     `trigger: {"id":"claim_…","tool":"Bash","pattern":"…","how_to_apply":"…","source":"lesson:claim_…"}`.
     Append-only and idempotent per line (a re-run fills in only missing
     lines). An unresolved skill refuses before any ledger write.
   - **Trigger format** (consumed by the tool-call hook): `<tool>:<regex>`.
     `<tool>` is the harness tool name (`Bash`, `Edit`, `Write`, `Read`, ...)
     or `*`; it may not contain `:`. `<regex>` is Go RE2, matched against the
     tool call's primary input (the command for `Bash`, the file path for
     file tools). A new regex may be at most 256 bytes, must compile to at
     most 1000 instructions, and must cost at most 400 µs per KiB on fixed
     worst-case inputs (6.4 ms on a 16 KiB command; the hook runs it on every
     call), and it may not
     fire on ordinary calls (`ls`, `git status`, `ls -la`, a long ordinary
     command, an empty input, a plain Read, Write or Edit) unless `--allow-broad-trigger` is given, which is recorded on the
     lesson (`broad_trigger: allowed`) and ranks it last. Example:
     `Bash:proof-check.*\|.*jq`. `mem.LessonTrigger.Matches`
     is the reference matcher. A harness delivers hook context with the NEXT
     tool result, so match the step before the damage (the listing, dry-run
     or read call), not only the destructive one.
2. **Status never promotes.** Machine status (`claim_type: status`: git heads
   and counts, deploy hosts, run output) is state, not a lesson. The operator
   adjudicate door, the explicit-confirmation door and the governed promote
   driver refuse a status promotion with `ErrStatusNeverPromotes`; the driver
   lists such rows under `status_refused` and leaves them untouched, and the
   source-control import (`compound authority git`) reports status values but
   no longer captures or promotes them. Existing status claims are history and
   are not rewritten. Not yet covered: the unstamped `Adjudicate` door still
   accepts status from the legacy machine-state importers (authority registry,
   path authority, product signals, runtime-proof fixtures); moving those to a
   state projection is a separate change.
3. **Contradictions park.** A lesson whose slot already holds a current lesson
   with a different `how` keeps both. Each gets a `needs_review` edge naming the
   other (`contested_by:<id>`), the position fold serves the newest with status
   `contested`, and default recall holds both until resolved
   (`--include-needs-review` shows them). The same `how` again is a duplicate
   and writes nothing.
Skill publication serializes the entire read/merge/rename for the canonical file path,
   using a stable sibling lock and a unique temporary file. The sibling lock is retained
   so concurrent writers cannot acquire different lock inodes. Retries remain idempotent.
   The offline hook-index compiler consumes current lesson state from a revision-bound
   memory snapshot; superseded guidance stays historical, and unresolved conflicts surface
   as uncertainty rather than active competing prescriptions.
   - **A lesson write serves itself.** The hook index is compiled from the ledger: every
     current lesson claim with a trigger is an entry, with or without `--skill`. The lesson
     door rebuilds the index after its ledger write, so the next matching tool call is served
     with no manual build. If the rebuild fails, the lesson stays in the ledger and the
     command exits 1, says serving is stale and names the repair (`compound hook lessons-index`).
     The index holds at most 256 KiB; newer lessons rank first and a full index leaves the
     oldest out, so the write that filled it exits 1 and names the lessons no longer served
     (docs/architecture/hook-redesign.md, "Rank and capacity").
   - **A lesson is shown once per context.** The main context of a session and each of its
     subagents is a context of its own. A matched lesson that this context was already shown
     is held back, and its place goes to the next match. It is shown again when its shown
     text changes, after 6 hours, or after a compaction of the main context. The state is one
     small file per context under `observed/lesson-sessions/`, named by hashes of the session
     and subagent ids (raw ids never reach the disk); session end removes the session's files.
     Any failure (no session id, a home this binary may not change, a broken state file, a
     lock that is not free within the call's time budget) serves every match as before.
     `COMPOUND_HOOK_LESSON_EVERY_CALL=1` serves every match and keeps no state. The spool line
     names held-back lessons in `lessons_suppressed`.
4. **The next consumer supersedes.** `compound work close --used <claim_id>`
   (or `lesson:<claim_id>`) records a use; when the used lesson is contested,
   the used lesson wins: a `supersedes` edge from it to each contesting lesson
   in the slot, and `needs_review_cleared` edges on both sides. The close
   rebuilds the hook index in the same command, so the superseded lesson stops
   being served at once. When the close misses its staked prediction (the
   Receipt's surprise signal is diverged), grading only demotes. With no
   `--miss-cause`, each used lesson gets a `demoted` version: same how and
   trigger, reason "Stake missed: predicted X but closed Y. Work W, date.",
   the work and receipt as evidence; the hook serves it as
   `trust=evidence-only` until a later staked close that names it holds, or
   `lesson restore` (a reviewer) or `lesson retire` decides. `--miss-cause
   outside[:what]` (base moved, infrastructure, account limit, overload)
   leaves the lesson as it was and says so. Only `--miss-cause lesson`
   replaces the how with "Stake missed: ... Drop the previous how."
4a. **Retire, amend, restore — one step each, any actor.**
   `compound memory lesson retire <claim_id> --reason R --by A`,
   `lesson amend <claim_id> [--how H] [--trigger T | --no-trigger] --by A`,
   `lesson restore <claim_id> --by A`. No carrier work item, no owner
   provenance, and owner names are refused: `--by` on the lesson door and
   every verb may not be an actor Compound reads as owner provenance
   (`operator`, `operator-…`, `operator:…`, `human-…`, `human:…`), so a typed
   owner name never looks like owner approval. The actor that runs the verb is
   recorded on the new version
   (`change`, `changed_by`, `changed_on`, `change_reason`). Each verb appends a
   new version of the lesson in the same slot that supersedes the head of its
   version chain (any id in the chain works), plus a `memory_delta`
   Transition, and rebuilds the hook index in the same command. Nothing is
   deleted; the chain is the history. Retire sets visibility `retired`
   (`cooled_reason: lesson_retired`): the lesson stops being served and
   recalled at once, also when the hook index is full (a build publishes
   what fits) or the full rebuild fails (the retired lesson is then removed
   from the published index directly), and it is never brought back by a
   skill line, because the ledger wins for lesson-backed lines. A malformed
   ledger row is skipped and reported; it does not block a write or a retire. Retiring one side of a contest clears
   the contest, so the other side is served alone. Restore undoes a retire
   (a restored lesson that differs from the slot's current lesson is parked as
   a contest again). An amend is undone by amending back; every receipt prints
   the exact undo command. Writing a retired lesson's exact how again is
   refused with the restore command, so a writer cannot silently undo a
   retirement; a different how in the slot is a new lesson. A contested
   lesson cannot be amended (retire the wrong side first). `rule`-class
   lessons that need owner provenance are a later slice (S7).
5. **Automatic producers are opt-in.** The automatic candidate writers run only
   with `COMPOUND_CANDIDATE_PRODUCERS=1`: knowledge import metadata rows and
   knowledge extraction (which then skips the model call), session-mining
   apply, the distiller fan-out, observation review candidates, and the
   work-close side effects (surprise, EV-card calibration, standing-proof
   graduation). Explicit paths always work: `compound capture`,
   `compound memory candidate`, `compound memory lesson`. A skipped write says
   so (`producer_note` or a warning), never silently.
6. **Agents decide memory; nothing waits for the operator.** On
   `compound memory adjudicate`, any actor may issue `no_promote` or `park`;
   the candidate is stamped with `adjudicated_by`, `adjudication_provenance:
   agent` and the `--reason` text. An agent may also `promote` under one
   measured rule: a verdict file passed with `--judges-ref <file>` that the
   door reads itself (`mem.AdjudicateAgentPromote`). The file must name the
   candidate and its current content hash, carry at least two `promote`
   verdicts at 0.8 or more from DIFFERENT canonical providers (provider names
   are canonicalised through the model registry and an alias table, so `zai`
   and `z.ai` count once), each naming its model and the time it was made, and
   answer the contradiction question for every current operator decision the
   candidate's statement matches. Free `--judge` flags are refused; a judge
   naming a contradicted decision, or a missing contradiction answer, parks
   the candidate. The claim carries `promotion_basis: agent_two_judge` and
   the judges, rule, agent and the verdict file's sha256 as qualifiers, so
   the decision can be audited. An agent promote never replaces a current
   claim: a slot that already holds a different claim parks the candidate
   with that claim named, for the next agent. Decision-typed, status and
   operator-confirmed candidates park the same way. `adjudicate <id> --undo
   --by <actor> --reason <why>` reverses one agent promote: the claim gets a
   retired version and the candidate parks again. `reject` still needs
   operator provenance (an agent files `no_promote`). The attention list sets
   every proposed memory aside as agent work, so none is counted as the operator's.

## Language And Runtime

The core is Go: CLI, ledger, scope, recall planning, importers, and future local
daemon. TypeScript remains useful for UI and historical prototypes. Python should
stay at ML edges when needed.


## Explicit recall and automatic source capture

`compound memory search "a question"` searches configured source indexes without
a lane or path. The typed report separates adjudicated current claims from
retrieved source evidence. Current claims use the same owned BM25/vector ranker and gated alias expansion
as the existing memory engine. Recall reads stamped vectors without writing or
embedding missing documents; an incomplete cache reports vector degradation and
retains lexical retrieval. Source candidates use configured embeddings. Scores are compared only within
one embedding identity; different identities are interleaved by rank. One best
chunk per distinct body plus bounded adjacent context prevents duplicate exports
from taking the whole budget. `--history` includes superseded source versions.
A source's latest snapshot is not an adjudication of the statements inside it.
Cross-source search ranks and deduplicates candidates before reading their bodies.
Only selected evidence receives source text and adjacent chunks. Before those reads,
the consumer rechecks the current source manifest and privacy classification;
a changed classification cannot disclose private text or private file-derived titles.
The existing query deadline and body integrity checks remain in force.

Claim excerpts and retrieved source text share a 16,000-rune context budget.
Truncation and omitted adjacent context are explicit; use the cited claim/source
or the lane-specific query to inspect the full evidence.

Private snippets remain suppressed unless the caller passes
`--include-private-text`. Source text never enters ambient ContextPacks through
this feature. Existing claim promotion and personal-corpus recall gates still
apply. An empty result is not proof that a conversation never happened: the
report names every configured lane and its coverage state. Missing indexes,
failed sources, incomplete capture, unfinished backfill and stale refreshes are
visible. Similarity candidates do not assert that an answer is supported.

For automatic capture, supply an approved `corpus_lanes` configuration to
`compound-memory-service setup --binary /absolute/bin/compound --memory-home
/absolute/compound-home --workspace /absolute/project --config sources.json`
inside an authorized `work advance --execute` setup action. The source installer
ships this helper; it does not silently enable capture. Each lane declares a
private, local embedder and `source: {root: /absolute/approved/root, format:
markdown|codex|claude}`. JSONL conversations preserve original bytes in source
custody. The derived retrieval view retains user/assistant text and record
attribution while excluding tools, reasoning and known harness injections.
Compressed archives and unlisted formats are outside this connector's coverage.

Setup creates a dedicated maintenance WorkEnvelope through native commands.
Existing live PostToolUse and SessionEnd hooks request background
`work advance --execute --resume-verifying` refreshes. The native execution rail
owns each action, policy decision, attempt and failure; a held or foreign-owned
work item is not taken over. Normal child failures return to verifying and can
retry. Abrupt host/process death during a running reservation remains a visible
stop requiring governed recovery; an audit sweep is not treated as proof that
execution is quiescent. After the work is terminal, rerun authorized setup with
the current approved corpus configuration to create a successor linked by
`--rework-of`. Setup and hooks follow the latest contiguous member of the family,
from the base ID through `_r2` to `_r64`. Persisted snapshots and indexes remain
readable. No new OS scheduler is installed. Ordinary hooks
throttle refresh to five minutes; session end can refresh a newly changed
transcript inside an approved root. File changes while no harness is active are
picked up at the next eligible hook. Source indexing never runs on the prompt
injection path.

Each capture pass selects recent changes, up to 128 files and normally 128 MiB;
one file may exceed the batch byte budget but cannot exceed 1 GiB. Oversized,
missing, changing and incomplete files are reported, not called complete.
Unfinished JSONL records never enter the owned version chain.
A changed file of 1 MiB or more earns a new owned version only after it has grown
by a quarter or stayed quiet for an hour, and is reported as pending until then;
its last owned version stays readable. Each version is a whole exact body, so on
APFS capture clones it: versions of an append-only transcript share their blocks
with each other and with the source. Size tools count every clone in full, so read
free space, not `du`, to see what a version costs.
Automatic refresh explicitly opts into partial capture: it refuses symlinked source
files individually, records their count as `refused_symlinks`, and captures eligible
regular files. After successful indexing, coverage stays `capture_incomplete` while
refusals exist; indexing failures keep their own status. It never
follows links, including outside the approved root; the strict directory and default
batch APIs still refuse the whole batch. A linked root itself remains invalid.
Subsequent passes resume historical backfill. Unchanged-file detection uses size and nanosecond
mtime and reports that basis; it is not a full disk-integrity audit.
During a refresh, backend health reports the lane as `refreshing` and evaluates
its previous result, original timestamps and backlog. A first or unverified
attempt cannot establish readiness. Once the refresh deadline passes, health
reports an interrupted attempt until a new result is available.
A pass that leaves changed files for the next pass is ordinary work, not damage:
health stays `ready` while that backlog is younger than two hours and names the
lane, the count and the age once it lasts longer.

Owned snapshots survive source removal. A return to earlier bytes creates a new
observed occurrence rather than reviving a superseded version.

The full-flow CLI test initializes a fresh home, uses normal setup, writes a
conversation, invokes Codex PostToolUse, recalls from a new process, then invokes
Claude SessionEnd after a correction and verifies both latest and history.
It performs no manual indexing or ledger repair between those steps. The
synthetic embedder proves wiring and privacy, not natural-language recall quality;
real-history evaluation is a separate acceptance check.


## Incremental conversation refresh

Approved directory capture reconciles file metadata on every refresh; inode and
change-time fingerprints detect replacements that preserve size and modification
time. Large active transcripts retain the existing quiet/growth snapshot window.
Missing native files are reported while their immutable owned versions remain
available. Optional approved `roots` and `roots_command` source configuration
extend the same family across account homes. The inventory command must return
`{"roots":["/absolute/source/root"]}`; the adapter refuses relative, linked,
overlapping, unavailable or oversized inventories. It never logs in, moves
credentials, or copies native sessions between accounts.

Refresh checkpoints prepared chunks by immutable body identity and embedding
prefix. Mirrored bodies retain separate source references but share semantic
vectors. Unchanged inputs read metadata, skip body/vector reads, and leave the
committed index byte-identical. Changed inputs read only uncached bodies.
SHA-256 addressed binary vector shards replace the monolithic JSON rewrite:
only changed hash partitions are published. An atomic manifest is the commit
point and carries pending/error state; a per-lane lock serializes both legacy and
incremental writers. Successful embedding batches survive interruption and
resume idempotently. Legacy vector files are retained for rollback.

Refresh coverage reports body bytes read, vector bytes read, index bytes written,
prepared/reused items, new embeddings, inventory roots and elapsed milliseconds.
These are payload counters, excluding filesystem metadata and kernel caching.
A configured-source `corpus index --lane L --rebuild` explicitly rereads and
rechunks all owned bodies and reconciles the incremental result. Query and doctor
verify referenced vector shard checksums; missing/corrupt shards are errors,
never an empty successful search. Empty normalized transcripts are recorded as
explicit empty-item checkpoints, not missing chunk records.

Optional local Ollama `embedder.model_digest` pins the current model's SHA-256
revision while preserving the existing embedding identity and index directory.
Inventory checks bracket embedding requests. A changed or removed bound pin
refuses query/reuse until an explicit rebuild; model-change errors never trigger
service restart or download. First adoption of an old unbound index is labeled
`prospective` and reuses vectors: it does not prove which historical weights
produced them. A rebuild labels guarded requests separately. These checks observe
before/after inventory; they do not attest the provider's internals or an
unobserved swap and return between checks. Pinned readers consume the exact
validated immutable shard manifest, including across concurrent index changes.

Backend health reports a credential-free endpoint and separates readiness from
safe recovery eligibility. Generic unpinned local OpenAI-compatible services
may pass their embedding probe without Ollama's inventory API. HTTPS readiness
keeps certificate verification. Automatic restart remains restricted to an
attested existing owner and an eligible endpoint; custom services receive an
actionable failure instead.


The installed memory-service helper accepts an explicitly released READY maintenance
item with `tick --start`, validates its identity and owner, and asks the native claim
owner to reclaim it. HELD work stays refused. Routine upgrades must quiesce writers
without turning the service into an operator-only hold. `tick --recovery-only`
reserves the same maintenance work and probes or recovers its existing backend without
indexing. Recovery defers while an observed corpus refresh or manual index is active,
including a global home argument or the configured binary path. This bounded process
observation is not an atomic guarantee against a process starting immediately afterward.

## Note verdicts: when a memory note stopped being true

Memory notes have no end date, so age alone used to decide how much a note counted. Compound now keeps an
append-only verdict per note under `observed/note-validity/` (one NDJSON file per month, schema
`compound.note-validity.v1`). A record never edits or deletes a note and is never rewritten. It carries two
clocks: `since` and `ended_on` are world time (when the note stopped being true), `at` is when the verdict was
recorded.

- **Current verdict.** A note's verdict is its newest record whose `note_hash` (sha256 of the whole file)
  matches the note now. A note edited after its verdict has no verdict and is served as current until it is
  judged again.
- **Judging.** `compound memory note-validity judge` asks two judges from two different companies (the
  `validity:` section of `config/memory-notes.yaml`; one company twice is refused). Each judge sees the note, up
  to 8 later neighbours from the meaning index plus later notes that link to it, and the paths the note names
  that no longer exist (found by code). The instruction holds one value at a time: two notes about two
  different things are never a replacement, added detail is not a replacement, a past event stays current,
  unsure means current. Only two sure, agreeing judges record `replaced`, `partly` or `ended`; both `current`
  records `current`; anything else, or a judge that fails, records `unknown` and the run ends non-zero.
  Personal notes (`type: user`) are never sent, and outgoing text goes through the `redact` secret scan first.
  A note whose hash and neighbour set are unchanged is not asked again.
- **Undo.** `note-validity undo <note> --by A --reason R` appends a `current` record that pins the note until
  the note itself changes. `note-validity show` lists the verdicts.
- **Two kinds of verdict.** A verdict from the judges (`basis` empty or `judged`) is a reading of text: it
  can be wrong when the real system moved on and no note says so. A verdict recorded with
  `note-validity mark <note> --status S --by A --evidence E` (`basis: checked`) is one that somebody checked
  against the real system; it needs evidence text, judges do not overwrite it until the note changes, and it
  is how an agent that finds a stale note while working records what it saw.
- **Doubt.** Two judges that both think the note is out of date but are not sure, or do not agree on how,
  record `check`. It marks the note and is not counted as a correction.
- **Brief.** Only with a `validity:` section (without it the brief is byte-identical) and with no model call.
  A judged verdict never removes a note from the brief: the note stays with a short marker before its
  description (`OUT OF DATE since D, see <newer note>`, `PARTLY OUT OF DATE`, `MAY BE OUT OF DATE`, `ENDED D`).
  The marker is printed before the description and does not shorten it: a line with a marker is longer by
  the marker, the description keeps the room it has without one.
  Only a checked `replaced` verdict gives the note's place to its replacement (chains of checked verdicts up
  to 3 hops, never into a missing, personal or dead-end note; a loop stops with a marker). One line counts
  the corrections of the last 7 days.
- **What changed.** `compound memory changes --since <RFC3339|Nd|Nh>` is read-only: corrections first (note
  verdicts, then facts replaced or retired, status rows excluded), then new or changed notes, 40 per page with
  `next_offset`.

## Recall learns from use; a slot cannot flip back by itself (2026-11-28)

Recall was measured only by hand-written must-see sets. It now also leaves a record of real use.

- **Served record.** Each `compound orient --brief` appends one line to
  `observed/brief-served/YYYY-MM-DD.ndjson` (`compound.brief-served.v1`). The line holds the pack id from the
  brief's footer, the harness, the checkout, a 16-hex hash of the task (never the task text), the note paths
  the printed brief holds, in printed order, the subset the note picker added, the picked notes it listed by name
  only (`named`), the decision and lesson refs it printed, the brief's size, and the task's knowledge facets (`task_facets`, `dim=value`; never the task text).
  The render path returns these items as data (`RenderOrientBriefServed`).
  The brief does not parse its own text to get them. A failed write prints one stderr line and never changes
  the brief or its exit code.
- **Opened record.** At `SessionEnd`, the hook scans the session transcript and appends one line to
  `observed/note-opens/YYYY-MM-DD.ndjson` (`compound.note-opens.v2`). `opened` holds the notes the agent read
  inside the note folders the brief reads: Read and View targets, single-file Grep targets, and reader shell
  commands (`cat`, `sed`, `grep`, `rg`, `head`, `tail`, `awk`, `less`) that name a note. `listed` holds note
  paths that a folder search printed and the session never read. The line also holds every `ctx_` pack id that
  appeared in a shell result. `MEMORY.md` and `index-*.md` that were read go in `index_opened`. A path through
  a symlinked alias of a note folder is recorded under the configured folder. Nothing else from the transcript
  is kept. Covered: Claude-format transcripts and Codex rollouts, the harnesses that send `SessionEnd`. For a
  Claude session the scan also reads the subagent records under `<session>/subagents/`, smallest first, at most
  64 of them. The scan runs after the receipt is written and the work is closed, and it stops at one deadline:
  the session-end worker's start plus its time limit (2 s by default, passed down by the session-end adapter)
  minus 300 ms. A subagent record not read to its end is counted in `subagents_skipped`; a main record cut by
  the deadline sets `truncated`. What was read before the deadline is kept.
- **Join.** A session's briefs are the served lines whose pack id the session saw. A note read but not served
  is a miss. A note served and read is a hit. A note served but never read is unused. A session that saw no
  brief counts as `no_brief`, not as misses. `compound memory note-use [--since <RFC3339|Nd>] [--limit N]
  [--json] [--export-must-see FILE]` prints the counts, the number of notes only listed by a search
  (`listed`), and the most-missed and most-unused notes. It reads v1 and v2 records. A v1 record counted
  search listings as opens, so a session with any v1 record is counted only in `sessions` and `v1_sessions`
  and is left out of every other number, row and export; the text output says so when there is one.
  `--export-must-see` writes the misses as a must-see set that the existing recall measure can run: one entry
  per (task, missed note), with the task text taken from the stored pack. An entry whose pack is gone is
  skipped and counted.
- **Slot guard.** In `applyPromotion`, before a replacement, an automatic promote is parked rather than
  replacing the current claim when either of these holds. `slot_flip_back`: the new value equals a value this
  slot already replaced. `slot_same_source_collision`: the new value differs from the current one but comes
  from the same `page_id` or the same source evidence refs, and one page cannot give two values of a one-value
  fact. The guard never parks status rows. It never parks an operator-provenanced promote: an operator actor
  (`policy.HasOperatorProvenance`), an explicit operator confirmation, or a decision record. On the ledger as of
  2026-11-28, the guard would have parked 0 of the replacements since 2026-11-03 and 7 of the 23
  promotion-path replacements in the whole history. All 7 came from one curated page whose two host facts
  replaced each other in one slot.

## The memory tree: one generated map over the note folders (2026-11-29)

A harness that loads a note folder's index file at session start reads only its first bytes, so a hand-kept
index has to be trimmed by whichever agent finds it full, and notes grouped by date cannot be found by topic.
`compound memory tree build` replaces the hand-kept index with a view built from the notes themselves. The
note files stay the record; the tree is rebuildable and never edited by hand.

- **Levels.** The root (`<notes dir>/MEMORY.md` by default) lists every branch with its note count, newest
  date and topics, then pinned notes and the newest notes, and always fits its byte cap (`root_bytes`,
  default 12,000): newest notes and line lengths shrink first, branches never drop. Each branch has one page
  under `<notes dir>/_tree/`, its topics newest first; a topic of more than 25 notes gets its own page and
  the branch shows its 5 newest. The note is the leaf.
- **Placement**, first match wins: the note's front matter `branch: Branch/Topic`, the config's `places` map,
  the config's ordered word `rules` on the file name, the same rules on the description, else `Unsorted`
  (counted on the root). Branch names, places, titles and rules live in the private
  `config/memory-tree.yaml`; without that file the tree is off and nothing is written.
- **Idempotent.** The same notes and config give the same bytes (no clock in the output); only changed files
  are written, each through a temporary file and a rename, so builds from several accounts at once agree.
  `compound memory tree check` exits 1 when any file would change.
- **Nothing lost.** A root without the generated marker line is replaced only with `--adopt`, after a copy is
  kept under `_tree/_before/`. List lines of the old root that the new one does not carry and that point to
  no existing note are kept in `_tree/_hand-lines.md`, each once. A page no longer built is reported and left.
- **Every harness.** Every live session start rebuilds the tree (bounded at 1.5 s; a slower build finishes in
  the background) and prints one line naming the root, so a harness that does not load the folder still
  finds it. `compound memory tree find <words>` ranks the notes with the brief's word ranking and prints each
  hit's place in the tree.

## Open work and notes for one message (2026-11-29)

`compound memory prompt-check [--words] [--json] < message` reads one operator message and prints the open work
items and memory tree notes that match it, at most about 1,600 bytes, ending with "If one of these covers it,
continue that one instead of starting something new." A short reply, injected text (system reminders, task
notices, pasted blocks) and a home without config give nothing. Open work counts only when its short title or its
done-test shares at least three words with the message, so incidental words in long briefs do not match.
`--words` adds the user's earlier words from the words pages (`words_dirs`).

There is one per-message hook: the operator's private "said before" hook finds earlier words of the operator and how that
attempt ended, and when it speaks it calls this command for the matching open work and notes. Compound installs
no second per-message hook for claude_code; Codex keeps its full per-message pack.

## A message that names no task, in a new chat (2026-12-02)

When the first message of a new chat names no task ("what about now?", "any update?", "ne oldu?"), word
matching finds nothing, and before this change no entry point knew which ask the folder was last about: the
ask was stored, but nothing joined it to the folder, so closing a chat lost it. `BareFollowUp` decides that a
message names no task: at most 8 words and 80 characters, every word from a small follow-up vocabulary.

`compound memory prompt-check --fresh [--cwd DIR]` (the caller says the message is the first of a new chat)
and `compound orient --brief` with such a task then serve the asks from the optional
`$COMPOUND_HOME/state/recent-asks.json` record (`{schema_version, generated_at, asks: [{roots[], asked_at,
words, first_words, chat, chat_ref, owner, state, outcome, outcome_at, work_ids[], row}]}`). An ask is shown
when one of its roots contains the cwd or, from a linked worktree, its main checkout (an ask made in the same
worktree comes first). At most three asks from the last 14 days are shown, newest first: the first with the
user's words, how the chat began, the latest owner, the state and the outcome so far; each work id is joined to
the live work record (its state and its lease holder, or "no such work record here"). When two asks are less than
an hour apart the agent is told to ask one short question naming both. A folder with no ask gets one short
question and no guess; a record older than six hours says how old it is. The text is at most 2,000 bytes.
When the record file does not exist (a home where nothing writes it), `orient --brief` adds no follow-up block,
while `prompt-check --fresh` says the record is missing, so it never reads as "no ask here". Every other task
gets the same brief as before.

Compound only reads the record: a private writer builds it from the operator's own chat store (typed
messages only, top-level chats, last 14 days), and the operator's per-message hook refreshes it when it is
older than two minutes before it asks `prompt-check --fresh`. A stored ask (ingestion) and a shown ask (recall)
are separate facts: the record being fresh does not prove the right ask is served, and the tests check the
served text, including that an ask from another folder never appears.

## A task that points back at an earlier ask (2026-12-04)

The record above keeps one ask per chat, its latest, cut to 400 characters. An earlier message of a long chat,
or one section of a long message, was therefore invisible: on 2026-12-01 a fresh agent asked "find my actual
request about the chats, who handles chat recall, and what happened" got none of the four in its brief. The
record now also holds `said: [{at, chat, chat_ref, message_ref, text, owner, reply, reply_at, work_ids[],
rows: [{key, what, state, next, role}]}]`: every substantive message the user typed in the window, with line
breaks kept (at most 12,000 characters), the last reply before the user's next message there, and the tracking
rows the writer joined to it (a row that quotes six or more of its words in a row, a row that names the message
id, or an ask-ledger decision).

`PastAskCue` decides that a task points back at the user's own words ("what I asked", "my actual request", "I
said", Turkish forms); a bare follow-up keeps the block above. For such a task `orient --brief` cuts each
message into passages (a heading starts one, none over 1,400 bytes), ranks them with the brief's word ranker
(rarer words weigh more, no length bonus; a passage must share a quarter of the task's words), shows each
message once and the same pasted text once, and prints at most three asks in at most 2,400 bytes: the user's
words (the heading and the best line; a line a row quotes counts two words extra), each row's key, role, state
and next step, the owner with the live state of each work id, and the reply. No match prints how many messages
were searched; a record without `said` prints nothing. Any other task gets the same brief as before.

## The brief's note list is in ranking order (2026-12-09)

`compound orient --brief` takes up to six notes from two rankings of the note folders: one by the words a note
shares with the task, one by words plus meaning. It keeps the best word matches and up to two notes that only
the meaning ranking serves. The ranked list holds them in the order of the ranking that kept each note: the
notes the word plus meaning ranking holds, in its order, then the notes only the word ranking kept, in its
order. The brief prints the notes it keeps grouped by folder, in this order inside a folder. Decisions and
lessons keep their own order, the best word and meaning items alternating.

At the size cap the brief drops the last note of the ranked list first, down to three, so the last note has to
be the one the ranking puts last. Until 2026-12-09 the note list alternated word and meaning matches whatever
their scores, and a note ranked second of six could stand fifth and be cut.

A freshness marker (the note verdicts above) makes its note line longer by the marker. The size cap does not
change. The brief checks its cap before it adds the note picker's picks, the corrections line and the
newest-handoff block, so those give way first; a ranked note or a memory line gives way only as before, when
the brief without those additions is over the cap.

The note picker reads the index in parts, and each part scores its picks without seeing the others. As the note
folder grows, more picks compete for the three places that get a full line. The picks that get no full line, by
rank or by the cap, are listed by file name on one line after the notes, best first, in room still free under the
cap (at most 300 bytes). A pick with an out-of-date verdict is left out. The line never moves another line.
