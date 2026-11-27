# ADR-0010: Verdict-Bridge Shared Scaffolding
**Status:** Accepted (moved out of code comments 2026-11-24; the decisions date from the R1 extraction, commit 980d26fd)
**Date:** 2026-11-24
**Supersedes:** none
**Related:** `internal/verdictflow/verdictflow.go`, `internal/verdictflow/guard_test.go`, `internal/verdictflow/verdictflow_test.go`, ADR-0008 (comment-free code)

## Context
These decisions lived as comments in `internal/verdictflow`. ADR-0008 moves decision records out of
code. The text under each heading is moved word for word from the comment named above it; only the
headings and this paragraph are new.

## Plumbing only: every terminal effect stays in the domain adapter
From the package doc comment (`verdictflow.go`):

Package verdictflow owns the shared plan->record->render->load->annotate scaffolding that the
panel-verdict review bridges (product observation, source observation, capgraph outbound
distribution) had copy-pasted. It is pure plumbing: it writes review artifacts through
internal/reviewartifact and reads them back, but it NEVER touches a ledger, store, or writeback
surface — every terminal effect stays in the domain adapter's own callback. Each helper is
byte-compatible with the pre-extraction code it replaces; the domain packages keep their exported
names, structs, and semantic cores and delegate only the identical mechanics here.

## Adapters keep their own exported types
From the doc comment on `PlanArtifacts`:

PlanArtifacts is the shared plan/review/review-yaml path triple every verdict bridge records.
Domain adapters copy it into their own exported *PlanPaths struct to keep those types
byte-compatible.

## The helper tests are a byte-compatibility contract
From the file header of `verdictflow_test.go`:

These tests PIN the current byte-compatible behavior of the extracted verdict
helpers (R1, landed 980d26fd). They are documentation of the contract the
three domain bridges depend on, NOT an invitation to "improve" a helper: a
change here that is not a conscious contract change is a regression. Every
case below is written so that a silent behavior drift reddens.

## A permanent one-implementation guard
From the file header of `guard_test.go`:

This is the permanent one-implementation guard for the verdict-bridge seam.

R1 (landed 980d26fd) extracted the shared plan-record / load / annotate-loop /
extras-scan / shell-quoting helpers out of the three panel-verdict bridges
(product, sourceobs, capgraph) into this package. Its acceptance teeth were
PROCEDURAL (a one-time scratch mutation that reddened the domain goldens);
nothing permanent stopped a future edit from silently copying a helper back
into a bridge and re-forking the behavior.

This guard reads the three bridge SOURCES as text (go test runs with cwd =
this package dir, so the "../<pkg>/..." relative paths resolve to the sibling
packages) and asserts BOTH directions of the law:

(a) each bridge still contains the exact delegation call sites it must, and
(b) no bridge re-defines a local copy of an extracted helper (by function
name OR by a distinctive body tell that survives a rename).

Plain substring / regex checks are deliberate: the retired copies lived in
OTHER files in the product/capgraph packages (product.go, review_queue.go,
evaluation_review_queue.go) and are legitimate there, so a go/parser walk of
the whole package would false-positive. Reading only the three named bridge
files, and keying the forbidden check on `func <name>(` DEFINITIONS (never
call sites), is what keeps this precise.

### How the guard catches a copied-back helper
From the doc comment on `forbiddenHelperDef`:

forbiddenHelperDef matches a LOCAL definition of any retired helper: a
package-level `func <name>(` whose name CONTAINS one of the extracted tokens
(case-insensitive). The retired privates were named e.g.
sourceObservationVerdictCompact / ...JoinShell / ...ShellArg, so keying on the
contained token catches a copy-back under any wrapper name. It keys on `func`
definitions only, so a delegation CALL (verdictflow.Compact(, verdictflow.ShellJoin(,
or capgraph's own shellQuote( call site) never trips it.

From the doc comment on `forbiddenBodyTells`:

forbiddenBodyTells are two verbatim lines from the retired helper bodies. They
survive renaming the copied function, catching a copy-back even when the
author invents a fresh name.

## Consequences

Only domain-valid records with a nonempty ID can win the latest-review scan. Ties keep the first
record in path order. With no eligible record the scan returns the zero value and false.

All three verdict bridges use the shared YAML decoder. Source observation reviews include the file
path in parse errors and discard partial records. The outbound distribution loader retains its
historical partially decoded value on a YAML type error.
