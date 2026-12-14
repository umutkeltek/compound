# ADR-0023: The door map is observed, cached and size-capped

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/tooltopology/doormap.go`, `internal/tooltopology/doormap_budget.go`, `internal/tooltopology/doormap_serve.go`, `internal/tooltopology/doormap_sources.go`, `internal/tooltopology/doormap_cli.go`, ADR-0008

## Context

The door map tells a harness, at session start, which doors, tools and MCP servers this machine offers. Its code carried the reasons for its choices as comments. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from.

### What the door map is and is not

From `internal/tooltopology/doormap.go:3-15`:

> Door map: one cached, evidence-class snapshot of "what doors, tools and MCP
> servers does this machine offer a harness, and what changed lately".
>
> The snapshot is OBSERVED, never executed: it reads files that other owners
> already publish (a door-doctor JSON report, harness MCP configs, harness
> binaries on PATH, the launch owner's lane projection) and never starts a
> door, an MCP server or a harness. It carries names and short recipes, never
> credential values: MCP configs are read for server NAMES only.
>
> The snapshot lives at COMPOUND_HOME/observed/door-map/ and is served to a
> harness at session start as a size-capped block. A stale or missing snapshot
> is served as a visible notice, never as silence and never as confident
> door status.

### How long door status is served

From `internal/tooltopology/doormap.go:37-39`:

> DefaultDoorMapTTL is how long door status stays trustworthy enough to
> serve. Doors flip on login expiry and device unplugging, so a day is the
> outer bound; beyond it the block stops asserting statuses.

### The size cap of the served block

From `internal/tooltopology/doormap.go:41-43`:

> MaxServedBytes is the hard cap on the block injected at session start.
> It leaves room for every door recipe of a ~15-door machine uncut: a
> recipe cut by "…" is a door the harness must rediscover by hand.

From `internal/tooltopology/doormap_cli.go:157`:

> FormatDoorMap is the full drilldown: every door with its recipe, nothing truncated.

### Recent changes outlive one refresh

From `internal/tooltopology/doormap.go:118-119`:

> RecentChanges rolls ChangedSinceLast forward for 72h so a refresh that
> observes nothing new does not erase the fact that something changed.

### A bad door report is an error, not an empty machine

From `internal/tooltopology/doormap.go:125-128`:

> ParseDoorDoctor adapts a door-doctor JSON report (an array of
> {door,status,detail,use}) into Doors. Unknown statuses become "unknown"
> rather than being guessed. An empty or malformed report is an error: a
> snapshot must not claim "no doors" when the source simply failed.

### Report text is cleaned before it is served

From `internal/tooltopology/doormap.go:223-224`:

> cleanField removes control characters, collapses whitespace, and caps bytes
> on a rune boundary so a hostile or noisy report cannot reshape the block.

### The snapshot is replaced atomically

From `internal/tooltopology/doormap.go:434-436`:

> WriteDoorMap rotates the current snapshot to previous.json and replaces it
> atomically (temp file + rename), so a concurrent session-start never reads a
> torn file.

### A refresh without a door report keeps the old observation time

From `internal/tooltopology/doormap.go:477-478`:

> DoorsJSON is a door-doctor report; nil carries the previous doors forward
> with their ORIGINAL observation time (so staleness keeps counting).

From `internal/tooltopology/doormap_serve.go:48-49`:

> observedAge is how old the DOOR statuses are, falling back to the
> snapshot time when the doors section carries none.

### A missing lane projection is a gap

From `internal/tooltopology/doormap.go:486-487`:

> ModelsObserved is false when no lane projection was available, so the
> snapshot records a gap instead of an empty fleet.

### What a session start serves when the snapshot is missing, corrupt or stale

From `internal/tooltopology/doormap_serve.go:13-18`:

> ServeDoorMap returns the block a harness receives at session start. It never
> fails and never blocks on anything but one bounded file read. A missing
> snapshot serves nothing: a fresh install has no door report to build one from,
> so a request for one would be the first, unusable thing the agent reads. A
> corrupt or stale snapshot becomes a short visible notice, because a stale
> table would assert statuses nobody re-checked.

### How the served block shares its bytes

From `internal/tooltopology/doormap_serve.go:78-84`:

> Section byte budgets. They stay under MaxServedBytes; RenderDoorMap hands the
> rest to doors and models, and the final fitBlock cap is the backstop that
> makes the limit unconditional. Harness versions are not served: they are
> for `compound doors show`, not for acting on the machine.
> WiringHint is the one line that points a harness at how every harness is
> wired, so it asks instead of rediscovering it. It rides inside the block,
> so MaxServedBytes still caps the whole block.

From `internal/tooltopology/doormap_serve.go:97-101`:

> RenderDoorMap renders the served block for a FRESH snapshot within MaxServedBytes.
> Pass one uses the base section budgets; whatever the cap has left over is then
> handed to the sections that lose the most information to truncation (door
> recipes and the launcher model list). If the enlarged render does not fit,
> the base render is served.

From `internal/tooltopology/doormap_serve.go:113-117`:

> A non-PASS line is cut at badLineBytes first. Bytes the cap still leaves
> unused go to the cut ones, so a door's cause is not cut while room remains.
> A line that becomes whole frees the rest of its share, so the share is
> handed out again until no cut line can grow. A cut that lands after a
> space can shift a line by a byte or two, so an overshoot halves the step.

From `internal/tooltopology/doormap_serve.go:275-276`:

> renderDoorLines sizes PASS recipes as if every non-PASS line were capped at
> badLineBytes; badExtra lets non-PASS lines grow past that cap afterwards.

From `internal/tooltopology/doormap_serve.go:300-301`:

> Every recipe whole when they all fit: an equal share would cut the long
> ones while short ones leave bytes unused.

From `internal/tooltopology/doormap_serve.go:436`:

> Per-harness share keeps a 23-server bridge from crowding out the rest.

### Seat lists are summarised, not served one by one

From `internal/tooltopology/doormap_serve.go:401-403`:

> A seat set ("family@home") is not served on its own: the block names the
> seats whose list differs from their family's, and `compound harness check`
> says how. Serving every seat would crowd out the families.

### Shortening the door map to a smaller budget

From `internal/tooltopology/doormap_budget.go:35-36`:

> Floor is the bytes a shortened map needs to keep its header, every failing
> and human-only door at its base cap, and the line that names the rest.

From `internal/tooltopology/doormap_budget.go:53-55`:

> Least is the bytes of the smallest map Within serves with any content: the
> header, one line counting the failing and human-only doors, and the line
> that names the command printing the rest.

From `internal/tooltopology/doormap_budget.go:76-81`:

> Within renders the map in at most budget bytes. The full block is served
> when it fits. Otherwise failing and human-only doors keep their lines first,
> as wide as the budget allows; passing doors shrink to short recipes or their
> names; the MCP, model and change lines give way to one line naming the
> command that prints them. complete is false only when some failing or
> human-only door had to be counted instead of shown.

From `internal/tooltopology/doormap_budget.go:109-110`:

> shortBadCaps are the widths tried for failing and human-only lines, widest
> first; the first width at which every such line fits is served.

From `internal/tooltopology/doormap_budget.go:174-175`:

> passNamesReserve keeps room for the line of passing door names, so failing
> lines widen only into bytes the names do not need.

From `internal/tooltopology/doormap_budget.go:198-200`:

> shortPassLines fits passing doors into room bytes: whole recipes when they
> all fit, recipes cut to an equal share when that share is useful, else one
> line of names.

### MCP files are read for server names only

From `internal/tooltopology/doormap_sources.go:15-18`:

> MCP source kinds. A kind names a config SHAPE, not a product; the harness
> registry owns the shapes and the one reader of them. It extracts server
> names only and never touches env, args, headers or URLs, so no credential
> can reach the snapshot.

From `internal/tooltopology/doormap_sources.go:20`:

> top-level "mcpServers" object

From `internal/tooltopology/doormap_sources.go:21`:

> "mcp" object: mcp.<name> and mcp.servers.<name>

From `internal/tooltopology/doormap_sources.go:22`:

> [mcp_servers.<name>] tables; enabled = false is off

From `internal/tooltopology/doormap_sources.go:23`:

> mcp_servers.<name> map; enabled: false is off

From `internal/tooltopology/doormap_sources.go:31-32`:

> Display is the home-relative label shown to readers ("~/..."), so the
> snapshot says where to look without embedding the absolute home path.

### Which MCP files are read

From `internal/tooltopology/doormap_sources.go:40-42`:

> DefaultMCPSources lists the MCP files the harness registry's wiring facts
> name for every active harness, each signed-in Claude seat's own list, and
> the bridge config. Absent files are skipped by ScanMCP.

From `internal/tooltopology/doormap_sources.go:75-76`:

> ScanMCP reads server names from each source. A missing file is quiet (the
> harness may not be installed); an unreadable or unparseable one is a gap.

From `internal/tooltopology/doormap_sources.go:102-103`:

> readMCPNames delegates to the harness registry's reader, so the door map and
> `compound harness check` can never disagree about what a file declares.

From `internal/tooltopology/doormap_test.go:95-97`:

> OpenCode 2.x reads mcp.<name> and mcp.servers.<name> from one file; the old
> reader reported a server literally named "servers" and missed the real ones.
> Codex and Hermes servers turned off are not servers the harness runs.

### Harness versions are inferred without running the harness

From `internal/tooltopology/doormap_sources.go:126-128`:

> vendorVersionDirs are conventional version-pin directories, relative to a
> user home, used when the executable on PATH is a wrapper rather than a
> versioned install.

From `internal/tooltopology/doormap_sources.go:133-136`:

> ResolveVersions infers each harness version WITHOUT executing the binary:
> a version in the resolved install path, a nearby package.json, a vendor
> version-pin directory, else an "unversioned@<mtime>:<size>" fingerprint that
> still changes when the binary is replaced.

## Consequences

The code carries no comment that points here; this record points at the code. A change to one of these behaviours updates the section it changes. No excuse comments were found in this slice, so no issues were filed with this record.
