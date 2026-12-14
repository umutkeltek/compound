# ADR-0034: The system inventory is observed, carried from the last good read, and shows unknown as unknown

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/projection/inventory.go`, `internal/projection/inventory_view.go`, `internal/projection/inventory_text.go`, `internal/projection/inventory_kinds.go`, `internal/projection/inventory_kinds.yaml`, `internal/projection/inventory_*_test.go`, ADR-0008, ADR-0023

## Context

`compound system inventory` reads one observation file that a collector outside the core binary writes, stores it, and shows it to a person. Its code and tests carried the reasons for its contract, its carry-forward and its handling of unknown facts as comments. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from. When the same comment stood in several files, it appears once with every place listed.

### What the inventory is and where it lives

From `internal/projection/inventory.go:3-13`:

> System inventory: accounts, hosts, guests, services, domains, sites, apps
> and paid plans, as one collector last observed them.
>
> Compound only reads. A collector outside the core binary runs the user's
> own signed-in, read-only listing tools and writes one observation file
> (compound.system_inventory_observation.v0.2; v0.1 still imports). `compound system inventory
> refresh --collector-json FILE` validates it against the contract and the
> kinds, and stores it under COMPOUND_HOME/observed/inventory/ (snapshot.json,
> with the one before kept as previous.json). The same evidence rules as the
> door map apply: observed, never executed; names and numbers, never
> credential values; a stale or missing snapshot is a visible notice.

### Observation and kinds versions

From `internal/projection/inventory.go:29-31`:

> InventoryObservationSchemaVersion names the collector's observation file.
> v0.2 adds typed links (confidence, evidence, observed_at), resource
> observed_at and product references; a v0.1 file still imports.

From `internal/projection/inventory.go:109-110`:

> ObservedAt (v0.2, optional) is when the resource was last really seen,
> for a source that carries older evidence.

From `internal/projection/inventory.go:119-122`:

> InventoryLink relates a resource to another resource (v0.2: a resource in
> the same file or a product:<id> reference; v0.1 also allowed a place).
> Confidence, Evidence and ObservedAt are v0.2; Evidence is a short pointer
> (a repo-relative file, a command name), never a value.

From `internal/projection/inventory.go:334`:

> v0.1 links stay loose (a place, any rel), so an old file still imports.

From `internal/projection/inventory_kinds.go:26-27`:

> InventoryKindsSchemaVersion names the kinds file shape (embedded and overlay).
> v0.2 adds relations and the is_false warning rule; a v0.1 overlay still loads.

From `internal/projection/inventory_v02_test.go:39`:

> A fact without its own time takes the resource's, not the source's.

From `internal/projection/inventory_v02_test.go:129`:

> Its links stored without v0.2 fields: the snapshot bytes keep the v0.1 shape.

### Link confidence and product references

From `internal/projection/inventory.go:48-50`:

> Link confidence: observed (a command or config file shows it now), declared
> (a person or a written record says it), inferred (concluded from a name or a
> match). A link without one is observed.

From `internal/projection/inventory.go:57-58`:

> InventoryProductPrefix starts a product reference: a link to a Compound
> product, or the id of a product resource that carries the product's links.

### Unknown is a first-class answer

From `internal/projection/inventory.go:67`:

> Fact states a collector may report. not_reported is reader-only.

From `internal/projection/inventory.go:151-152`:

> InventoryObservedFact is one fact with how and when it was read. Value is a
> json.Number, string, bool or nil; it is nil whenever State is not "ok".

From `internal/projection/inventory.go:392`:

> Facts the kind does not declare are allowed; the reader shows them as "other".

From `internal/projection/inventory_kinds.go:57-58`:

> Fact groups. Cost and credit facts that a collector does not report are
> shown as "not known", never as zero.

From `internal/projection/inventory_kinds.go:65-66`:

> InventoryGroupOther is the reader-side group for facts a resource
> carries but its kind does not declare. It is never valid in a kinds file.

From `internal/projection/inventory_text.go:215-216`:

> formatInventoryValue renders a known value in plain words. It is only ever
> called with the value of an ok fact.

From `internal/projection/inventory_view.go:3-10`:

> The read side of the system inventory: one projection over the stored
> snapshot (and the one before it, for changes). It reads only files under
> COMPOUND_HOME; it makes no external call and needs no credentials.
>
> Unknown is a first-class answer. Every declared fact of a resource's kind is
> listed; a fact the collector did not report is "not_reported", and a fact
> whose state is not "ok" never carries a value, so a missing number can never
> render as a number.

From `internal/projection/inventory_view.go:405-406`:

> inventoryFactViews lists every declared fact in kind order, then the
> undeclared ("other") facts by name. A non-ok fact never carries a value.

### Refresh enforces the contract

From `internal/projection/inventory.go:221-222`:

> ParseInventoryObservation decodes an observation strictly (unknown fields
> are errors) and validates it against the contract and the served kinds.

From `internal/projection/inventory.go:240-243`:

> ValidateInventoryObservation checks the observation contract: schema,
> timestamps, known source and fact states, unique ids, known kinds, declared
> sources and parents, and the value/state rule (ok needs a value; any other
> state has value null). Problems name resources by masked id only.

From `internal/projection/inventory.go:452-455`:

> RefreshInventory validates one collector observation and stores it as the
> current snapshot, keeping the one before as previous.json. It refuses an
> observation older than the stored snapshot unless opts.AllowOlder. It makes
> no external call: the only input is the file the collector already wrote.

### A link may point outside the file

From `internal/projection/inventory.go:344-346`:

> A target not in this file is allowed: a source that did not answer
> gets its resources back only by carry-forward. Refresh counts such
> links and the graph shows them as not in the inventory.

From `internal/projection/inventory_v02_test.go:94-95`:

> A target outside the file is kept (a failed source's resources come back
> only by carry-forward) and counted in a note, never refused.

### Carry-forward from the last good read

From `internal/projection/inventory.go:112-114`:

> Carried and LastObservedAt are set by refresh, never by a collector: a
> carried resource is shown from the last good read of a source that did
> not answer this time, with its facts unchanged.

From `internal/projection/inventory.go:171-172`:

> DefaultInventoryCarryMaxAge is how long a resource of a source that does not
> answer is carried from its last good read before refresh drops it.

From `internal/projection/inventory.go:527-534`:

> carryInventoryResources keeps the resources of a source that did not answer
> this time. A source whose new row has a state other than ok or skipped gets
> its resources from the stored snapshot carried forward unchanged (facts and
> their observed_at as they were), marked carried, with last_observed_at set
> to the last good read. A resource the new observation already lists (by id)
> is never carried, so a recovered source replaces its carried rows. A skipped
> source (turned off by the user) carries nothing. A carried resource whose
> last good read is older than maxAge is dropped and reported with a reason.

### The snapshot is replaced atomically

From `internal/projection/inventory.go:662-664`:

> writeInventorySnapshot keeps the current snapshot as previous.json and
> replaces it atomically (temp file + rename), as the door map does, so a
> concurrent reader never sees a torn file.

### Ids are masked in text a person reads

From `internal/projection/inventory.go:211-212`:

> MaskInventoryID shows only the last four characters of an id, for any
> output a person reads.

### A missing snapshot is a notice, not an error

From `internal/projection/inventory_view.go:187-189`:

> BuildInventory projects the stored snapshot. It fails only on an invalid
> embedded kinds file or an unknown --kind; a missing or unreadable snapshot
> is a "missing" state with a notice, never an error.

### Attention rows, thresholds and changes

From `internal/projection/inventory_view.go:109`:

> 0 snapshot, 1 failed source, 2 sign-in source, 3 warning, 4 failed or sign-in fact

From `internal/projection/inventory_view.go:124-125`:

> InventoryLinkChange is one link (resource, relation, target) that appeared
> or disappeared since the previous import. A parent counts as a runs_on link.

From `internal/projection/inventory_view.go:330-332`:

> A fact that failed or needs sign-in is something to fix. A fact
> that needs the owner, costs money, is not supported or was not
> reported is a standing unknown and is not an attention row.

From `internal/projection/inventory_view.go:447-449`:

> inventoryPastThreshold returns how far (relative) an ok numeric value is
> past its kind's threshold, or 0 when it is not past it. Under the boolean
> rule is_false, a value of no is 1 past (and yes, or not a bool, is 0).

From `internal/projection/inventory_view.go:496-499`:

> diffInventory reports added and removed resources and, for resources in
> both, facts whose state or value changed (observed_at alone is not a change).
> A carried resource is never added or removed; a removed resource that refresh
> dropped carries the drop reason.

From `internal/projection/inventory_view.go:557-559`:

> diffInventoryLinks compares the (resource, relation, target) links of two
> snapshots; a parent counts as a runs_on link and the same link twice counts
> once. A carried resource keeps its links, so carrying changes none.

### Kinds are data, with an overlay that never breaks the read

From `internal/projection/inventory_kinds.go:3-10`:

> System inventory kinds: the data that says which resource kinds exist
> (account, host, guest, ...) and which facts are worth knowing about each.
>
> Kinds are data, not code. The embedded file is the public default; a user
> may add kinds or facts, or change a warning threshold, in the optional
> overlay COMPOUND_HOME/config/inventory-kinds.yaml, merged by id. A broken
> overlay never breaks the read: the embedded kinds are served and the error
> is reported as OverlayError.

From `internal/projection/inventory_kinds.go:197-200`:

> LoadInventoryKinds returns the embedded kinds merged with the overlay under
> homePath (when homePath is non-empty and the overlay exists). It fails only
> when the embedded file itself is invalid; any overlay problem is reported in
> OverlayError while the embedded kinds are served.

From `internal/projection/inventory_kinds.go:262-263`:

> ParseInventoryKinds decodes a kinds file strictly: unknown fields and a
> wrong schema_version are errors. An overlay may omit schema_version.

From `internal/projection/inventory_kinds.go:317-319`:

> MergeInventoryRelations merges overlay relations into base by id: a known
> relation takes the overlay's non-empty fields, a new one is appended. The
> result is not validated here.

From `internal/projection/inventory_kinds.go:400-403`:

> MergeInventoryKinds merges overlay kinds into base by id. A known kind takes
> the overlay's non-empty title and question; its facts merge by name, field
> by field (an overlay fact may change only warn_at). A new kind or fact is
> appended. The result is not validated here.

### The inventory text view

From `internal/projection/inventory_text.go:13-14`:

> inventoryTextGroupMax is the largest kind-and-provider group listed one
> line per resource when no --kind filter is given.

From `internal/projection/inventory_text.go:20-27`:

> FormatInventoryText renders the projection for a person, in plain words:
> the snapshot age line, what needs attention (every row, never collapsed),
> the sources, one line per kind, the changes since the previous import, then
> resources grouped by kind and provider with the facts that are known. Ids
> are masked to their last four characters. A fact that is not known never
> shows a value. Without --kind, a group of more than six resources is one
> summary line that says how to list it, which keeps a real snapshot near 40
> lines.

From `internal/projection/inventory_text.go:142-143`:

> Without --kind, a group of more than six resources is one line:
> how many, how many warn, how many are carried, and how to list them.

From `internal/projection/inventory_text.go:262-263`:

> inventoryClean makes collector text safe for one line: control characters
> become spaces and the text is cut at max runes.

From `internal/projection/inventory_text.go:60`, a trailing comment on `if a.Kind != "snapshot"`, the test that leaves the snapshot row out of the attention list in the text view:

> the notice line already says it

### How the inventory tests are built

From `internal/projection/inventory_carry_test.go:3-5`:

> Falsifiers for carrying a source's resources from its last good read when
> the source does not answer: one listing tool timing out must not make its
> resources look removed.

From `internal/projection/inventory_carry_test.go:13-14`:

> inventorySourceDown sets a source's state and drops its resources, the way a
> collector reports a source whose listing tool did not answer.

From `internal/projection/inventory_carry_test.go:183-184`:

> A partly recovered source: the resource it lists again is fresh, the
> others stay carried, and no id appears twice.

From `internal/projection/inventory_falsifier_test.go:3-8`:

> Falsifier tests for the system inventory reader. Each one fails if the
> feature it names is removed: unknown never renders as a number, unreported
> money facts say "not known", staleness is visible, thresholds come from the
> kinds data, refresh enforces the contract, changes are reported, the
> overlay extends the kinds, a broken overlay still serves, and text shows
> only masked ids. All data is synthetic.

From `internal/projection/inventory_falsifier_test.go:20-21`:

> storeInventoryUnchecked writes a snapshot without refresh validation, the
> way a hand-edited or older-version file could reach the reader.

From `internal/projection/inventory_falsifier_test.go:46-47`:

> The contract says a non-ok fact has value null, and refresh enforces
> it; the reader must still never show a number that slipped through.

From `internal/projection/inventory_falsifier_test.go:59`:

> previous.json carries the same smuggled values, so changes are covered too.

From `internal/projection/inventory_falsifier_test.go:179-180`:

> Raising the threshold in the overlay removes the warning; adding one
> to a fact that had none creates a warning.

From `internal/projection/inventory_falsifier_test.go:216`:

> keep the plan's reset time equal, so only observed_at moves there

From `internal/projection/inventory_falsifier_test.go:327`:

> Two imports, so the changes line and diff paths are exercised too.

From `internal/projection/inventory_falsifier_test.go:360-361`:

> 20 guests in one kind-and-provider group: the 2 in the fixture plus 18.
> Five more warn (memory 99 > 95), twelve have a failed fact.

From `internal/projection/inventory_falsifier_test.go:438-440`:

> already in the fixture: account cost_month_to_date costs_money,
> credit_left needs_owner; guest disk_pct not_supported; domain plan
> needs_sign_in; host cost_month not reported.

From `internal/projection/inventory_kinds_test.go:234`:

> The embedded seed is not mutated by a merge.

From `internal/projection/inventory_test.go:13-14`:

> inventoryLongID is a deliberately long fake id: output a person reads may
> show only its last four characters.

From `internal/projection/inventory_test.go:17-18`:

> inventoryFixture is a synthetic observation. {{T}} is replaced with the
> observation time so tests never compare the wall clock with fixed dates.

From `internal/projection/inventory_v02_test.go:3-6`:

> Falsifiers for the v0.2 observation contract: typed links with confidence,
> evidence and observed_at, resource observed_at, strict refusal of a link the
> kinds do not know, the boolean warning rule, and links that survive refresh,
> carry-forward and the diff. A v0.1 file still imports.

## Consequences

The code carries no comment that points here; this record points at the code. A change to the observation contract, carry-forward, the kinds file or the text view updates the section it changes. No excuse comments were found in this part of the slice.
