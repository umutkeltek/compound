# ADR-0025: Tool topology import keeps health apart from retirement and keeps access facts

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/tooltopology/tooltopology.go`, `internal/tooltopology/mcporter.go`, `internal/tooltopology/os_resolver.go`, `internal/tooltopology/health_test.go`, `internal/tooltopology/mcporter_connection_test.go`, `internal/tooltopology/tooltopology_test.go`, ADR-0008

## Context

The tool topology importer reads observed tool and MCP catalogs into the capability graph. Its code and tests carried the reasons for how it treats a server that is down and how it keeps the address of a tool. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from.

### The importer observes, never executes

From `internal/tooltopology/mcporter.go:14-16`:

> LoadMCPorterCatalog adapts `mcporter list --json` output into the generic
> ToolTopology contract. It observes the catalog only; it never invokes MCP
> tools or mutates mcporter config.

From `internal/tooltopology/os_resolver.go:14-16`:

> LoadOSResolver adapts a generated tool-resolver JSON view into Compound's
> generic ToolTopology contract. It is read-only: the generated view is
> evidence, never the runtime owner.

From `internal/tooltopology/tooltopology.go:1-3`:

> Package tooltopology imports observed tool/MCP topology into the capability
> graph. It is deterministic adapter code: it makes tools legible and routable,
> but never executes them and never mutates the source owner.

### Health is not retirement

From `internal/tooltopology/mcporter.go:69-76`:

> NOT Retired. mcporter reports how a server responded to a probe, and
> a probe is a health observation -- a stdio server that was not running
> at that moment, a remote that timed out. Retiring on it made the graph
> forget a capability over a transient blip, and because retirement also
> removes the node from surfacing, nothing downstream could report the
> loss. Degradation is carried by Health (visible) and by the low weight
> mcporterWeight already assigns (it ranks down), which is the whole job
> retirement was wrongly doing.

From `internal/tooltopology/mcporter.go:259-263`:

> mcporterHealth reports the observed operational state, empty when the server
> is fine. "on_demand" is mcporter's healthy state for a server that is started
> when needed -- it is the NORMAL condition for stdio servers, not a degradation,
> which is precisely why treating anything-but-on_demand as retirement was wrong
> in both directions.

From `internal/tooltopology/tooltopology.go:50-53`:

> Health is the observed operational state when it is not fine. It is kept
> apart from Retired because an adapter observing a source can only ever
> learn health -- whether something is WITHDRAWN is a decision the source
> makes explicitly, never something to infer from a failed probe.

From `internal/tooltopology/tooltopology.go:176-179`:

> Only genuinely withdrawn states retire a node. A transient health
> state must never reach this field: retirement removes the node from
> surfacing, and a capability deleted because a probe failed cannot
> report that it is missing.

### A broken capability is not offered but is still named

From `internal/tooltopology/health_test.go:99-106`:

> FALSIFIER (the exact line between the two states): a broken capability is NOT
> offered for a task -- an agent handed a dead tool burns a turn finding out --
> but it must still be NAMED, counted, and listed with its condition.
>
> That pair is the whole point of the split, and testing either half alone would
> miss the bug. Asserting only "not offered" passes under the old retirement
> behavior too. Asserting only "still named" would pass a version that offers
> broken tools. The regression this file exists to prevent lives between them.

From `internal/tooltopology/health_test.go:189-192`:

> FALSIFIER: degradation must be COUNTED, not just stored. Before this slice a
> degraded node was excluded from the tally entirely (it was retired), so "down"
> and "never existed" produced identical reports. Degraded nodes must appear in
> Nodes AND in Degraded.

From `internal/tooltopology/health_test.go:230-233`:

> FALSIFIER (recovery must be observable, or health is write-once noise): after a
> server comes back, re-importing clears its Health. If a health change were
> treated as "no change" by any dedupe path, the node would stay marked down
> forever and the operator would chase a phantom outage.

From `internal/tooltopology/tooltopology_test.go:177-190`:

> An auth-blocked server must not surface as AVAILABLE. That guarantee is
> unchanged; what changed is how it is enforced.
>
> It used to be enforced by retiring the node, which also deleted it from the
> graph's offers entirely -- so "needs auth" and "does not exist" became the
> same state, and a server that was merely down at probe time disappeared the
> same way. Availability is now carried by Health plus the degraded weight,
> and the node keeps existing.
>
> The assertions below are deliberately STRONGER than the Retired check they
> replace: Retired was an internal flag, while a consumer's actual exposure is
> the offer it receives. So this pins the consumer-visible surface -- the
> capability still reaches a session, and it arrives carrying a required
> health constraint that makes it unmistakable for a working one.

### Access facts become a connection surface

From `internal/tooltopology/mcporter_connection_test.go:151-157`:

> FALSIFIER (end to end, against the projection that actually reports the gap):
> importing a catalog must move `mcp` and `tool` OFF zero reachability. This is
> the guarantee the whole slice exists to produce, and it is asserted through
> ComputeReachability rather than by reading the sidecar, because the sidecar
> being written is not the same claim as the report changing. Drop the
> AddConnectionSurface call in Apply and this goes red while every unit test
> above stays green.

From `internal/tooltopology/tooltopology.go:56-62`:

> Connection carries the access facts an adapter already read, so Apply can
> mint a capgraph ConnectionSurface instead of discarding them. Before this
> existed the adapters flattened transport and config-path facts into free
> strings in Constraints ("transport:stdio"), which preserved the CLASS of
> access and threw away the ADDRESS -- leaving every tool and MCP node named
> but unreachable, and every consuming harness to infer an invocation.
> Optional: an entry with no access facts leaves it nil and mints nothing.

From `internal/tooltopology/tooltopology.go:66-70`:

> EntryConnection is the "how do I reach this entry" half of a topology entry.
> It is a narrow projection of capgraph.ConnectionSurface on purpose: adapters
> supply observed access facts only, and never credential material -- the
> capgraph write door refuses value-shaped input, and this type gives an adapter
> no field to put one in.

From `internal/tooltopology/tooltopology.go:78-81`:

> hasFacts reports whether this connection carries anything worth persisting.
> An all-empty connection mints no surface, so a node never becomes "reachable"
> on the strength of an empty record -- that would move the reachability number
> without moving the reality it measures.

From `internal/tooltopology/tooltopology.go:111-115`:

> ConnectionSurfaceIDs names the entries that arrived with access facts, and
> ConnectionSurfacesAdded counts the ones that were NEW. The two differ on a
> re-import with unchanged sources (every id present, zero added), which is
> the signal that distinguishes "this door is idempotent" from "this door did
> nothing" -- indistinguishable if only one number were reported.

From `internal/tooltopology/tooltopology.go:188-191`:

> Fail closed. A rejected surface means the adapter produced something the
> capgraph write door refuses (credential-shaped input is the case that
> matters), and importing the NAME while silently dropping the ACCESS is
> precisely the failure this whole change exists to remove.

### Reading the mcporter transport string

From `internal/tooltopology/mcporter.go:150-159`:

> mcporterConnection projects one catalog server onto the access facts a
> consumer needs to actually reach it.
>
> mcporter reports transport as ONE compound string -- "HTTP https://host/mcp"
> or "STDIO npx -y pkg" -- where the first field is the class and the remainder
> is the address or the command. The previous import kept only the first field
> (as a "transport:http" constraint) and dropped the remainder, so a harness was
> told an MCP server existed, and told what protocol it spoke, and never told
> where it was. That is the exact shape of "named but unreachable": the fact was
> read from the source, then discarded one step before it became useful.

From `internal/tooltopology/mcporter.go:168-169`:

> A class with no address teaches nothing; record no address rather than
> echoing the class into a field that is supposed to hold a location.

From `internal/tooltopology/mcporter.go:178-181`:

> splitTransport cuts mcporter's compound transport string into class and
> remainder. It splits on the FIRST whitespace run only: stdio commands contain
> spaces (arguments, and paths with spaces like "/Applications/Open Design.app/..."),
> so anything greedier truncates the command it is supposed to preserve.

From `internal/tooltopology/mcporter.go:195-198`:

> isDialable decides endpoint-vs-launch-command. It trusts the declared class
> first and falls back to the address shape for classes this adapter has not
> seen, so an mcporter release that adds a transport name does not silently
> reclassify a URL as a command (or a command as something to dial).

### A tool is reached through the gateway

From `internal/tooltopology/mcporter.go:99-106`:

> A tool is not reached the way its server is. You do not dial an
> individual tool, and you do not spawn the server yourself to use
> one -- you go through the gateway, which is what mcporter IS. So
> the tool's launch command is the gateway invocation, and the
> server's endpoint is deliberately NOT inherited: copying it down
> would tell a harness to dial an address that does not serve this
> tool. Config paths and auth posture DO carry down, because those
> are properties of the server the tool lives in.

From `internal/tooltopology/mcporter_connection_test.go:129-133`:

> The node ID is slugged (fetch_thing -> fetch-thing) because ids are graph
> identifiers. The INVOCATION is not: mcporter is called with the server and
> tool's real names. Asserting both in one place pins the distinction, because
> deriving the command from the id would produce a command that does not run
> and would look correct in every report.

### Config paths and auth posture

From `internal/tooltopology/mcporter.go:209-211`:

> mcporterConfigPaths collects where this server is DEFINED, deduped and order
> preserved. Answering "where is it configured" is what makes a broken server
> fixable without a filesystem hunt.

From `internal/tooltopology/mcporter.go:230-233`:

> mcporterAuthMode reports auth posture ONLY where the catalog gives evidence of
> it. An unknown posture stays empty rather than defaulting to "none": a
> confident wrong "none" sends an agent to a server without the credential it
> needed, which is worse than an admitted gap.

### Test fixtures are synthetic

From `internal/tooltopology/mcporter_connection_test.go:11-17`:

> writeMCPorterFixture writes a synthetic `mcporter list --json` catalog.
>
> Every host and path here is invented. Fixtures are where a real private path
> or product name gets typed by reflex, and this repo ships public -- so the
> catalog below deliberately looks nothing like a real machine while keeping the
> SHAPES that matter: a compound transport string, a path containing a space,
> an http server, a stdio server, and a server with tools.

## Consequences

The code carries no comment that points here; this record points at the code. A change to one of these behaviours updates the section it changes. No excuse comments were found in this slice, so no issues were filed with this record.
