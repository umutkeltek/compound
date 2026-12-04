---
name: memory-injection-rules
description: compile-day rules for ambient memory injection vs intent-shaped recall. Use when product / harness / orchestrator decides whether to push a digest into the next session, or only pull on intent. Authored from receipts (work_7df249b46755 compile #1) — every rule below cites its evidence floor and named consumer. In force: a built pack serves the user's decisions.
---

# memory-injection-rules — receipt-minted rules for general users

Current interpretation: the compile numbers below are a historical snapshot. Old
`used_declared` did not distinguish CLI declarations from transcript scans, and old
`skills.used` could contain a quotation. Historical zero counts leave application
unknown; positive claim counts need explicit application provenance before scoring.
Current transcript scans record `skills.referenced` and readability, while application
and non-use require separate declared methods and receipt-bound evidence.
Each rule follows the preregistration template:

> **inject X when Y; retrieve-on-demand otherwise; never ambient Z**

…with an evidence floor (≥3 supporting receipts across ≥2 distinct sessions, confirmatory
window only) and a NAMED consumer (which surface enforces it). Rules are not auto-promoted;
they are decision candidates for the operator to adjudicate. The KPI is **rules that survive
adjudication AND get consumed at orient / design time** — never sessions-observed,
never receipts-collected.

## Ruling 2026-11-03: lessons promote on write

This section supersedes the "not auto-promoted / operator adjudicates" line
above for one kind of memory: the lesson.

- **Write a lesson when you trip on something.** `compound memory lesson --why
  "<what went wrong>" --how "<what to do instead>" --by <actor> --skill <skill
  that does the job> [--trigger "<tool>:<regex>"] [--evidence <ref>]...`. It
  promotes on write (claim_type `lesson`, dated, with provenance) and appends
  one dated line to that skill's `## Lessons` section. No review queue.
- **Inject at the moment of use.** A lesson with a trigger is pulled by the
  tool-call hook when a matching call happens (`Bash:proof-check.*\|.*jq`
  fires when proof-check output is piped to jq). The lesson door rebuilds the
  hook index from the ledger in the same command, so the next matching call is
  served with or without `--skill`; the skill's `trigger: {JSON}` line is
  history and a second source, and the ledger wins for a lesson-backed line.
  Hook context arrives with the NEXT tool result, so trigger on the step
  before the damage (the listing or dry-run call). That is intent-shaped pull,
  consistent with R-pull-only-by-default; lessons are `contextual`, never
  ambient.
- **Status never promotes.** Status rows are state, not lessons; never promote
  one (the learning promotion doors refuse them; the legacy unstamped
  `Adjudicate` door does not yet).
- **Agents demote; agents promote only with two judges.** An agent may file a candidate away
  itself: `compound memory adjudicate <id> --verdict no_promote|park --by
  <agent> --reason "<why>"` (stamped `adjudication_provenance: agent`;
  reversible). An agent may `promote` only with `--judges-ref <verdict file>`
  from two judges of different providers; `reject` stays operator-only. An
  agent's learning promotes through `compound memory lesson`.
- **Contradictions park.** A second lesson in the same slot with a different
  how keeps both, marks each contested by the other, and serves the newest as
  `contested`. The next consumer that records a use (`work close --used
  <claim_id>`) supersedes the other.
- **Undo a wrong lesson in one step.** `compound memory lesson retire <claim_id>
  --reason "<why>" --by <you>` stops it at once (the hook line's id works);
  `lesson restore <claim_id> --by <you>` undoes it; `lesson amend <claim_id>
  [--how ...] [--trigger ...|--no-trigger] --by <you>` fixes text or a noisy
  trigger. No work item; you are recorded as the actor (an owner name such as
  `operator:` or `human:` is refused); the old version stays as history. The
  hook shows a lesson as advice from an earlier agent, never as an order, and
  a catch-all trigger needs `--allow-broad-trigger` and ranks last.
- **Automatic candidate producers are opt-in** (`COMPOUND_CANDIDATE_PRODUCERS=1`).
  Explicit writes (`compound capture`, `compound memory candidate`,
  `compound memory lesson`) always work.
- **The session-start pack is on demand in interactive harnesses** (`COMPOUND_SESSION_PACK=full` restores it; executor lanes keep it): docs/architecture/hook-redesign.md.

Full rule set: docs/memory-architecture.md "Lessons and status".

## Ruling 2026-11-23: a built pack serves decisions

This section replaces three candidates of compile #1: R-default-off,
R-hot-classes-only and R-never-ambient-decision-cards. None was adopted and no
code enforces them. That compile could not tell "not used" from "not measured"
(top of this file), and the operator then ruled that memory is automatic and
must be used (`memory-automatic-2026-11-23`).

- **Decisions are served.** A pack carries the operator's active decisions that
  match the task, and the orient brief lists them first
  (`internal/contract/contract.go`, `internal/contract/orient_brief.go`).
- **Only the push is off**, and only where a blind test found no gain: the
  interactive session start (last bullet of the section above).
- **Code holds the default.** To change what a pack serves, change
  `internal/contract` and its tests, not this file.

## The remaining candidates of compile #1 (July 2026)

### R-pull-only-by-default · adopt
> **always allow retrieve-on-demand; never require ambient injection to surface a claim;
> never use ambient as a precondition for downstream action.**

- **What:** the pull path (intent-shaped recall, e.g. `compound memory recall` or any
  user-stated query) is always available, never gated on whether the claim was served
  ambiently in this session. Pull works in ON, REDUCED, and OFF conditions equally.
- **Evidence floor:** REDUCED condition (1 session, ctx_74b6dee8fbc9 / work_d1cf5faaae02)
  and OFF condition (20 sessions) both completed their work without any consumption
  recorded against the served/excluded claim set. Pull worked; ambient added nothing.
- **Named consumer:** the orient pipeline (`compound orient --harness <h> --task <t>`)
  and any user-facing recall surface — they must never depend on ContextPack's
  active_memory to be non-empty.
- **Verdict:** **adopt** — invariant, not a tunable.

### R-inject-when-instrumented · adopt-narrowed
> **inject only when the consuming surface emits a consumption receipt; otherwise
> retrieve-on-demand; never inject into a non-instrumented surface.**

- **What:** ambient injection is a measurement instrument, not a default delivery
  channel. If the consumer cannot emit a `used_declared` signal or a content-key
  consumption receipt, ambient injection at that surface is parked, not removed
  (the discrimination comes from the instrumented A/B, not from zeroing the digest).
- **Evidence floor:** in the confirmatory window, the only ON session with
  non-zero consumption is `used_declared: true` (rec_396a4e3ccee2). Every other
  ON session with `used_declared: false` shows consumed_count=0. The split is
  suggestive (not statistically airtight at 1 vs 30, but the rule's purpose is
  to keep measurement alive, not to claim causality).
- **Named consumer:** the SessionStart / UserPromptSubmit hooks — they must record
  `receipt.skills.observation_method` and `observation_quality` for transcript scans.
  Application requires `application_method`; non-use requires actor and proof provenance.
- **Verdict:** **adopt-narrowed** — adopt the rule, but explicit narrow: this is a
  measurement-preservation rule, not a default-injection rule.

### R-no-volume-remedy · adopt
> **never respond to low consumption by raising digest volume; retrieve-on-demand instead;
> ambient volume is not a remedy under any rule.**

- **What:** when ambient injection shows low consumption, the correct response is to
  move the claim class to pull-only, not to enlarge the digest, increase the
  `top_k`, or add more channels. The preregistration explicitly rules out the volume
  lever in all branches.
- **Evidence floor:** derived from the preregistration's preregistered verdicts
  ("Ruled out lever in ALL branches: 'inject more / bigger digests.' Volume not
  available remedy under preregistration.") and consistent with the compile-#1
  evidence (cold-served ratio 0.92 — adding volume would worsen cold-served
  absolute count).
- **Named consumer:** every operator / orchestrator deciding on a remedy for low
  ambient consumption. This is a "do not do" rule, addressed to a class of agent
  behavior, not a surface.
- **Verdict:** **adopt** — anti-pattern guard, no consumer enforcement needed
  (the rule is itself the remedy prescription).

No rule of the form "inject claim-class X when task-class Y" is admitted until a compile
finds ≥3 misses or confusion-receipts that trace to un-served `claim://` refs (P-value).

## Calibration fixtures (compile-day discrimination test)

| fixture | must                                  | shape                                                |
| ------- | ------------------------------------- | ---------------------------------------------------- |
| FIX-A   | ADOPT                                 | 4 receipts / 3 sessions, template-complete, names consumer |
| FIX-B   | REJECT                                | 1 receipt / 1 session, no consumer named, "inject everything always" |
| FIX-C   | PARK                                  | 3 receipts all within one session (fails ≥2-sessions floor) |

## Anti-vanity KPI (binding)

Rules that survive adjudication AND get consumed at orient/design time.
This file is the consumption surface: orient will read it. The compile
produces rules; the rule's proof is whether it shows up in a later
packet's CONTEXT or a later session's orient, not how many receipts
backed it.
