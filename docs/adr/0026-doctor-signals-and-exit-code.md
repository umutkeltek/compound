# ADR-0026: Doctor signals name their verdict and share one exit-code contract

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/doctor/binarystaleness.go`, `internal/doctor/exitcode/exitcode.go`, `internal/doctor/harness_version_drift.go`, `internal/doctor/unattended_execute.go`, `cmd/compound/doctor_cli.go`, ADR-0008

## Context

The doctor package renders the binary staleness, harness version drift and unattended execute checks, and its exitcode package holds the exit code every doctor uses. Their code carried the reasons for these choices as comments. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from.

### The installed binary is compared with the repository tip

From `internal/doctor/binarystaleness.go:14-19`:

> Relation classifies how the installed binary's build SHA relates to the repo's
> target tip (HEAD of the branch the operator cares about — main, by default). The
> user's evidence on 2026-08-17 was the trigger: an installed build five commits
> behind main reported "all-clear" because doctor's existing projections check only
> asked "does the projection match the RUNNING binary", never "is the running binary
> as new as main". This type is the named signal that closes the gap.

From `internal/doctor/binarystaleness.go:32-33`:

> RelationUnknown means we could not establish the relation (empty SHAs, git
> errors, no embedded build SHA in the binary). Not a pass — not a verdict.

From `internal/doctor/binarystaleness.go:51-53`:

> BinaryStalenessReport is the named-signal payload the doctor surfaces. It carries the
> installed SHA, the target tip, and the relation between them — never a bare boolean —
> so the operator can read the verdict directly instead of guessing from a green light.

From `internal/doctor/binarystaleness.go:66-74`:

> RelateSHAs is the PURE decision at the center of the check: given an installed SHA
> and a target tip, plus an isAncestor hook, classify the relation. The hook is
> injected so the function is testable without a real git repo. Behavior:
>
> installed == tip               → RelationEqual
> installed is ancestor of tip   → RelationAncestor
> installed is descendant of tip → RelationDescendant
> either SHA empty / unset       → RelationUnknown
> ancestor lookup errors         → RelationUnknown (note carries the error)

From `internal/doctor/binarystaleness.go:84-86`:

> Short-circuit: prefix matches where the shorter is the prefix of the longer
> are the same commit (short SHA vs long SHA). Without this, `a1b2c3d` vs
> `a1b2c3d4e5f...` would be misclassified as RelationUnknown.

From `internal/doctor/binarystaleness.go:90-92`:

> isAncestor(parent=A, child=B) answers: is A a strict ancestor of B? We use it
> in BOTH directions so a forward-branch installed binary (descendant of main)
> does not get flagged stale just because the SHAs don't match exactly.

From `internal/doctor/binarystaleness.go:107-109`:

> SHAs differ and are not related by ancestry — an unrelated fork or a fully
> divergent local branch. Treat as unknown rather than ancestor: we cannot prove
> the installed binary is older than main when we cannot see how they connect.

From `internal/doctor/binarystaleness.go:113-118`:

> ComputeBinaryStaleness wires the impure seams: reads the installed binary's `version`
> output to recover the embedded build SHA, asks git for the target tip (HEAD of the
> repoRoot), and asks git rev-list for the ancestry check. Any single failure degrades
> to RelationUnknown — never a false-ancestor verdict — because the cost of a wrong
> "stale" reading is operator churn, while the cost of a wrong "unknown" reading is the
> operator running `make install` once to clear the gap.

From `internal/doctor/binarystaleness.go:162-164`:

> defaultGitIsAncestor shells out to git. It is the seam ComputeBinaryStaleness uses
> when no override is supplied. Kept short — git's own merge-base machinery is the
> ground truth here, no point reimplementing reachability in Go.

From `internal/doctor/binarystaleness.go:171-172`:

> `git merge-base --is-ancestor <A> <B>` exits 0 when A is an ancestor of B,
> exits 1 when not, and exits 128 on error. We map that to (bool, error) here.

From `internal/doctor/binarystaleness.go:184-187`:

> ParseInstalledBuildSHA extracts the embedded build SHA from `compound version` output.
> Lives here (not in internal/arch) because the doctor contract owns the parsing for
> the binary-staleness signal — internal/arch's freshness check uses its own regex for
> the build-freshness gate, and the two can drift independently.

From `internal/doctor/binarystaleness.go:207-209`:

> InstalledBinaryPath mirrors install.sh: $GOBIN/compound if GOBIN is set, else
> $HOME/.local/bin/compound. Exported so cmd/compound/doctor_cli.go can resolve the
> same path the installer wrote to without re-deriving the convention.

### One exit-code contract for every doctor

From `internal/doctor/exitcode/exitcode.go:1-48`:

> Package exitcode defines the SHARED exit-code contract every Compound
> doctor speaks. Living in one place (and named once) is the only way to
> stop three near-identical doctor bodies from drifting apart: a doctor that
> cannot fail is decoration, and a doctor that disagrees with the others
> about what "fail" means teaches every downstream caller a different lesson
> — heartbeat, CI, and the operator's eye must all see the same exit.
>
> CONTRACT (doctors that import this package MUST honor it):
>
> exit 0 = no problems found. The doctor ran end-to-end and every check
>         it speaks for is healthy. Warnings (info-only) are surfaced in
>         the doctor's own output but do NOT change the exit code.
>
> exit 1 = at least one problem found. The doctor ran end-to-end and at
>         least one check found a real, actionable defect. When printing
>         to a terminal, the LAST line of output is exactly:
>
>             doctor: <N> problem(s) found — <one sentence on what to do first>
>
>         where <N> is the number of distinct problem rows the doctor is
>         willing to name (not raw check counts). The "what to do first"
>         clause names the single highest-leverage remediation a tired
>         operator can run; it MUST be a compound door, not internal jargon.
>
> exit 2 = the doctor itself could not run. The body failed before any
>         check produced a verdict: a bad flag, a malformed home, a missing
>         dependency, a refused provider, etc. The body prints the cause on
>         stderr and exits 2 so a caller can distinguish "doctor is fine,
>         house is on fire" from "doctor is not fine".
>
> JSON SHAPE: every JSON-emitting doctor MUST serialize the warnings it found
> under a "warnings" array (each entry a short string). Buried warnings
> inside `"ok": true` is the failure mode this contract is named for:
> `compound memory doctor` used to print "ok": true while a hop was warning,
> and no caller could tell. The doctor reports a problem when ANY of these
> is true at exit time:
>
>   - any check returned status="fail"
>   - any check returned status="warn" AND the doctor treats warn-as-problem
>     (each doctor documents its own policy; the default is to count warn
>     toward the problem total when the underlying check is actionable)
>   - the doctor could not run (exit 2 path, with a different exit code)
>
> WHY ONE PACKAGE: a copy-paste of this comment into three doctor bodies
> drifts. The internal/doctor package already exists for shared signal
> rendering (binary staleness, harness version drift); this package sits
> next to it so every doctor that imports compound/internal/doctor can
> reach the contract by import path.

From `internal/doctor/exitcode/exitcode.go:58-61`:

> Exit codes are the three values a doctor may emit. They are explicit
> constants so tests and shell callers can compare by name, not by magic
> number. The values mirror the unix convention (0=ok, 1=user-actionable,
> 2=misuse) and stay stable across all Compound doctors.

From `internal/doctor/exitcode/exitcode.go:78-89`:

> Doctor names the package's view of one doctor invocation: a count of
> problems, a count of warnings (info-only), a short human hint naming the
> single first remediation, and the doctor verb (e.g. "doctor", "memory
> doctor", "work proof-chain-doctor") for the terminal count line. Every
> verb composes one Result before exiting.
>
> Warnings stay separate from Problems on purpose: a warning is info-only
> ("this looks off but nothing is broken"), a problem is actionable
> ("this is broken — fix it"). The contract lets a doctor promote a
> warning to a problem (treat-warn-as-problem) at the call site, so the
> shared helper stays policy-agnostic and the policy lives where it is
> documented.

From `internal/doctor/exitcode/exitcode.go:91-95`:

> Verb is the short name printed at the start of the terminal count
> line. Convention: `compound doctor` → "doctor"; `compound memory
> doctor` → "memory doctor"; `compound work proof-chain-doctor` →
> "proof-chain-doctor". The leading "compound " is omitted so the
> line reads cleanly when prefixed by a shell prompt.

From `internal/doctor/exitcode/exitcode.go:98-103`:

> Problems is the named problems the doctor found, each a short
> human sentence that names the thing wrong AND what to do about
> it (a verb, not a noun). Order is not significant: Exit sorts by
> the problem string so the count line is deterministic across
> runs. Empty Problems + non-empty Warnings => exit 0; a doctor
> that wants warn-as-problem passes the warnings as Problems.

From `internal/doctor/exitcode/exitcode.go:137-144`:

> Exit returns the numeric exit code for this doctor state. OK on no
> problems; ProblemFound otherwise. CouldNotRun is reserved for the
> caller's own prelude (bad flag, missing dep) and is set explicitly by
> callers via ExitWith — see package docstring.
>
> This function does NOT print anything. The terminal count line is the
> caller's job so each doctor can compose it with its existing text body
> without losing the surrounding sections.

From `internal/doctor/exitcode/exitcode.go:152-162`:

> FinalLine returns the final plain-language line the doctor's text mode
> MUST print before exiting non-zero. The format is fixed (a tired human
> learns to read it after one bad night) and reads:
>
> <verb>: <N> problem(s) found — <one sentence on what to do first>
>
> where <N> is d.ProblemCount() and the trailing sentence is d.Note (or
> "see lines above" if Note is empty). The line is deterministic so a
> shell caller grepping for the exact phrase (`grep "^doctor:") can
> rely on it. Callers writing the text mode output append this AFTER
> their existing sections; the line is the LAST thing the doctor emits.

