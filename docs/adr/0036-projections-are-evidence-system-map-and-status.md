# ADR-0036: Projections are evidence; the system map and system status read their sources live

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/projection/projection.go`, `internal/projection/context.go`, `internal/projection/dashboard.go`, `internal/projection/repair.go`, `internal/projection/system_map.go`, `internal/projection/system_status.go`, `internal/projection/system_map_test.go`, `internal/projection/system_status_test.go`, `internal/projection/system_status_parity_test.go`, ADR-0008

## Context

Package `internal/projection` builds generated views: freshness checks, dashboards, the system map and the system status report. Its code carried the reasons why a view is evidence and not authority, and how the map and status read their sources, as comments. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from. When the same comment stood in several files, it appears once with every place listed.

### A projection is evidence, never authority

From `internal/projection/context.go:16-17`:

> ContextRecord is a persisted orientation snapshot for generated-view
> freshness. It is context evidence only; it never proves source truth.

From `internal/projection/dashboard.go:21-22`:

> DashboardReadModel is the generic shape of a bounded operator/control
> dashboard. Cards are projection evidence only; they are not authority.

From `internal/projection/projection.go:1-2`:

> Package projection checks GeneratedViewObservation / ProjectionFreshness.
> A generated view can prove freshness or drift; it cannot promote truth.

From `internal/projection/projection.go:64-66`:

> NeedsWriteback reports whether the projection observation should enter the
> owner writeback gate. Fresh projections are proof; stale/drifted projections
> are evidence that an owner surface may need regeneration or review.

From `internal/projection/projection.go:71-73`:

> WritebackGate converts a stale/drifted projection observation into the
> generic owner writeback contract. It only describes the proposed writeback;
> policy and receipts stay with the spine caller.

From `internal/projection/repair.go:14-16`:

> RegenerationPlan is a reviewable generated-view repair artifact. It records
> the evidence needed to regenerate or review an owner view, but never writes
> that owner view.

### The system map probes host reachability once per bundle

From `internal/projection/system_map.go:42-47`:

> Target binds a node to the live source that hydrates it. For the
> "host-reachability" projection it is "<bundlePath>[#<probeID>]": the bundle
> path resolves against COMPOUND_HOME (or an absolute / ~-prefixed path), and
> an optional "#probeID" fragment selects one probe (per-host node); with no
> fragment the whole bundle is aggregated (e.g. "6/7 reachable"). It stays
> product-generic: any future projection may reuse it to point at its source.

From `internal/projection/system_map.go:209-211`:

> hostReachability memoizes live probe reads per bundle for one BuildSystemMap
> call: a bundle referenced by many host nodes (per-host probes + an aggregate)
> is loaded and probed exactly once, so a down host is dialed once, not per node.

From `internal/projection/system_map.go:222-224`:

> results loads + probes a bundle once, memoizing by resolved path. ok is false
> when the bundle could not be loaded (missing/invalid) so callers degrade to an
> honest "unverified" status instead of claiming reachability they never proved.

From `internal/projection/system_map.go:239-243`:

> hydrateHostReachability turns a live probe read into a topology node's status
> + volume. A passing probe is "live"; anything else (unreachable, missing
> bundle, unknown probe) is "divergent" — the observed-truth signal that a host
> the map expects to be up is not answering. Status is a free string here; the
> console maps "live" -> green and everything else -> not-live.

From `internal/projection/system_map.go:274`:

> Aggregate node: the whole bundle. Live only when every host answers.

From `internal/projection/system_map.go:297-301`:

> parseHostTarget splits a host-reachability target "<bundlePath>[#probeID]" and
> resolves the bundle path: ~/ expands to the home dir, absolute paths pass
> through, and a relative path resolves against COMPOUND_HOME. Probe/bundle
> paths carry no host data into the public repo — the bundle itself is private
> runtime state under COMPOUND_HOME.

### The system status projection folds named authorities read-only

From `internal/projection/system_status.go:1-40`:

> system_status.go — the system-status projection (W5 J4).
>
> A rebuildable, READ-ONLY fold of the existing owned authorities into ONE
> status report so the legacy `os status` reader (an absorbed operating
> system's exec-lane/os.ts) can become a passthrough over
> `compound://projections/system-status` (W5 J8) and
> the console home-briefing can consume the SAME projection (W5 G2 — one
> projection, not two).
>
> It is a projection, never truth: rebuilt from scratch on every call (nothing
> is written to the ledger or to projections/ — a status report is inherently
> ephemeral, matching the system_map / system_stats / source_connections
> read-on-call idiom in this package). Every folded section carries its own
> `source_ref` (compound://...) so a consumer can drill down to the owning
> authority. No new state is created; each section reads only an existing owned
> authority.
>
> Scope (W5 J4 objective — the five NAMED authorities):
>   - workbench       → internal/work read model (open/needs-review/needs-claim counts)
>   - job_roster      → internal/authority job-roster authority (cron roster + errors)
>   - route_evidence  → internal/routeevidence execution-route-evidence authority
>   - product_authority → internal/product feedback authority (products/signals/reviews)
>   - capability_authority → capability-graph registry node/edge counts
>
> os.ts's snapshot carries more keys than these five; the field-parity fixture
> in system_status_parity_test.go enumerates every os.ts key and records, for
> each, whether it is folded here, excluded (legacy/gbrain — retires), or
> deferred (a real compound authority outside J4's named scope, to be folded
> before J8 can fully gut os.ts). A documented disposition is honest; a silent
> drop is not.
>
> Layering note: internal/projection is a LOW layer (internal/contract imports
> it), so it cannot import the high-layer authority packages that would cycle
> back through contract. capability and product are folded by reading their
> registry/ledger files directly (the system_map.go idiom): importing capgraph
> cycles via capgraph→sourceobs→projection, and importing product cycles via
> projection→product→panel→distiller (distiller's test imports contract, which
> imports projection). work / authority / routeevidence are cycle-safe and are
> folded through their own load functions so those sections never re-implement
> (and cannot drift from) the authority's own computation.

From `internal/projection/system_status.go:59-60`:

> SystemStatusProjectionRef is the stable ref for this generated view — the
> target named by the os_status_cli absorption row (W5 J8).

From `internal/projection/system_status.go:63-65`:

> workbenchSourceRef is the drilldown ref for the folded workbench read model.
> The workbench is a read model over WorkEnvelope (no `compound://` authority
> const exists for it); the CLI surface `compound workbench` is its drilldown.

From `internal/projection/system_status.go:82-84`:

> SystemStatusProjection is the full derived surface — a union of the folded
> authority sections plus a fold-scoped verdict. It is returned on-read and
> never persisted.

From `internal/projection/system_status.go:89-92`:

> Verdict is scoped to the FOLDED authorities only ("attention" if any folded
> authority signals operator work, else "ok"). It is NOT the full os doctor
> verdict — os.ts's verdict also folds daemon/switchback/gbrain health probes
> this projection deliberately does not run (see the parity fixture).

From `internal/projection/system_status.go:98-100`:

> SystemStatusSections holds one folded section per named authority. The JSON
> keys deliberately match os.ts's snapshot keys so J8's passthrough and the
> console G2 seam map field-for-field.

From `internal/projection/system_status.go:109-111`:

> sectionStatus values are the per-section health envelope, mirroring os.ts's
> per-probe status: "ok" (authority read), "missing" (authority not yet
> installed in this home), "unavailable" (authority present but unreadable).

From `internal/projection/system_status.go:151-155`:

> SystemStatusProduct folds the product-feedback ledger files directly (see the
> layering note): product_count + signal_count from the signals ledger, and the
> recorded review rows. The richer per-product doctor counts (hypotheses,
> pending/ready reviews) live behind product.Authority, which this low layer
> cannot import; a consumer drills into source_ref for those.

From `internal/projection/system_status.go:173-177`:

> BuildSystemStatus folds the five named authorities into one status report.
> Each section degrades independently: a missing/unreadable authority yields a
> non-"ok" section status, never a failed projection — so the CLI stays robust
> the way os.ts's independent probes are. The returned error is reserved for a
> caller-level failure (an empty home path that no authority can resolve).

From `internal/projection/system_status.go:213-215`:

> foldWorkbench reads the work read model. work.Open only fails on an empty home
> path; store.Workbench is a pure read model ("does not dispatch, claim, close,
> or repair work").

From `internal/projection/system_status.go:237-239`:

> foldJobRoster reads the imported job-roster authority. A not-yet-imported
> roster (file absent) is "missing", not an error — the roster is imported by
> `compound authority import-job-roster` and may not exist in a fresh home.

From `internal/projection/system_status.go:259-261`:

> foldRouteEvidence reads the execution-route-evidence authority, which already
> returns its own status/installed envelope (a missing ledger is a valid
> "missing" report, not an error).

From `internal/projection/system_status.go:280-283`:

> foldProduct reads the product-feedback ledger files directly (this low layer
> cannot import internal/product — see the layering note). An absent signals
> ledger means the product loop has produced nothing in this home yet →
> "missing", consistent with the other file-backed sections.

From `internal/projection/system_status.go:297-299`:

> distinctProductIDs counts the distinct non-empty product_id values in a
> product-signals JSONL ledger. A malformed line is skipped (never fatal) — the
> projection stays robust the way os.ts's independent probes are.

From `internal/projection/system_status.go:323-326`:

> foldCapability counts the capability-graph registry JSONL directly (the
> system_map.go idiom) — importing capgraph here would be an import cycle. The
> nodes file's existence is the "installed" signal (an empty count with the file
> present is still installed).

From `internal/projection/system_status.go:68-71`:

> capabilityGraphSourceRef duplicates capgraph.CapabilityGraphAuthorityRef on
> purpose — this package must not import capgraph (cycle:
> capgraph→sourceobs→projection). capgraph.CapabilityGraphAuthorityRef is the
> source of truth for the value.

From `internal/projection/system_status.go:74-78`:

> productFeedbackSourceRef duplicates product.AuthorityRef on purpose — this
> package must not import product (cycle: projection→product→panel→distiller,
> and distiller's test imports contract→projection). product.AuthorityRef is
> the source of truth for the value; the product section folds the
> product-feedback ledger files directly (see foldProduct).

From `internal/projection/system_status.go:340-342`:

> systemStatusVerdict is "attention" if any folded authority signals operator
> work (an active cron error, or work needing a claim/review), else "ok".
> Scoped to the folded authorities only — see the Verdict field doc.

### How the projection tests are built

From `internal/projection/system_map_test.go:79-83`:

> TestBuildSystemMapHostReachabilityLiveVsDown is the depth test: a
> host-reachability node whose probe hits an open listener must render "live",
> while an identically-shaped node whose probe hits a closed port must render
> "divergent". If the projection stopped actually probing (e.g. echoed the
> fixture status), both would collapse to the same value and this fails.

From `internal/projection/system_map_test.go:85-86`:

> One listener stays open (reachable); the other is opened only to reserve a
> port, then closed so the port is guaranteed refused (unreachable).

From `internal/projection/system_map_test.go:165-168`:

> TestBuildSystemMapHostReachabilityDegrades proves the projection fails safe:
> a missing bundle, an unknown probe id, and an empty target each degrade to a
> non-live status with an explanatory volume — never a panic, never a false
> "live".

From `internal/projection/system_map_test.go:179-180`:

> A bundle with no matching probe id so "unknown-probe" resolves the bundle
> but not the probe.

From `internal/projection/system_status_parity_test.go:9-11`:

> osStatusKeyDisposition records, for one top-level key of os.ts's self-computed
> snapshot, whether the system-status projection folds it, excludes it, or defers
> it — with a one-line reason.

From `internal/projection/system_status_parity_test.go:19-20`:

> folded: the key is present in the system-status projection (a section or a
> top-level field).

From `internal/projection/system_status_parity_test.go:22-23`:

> excludedLegacy: no compound authority backs the key, or it retires with
> gbrain / the os doctor probes — a documented, intentional drop.

From `internal/projection/system_status_parity_test.go:25-28`:

> deferredCompoundAuthority: a REAL compound authority os.ts folds, but outside
> W5 J4's named five-authority scope (and, for capgraph-hosted ones, blocked by
> the projection→capgraph import cycle). J8 must fold these before os.ts's
> snapshot can fully retire — this is the checklist.

From `internal/projection/system_status_parity_test.go:32-38`:

> osStatusSnapshotKeys is the FIELD-PARITY FIXTURE (W5 J4 falsifier): every
> top-level key os.ts writes to the legacy operator OS's dashboard/os-status-latest.json, as
> live-probed 2026-07-11. Enumerated by reading both the os.ts snapshot assembly
> (probe* functions writing onto a shared record, write site os.ts:4351) and the
> on-disk dashboard file (22 keys, confirmed consistent). If os.ts grows a key,
> re-run the recon and add it here with a disposition — the test guards the
> count, so an unaccounted key is caught.

From `internal/projection/system_status_parity_test.go:69-72`:

> TestSystemStatusOSFieldParity is the J4 falsifier: it proves every os.ts
> snapshot field is accounted for — present in the projection (folded) or
> documented as excluded/deferred with a reason. A folded key missing from the
> projection reds; a new projection section not documented in the fixture reds.

From `internal/projection/system_status_parity_test.go:132-133`:

> 4. reverse parity: every projection section must be a documented folded key —
>    a new section without a fixture entry is undocumented drift.

From `internal/projection/system_status_test.go:16-19`:

> TestBuildSystemStatusEmptyHomeGracefulAndOK proves the projection degrades per
> section rather than failing: a fresh home with no imported authorities still
> builds, with each not-yet-installed authority reported "missing" (never an
> error) and every section carrying its canonical source ref.

From `internal/projection/system_status_test.go:53-57`:

> TestBuildSystemStatusFoldsAuthoritiesFaithfully is the depth falsifier: it
> seeds real data into each of the five named authorities, then asserts the
> folded section EQUALS the authority's own direct computation (no drift) AND
> carries the canonical source ref. A field mis-map (e.g. open<-total) or a
> dropped source ref reds this test.

## Consequences

The code carries no comment that points here; this record points at the code. A change to one of these views updates the section it changes. Two comments defended copies of authority refs that nothing checks; they were deleted and filed as issue #73 (https://github.com/umutkeltek/compound-private/issues/73).
