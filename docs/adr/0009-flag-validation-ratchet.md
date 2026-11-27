# ADR-0009: Flag-Validation Ratchet
**Status:** Accepted (moved out of code comments 2026-11-24; the decisions date from the flagaudit landing)
**Date:** 2026-11-24
**Supersedes:** none
**Related:** `internal/flagaudit/ratchet.go`, `cmd/compound/flag_validation_ratchet_test.go`, ADR-0008 (comment-free code)

## Context
These decisions lived as doc comments in `internal/flagaudit/ratchet.go`. ADR-0008 moves decision
records out of code. The text under each heading is moved word for word from the comment named
above it; only the headings and this paragraph are new.

## What the census measures, and why it is behavioral
From the package doc comment:

Package flagaudit runs the flag-validation ratchet for the compound CLI.

The defect class under census: a first-party command path that silently
accepts an unknown flag instead of refusing it. `compound work list --json`
printed the fixed-width table while swallowing the flag — and any other
typo'd flag — then exited 0, so an operator asking for machine output got
the wrong shape with success semantics and no complaint (fixed by
internal/work.ValidateWorkListFlags). The generalization is behavioral, not
per-command: enumerate every command path the CLI runtime registry exposes
(cmd/compound/command_registry.go is the enumeration seam), run each one in
a hermetic subprocess with one obviously-unknown flag appended, and record
whether the path still completes successfully.

A path silently accepts the flag when BOTH loud signals are absent: it
exits 0 (success semantics for scripts and operators) AND its combined
output never mentions the probe flag. Either signal alone counts as
refusing: a non-zero exit refuses the invocation (this codebase's
convention is exit 2 for usage errors, exit 1 for runtime errors), and a
path that names the unknown flag while still exiting 0 has a wrong-exit
defect but did not swallow the flag silently. The paths that silently
accept form the census, and EnforceCeiling pins that census as a ratchet
ceiling: it may only shrink.

## The probe flag cannot look like a real flag or like help
From the doc comment on `DefaultProbeFlag`:

DefaultProbeFlag is the unknown flag every census run appends to each
probed argv. Deliberately namespaced so it cannot collide with a real flag,
and deliberately not --help-shaped so hasUsageFlag-style helpers cannot
short-circuit it into a help path that never reaches the handler.

## Probes travel the real dispatch path
From the doc comment on the child-contract constants (`ChildTestPattern`, `ChildEnvActivate`, `ChildEnvArgs`):

Child contract: the cmd/compound child test (flag_validation_ratchet_
test.go) is selected by ChildTestPattern when the parent census run re-execs
the test binary; it decodes ChildEnvArgs (base64 JSON argv) and calls
main(), so a probe travels the REAL dispatch path — global-arg preparation,
registry lookup, handler Run — exactly as an operator's shell would.

## Probes are hermetic, and a hung probe fails the run
From the doc comment on `RunCensus`:

RunCensus probes every given command path in a hermetic subprocess and
returns the sorted census: names of paths that silently accept the unknown
flag. Hermeticity: each probe gets a freshly initialized COMPOUND_HOME, an
empty HOME, an empty PATH, a private cwd, and a strict environment
allowlist, so census membership depends only on the code under test — never
on the operator's machine (no real home, no harness configs, no network
credentials, no spawnable binaries). A probe that neither refuses nor
settles (timeout) fails the run: an incomplete census cannot back a
ceiling.

## The ceiling fails in both directions
From the doc comment on `EnforceCeiling`:

EnforceCeiling is the ratchet. It fails when the census grew — a new
unvalidated command path silently accepts an unknown flag — and when it
shrank — a path gained flag validation, so the ceiling must be lowered to
lock the improvement in. Growth without a pinned entry is how an
unvalidated command lands silently; a stale pin above the census is how a
regression lands silently. Both are test failures.

## The pinned list, and the fix pattern that empties it
From the doc comment on `PinnedSilentAcceptors`:

PinnedSilentAcceptors is the ratchet ceiling: the census of first-party
compound command paths that silently accept an unknown flag instead of
refusing it, measured at the landing of the work-list flag-validation fix
(commit "fix(work-list): validate flags, honour --json, name valid set").
The ratchet fails when the live census grows past this list. Shrinking it
is the intended direction of travel: fix a path's flag validation (the
internal/work/list_flags.go pattern — canonical flag table shared by usage
string, validator, and handler), then remove the entry here. Entries carry
the reason they are still on the wrong side of the ratchet.

## Consequences
- The ceiling is empty. The version aliases, decisions list, doctor, home reports, MCP transport and route evidence report reject unknown flags with exit status 2.
- A new pin needs an issue, not a justification comment. The `EnforceCeiling` error text says so.