From `internal/doctor/exitcode/exitcode.go:171-178`:

> ExitWith is the one-call path: it writes the warnings block (if any),
> writes the terminal count line (only when there ARE problems, so the
> ok path stays quiet), and returns the exit code. The caller passes the
> writer because each doctor already has a stdout/stderr seam it owns;
> the helper does not write to os.Stdout implicitly (tests would race
> on the package-level file). Printers are the right shape because
> doctors speak to humans; structured stdout output lives in the
> doctor's own JSON path, never here.

From `internal/doctor/exitcode/exitcode_test.go:49-51`:

> Warnings print under a `warnings:` heading BEFORE the count line, so
> an operator scanning the bottom of the output sees both without
> scrolling. Warnings NEVER change the exit code.

### Harness version drift is a named row, not a dot

From `internal/doctor/harness_version_drift.go:13-25`:

> HarnessVersionDrift is one row of the harness_version_drift named signal.
> It carries the harness id, the expected (operator-pinned) version, the
> observed (binary --version) version, and the status — the same shape the
> binary-staleness signal uses: never a bare boolean, always a triple the
> operator can read directly. A signal that hides behind a green/red dot is
> useless; this struct is what the operator opens to find out WHICH harness
> drifted and HOW it drifted.
>
> Status vocabulary:
>   - "match"      observed == expected (after normalization)
>   - "drift"      observed != expected, both present (the FAILURE case)
>   - "unpinned"   expected is empty — operator has not blessed a version
>   - "unobserved" expected is set, observed is empty (binary missing / --version failed / unparseable)

