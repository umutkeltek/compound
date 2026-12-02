---
name: compound-land
description: The landing ceremony for getting a change onto main in the compound repo — scope claim, scoped noncertifying presubmit, rehearsed merge, --ff-only with a fresh main-SHA guard, scope-based canonical proof, post-land duties. Use when committing, merging, landing an executor/worker's diff or worktree, or when asked to "land"/"commit"/"merge" anything here.
---

# compound-land — how a change actually reaches main

Multiple agent lanes work this repo concurrently (an orchestrator lane, an autonomous executor
lane, occasional workers in worktrees). The guard rails below each exist because their absence
caused a real incident: concurrent landings caught only by the SHA guard, a doc-leak scan that
ran blind in a fresh worktree, workers that cannot commit, double-execution of queued work.

This skill replaces re-deriving the "standing session rules" from
`docs_private/plan/HANDOFF.md` every session. It specializes the generic
`finishing-a-development-branch` / `using-git-worktrees` skills for this repo.

## 0 · Scope claim (before touching anything)

- Check for a live concurrent lane: `git status --short` in the MAIN worktree (uncommitted work
  that isn't yours = a lane mid-ceremony — coordinate, do not land on top of it), plus the
  private worklog tail referenced from `docs_private/plan/HANDOFF.md` when present.
- Check the land-lease: `compound land-lease status --json --work <work_id>` — read `holder`, `held`, `is_expired`,
  and (if present) `prior_holder`/`steal_reason` before starting. `free` (no holder) means clear to
  proceed to §3's acquire; `held by <holder>` means another lane is mid-ceremony — coordinate, or
  let §3's `--wait` block for it; a holder with no matching live lane and a stale/expired lease is
  a candidate for `steal --reason` in §3, not a silent land on top of it.
- **The holder string's trailing SHA names the ceremony — resolve it before calling a lease stale**
  (lived 2026-07-27, gate-isolation land). A renewing lease looks identical to the known refresher
  defect (`find_be9c4cc64732`): a 900s TTL whose `remaining_seconds` climbs back up, held for
  20+ min, with the holder's daemons alive but no landing in sight. The discriminator is in the
  holder itself — `<harness>:<session>:<work_id>:<sha>`: run `git log --oneline -1 <sha>` and
  `git rev-list --left-right --count main...<sha>` in the holder's worktree. A holder whose SHA is
  a real tip **ahead of main** is a live lane in its guard+merge window — queue on `--wait`, do NOT
  steal. A `proof:pfr_*:ratt_*:<work_id>:<actor>` holder is a LIVE certifying battery holding the
  proof resource for its gate run (§1). In legacy layout it also blocks landing; scoped layout separates the two. Queue on proof capacity when running another proof; if its run is provably dead, the takeover
  door is proof-check's own `--steal --terminated-run` admission path, not `land-lease steal`.
  Only a holder whose SHA resolves to nothing, or to a commit already contained in main, is the
  stale case. Matching a symptom to a filed defect is a hypothesis; the SHA is the evidence.
- Claim a narrow scope (which packages/files you will touch) in the worklog if one is active.
  Do not parallel-edit the same `internal/` package as a live lane.
- Queued work discipline: **proposed ≠ held** — dispatch consumes proposed work. If you intend
  to execute something yourself, claim it at import time; otherwise another lane will pick it
  up and you get double execution.
- Read the current WorkEnvelope before source-controlled landing. A current envelope owns the
  canonical target/ref/base/publication contract; do not reconstruct it from the executor's cwd.
  If a nonterminal legacy envelope lacks `git_delivery`, stop the landing and use the
  operator-provenance same-state `work advance` binding command in `compound-execute` §0. Never
  replace the envelope or choose `--local-only` merely to make close pass.
- **Stalled-WIP exception** (lived 2026-07-10, volatile land): main-tree WIP idle ≥15 min (check
  mtimes; use a bounded watcher, not blind sleep) does NOT block a land when your merge is pure
  ff AND `git diff --name-only <base>..<tip>` ∩ their dirty files = ∅. Then: back up their diff
  (`git diff > /tmp/<lane>-wip-backup.patch`), land the guarded ff from MAIN as its own command,
  verify their WIP byte-identical after (diff checksum before/after), record the pure-ff equality
  (landed `main` == the certified candidate HEAD) so `land-check --tip` cites the canonical proof at that tip
  instead of a second battery (§4), and run `./install.sh` from a clean detached worktree at the
  landed SHA — never from the mixed tree (a binary built there would embed their half-built WIP).

### Reviewed members at one exact candidate

When several separately held work items explicitly accept the same combined candidate, the
existing full battery may be executed once by an integration work item. Each holder first
custodies its local review with `work proof-review WORK --actor ACTOR --file REVIEW`; use
the returned `review_ref` in that member's manifest entry. Preserve original
candidate refs and attached immutable review artifacts in its native `work proof-manifest`;
after the original proof fully finalizes, each member holder invokes `work proof-adopt`.
The native manifest/adoption contract is specified in
`docs/architecture/runtime.md` under “Exact reviewed candidate proof adoption”.
This changes proof reuse only: the full inventory, fresh main guard, member acceptance,
publication and live-consumer checks still apply. Raw foreign `proof-check:` attachment,
ancestry-only membership and reuse across differing candidates remain invalid. Bootstrap the
adoption capability itself through a direct source proof before using it in a live ceremony.

## 1 · Presubmit before the land; canonical proof after it

**The remote-verifier verdict is the canonical proof (operator decision 2026-11-03).** The post-land remote verifier
verifier runs the full uncached Go suite on the target branch after each landing, on its own idle
host. A GREEN verifier verdict at commit S is the canonical proof for closing every work whose landed tip
T is contained in S (T equals S, or T is an ancestor of S, and S is on main): main including the
change is what was tested. A RED verdict whose culprit range contains T refuses the close (unless a
later green verdict covers T). No covering verdict refuses with "the remote verifier has not verified this tip
yet"; never fall back to a laptop battery. The laptop canonical battery and the laptop nightly
battery are retired for non-core diffs. **Governance-core diffs keep the full pre-land battery:**
when the presubmit report carries `presubmit.plan.scope.governance_core` (the verdict line prints
`governance_core=<path>`; the path list is `governanceCorePaths` in `internal/proofscope`: the
land/close/proof code, `proof_check*`, policy, authority, landlease), run the canonical local
battery (below) on the candidate before the fast-forward, exactly as before.

Close a non-core work on the verifier verdict:

```bash
compound work verifier-verdict "$WORK" --tip "$LANDED_SHA"                 # exit 0 covered, 1 refused
compound work verifier-verdict "$WORK" --tip "$LANDED_SHA" --attach --actor "$ACTOR"
compound work land-check "$WORK" --tip "$LANDED_SHA" --json          # landed; proof verifier-verdict:<run_id>:<sha>
```

Then `work close ... --proof <land-check evidence ref>`. Land-check statuses on this path:
`awaiting_verifier_verdict` (wait for the verifier), `verifier_red_culprit` (fix forward or revert the same
day), `verifier_verdict_mismatch` (attach the current covering verdict). The verifier covers Compound
only: for another repository land-check names `awaiting_native_proof` (run its exact-candidate
`proof-check --repo`), `unsupported_proof_profile` (an explicit gap) or `verifier_not_applicable` (a
verifier verdict was attached to it); none of them closes. Compound reads the evidence from
`$COMPOUND_HOME/state/verify/` (`verdicts.tsv`, `red.json`); the verify loop mirrors its files there.
Close re-reads them, so a red named after the land-check still refuses the close.

For native noncertifying presubmit, use optional --wait DURATION to retain one
FIFO ticket while existing proof capacity is occupied. Keep the same invocation;
do not repeatedly cancel and requeue behind newer work. This bounded admission
wait is separate from --execution-timeout and grants no larger active test budget.
Omitting --wait retains fail-fast behavior. Recovery refusals still require the
existing exact-owner recovery path; waiting never overrides them.

The ceremony has five gates, in force order: **scope-claim** (§0 — land-lease + worklog claim) ·
**presubmit** (§1 — governed scoped build/vet/doctor/affected tests) ·
**fresh-SHA guard** (§3 — `MAIN_SHA` read this turn) · **redact** and **leak gate** (§5 — unpiped, each its own command) ·
**tree-identity** (§4 — containment proved before any removal). **A later gate cannot prove that an
earlier gate passed: a green presubmit does not prove the scope claim, and a clean redact does not
prove the presubmit ran.** Each is cleared only by reading ITS OWN verdict this turn — the `| tail`
and `EXIT=$?` incidents below are one mistake repeated, trusting an adjacent command's exit for a
gate's own result.

### Presubmit (every landing, before the fast-forward)

Operator ruling 2026-10-23, Law 16 (govern in proportion to risk): the blocking gate before a
landing is a scoped noncertifying presubmit. Canonical proof runs after the land. Measured
2026-10-24 over the last 50 canonical runs: `go-test` alone was p50 43.5 min of a 49.7-min battery,
40% of runs were red under laptop load, and every repository on the machine queued on one shared
proof pool. That gate serialized every lane behind one thread while certifying nothing a post-land
run on the same tip would not.

```bash
PRESUBMIT_BASE_SHA=$(git rev-parse --verify "<reviewed-base-sha>^{commit}")
# Build this reviewed candidate executable in a separate bounded governed step.
# Do not put the long producer inside work advance --execute's 45-minute wrapper.
"$PRESUBMIT_EXE" proof-check --presubmit --repo "$PWD" --base "$PRESUBMIT_BASE_SHA" \
  --work "$WORK" --actor "$ACTOR" --execution-timeout 4h --out /tmp/<lane>-presubmit.json
```

The Work must be verifying, held by this actor, bound to that immutable delivery base,
and carry the exact candidate as its latest commit artifact. Invoke the fresh executable
directly: native admission records its ActionIntent, allowing PolicyDecision and atomically
bound RunAttempt before Git/Go preparation or output write probes. A separate bounded
governed build may compile the executable; `go run` would compile before native admission.

`--execution-timeout` chooses a positive active budget up to 4h. This is an upper ceiling,
not an expected wait: the command returns when the unchanged gates finish. The ceiling
covers up to six unchanged sequential 30-minute test phases plus preparation and other
gates. The generic harness cap remains 45 minutes. The native producer uses existing
`system_full` proof capacity and its execution barrier to avoid competing full-load work;
it creates no new queue or reservation type that can certify source.

Per-gate checkpoints and current raw output persist beside the report in an exclusive,
rooted per-attempt directory and in private execution artifacts. Ordinary deadline,
SIGINT and SIGTERM cancel exact owned groups, including Go descendants that drop inherited
descriptors. Darwin keeps the leader unreaped until its exact group drains. Linux requires
the group-pidfd capability introduced in kernel 6.9, holds that handle across any early
leader reap, and never signals a recycled numeric group. Unsupported capability refuses.
Use the fixed native recovery door for authentic pre-child loss, durably closed groups,
or a producer killed mid-gate whose recorded group is now empty:

```bash
"$PRESUBMIT_EXE" proof-check --presubmit-recover-execution "$PRESUBMIT_RUN" \
  --work "$WORK" --actor "$ACTOR" --reason "exact stopped producer and quiescent owned execution"
```

Recovery records failed execution evidence and releases only its exact eligible holder.
A started group without durable closure (mid-gate SIGKILL) is recovered only after the
exact holder lease has expired, the producer heartbeat is older than its TTL, and a
kernel membership query finds no member of that group. Any member, including a reused
group number, refuses. An unregistered or ambiguous launch and observed containment
uncertainty still need separate exact external/manual recovery; the reason string is
not cleanup evidence. Ordinary admission refuses expired predecessors too. The door
never signals stored PIDs or recorded groups, certifies source, or substitutes for a
new presubmit or canonical proof. Escaped groups/sessions and persistence
impossibility remain explicit limits; retain uncertainty rather than claiming cleanup.

One command, one final `presubmit: ok|FAILED non_certifying=true scope=... passed=... failed=... go_test_host=... out=FILE`
stdout line; exit `0` is the only green (`1` execution, gate, or report failure; `2` usage). Commit first: the scope is derived from the base and HEAD
commits, and the build and vet gates run `go run ./scripts/testbattery build|vet --source-head HEAD_SHA`,
which refuse a dirty tree. Gates, in order: build and vet of the Git source inventory, `gofmt` on
tracked `*.go`, `git diff --check BASE...HEAD`, `architecture doctor --strict`,
`go test -short -count=1 -timeout=30m <affected packages>` (plus the restricted CLI run below),
`console-tsc` when a console input changed, and `redact-public` of the changed files. The `--out` JSON
carries the derived scope under `presubmit.plan`.

#### Go test gates on the routed Linux host

A native presubmit can read a private route from
`$COMPOUND_HOME/config/presubmit-remote-go.json`. The route specifies an SSH alias,
an absolute run directory and Go executable on the host, a Go version, a timeout,
a minimum free-space requirement, and optional ceremony-owned ignored inputs.
Only the Go test gates use the route. The whole attempt stays local if a changed
file compiles only on the local platform, a changed non-test Go file branches on
the platform, the local Go version differs from the route, or the Linux probe
fails. An invalid route fails before any gate.

A remote gate runs the planned tests on Linux. After a successful Linux run,
the same gate runs tests that only the local platform compiles and tests in
files that branch on the platform locally. Both parts need a result line for
each package they run. A remote failure ends that gate. If an archive export
rule (`export-ignore` or `export-subst`), a submodule, or an input that Git
does not ignore changes the reconstructed tree, the gate fails with exit 94.

The local execution barrier proves local quiescence. The slot lock, SSH
lifeline, and host-side time limit bound work on Linux. Configure the host's
`sshd` with `ClientAliveInterval` to drop dead clients. The lifeline sees a
client disappear when the connection closes. Certifying readers do not accept
`presubmit_remote` evidence.

The verdict field before `out=` is `go_test_host=remote` for routed gates,
`local` when no route is set, `local_fallback` when the run chose local with a
warning, or `none` when no Go test gate ran. Governance-core diffs still run
the full local battery before landing. To undo routing, remove the route file.

Then the redact gate (§5), unpiped, as its own command; the presubmit's `redact-public` step does
not replace it. Read each verdict; exit `0` is the only green.

Presubmit forces fresh test execution with `-count=1`; Go still reuses compiled packages.
The everyday `--dev` lane keeps its test-result cache. Both non-certifying modes retain a
completed failed gate's full output at `<out>.gates/<gate>.log` before starting the next
gate, so a later interruption does not erase that failure evidence. These logs are
diagnostics; an interrupted run without its final report has not passed.

The selected Go tests use the same package phases as the canonical runner: general packages, then CLI, then Work, then Release, then Hook, then Home. CLI, Work, Release, Hook, and Home each run alone when selected. CLI and Work have substantial serial workloads, and Release exercises machine-wide sync barriers; separating these shared IO owners keeps package deadlines meaningful. Hook and Home scale assertions also run without other selected packages from this suite. This does not prevent contention from other processes. Every selected package and test filter remains in the plan, with the same 30-minute package deadline.

**Affected packages** — `--presubmit` derives them from the diff with `internal/proofscope`, never
from memory. The rule it applies:
- Go files changed under dirs `D1..Dn` → those packages, every package whose tests name a changed
  path (a test naming only a parent of its own package, such as a `".."` row in a traversal table,
  does not count), plus `./internal/arch/` (operator ruling 2026-10-23: changed packages before the
  land, the rest after it). The build and vet gates still compile every package, so a broken caller stops the
  landing. Reverse dependents are listed in the report as `deferred`; the post-land verifier and the
  canonical battery run them. `./cmd/compound/` runs whole when a file in it changed; otherwise only
  its doctrine readers run.
- A changed path in the governance core (`presubmit.plan.scope.governance_core` in the report; the
  list is `governanceCorePaths` in `internal/proofscope`: proof, landing, close and publication
  decisions, `internal/landlease`, `internal/policy`, `internal/authority`) keeps the wider plan:
  those packages, every package that imports them (directly or transitively) or whose tests import
  them, and the whole CLI when reached. A hub package costs ~10 min idle; that is the honest price of
  touching the rules that decide landings.
- Only docs, skills, contracts or `AGENTS.md` changed → `./internal/arch/` (every served-doctrine
  guard lives there) plus the CLI readers by name:
  `go test -short ./cmd/compound/ -run 'Ceremony|ContractCompile|Orient|ProofCheck|Doctor'`.
- `go.mod`, `go.sum`, `scripts/testbattery/`, `internal/proofscope/`, a root file or a removed
  package → every package of the Git inventory at HEAD, named one by one.
  Never a bare `./...` walk: it reaches gitignored `docs_private/**/*.go` and broke the `--dev`
  lane's build on 2026-10-24.
- Other repository-root readers (packages whose tests read the whole tree) are listed in the report
  as `deferred`; the canonical battery after the land runs them.

Measured 2026-10-24 on this laptop, idle: `go build ./...` 67 s, `go vet ./...` 61 s, strict doctor
8.5 s, `internal/arch` guards 9-27 s, the whole `cmd/compound` package 51 s. **Under a concurrent
canonical battery (load 10-12, swap full) the same `cmd/compound` package did not finish inside 10
minutes, and `proof-check --dev` took 17.8 min and went red on 10-minute package timeouts.** The
presubmit has no unconditional minutes-scale promise. Duration depends on the selected
packages and host load; its explicit native ceiling prevents wrapper restarts and preserves
truthful partial progress. The canonical battery runs after the land, detached and nice'd
or on the remote verifier.

**Test budget: 10 minutes (2026-11-03).** The changed packages' own tests run first, in their
own `go-test-changed*` gates, to completion under the 30-minute package deadline; they are never
budgeted or deferred, and a changed package that did not run green fails the presubmit. The
remaining go-test gates (reverse dependents, path readers, `internal/arch`, the CLI doctrine
readers) share one 10-minute wall-clock budget. A budgeted gate that cannot start inside the
budget, or that the budget cuts before any test failure printed, is `deferred`: the verdict line
counts deferred packages in its one `deferred=<count>` field and `--out` names them
(`presubmit.plan.deferred`, `presubmit_budget_deferred`). A deferred gate is neither a pass nor a
silent skip; the verifier verdict covers it after the land. A failure printed before the cut stays red.
Build, vet, gofmt, diff-check, doctor and redact are never budgeted. A full-scope plan (scope
owner or governance-core path changed, `scope=full` on the verdict line) is never budgeted: it has
no changed-package gates, so every go-test gate runs under the package deadline, as before.
Exit 0 needs every gate that
ran to be green and every changed package to have run.


Add, when they apply, before the presubmit (seconds each):
- new tracked text files → `git add` them first; the doc-leak gate sees tracked files only (ordering hazard below);
- CLI or `internal/` structure changes → the arch quick tests named under the ordering hazards below.

Presubmit red: fix it or do not land. Never weaken a gate to turn it green (AGENTS.md §Proof discipline).
Every presubmit step is non-certifying by design: it does not produce canonical
installed-runtime proof. Complete the scope-based canonical proof below before close.

### Canonical proof — select by changed scope

For non-core diffs, the remote post-land verifier supplies the canonical proof described in §1.
Read its actual result, attach the covering green verdict and run `land-check` before closing.
Do not launch a duplicate laptop battery or wait for the retired laptop nightly job.
A red verdict must be fixed forward or reverted the same day by the lane that landed it.

For governance-core diffs, the full local battery runs on the exact candidate BEFORE the
fast-forward. The local procedure below applies to that path and to explicit operator-requested
full runs. Preserve its exact base/head binding; it does not replace the verifier path for
ordinary changes.

Run the `compound-verify` skill. Select two distinct full commit IDs before proof:

- `PROOF_BASE_SHA` (B) is the immutable reviewed coverage base for `base...HEAD`.
- `PRE_PROOF_TARGET_SHA` (T) is the actual target tip before proof.

Default B to T. A reviewed batch may retain an earlier B only after checking
`B != H` and `B <= T <= H`, where H is the exact candidate. For this earlier-base
route, also require `B <= M <= H` for each member's immutable creation base M.
When M equals B, the full canonical range covers that member's range. When B
precedes M, native `work proof-manifest` admission additionally checks exact
member inventory coverage and the independent committed member diff-check.
Common ancestry alone never supplies coverage.

Select and validate B explicitly. Its value may equal
`git_delivery.expected_base_sha`; copying that field without these checks is
insufficient. Never guess an oldest ancestor. Preserve B, T and H with the report.
Changing B or H requires a new canonical proof; advancing T within unchanged H
does not. Minimum bar before any commit to main:

```bash
PROOF_BASE_SHA=$(git rev-parse --verify "<reviewed-base-sha>^{commit}") &&
PRE_PROOF_TARGET_SHA=$(git rev-parse --verify "main^{commit}") &&
CANDIDATE_SHA=$(git rev-parse --verify "HEAD^{commit}") &&
test "$PROOF_BASE_SHA" != "$CANDIDATE_SHA" &&
git merge-base --is-ancestor "$PROOF_BASE_SHA" "$PRE_PROOF_TARGET_SHA" &&
git merge-base --is-ancestor "$PRE_PROOF_TARGET_SHA" "$CANDIDATE_SHA" &&
go run ./cmd/compound proof-check --json --base "$PROOF_BASE_SHA" \
  --work <work_id> --actor "<harness>:<lane>" \
  --out <absolute-report.json>   # canonical inventory; add --with-console to force console gates
```

**Console gates are opt-in (operator decision 2026-11-03).** The `console-tsc` type check and the
console smokes (every gate rooted in `console/`, 39 today) run only when a console input changed in
`PROOF_BASE_SHA...HEAD`, or when `--with-console` is passed. Otherwise the battery runs 14 gates;
the `--out` report's `steps` show which ran, and `--dry-run --json` with the same `--base` shows the
plan first. Console inputs include the console directory and the work close-outcome and transition JSON files imported by the UI. The selection is sealed into the reserved profile, so a console-touching range cannot
be certified without them. `--ci-console` still runs exactly the console subset.

Detached post-land form of the same command (same captured base, landed tip checked out on main).
A full local battery is admitted only with `--work`, `--actor` and `--out` (it reserves proof
capacity bound to that WorkEnvelope; refused before any gate subprocess otherwise — proven
2026-10-25):

```bash
nohup nice -n 10 go run ./cmd/compound proof-check --json --base "$PROOF_BASE_SHA" \
  --work <work_id> --actor "<harness>:<lane>" --wait 90m \
  --out <absolute-report.json> >/dev/null 2>&1 &
```

A landing with no WorkEnvelope (a trivial docs/skill commit) has no canonical proof to produce;
its post-land check is the full uncached Go suite on the landed tip on the operator's remote
verifier (private overlay), and the landing lane reads that verdict, not a schedule. The laptop
nightly battery is retired.

Every capture and guard is joined to proof execution: a failed predicate cannot
fall through to a new proof. Before this command, record the reviewed manifest
and check each pinned member base with the same committed ancestry reader.

- The actor must already hold the named WorkEnvelope's work lease. Full local proof is a
  `canonical_full` profile: Compound reserves canonical proof capacity (the shared lease before cutover) and binds it
  to that `work_id`, exact `ratt_*`, repo/base, and gate digest before the first subprocess. A
  conflicting run is refused before execution, and that refusal still mints an abandoned
  `ratt_*` that close must acknowledge; add `--wait DURATION` (e.g. `--wait 60m`) to queue
  instead — it waits, writing nothing, until the resource frees, then reserves. Custom `--ttl`
  values below 30s are refused before reservation; accepted values refresh at `min(TTL/3, 5s)`
  and monitor holder loss continuously.
  Each gate inherits its proof resource kernel execution barrier. Lease loss, SIGINT/SIGTERM, or
  a governed steal request cancels and waits the whole gate process group; generic landing acquire,
  expiry, and `run-attempt sweep` cannot bypass a live descendant. A first live-steal request may
  refuse while it asks the predecessor to stop; retry the exact command after that audited release.
  For a stale already-dead predecessor use
  `--steal --reason "<why>" --terminated-run <ratt_*>`; Compound's barrier probe produces the
  immutable Work-reachable termination evidence. Caller JSON and bare/reused PIDs are not proof.
  Certifying proof is agent-invocable: non-terminal, redirected, and backgrounded stdout are
  supported. `--out` is the authoritative full report. Every reserved gate must finish `ok`
  to certify; `skipped` is non-certifying. A complete canonical red battery (every gate
  `ok|failed`, at least
  one failed) finalizes as non-certifying evidence, releases the resource, preserves the full
  report, ends stdout with one `battery: FAILED`, and exits 1. Refusal leaves `--out` absent or
  byte-identical, and successful publication syncs a sibling temp before atomic rename. A committed
  green or red result whose lease removal remains pending exits non-green with an explicit recovery
  error; retry the exact command to release the retained holder before treating the battery as
  available to a successor. That retry resumes the prior owned report before reservation,
  atomically restores and byte-verifies `--out` from Compound custody while the lease remains held,
  and does not rerun the gates or mint a new `ratt_*`. Restore failure retains exclusivity and
  cannot print green. The
  first release-pending command preserves `--out` and ends stdout with
  `battery: FAILED release_pending=true`, never `battery: ok`. Any other error after a complete
  durable report also ends stdout with exactly one non-green battery verdict; pre-report
  usage/admission errors print none. Publish the installed-runtime Workbench artifact only after a
  green governed completion has released—never from candidate, failed, invalid, release-pending,
  dry-run, or CI output.
- **Exact-base differential proof is the narrow exception for complete red batteries, not a green
  rewrite.** Run the same canonical battery on the candidate and its exact base using a binary that
  emits `failure_facts`. When the base result HEAD equals the candidate result BASE, repository and
  gate inventories match, both failed-result finalizer chains are authentic, and every candidate
  failed-gate fact is already present on the base, attach the governed verification with the existing
  lifecycle command:
  `compound work advance <work_id> --to <current-state> --by <actor> --verification
  proof-diff:<candidate_pfrs_id>:<baseline_pfrs_id> --note "exact-base differential proof"`.
  `advance` validates both chains and the comparison before mutating the WorkEnvelope; `land-check`
  reloads and recomputes them again before accepting the verification.
  Missing facts, new facts, changed commands, dirty/stale source, malformed refs, and incomplete or
  forged result chains fail closed. Host-coupled facts are semantically normalized only for bounded
  classes proven by real batteries: a Go timeout dump is accepted only when every nonblank line
  matches the strict timeout/stack/package grammar and its facts retain each timed-out test's
  normalized wait state plus ordered function frames through the test. For ordinary Go failures,
  strict successful-package summaries are discarded and only strict test/package durations are
  removed; assertion text, panic text, diagnostics, build errors, and every unrecognized line remain
  exact. Bun cache-resolution lines retain the requested package identity. Within the strict timeout
  parser specifically, any unrecognized line falls the entire timeout output back to exact hashes. Old reports without
  `failure_facts` cannot certify this path.
  The red reports remain red; the differential reference says only that the candidate added no
  observed failure relative to its exact base. No scheduler or parallel authority is introduced.
- Exit contract: `0` ok · `1` a gate FAILED · `2` usage/admission/publication/finalization error.
- `--base` is the explicitly selected immutable coverage base `PROOF_BASE_SHA` (B).
  It may equal the contract base or target tip, but neither is copied without
  the selection checks above. It resolves once. Certifying proof refuses dirty or
  uncommitted candidates and seals repository fingerprint, base SHA, HEAD SHA, tree SHA,
  and clean state. Diff-check and redact both inspect the committed `base...HEAD`. A
  rebase, replay, or new HEAD invalidates the proof and requires a fresh battery.
- Canonical gates execute in a detached temporary checkout of the sealed HEAD,
  with only the five ceremony-owned ignored inputs copied as snapshots. The
  caller worktree is revalidated but is never the gate execution surface.
- Never "fix" a red gate by weakening
  the gate, deleting the test, or raising a budget — that is the one unforgivable move here.
- **Remove executor build caches (`.gocache/`, `.cache/`) from the worktree before the battery** —
  the redact gate scans untracked files; build-cache blobs carry 16-digit runs that false-positive
  the credit-card detector (observed 2026-07-10, reconciler land: MEDIUM pii.cc on `.gocache`).
- **Never pipe the battery through `| tail`/`| head`** (near-miss 2026-07-07). zsh has no `pipefail`,
  so the pipeline's exit status is `tail`'s (always `0`) — a real gate failure reads as green. The
  truncation also drops the top-of-output verdict and the `go-test`/`go-vet`/`go-build` gates. Run
  it unpiped as its own command and read its exit/verdict. This is shell-observation safety, not
  an admission requirement: background or redirection is supported when the caller preserves
  proof-check's actual exit and reads `--out`.
- **`--out <file>` is the sanctioned invocation now; the `> out.json 2>&1; echo "EXIT=$?"` wrapper
  is RETIRED.** `proof-check` owns its own output contract: `--out FILE` writes the FULL report to
  FILE itself (a prepare/publication failure is its own exit-2, even if every gate passed), and prints one
  `battery: ok gates=N/M out=FILE` or `battery: FAILED gates=N/M first_failed=NAME out=FILE` line as
  the LAST stdout line — with a truthful process exit code (`0`/`1`/`2`) throughout. There is no
  wrapper shell exit left to lie. Foreground: read the verdict line (or just check `$?`). Backgrounded:
  the completion notification tail now carries proof-check's OWN last line, not a wrapper's `echo`'s —
  on a FAILED verdict still open FILE and read the named gate's `output_tail` before landing.
  History (compressed): the old `echo "EXIT=$?"` wrapper's masked exit lied green three times —
  2026-07-07 (piped through `tail`), 2026-07-15 and 2026-07-18 (backgrounded: the wrapper's trailing
  `echo` exit, always `0`, was trusted as the battery's exit) — which is why the battery, not a shell
  wrapper, now owns the output contract.
  New reports are private; ordinary existing modes are preserved. Symlink, non-regular,
  or raced targets are refused, publication is atomic within the captured parent, and
  timing warnings are sealed before report file, installed artifact, and JSON agree.
- **Never derive the verdict from a JSON walk over the report either** (lived 2026-10-22: a helper read
  a key the report does not have, printed `failed []` for a 52/53 red battery, and the lease → ff → push
  went ahead on it). A filter that finds nothing looks identical to a filter that found no failures. The
  report's array is `steps[]` with `status`; the gate is the `battery:` / `presubmit:` stdout line and the
  process exit code, read for the exact tip about to be merged. Parse the report only to name the failed
  step (`steps[].status != "ok"`, then its `output_tail`), never to decide green.
- **A pre-commit battery CANNOT clear the doc-leak gate for NEW files** (lived 2026-07-19, inventory
  door). The gate enumerates TRACKED text files only, so files still untracked (`??`) at battery
  time are invisible to it — the battery goes green, the commit makes them tracked, and the NEXT
  battery fails on a leak that is already landed and pushed. Landing new files therefore has an
  ordering hazard the standard battery does not cover. Before committing any NEW text file, run the
  leak gate against the staged-as-tracked state — `git add` the files FIRST, then run
  `go test ./internal/arch/ -run '^(TestDoctorGreenAgainstRealRepo|TestCheckCmdCompoundBudgetPassesOnRealRepo|TestDoctorEmitsCmdCompoundBudgetFindings)$' -count=1` (seconds, not the full battery) —
  or grep the new files against `docs_private/leak-tokens.txt` directly. Test FIXTURES are the
  usual offender: a realistic-looking fixture is exactly where a real private product name gets
  typed. Use synthetic names in fixtures always.
- **The proof-ceremony doctrine guard has its own cheap preflight** — run
  `go test ./internal/arch -count=1 -run '^TestProofCeremony'` (seconds, not the full battery)
  after editing the served proof doctrine in `CONTRIBUTING.md`, `skills/compound-land/SKILL.md`,
  or `skills/compound-verify/SKILL.md`. It is the same guard the canonical battery runs, so a
  doctrine edit that breaks the captured-base or base-drift contract — a capture that is not one
  lone `git rev-parse --verify` command, a base that is recaptured, or a base that drifts between
  proofs — is caught here instead of forty minutes later inside a full battery.
- When changing CLI source, run that same staged preflight even with no new files. The generic
  doctor regression is non-strict and tolerates size warnings; the dedicated CLI ratchet and
  strict doctor wiring tests catch them before banking and the full battery. Simplify or move responsibility to its
  existing owner; never raise the limit or remove checks to clear the ratchet.
- **The battery needs FIVE gitignored inputs** (observed 2026-07-07, ESM land; fourth found
  2026-07-09, home-backup land; fifth found 2026-07-28, sealed source-token proof):
  `docs_private/plan/` (arch doctor's adaptation-steering test reds without it),
  `console/node_modules` (console gates), `docs_private/profiles/` (the `profiles-check` gate
  compares generated agents against the operator overlay — it reds with an empty detail string
  without it), `docs_private/leak-tokens.txt`, and `docs_private/source-leak-tokens.txt` (the
  embedded baseline keeps the generic leak gate armed without them, but each operator overlay
  carries its own product/tool-specific scan). The sealed battery can copy missing inputs from a
  linked worktree's main checkout. The presubmit checks console prerequisites in the candidate
  checkout before running its selected gates. If a selected gate needs the console, supply
  `console/node_modules` there first. When both worktrees use the same dependency lockfile,
  an APFS clone (`cp -Rc`) of the main checkout's dependency directory works. Otherwise install
  the candidate's locked dependencies. A separate clone needs its own inputs. A symlink at
  `console/node_modules` can appear as an untracked file during the redact scan.
- **The Codex sandbox cannot run `git worktree add` against the main checkout** (observed
  2026-07-09: `.git` refs are read-only to it — `cannot lock ref`). Either the ORCHESTRATOR
  pre-creates the worktree before dispatching, or the executor falls back to a local clone
  (fetch+ff path below). State which in the dispatch prompt; a blocked executor that stops and
  reports (rather than improvising) is behaving correctly.
- Landing an executor's output: workers finish with **verified uncommitted trees** (they cannot
  write `.git/worktrees/<n>/index.lock`). You, the lander, verify EVERYTHING yourself —
  build/tests/doctor/redact/temp-home e2e — then commit. Never commit a worker tree unverified.
- **Before declaring a background executor's artifacts "lost," ASK THE RUNTIME where they are.**
  A job can leave *stray edits to existing files* in the MAIN tree while its real work looks absent —
  this reads like a lost-writeback panic. It usually is NOT: the commits are in the job's own
  worktree/clone, and the executor runtime knows the path. Ask the runtime for the job's status,
  read the reported worktree path → `git -C <that-path> log --oneline` →
  `git -C <that-path> diff --stat <main>..<tip>`. A real case: a job's two commits were intact in
  its own clone the whole time and landed clean the next session — the earlier "sandbox lost the
  artifacts" diagnosis was WRONG. Only after the runtime-reported path is confirmed empty/absent is
  it a real lost-writeback. To dispatch defensively, still require the worker to COMMIT + REPORT the
  SHA; the point here is verification order — runtime-status FIRST, revert-and-re-dispatch LAST.
- **Codex-runtime worktrees are separate CLONES, not linked worktrees** (observed 2026-07-06,
  W1-J4). Tells: the dir is absent from `git worktree list --porcelain` in MAIN, and
  `git cat-file -t <its-sha>` fails from MAIN (the commit lives in a different object DB). You
  cannot `git merge <its-branch>` — the ref is invisible. Land it with
  `git fetch <worktree-path> <branch>` then `git merge --ff-only FETCH_HEAD`. Opus/Agent-native
  `isolation:"worktree"` trees ARE linked (normal `merge --ff-only <branch>` works).
- **Reconcile current main against the reviewed candidate before replay.** An endpoint
  `main..HEAD` diff can show target-only files as deletions on an older branch; inspect the merge
  base and actual changes. If current main is already an ancestor of the exact certified H,
  preserve that candidate and its original B/H proof, then use a fresh landing guard. A target
  that moved during the proof does NOT discard identical B/H evidence while the fresh target
  stays inside the certified H (`B <= T' <= H`); only a different H, or an intentionally
  different B, needs a fresh proof. Otherwise
  prepare a successor in an isolated worktree by replay or the reviewed integration merge
  procedure in §3; review the resulting tree and run a fresh full canonical proof.

- **ff refuses "diverging" despite a CLEAN guard → check `git branch --show-current`** (observed
  2026-07-15, next_consumer land): a non-ceremony lane can `git checkout` ITS branch in the shared
  MAIN worktree, so `git merge` compares against THEIR HEAD, not main — and land-check later fails
  `wrong_target_worktree`. Do NOT switch their checkout while they may be live. Escape hatch: verify
  NO worktree has main checked out (`git worktree list --porcelain | grep -B2 'branch refs/heads/main$'`),
  then land with an atomic CAS that never touches any checkout:
  `git update-ref refs/heads/main <verified-descendant-tip> <fresh-main-sha>` — the old-value arg IS
  the guard (fails if main moved), and merge-base == main must be verified first (pure ff only).
  Restore the main checkout to main only after proving the hijacking lane idle (no live process,
  clean tree, reflog/HEAD-mtime stale) — its branch keeps its commits; log the restore in the worklog.

## 2 · Commit shape

- Conventional, scoped, single-concern: `feat(source): …`, `fix(console): …`,
  `test(authority): …`. Look at `git log --oneline -20` and match it.
- **Same-change doctrine:** the docs/contract/instruction updates a change implies land in the
  SAME commit as the code (status.md notes, contract guards, AGENTS.md rules). A code change
  whose doc lands "later" fails the arch doctor's contract guards now or rots.
- Never `git add -A` / "commit all". Stage explicitly; check `git status --short` for strays
  (`.DS_Store`, scratch files, `home/` runtime state) before staging.
- `git commit <pathspec>` commits that file's **working tree**, not what you staged — on a shared
  file carrying another lane's uncommitted hunk it silently sweeps their WIP into your commit
  (live case 2026-07-19: packets README). On any shared-checkout file, stage YOUR hunk with
  `git add -p`, verify with `git diff --cached`, then commit with NO pathspec.
- Generated runtime state never enters the repo: anything under `COMPOUND_HOME`, `home/`,
  `bin/`, root `./compound` binary is untracked by design — if `git status` shows it, stop.

## 3 · Rehearse, then land fast-forward-only

For anything beyond a trivial single commit on a quiet main:

```bash
git worktree add --detach /tmp/land-rehearsal <your-branch>
# merge/rebase against a fresh fetch of main there; run the presubmit in the rehearsal tree
```

Acquire the land-lease AFTER the presubmit completes green and before touching the real
main — it serializes the guard+merge window (complementary to, not a replacement for, the
`MAIN_SHA` guard below, which is the real correctness check). Before resource cutover, the battery must find
the shared lease free. After cutover, it reserves independent proof capacity and
other landings can advance main during the battery; always re-read main for the
fresh-SHA guard. Check `compound land-lease status --proof --json` for proof
capacity. Scoped landing mutations require their work and actor:

```bash
compound land-lease acquire --holder "<harness>:<session>:<work_id>" --work <work_id> --actor "<harness>:<lane>" --wait --timeout 120
```

Use a structured holder string — `<harness>:<session>:<work_id>` (e.g.
`claude:fable-2026-07-14:work_af4c4bb47e0`), never a bare `"codex"`/`"claude"` — a bare name can't
be traced back to a lane or reasoned about later if it goes stale. A LIVE competing holder makes
`acquire` refuse outright (non-zero exit, current holder printed on stderr) or, with `--wait`, poll
until the lease frees or `--timeout` elapses — either way you are blocked from landing until it
clears; that block is the point, not a bug to route around. If the printed holder is provably
stale (its lane is dead/gone), the escape hatch is
`compound land-lease steal --work <work_id> --actor "<harness>:<lane>" --holder "<harness>:<session>:<work_id>" --reason "<why>"` — a reason is
required and the steal is auditable (`prior_holder`/`steal_reason` show up in the next `status`).

Then land on the real main:

```bash
test "$(git -C <MAIN-worktree> symbolic-ref --quiet HEAD)" = refs/heads/main &&
MAIN_SHA=$(git -C <MAIN-worktree> rev-parse --verify "main^{commit}") &&
git -C <MAIN-worktree> merge-base --is-ancestor "$PROOF_BASE_SHA" "$MAIN_SHA" &&
git -C <MAIN-worktree> merge-base --is-ancestor "$MAIN_SHA" "$CANDIDATE_SHA" &&
test "$(git -C <MAIN-worktree> rev-parse --verify "main^{commit}")" = "$MAIN_SHA" &&
git -C <MAIN-worktree> merge --ff-only "$CANDIDATE_SHA"
```

- The guard is the point: if main moved since `MAIN_SHA`, **stop that landing transaction**.
  Re-read main and prove it is an ancestor of the unchanged certified H before taking a fresh
  guard. If source composition or the proof base changes, prepare and prove the new B/H first.
  Never force past a stale guard.

- **Never put retirement in the same command as the guarded merge**
  (near-miss 2026-07-09, Packet F): the guard tripped (main had moved a THIRD time that day), the
  `&&`-chain correctly skipped the merge — but a `;`-separated tail in the same command went on to
  battery/install/delete the UNMERGED branch and worktree. Recovery worked only because the tip SHA
  was in the transcript (`git branch recovery-x <sha>`; Agent worktrees share the object DB, so the
  commits survive worktree removal until gc). Rule: land = its own command; retirement is a
  separately reviewed Compound transaction issued only after `git log` shows the candidate tip is
  contained or patch-equivalent on both local and published authority.
- **Reviewed integration merges belong in an isolated candidate, never in the main checkout.**
  An integration work item may combine pinned, reviewed candidate tips from the same repository
  with merge commits to preserve their original ancestry. Review the complete resulting tree and
  every conflict resolution, then run the presubmit at the final exact B/H; the canonical proof runs on the landed tip (§1). A parent's
  proof never certifies the merge result. Main still advances only under its scoped landing
  lease, fresh SHA guard and `--ff-only`; current main must be an ancestor of certified H.
  Composition grants no membership, proof adoption, acceptance or lifecycle authority over
  another Work. The existing explicit holder acceptance and immutable manifest gates remain.
  Preserve uncontained merge candidates: ordinary patch IDs omit merge resolutions, so
  inventory/retirement refuse such equivalence and salvage refuses blind merge cherry-picks.
  Exact target and required publication containment remain sufficient for normal retirement.

- **Racing a fast-landing concurrent lane is how the cwd trap recurs** (observed 2026-07-09 late,
  lane K2 — it bit AGAIN with the rule below already written): after repeated guard trips the
  instinct is to chain rebase-in-worktree + guarded merge into ONE command to "shrink the window" —
  that chain is exactly what puts the merge inside the worktree. The window does not need
  shrinking: rebase/verify in the worktree first, then guard+merge as its own command from MAIN.
  If main moves in between, the guard trips and you loop — the loop is the design.
  When the loop provably cannot converge — a concurrent lane lands FASTER than your battery cycle
  (lived 2026-07-17, rebaseline land: two trips in a row, ~15-min lands vs ~13-min batteries) —
  acquire the target landing lease only for the guard+merge window. Scoped proof
  capacity does not hold main still. A changed candidate/base needs fresh canonical
  proof; the lease does not replace the SHA guard.
- **Legacy layout: never acquire the land-lease BEFORE a certifying battery — the poisoned-predecessor trap**
  (lived 2026-07-28, Jaynes docs land): admission renames a pre-held generic
  `<harness>:<session>:<work_id>` lease into its `proof:` reservation holder and records the
  generic holder as the reservation's predecessor — and the predecessor recovery walk parses only
  `proof:`-shaped holders, so admission exits 2, the DEAD reservation retains the lease for its
  full TTL, and every retry INCLUDING `--steal --terminated-run` refuses on the same parse.
  Recovery: release with the FULL `proof:pfr_*:ratt_*:...` holder string printed in the refusal
  (the holder's own release is the tool's sanctioned path), confirm the dead run self-terminalized
  (`compound run-attempt list --non-terminal` — proof-check terminalizes its own ratt on the
  admission error path), then rerun the plain exact command on the freed resource.
- **A green presubmit survives a clean rebase; do not go back to the end of the line.** Every
  landing makes each other queued candidate stale, so re-queuing multiplies the wait by the number of
  lanes. When your presubmit at H ended `presubmit: ok` and main has moved, rebase onto the fresh tip T
  and keep that result when ALL of these hold: the scope was `affected`; the report names no
  `presubmit.plan.scope.governance_core`; the rebase finished without a conflict; and no Go package
  changed on both sides:

  ```bash
  go_packages() { git diff --name-only "$1" "$2" | grep '\.go$' | xargs -n1 dirname | sort -u; }
  test -z "$(comm -12 <(go_packages "$B" "$T") <(go_packages "$T" HEAD))"
  ```

  Then run these on the new tip, without a proof ticket (seconds, not hours), read each exit, attach
  the new tip with `work advance --artifact commit:<new-tip>`, and take the fresh-SHA guard:

  ```bash
  go run ./scripts/testbattery build --source-head "$(git rev-parse HEAD)"
  go run ./scripts/testbattery vet --source-head "$(git rev-parse HEAD)"
  "$PRESUBMIT_EXE" architecture doctor --strict
  ```

  Any other case, or any red, is a new presubmit at the new tip. A semantic conflict that compiles
  reaches main; the post-land verifier and the canonical battery catch it, and the landing lane fixes
  it forward or reverts the same day. This carries the noncertifying presubmit only.
- **Package disjointness never preserves canonical proof after replay or a new merge.** If reconciling
  main changes the candidate HEAD or proof base, attach the new H; the presubmit reruns or carries under the rule above, and the
  canonical proof is for that exact B/H on the landed tip (§1). If main merely advances to a target tip T' inside
  the unchanged certified H (`B <= T' <= H`), retain the original B/H proof and take a fresh
  main-SHA guard; do not relabel its base. Use the short landing lease and ordinary `--ff-only` landing.
  Never land an untested tip — presubmit (or its carry) before the fast-forward, canonical proof on the
  landed tip after it — and never use `git update-ref` or target-ref CAS to bypass a stale
  guard, changed-source proof, acceptance or publication checks.
  The separate hijacked-checkout exception in §1 still requires an already-certified descendant;
  it does not authorize proof reuse for a changed base or candidate.

- **Recover stale index locks through the native owner.**
  Use `compound authority git-index-lock recover --repo ROOT --work WORK --actor ACTOR`
  with the current running owner work. This agent-managed path prepares and records
  its own exact plan and observation window; it does not require the operator to
  pause other agents or repair an unrelated mount. Do not move or delete the lock
  by hand or relax generic `.git` path protection.
  Recovery still requires an empty, current-user, single-link regular lock at least
  fifteen minutes old, conclusive liveness, no active Git operation, and exact index,
  staged/unstaged patches and tracked-byte preservation. Untracked files, hidden
  index flags, special entries, live holders and unknown diagnostics refuse.
  Native recoveries serialize at the pinned repository directory. Agent-managed
  mode accepts the bounded final rename race with an unmanaged lock replacement;
  it never fabricates an all-writer pause. Private synced preimages and a no-overwrite
  move remain mandatory, and post-move drift never permits restoring over a new writer.
  If an apply is interrupted, use the returned exact plan/review IDs with
  `git-index-lock apply --plan ID --review ID --actor ACTOR` to reconcile retained
  evidence without repeating the move.
  The optional manual `plan|review|apply` path remains available when an actual
  coordinated writer pause exists; its review still requires operator provenance,
  `--writers-paused`, the real agreement evidence and a maximum five-minute expiry.
- **A skill/doc under `.claude/` may be a SYMLINK into the tracked tree — check the target, not the link**
  (lived 2026-07-27). `.claude/` is gitignored wholesale (`.gitignore:12`), so
  `git ls-files .claude/skills/<s>/SKILL.md` reports untracked and `check-ignore` confirms it — but the
  path is a symlink to `skills/<s>/SKILL.md`, which IS tracked and IS public-repo-destined. Editing it
  needs the full ceremony, and the Edit tool refusing to "write through symlink" is the tell. Resolve
  with `readlink -f`, then `git ls-files --error-unmatch <resolved>` before concluding anything about
  tracking. Testing the link tells you about the link.
- **Guard SHAs are READ, never reconstructed** (self-inflicted false trip 2026-07-09 late):
  compare against a full SHA captured from actual command output this turn (`git rev-parse main`).
  Expanding a short SHA from memory fabricates a guard failure — or worse, a false pass.
- **Parallel tool calls do NOT deterministically share cwd** (observed 2026-07-16, event-show
  land): a "main is clean" `git status` read came from the WRONG worktree while a parallel call
  rebased another branch — and a land-check raced that rebase. Every guard/status/land read goes
  through explicit `git -C <MAIN-path>`; never pair a git-state mutation with another git read as
  parallel calls in the same turn.
- **`pwd` before the guard+merge — shell cwd PERSISTS across commands** (near-miss 2026-07-07):
  after `cd <executor-worktree>` for a battery run, a later `git merge --ff-only <branch>` runs
  INSIDE that worktree ON the branch itself and prints "Already up to date" — a silent no-op that
  reads as landed while main never moved. Land from the MAIN worktree with an explicit
  `cd <MAIN> && pwd` in the same command, and verify with `git log` + tree-identity afterward.

## 4 · Post-land

- Release the land-lease with the SAME holder string used to acquire it, right after the guarded
  merge/push succeeds and before the rest of post-land duties, so the next lane's `status`/`acquire`
  sees it free:
  ```bash
  compound land-lease release --holder "<harness>:<session>:<work_id>" --work <work_id> --actor "<harness>:<lane>"
  ```
  A non-holder release is refused (someone else's lease is never dropped by accident), and
  releasing with nothing held is an idempotent no-op — safe to run even if acquire never happened
  (e.g. a trivial single-commit land that skipped §3). `steal --reason` (§3) remains the escape
  hatch if a DIFFERENT lane needs to take over a lease this one abandoned without releasing.
- **Use the proof path selected in §1 (operator decision 2026-11-03).** For a non-core
  diff, attach the remote verifier's actual green verdict covering the landed tip and run
  `land-check`. The verified commit may contain the candidate on the bound target branch;
  do not require equality or launch a duplicate laptop battery. An applicable red verdict or
  a missing covering verdict still prevents close.
  For governance-core diffs, retain the full pre-land canonical proof and its exact base/head
  binding. A pure fast-forward of that certified tip needs no rerun: record tree identity and
  run `land-check`. A changed base or candidate needs new proof. Preserve the original report;
  never recapture landed `main^{commit}` as its baseline and certify an empty range.
- **If the land touched `cmd/compound` or `internal/{hook,harness,contract,mem,breadth}`: run
  `./install.sh`** — hooks and external consumers use the installed binary, which self-reports its
  build SHA since 9b5736b (`compound version`; arch doctor warns fresh/stale/missing). A stale
  installed binary silently serves yesterday's behavior to every session.
- For a source-controlled WorkEnvelope, run `compound work land-check <work_id> --tip
  <full-candidate-sha> --actor <lease-holder>` after local landing and after the normal push when
  publication is required. It certifies only the envelope-bound repository, local target ref, and
  remote-tracking publication ref; a feature worktree, second clone, or local-only main cannot
  supply close proof. One narrow exception matches the §1 CAS escape hatch: when the canonical
  checkout remains on an active feature branch, **no worktree checks out the target ref**, and the
  target plus required publication already contain the certified candidate, land-check certifies
  from those immutable refs without inspecting or interrupting the foreign checkout. If any
  worktree checks out the target ref, the ordinary canonical-worktree rule still applies. The §3
  read-not-reconstruct rule applies to the `--tip` SHA too:
  capture it from `git rev-parse` output THIS turn (`TIP=$(git rev-parse main)`), never expand a
  short SHA from memory — a fabricated tip reads as `invalid_lineage` "recover candidate tip"
  (caught live 2026-07-15: a hand-expanded tip tail sent land-check hunting a phantom commit;
  the correct read SHA certified `landed` immediately). Attach the SAME captured variable as the
  `commit:` artifact.
- For governance-core local proofs, the `land-check` candidate tip must equal both the
  stored successful proof HEAD and the current attached commit candidate. A rebase,
  replay, or new candidate tip requires a fresh battery; mismatched proof refuses close.
  For non-core work, use the covering remote verifier verdict described in §1.
- Close the WorkEnvelope through the governed path (`work close-plan` → `work close`) with
  proof refs, so Receipt + Transition exist for the landed change.
- After `work close`, run `compound act post --from-work <work_id> --transport buzz --confirm`; it holds silently unless the operator's standing grant is imported.
- **Retire YOUR OWN scratch/rehearsal worktrees at close — do not defer them.** This ceremony's
  rehearsal tree, probe trees, and any detached scratch tree this lane created are yours to remove
  in post-land with the self-guarding pair: verify containment
  (`git merge-base --is-ancestor <tip> origin/main`), then non-force `git worktree remove <path>`
  (refuses a dirty tree) and `git branch -d <branch>` (refuses an unmerged branch). Deferring this
  is how 44 scratch trees accumulated by 2026-07-21 (cleared only by an operator-authorized batch
  sweep, `find_4b487836d8b2`): per-land self-cleanup is the rule, batch sweeps are the exception.
- **Retire the landed worktree/ref only through Compound authority, never with hand-run
  `git worktree remove`, `git update-ref -d`, or `branch -D`.** A separate running cleanup
  WorkEnvelope owns the mutation; the landed source WorkEnvelope must already be proof-complete
  `completed` or `failed`, its Receipt outcome must exactly match that terminal state, and it must
  have a current `land-check` plus at least one content-addressed recovery proof that still resolves.
  A failed source remains failed; cleanup proves only that its workspace surface is redundant.
  Cancelled, nonterminal, and state/outcome-mismatched source work cannot authorize retirement. Run
  `compound authority worktree-retire plan ...`, have the operator record the exact generated YAML
  with `compound authority worktree-retire review ... --decision authorize_retirement`
  for removal alone, or `--decision authorize_retirement_and_close` when the
  operator also approves the cleanup work's closure. Run
  `compound authority worktree-retire apply ... --actor <cleanup-lease-holder>`.
  The combined path verifies recovery and records a terminal receipt. Resume
  interrupted closure with `authority worktree-retire finish PLAN --actor HOLDER`. The adapter
  revalidates Git/work/lease/liveness/recovery state, persists its mutation phases, uses only
  non-force removal plus expected-tip CAS, and records Receipt + Transition identities on the
  cleanup work. If any proof is missing or stale, leave the worktree/ref intact; do not fall back to
  manual cleanup. Plan, review, and apply remain separate commands.
- Update `docs_private/plan/HANDOFF.md` (when present / operator lane) with what landed, its
  commit SHA, and any opened branch — the next session orients from it.
- Run the `extract-approach` skill if the change solved a non-trivial problem.

The following clauses apply only to governance-core local canonical proof; non-core work uses
the verifier containment rule in §1.

A rebase, replay, or new HEAD invalidates prior proof and requires a fresh battery.
For source-controlled work, a committed stored successful proof is required:
`land-check` candidate tip, current attached commit candidate, and stored proof HEAD
must match; close refuses a missing, mismatched, or rebased proof.

## 5 · Push floor

Normal `git push` of committed work to the existing remote is covered by the standing operator
grant. A clean `redact` scan is a separate required gate before a public push; add
`release export-public` sanity when the push is release-shaped. Force-push, history rewrite, or a
new remote still requires explicit confirmation.
- **Leak gate before every push (the push gate).** Run it as its own command and read its own verdict line:
  `python3 -I scripts/leak-gate/leak-gate.py range origin/main..main` prints `leak-gate: ok: ...` (exit 0) or
  `leak-gate: REFUSED ...` (exit 1; exit 2 means it failed closed, e.g. the private rule file is missing). It
  scans only the commits the push would add: added lines, new binary files, paths, messages. The repo's
  `pre-push` hook runs the same script on the real push, so a hook refusal is the same verdict: fix the named
  commits, never `--no-verify`. `python3 -I scripts/leak-gate/leak-gate.py status` shows whether the hook is
  installed and which rule file it reads; `... install` writes the hooks again.
- **Never pipe `redact` through `| tail`/`| head`, and never chain the push after it in the same
  command** (real incident 2026-07-10: `redact | tail -1 && git push` — the pipeline's exit was
  tail's `0`, a MEDIUM-flagged scan read as green, and the push fired; findings were benign
  loopback URLs, but the gate did not gate). Same zsh-no-pipefail trap as the battery (§1).
  Run redact unpiped as its own command, READ the verdict, then push as a separate command.
- **compound-publish: the public repository is a cleaned mirror, never a push target from here.**
  This checkout's `origin` is the private working repository. The public repository is rebuilt
  from it by the operator's publish tool (private overlay): it re-applies the private-name rules
  to every commit, scans the result, and pushes only when every existing public commit is
  unchanged. Never add the public repository as a remote here and never push this history to
  it; land here, then run the publish tool.

## Coordination resource cutover

Resource migration is explicit, governed, and requires an actual short all-writer
pause. See `docs/architecture/runtime.md`, “Scoped proof and landing resources.”
Install the new binary in every participating home before migration; bind them to
one explicitly supplied shared backing home. The first migration call returns a
held security/irreversible ActionIntent; use the existing exact action-plan and
action-approve protocol, then retry identical arguments before pause expiry.
Work generation or predecessor drift invalidates an old approval. Do not assert `--writers-paused` from general task
authorization. Keep every writer paused until all homes have migrated and scoped
proof/landing status and audit reconciliation are verified. Keep the migration work generation and its lease owner unchanged until reconciliation completes; a changed generation refuses recovery and preserves newer authority. Old clients refuse on the permanent legacy fence.

### Remote canonical Go execution

When a private route has passed deployment review and proof-domain v0.3 cutover,
use the existing canonical proof command with `--remote-go-test ROUTE_FILE`.
The native reservation seals the route, source, complete owned inputs and gate;
a transport failure leaves exact remote fences and never falls back to local Go
testing. Use `--remote-reconcile RESERVATION --work WORK --actor ACTOR [--cancel]`
for the original request. Read the structured recovery disposition and retain its
expiry trigger if no completion journal existed; cleanup alone grants no proof.
Runtime semantics and activation evidence requirements: [runtime.md](../../docs/architecture/runtime.md#native-remote-canonical-go-gate).

For bounded unattended canonical execution, proof-check --execution-timeout <duration>
uses one active-operation allowance across preparation and the admitted run, excluding
queue wait. See compound-verify for cancellation, durable-cleanup and remote-fence semantics.

### Exact local proof recovery

A retained fresh local proof can be failed through
proof-check --reconcile-quiescent PFR --work W --actor A --expected-run R
after native repository and capacity barriers both attest execution quiescence.
This path does not join the proof queue or certify a result. It preserves the
original failed attempt and unknown producer exit. Its exact interrupted failure
journal can resume the same original attempt while the fresh holder remains.

If that failure already committed and its original holder is absent or replaced,
recovery may clear only its exact old journal after authenticating the complete
stored chain and current work generation. The result reports no new resource
release; a successor stays untouched. Other expired, live-child, missing-barrier,
remote, foreign-journal and newer-generation cases refuse. See compound-verify
for the private-source authority prerequisite and exact acceptance conditions.
