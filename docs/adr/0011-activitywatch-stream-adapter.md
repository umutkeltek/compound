# ADR-0011: ActivityWatch Stream Adapter
**Status:** Accepted (moved out of code comments 2026-11-24)
**Date:** 2026-11-24
**Supersedes:** none
**Related:** `internal/adapter/awstream/aw.go`, `internal/adapter/awstream/normalize.go`, `internal/activity/tier1/tier1.go`, ADR-0008 (comment-free code)

## Context
These decisions lived as comments in `internal/adapter/awstream`. ADR-0008 moves decision records out
of code. The text under each heading is moved word for word from the comment named above it; only the
headings, these paragraphs and the notes marked **Note** are new.

## Read-only, and host provenance travels beside each event
From the package doc comment (`aw.go`):

Package awstream reads ActivityWatch events from one or more AW servers (the legacy
Python aw-server and the Rust aw-server-rust) and joins them across hostnames into a
single normalized Tier-0 stream for compound's `internal/activity` package. It is
read-only: never writes, never mints memory candidates, and respects the activity
package's content-free invariant (F5) by refusing to forward any event whose `data`
payload carries a banned meta key.

The companion normalize.go handles the cross-hostname join and produces the parallel
[]envelope.HostBindings slice so the caller can stamp per-event host provenance on
outbound ActionIntents without smuggling host keys through the activity.Event Meta map.

**Note:** the clause about refusing events whose payload carries a banned meta key no longer holds. The
input/output decision below replaced it: banned keys are ignored at input and never copied to output.

From the doc comment on `Normalized` (`normalize.go`):

Normalized is one Tier-0 activity.Event plus the parallel host bindings the caller
should stamp on any outbound ActionIntent or persisted JSONL header. The two slices
returned by Normalize stay in lockstep — index N of events corresponds to index N of
hosts. Neither carries the other inline: Meta is reserved for watcher-shaped keys
(file, project, pane_cwd) and host provenance lives on the typed envelope.Header.

## One client per server
From the doc comment on `Client` (`aw.go`):

Client is the minimal AW REST surface: list buckets, fetch events. Both aw-server
and aw-server-rust speak the same contract; the client does not care which is behind
the URL. A single Client targets ONE server — to read from both, instantiate two
Clients and union their outputs (the normalize step joins across hostnames regardless
of source server).

## Content-free output: ignore content at input, copy only safe fields
From the comment above `Normalize` (`normalize.go`):

INPUT-vs-OUTPUT boundary for content-free:

Previously Normalize DROPPED any window/web event whose data payload contained
a banned meta key (title, url, document, text, content). That made the bridge
useless on real AW data — standard payloads carry title/url. The fix is to
IGNORE banned keys at input and protect OUTPUT: we only copy safe, explicit
fields (app, bundle_id, app_name) from the raw payload into the activity event.
The activity.Event.Meta map is therefore always empty for awstream output, and
the F5 content-free invariant on the OUTPUT holds by construction.

## The Normalize contract
From the doc comment on `Normalize` (`normalize.go`):

Normalize converts AW raw events into Tier-0 activity.Event values joined across
hostnames. The contract:

  - Input order is irrelevant; output is sorted by (bucket_type, ts) ascending.
  - Events with the same (bucket_type, ts) from multiple hostnames are kept in
    alphabetical-hostname order (deterministic). Both are returned; the caller can
    decide whether to de-dup. (Per the architecture decision: keep both, log it.)
  - AW `aw-watcher-window_*` events map to KindAppActivated; bundle_id is taken from
    data.app (preferred) or data.bundle_id. Empty bundle_id is REFUSED (activity's
    requiresBundle gate fires on drain, but we surface it earlier so the caller
    can log/count).
  - AW `aw-watcher-afk_*` events map to KindIdleStarted/KindIdleEnded. Empty
    bundle_id is OK (afk is session-scoped, not app-scoped).
  - The F5 content-free invariant protects OUTPUT, not input. Standard AW
    payloads carry content-bearing fields (title, url, file, document) that we
    IGNORE — they are never mirrored into Meta. An event with title/url present
    is ACCEPTED, with output Meta empty.
  - Seq is assigned monotonically per output position: 1, 2, 3, ... — deterministic.
  - engine.id = "compound-activity-awstream"; engine.revision = SchemaVersion.

Returns: events + hosts (parallel slices), and a non-nil Logs if anything was dropped.
Identical input produces byte-identical events+hosts (F12).

**Note:** two clauses no longer match the code. `Normalize` does not assign `Seq`; the separate
`AssignSeq` does. And the logs are returned as a value, not a non-nil pointer.

## Unknown watcher types become capture gaps
From the comment in `mapEvent`'s default case (`normalize.go`):

Unknown watcher type: forward as a no-op KindCaptureGap (gap marker) so the
segment reducer doesn't open a foreground interval we can't classify.

## Bundle ids, never process names
From the doc comment on `appNameToBundleID` (`normalize.go`):

appNameToBundleID maps AW's `app` field (a human-readable process/app name) to a
macOS bundle identifier when the watcher emits `app` instead of `bundle_id`.
Most AW window watchers (Linux/Windows variants, older aw-watcher-window versions)
write `app` as the process name rather than the bundle id. The bundle id is what
the activity classifier + Tier-1 source registry key on, so we translate the
common names here. Watchers that DO emit bundle_id go through the preferred path
without consulting this map.

From the doc comment on `resolveBundleID` (`normalize.go`):

resolveBundleID extracts a bundle identifier from an AW window/web payload.
Priority: data.bundle_id (always authoritative) → data.app if it looks like a
bundle id → data.app mapped via appNameToBundleID → "aw-app:<slug>" pseudo
for unknown app names so the classifier gets CategoryUnknown honestly.

Critical: we NEVER silently use a human process name (e.g. "Google Chrome")
as a bundle identifier. The Tier-1 source registry keys on bundle id; passing
"Google Chrome" through would silently miss the cmux/iTerm/VSCode source and
fall through to no envelope resolution.

## When to bump the engine revision
From the doc comment on `EngineRevision` (`normalize.go`):

EngineRevision is the awstream package's revision. Bumped when normalize semantics
change (new mapping, new field, etc.). Surfaces in the activity.Event.Engine.Revision
field so downstream consumers can detect normalization drift.

## Consequences

A bucket fetch decodes each event separately. Both collectors count malformed records in
`events_skipped` and process the other records in order. An unreadable response or an invalid bucket
array counts toward `buckets_failed`.

The ActivityWatch client spells out the bucket events endpoint in its HTTP request. The event-store
ownership check still rejects filesystem access to an events path in that client. Normalized events
take their schema version from `activity.SchemaVersion`.