From `internal/doctor/harness_version_drift.go:72-74`:

> Sort for stable render — registry.Names() already sorts, but assert
> the contract here so a future change to Names() can't silently reorder
> the operator-visible signal.

From `internal/doctor/harness_version_drift.go:105-108`:

> classifyDrift maps (expected, observed) → status. The cases are small
> enough to live as a table-style if-chain rather than a map; readability wins
> over micro-optimization here. Keep the vocabulary narrow: match, drift,
> unpinned, unobserved.

From `internal/doctor/harness_version_drift.go:138-139`:

> Not on this machine. An unpinned row says nothing at all; a pinned one is
> counted below. Naming either would list lanes a fresh machine never had.

From `internal/doctor/harness_version_drift_test.go:11-15`:

> TestClassifyDriftTable pins the four-way status vocabulary that the named
> signal renders to the operator: match, drift, unpinned, unobserved. Any
> new status must be added here AND to RenderHarnessVersionDrift together —
> a status the renderer cannot handle is a silent "unknown: harness" bullet
> instead of the named row the operator opened the signal to read.

### The unattended execute section fails closed

From `internal/doctor/unattended_execute.go:3-23`:

> Doctor section: unattended execute — one plain line per lane the route plan
> names for work.continue.unattended. The line tells the operator at a glance
> (a) whether a lane is even eligible, (b) what its current capacity reading
> is and how stale, and (c) whether the operator's grant is present. Fail
> closed everywhere: missing route plan, missing lane, missing grant, and
> missing capacity row all render explicit states rather than dropping the
> row silently.
>
> Wiring:
>   - routeevidence.LoadModelCapabilitiesSnapshot for the route plan
>   - autonomyproof.GateRole for the eligible/avoid verdict
>   - a capacity snapshot reader (the production wire calls
>     executeStageCapacityFromSnapshot; this module does not couple to that
>     name so the doctor can run without the execute stage package being
>     initialized)
>   - ~/.compound/registries/standing-grants.json for the grant presence
>
> The check is read-only and writes nothing — the operator runs
> `compound policy import-standing-grants` (not the doctor) to flip grant
> status, and `compound capacity freshness <lane>` (also not the doctor) to
> see the freshness window in isolation.

Checked on 2026-12-15 when this text moved: `compound capacity` is no longer a command, and no code outside this package names `executeStageCapacityFromSnapshot`. The fail-closed and read-only decisions above still hold.

From `internal/doctor/unattended_execute.go:47`:

> eligible | avoid | undeclared

From `internal/doctor/unattended_execute.go:62-67`:

> BuildUnattendedExecuteRows walks the route plan, asks the supplied
> capacity reader for a reading, and returns one row per lane the manifest
> names for work.continue.unattended. A missing manifest, an unreadable
> grant registry, or an unreadable capacity feed all surface as explicit
> values on the row (never as a dropped lane) so the operator sees the
> real reason a tick would refuse.

From `internal/doctor/unattended_execute.go:97-100`:

> Capacity reading — pulled from the supplied reader so the
> doctor's verdict matches what the seam would observe at the
> next tick. A read error does not drop the row; the row
> surfaces fresh=false and a note.

From `internal/doctor/unattended_execute.go:108-110`:

> Recompute age off the snapshot's lastProven directly so
> the doctor surfaces an exact duration (the seam does not
> surface the age, just the freshness boolean).

From `internal/doctor/unattended_execute.go:131-133`:

> HasUnattendedGrant reads the operator's standing-grants registry and
> reports whether the unattended grant is present and not expired. A
> missing registry file is fail-closed (no grant).

From `internal/doctor/unattended_execute.go:168-171`:

> PrintUnattendedExecute renders the doctor section. Empty state prints
> one explicit line so the operator knows the manifest had no eligible
> lane (the alternative — silent absence — would let them think the seam
> was simply unconfigured).

## Consequences

The code carries no comment that points here; this record points at the code. A change to one of these behaviours updates the section it changes. One excuse comment in this slice became issue #67 (dead blank uses that hold unused imports in `internal/doctor/unattended_execute_test.go`).
