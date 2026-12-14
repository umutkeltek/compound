# ADR-0032: Outbound transports are enrolled, bounded and never retried

**Status:** Accepted
**Date:** 2026-12-15
**Supersedes:** none
**Related:** `internal/act/exec_adapter.go`, `internal/act/content_transport.go`, `internal/act/remote.go`, `internal/act/paddle_sandbox.go`, `internal/act/exec_adapter_test.go`, `internal/act/exec_recovery_test.go`, `internal/act/remote_test.go`, `internal/act/paddle_sandbox_test.go`, ADR-0008, ADR-0031

## Context

The adapters in `internal/act` that reach outside the machine (an enrolled executable, the content transport, files on a remote host over ssh, and the Paddle sandbox notification setting) ride the gate of ADR-0031. Their code carried the reasons for their safety rules as comments. ADR-0008 removes comments from code, so this record keeps those reasons.

## Decision

Each section below is one decision. The text under it is the removed comment, word for word, with the place it came from. When the same comment stood in several files, it appears once with every place listed.

### An executable transport is an enrolled program, not a shell

From `internal/act/exec_adapter.go:18-20`:

> ExecTransportAdapter delivers an outbound body through one named, home-configured
> executable transport. Its unexported write method keeps execution behind Execute's
> PolicyDecision gate.

From `internal/act/exec_adapter.go:70-73`:

> execTransportAllowedNames is the allowlist of executable basenames a transport
> config may invoke without an absolute path. It keeps the "named, home-configured
> executable transport" model intentional: a transport is a deliberately enrolled
> local program, not a shell or arbitrary command lookup.

From `internal/act/exec_adapter.go:83-86`:

> shellUnsafeRe rejects arguments that look like shell control operators, redirects,
> command separators, or variable/command substitutions. The adapter does not use a
> shell, but the config file is operator-edited, so we fail closed on characters that
> could be misinterpreted by a downstream shell or by exec.Command's argument splitting.

From `internal/act/exec_adapter.go:89-93`:

> shellExecutableDenylist rejects well-known interactive shells and interpreters even
> when they are referenced by an absolute path. A transport is a deliberately enrolled
> executable, not a shell or interpreter invocation. The map intentionally omits
> version suffixes; isShellExecutable strips trailing version fragments like "3.9" or
> "2.7" so that "/usr/local/bin/python3.9" is rejected as readily as "python".

From `internal/act/exec_adapter.go:111-114`:

> shellExecutableVersionRe captures a base interpreter name followed by a trailing
> version suffix (e.g. "python3.9", "ruby2.7", "perl5.34", "node18"). The non-greedy
> group ensures we peel the smallest matching base, then check that base against the
> denylist.

From `internal/act/exec_adapter.go:181-184`:

> validateExecArgv enforces the executable allowlist / absolute-path + argument
> validation rule. argv[0] must be either a clean absolute path to a non-shell
> executable, or one of the allowed basenames. Every argument must be free of shell
> metacharacters.

From `internal/act/exec_adapter.go:189-203`:

> ValidateEnrolledArgv is the ONE owner of "may this operator-enrolled config
> invoke this program?". It is exported because a second enrolled-executable
> surface exists (product media generators) and a security rule with two copies
> is a rule that drifts — the same failure class as a platform list that lived in
> three places while claiming to be one.
>
> kind and name only shape the error text. allowedBareNames is the caller's
> allowlist for non-absolute argv[0]; pass nil to require an absolute path.
>
> The rules, unchanged: an absolute argv[0] must be clean and must not be a shell
> or interpreter (which would turn an enrolled program into arbitrary command
> execution); a bare argv[0] must be a plain basename on the caller's allowlist;
> and no argument may carry shell control characters, because the config is
> operator-edited and may be read by a downstream shell even though this adapter
> never uses one.

### Transport output is bounded and stdout is the response

From `internal/act/exec_adapter.go:36-38`:

> ReadCurrent returns the successful transport's bounded stdout after a write,
> making a remote id or verification object the governed post-image. Before a
> write, the outbound state has no remote pre-image and remains the empty sentinel.

From `internal/act/exec_adapter.go:131-132`:

> Do not embed bytes.Buffer: its promoted ReadFrom lets io.Copy bypass
> Write, silently defeating the size limit for exec's output pipe.

From `internal/act/exec_adapter.go:232-234`:

> summarizeOutput returns a redacted, bounded summary of combined stdout/stderr for
> error messages. The full output is retained in the cappedTransportOutput buffer for
> separate recording if needed, but it is never echoed verbatim to callers.

From `internal/act/exec_adapter.go:288-289`:

> Stdout is the response contract. Stderr is diagnostic only. Retain
> partial response bytes even on error: the external operation may exist.

From `internal/act/exec_recovery_test.go:62-63`:

> A complete JSON prefix followed by padding and trailing junk must not
> become valid publication evidence merely because the buffer is bounded.

### An external effect is never retried and never undone by an empty pre-image

From `internal/act/exec_adapter.go:46-47`:

> A transport creates an external effect; its empty pre-image is not a request
> that can undo it. Cancellation needs its own exact, authorized contract.

From `internal/act/paddle_sandbox.go:598-599`:

> Never retry an uncertain PATCH. One GET can prove it succeeded, prove
> it did not apply, or send the uncertainty into Execute's recovery path.

### The content transport contract

From `internal/act/content_transport.go:17-19`:

> ContentTransportContract is opt-in at the enrolled executable. The protocol
> has two operations: schedule creates idempotently; observe only reads that
> exact attempt. Generic executable transports never gain a read door.

From `internal/act/content_transport.go:77-78`:

> Decode the exact hashed bytes and validate them again, so the digest and
> resolved executable cannot come from different config generations.

From `internal/act/content_transport.go:119`:

> NewContentTransportAdapter retains the one policy-gated mutation owner.

From `internal/act/content_transport.go:141-143`:

> ObserveContentTransport is the explicit read operation of the pinned v0.2
> contract, not an arbitrary executable request relabeled read by a caller.
> A failed/truncated response is never returned as a complete observation.

### Remote managed files: one core and two grammars

From `internal/act/remote.go:19-32`:

> remote.go adds TWO governed outbound adapters that ride the SAME Execute gate as the
> config-key repoint: a DNS host->target record on a router, and an NPM vhost block on an
> apps host. Both are plain grammars over ONE shared "remote managed-file" core, and both
> touch the outside world only through an injectable RemoteRunner — the transport every
> test fakes. There is NO new governance path here: a mutation still requires an allowing
> PolicyDecision for its exact ActionIntent, because the mutating adapter method (write)
> stays unexported and Execute is its only caller.
>
> Shape decision (OPEN #2): ONE shared core + two grammars, not two hand-rolled adapters.
> Both operations are "append a marked block to a remote config file, then reload"; the
> only differences are the rendered block, the idempotency marker, and the reload command
> — all data. Sharing the ssh/idempotency/rollback logic keeps each adapter's failure
> modes IDENTICAL and legible in receipts, while the grammar keeps DNS vs vhost distinct.
> This is an abstraction for the two cases that exist, not a speculative third.

From `internal/act/remote.go:34-37`:

> RemoteOp is one transport operation. Kind gives the fake its semantics; Command is the
> exact shell string that runs on the host (recorded in receipts / audit); Payload is the
> content an apply/restore writes. The production runner executes Command; a fake keys off
> Kind + Payload so tests never depend on parsing shell strings.

From `internal/act/remote.go:51-52`:

> RemoteEndpoint is where a RemoteRunner connects. It is supplied at runtime (synthetic in
> tests; real values only in the operator's untracked invocation) — never hard-coded.

From `internal/act/remote.go:59-63`:

> RemoteRunner is the injectable transport — the ONE remote-client seam both adapters ride.
> The production default (sshRemoteRunner) shells out to ssh; every test injects a fake that
> records commands and never opens a connection. Exporting this interface does NOT weaken the
> governance seal: only package act can construct an Adapter (write is unexported), and a
> RemoteRunner only carries an already-gated write to the host — it can never reach one.

From `internal/act/remote.go:68-69`:

> defaultRemoteRunner is the package-var default transport (swappable in-package for tests,
> like recordEnvelopeFn). A constructor's nil runner falls back to it.

From `internal/act/remote.go:72-74`:

> sshRemoteRunner runs op.Command over ssh. It is the real transport; tests never reach it
> (they inject a fake), so it is deliberately thin. It refuses an empty host/command rather
> than shelling out to something ambiguous.

From `internal/act/remote.go:113-115`:

> remoteGrammar is the per-adapter data: the target kind, the reload command, and how to
> render an additive block (returning the idempotency marker + the block text) from the
> record's name/value. It carries NO ssh/rollback logic — that all lives in the shared core.

From `internal/act/remote.go:122-125`:

> remoteManagedFileAdapter is the shared core. ReadCurrent captures the whole remote file
> as a schema-tagged pre-image; write either APPENDS an additive block (a forward value) or
> RESTORES the whole file (a pre-image value) — so Execute's afterWriteFailure rollback and
> RevertIntent both restore exact bytes through the same seam, exactly like FileArtifactAdapter.

From `internal/act/remote.go:136-138`:

> NewDNSRecordAdapter returns the DNS host->target adapter as an Adapter. A nil runner uses
> the default ssh transport; a nil/empty reload uses the grammar default. External callers
> obtain the adapter here and hand it to Execute — they cannot call its write directly.

From `internal/act/remote.go:159-161`:

> dnsGrammar renders an OpenWrt/dnsmasq additive host->address mapping as a config-file
> line (`address=/<host>/<addr>`) and reloads dnsmasq. The marker is `address=/<host>/`, so
> any existing mapping for that host is a conflict — an additive create never shadows one.

From `internal/act/remote.go:173-174`:

> vhostGrammar renders an nginx (NPM custom-conf) server block proxying a server_name to an
> upstream, tagged with a compound marker comment used for idempotency, and reloads nginx.

From `internal/act/remote.go:211-212`:

> DNSRecordForwardValue encodes the additive DNS record (host -> address) the CLI hands to
> Execute as newValue. write decodes it as a forward append (distinct from a pre-image restore).

From `internal/act/remote.go:228-230`:

> ReadCurrent captures the whole remote file as a schema-tagged pre-image (empty content
> when the managed file does not yet exist). The tag is interpreted only by the distinct
> restorePreImage path; forward append bytes never become rollback control data.

From `internal/act/remote.go:239-240`:

> write is the forward-only path: it accepts an additive block and never
> interprets pre-image control bytes.

From `internal/act/remote.go:289-290`:

> Refuse-as-conflict: an additive create whose record already exists is drift the
> operator must see, not a silent no-op (Execute's receipt would falsely claim changed).

### The restore heredoc and quoting

From `internal/act/remote.go:313-314`:

> restoreHeredocDelimiterAttempts bounds delimiter regeneration so content
> engineered to always collide fails closed instead of looping forever.

From `internal/act/remote.go:317-324`:

> restoreHeredocDelimiter picks a per-invocation heredoc terminator that does
> not occur anywhere in content. restore() previously used a single static
> delimiter (COMPOUND_RESTORE_EOF) over unsanitized remote file content: a
> captured pre-image containing that literal line closed the heredoc early
> and handed the remainder of the file to the remote shell as commands — a
> command-injection surface in the governed DNS/vhost rollback path (E6).
> Randomizing the delimiter per call and scanning content for a collision
> (regenerating on one) closes it.

From `internal/act/remote.go:372-374`:

> singleQuote wraps a value in single quotes. Safe ONLY because every interpolated token /
> path is validated to exclude the single-quote character (and shell metacharacters); the
> rendered block itself is built only from such validated tokens plus fixed literals.

From `internal/act/remote_test.go:374-384`:

> TestRemoteAdapterRestoreDelimiterNeverCollidesWithContent is the E6
> falsifier: restore() historically built its heredoc with a STATIC
> delimiter ("COMPOUND_RESTORE_EOF") over unsanitized remote file content. A
> captured pre-image containing that literal line — attacker-controlled or
> merely unlucky drift on the remote host — closes the heredoc early and
> hands everything after it to the remote shell as commands: a command
> injection surface in the governed DNS/vhost rollback path (landed
> cbe7ca28). This proves the terminator restore() actually emits can never
> collide with a line inside the content it wraps, whatever that terminator
> is — it does not hardcode the historical delimiter value, so it keeps
> falsifying after the fix randomizes it per invocation.

From `internal/act/remote_test.go:400-402`:

> A captured pre-image whose content contains, as its own line, the exact
> literal string restore() historically used as its heredoc terminator,
> followed by an injected command it would hand to the remote shell.

From `internal/act/remote_test.go:431-434`:

> heredocTerminator extracts the delimiter word restore() actually chose from
> a `cat > 'path' <<'DELIM'\n...` command, so the test asserts a general
> safety property (whatever delimiter is chosen never collides with content)
> instead of asserting against a hardcoded value.

### The Paddle sandbox notification adapter

From `internal/act/paddle_sandbox.go:44-46`:

> PaddleSandboxNotificationAdapter only changes callback URL and the additive
> recovery-event union. Its private mutation methods are reachable via Execute.
> No raw provider response, key, or secret is retained in artifact images.

From `internal/act/paddle_sandbox.go:60-62`:

> SetAdmissionCheck supplies the owning CLI's fresh work/lease/halt check.
> It is called after the final provider read and before a new mutation, never
> instead of the PolicyDecision gate. Automatic compensation is not a new action.

From `internal/act/paddle_sandbox.go:126-127`:

> The generic gate binds decision to intent. This adapter additionally binds
> the actual bytes, capability, schema and provider target to that intent.

From `internal/act/paddle_sandbox.go:249`:

> Plan is a bounded read. It neither records authority nor sends a PATCH.

From `internal/act/paddle_sandbox.go:289-291`:

> snapshot hashes every untouched provider field, including the secret, as one
> opaque preservation fingerprint. Neither a secret nor a secret-only hash is
> returned. New provider fields are protected by default, not silently ignored.

From `internal/act/paddle_sandbox.go:345-346`:

> Decode the preserved object once before hashing so whitespace and key order
> in a provider's JSON cannot manufacture drift.

From `internal/act/paddle_sandbox.go:405-407`:

> BuildPaddleSandboxNotificationRevertIntent proposes a sealed fresh intent.
> It grants no restore authority: AuthorizeRevert must verify durable provenance,
> and ExecuteRevert separately requires a matching allowing PolicyDecision.

From `internal/act/paddle_sandbox.go:430-432`:

> AuthorizeRevert binds this one-shot adapter to a completed original action's
> canonical Receipt/Transition and content-addressed images in the execution home.
> Caller-constructed Result bytes, or even a fresh policy grant, are not provenance.

From `internal/act/paddle_sandbox_test.go:202-203`:

> Build synthetic userinfo structurally: preserve the invalid URL case without
> embedding a credential-shaped URL in a public source fixture.

From `internal/act/paddle_sandbox_test.go:429`:

> Rehydrate images from durable artifacts; no adapter in-memory state crosses.

From `internal/act/paddle_sandbox_test.go:454`:

> Replaying with a fresh adapter must not invent a changed=true receipt.

### How the transport tests are built

From `internal/act/exec_adapter_test.go:172-174`:

> F7: a transport config cannot name an arbitrary executable, a shell interpreter,
> a relative/traversal path, or contain shell metacharacters in arguments. The load
> fails closed before the process is spawned.

From `internal/act/exec_adapter_test.go:212-213`:

> F8: error messages surface a bounded, redacted summary of transport output; the
> full combined stdout/stderr is not echoed to the caller.

From `internal/act/exec_adapter_test.go:297-298`:

> Generous budget: the spy exits immediately, so the deadline exists only as a
> safety net — a tight budget races shell startup under full-battery load.

From `internal/act/exec_adapter_test.go:332-333`:

> 5s budget for shell startup + printf vs a 60s hang: the deadline deterministically
> wins AND the partial output deterministically lands, even under full-battery load.

From `internal/act/remote_test.go:15-20`:

> These tests drive the TWO governed remote-outbound adapters (a DNS host->target
> record on a router, an NPM vhost block on an apps host) through the SAME Execute
> gate the config-key repoint uses. Every op runs through a fakeRemoteRunner that
> records the command sequence and simulates a remote file IN MEMORY: no test ever
> opens a real ssh/network connection (that would be a defect), and nothing touches a
> real operator home — only t.TempDir() artifact/event stores.

From `internal/act/remote_test.go:22-24`:

> fakeRemoteRunner is the injected transport. It records every RemoteOp (so a test can
> assert the exact command sequence) and simulates one remote file per path in memory.
> Failure knobs let a test force the post-write / rollback hazard paths deterministically.

From `internal/act/remote_test.go:131-133`:

> F2-core: a granted DNS-record act rides the SAME Execute gate: it reads the pre-image,
> refuses to open a real connection (fake runner), appends exactly one additive record,
> re-reads the post-image, and records a resolvable receipt + transition with pre/post refs.

From `internal/act/remote_test.go:201-202`:

> F5-core: the SAME governance seal on the vhost grammar — only the rendered block and
> reload command differ, proving remote-outbound generality at zero governance cost.

From `internal/act/remote_test.go:239-240`:

> F3: an intent with an empty RollbackPlan is refused by the existing gate BEFORE the
> adapter is ever touched — the fake runner records ZERO ops (target byte-identical).

From `internal/act/remote_test.go:262-264`:

> Idempotency (OPEN decision 3 = refuse-as-conflict): when the record already exists
> remotely, the additive-only adapter refuses BEFORE any apply — no silent no-op that
> would mask drift, and no dishonest changed=true receipt.

From `internal/act/remote_test.go:295-298`:

> F6: a post-write failure (fake fails the post-image read) triggers best-effort rollback;
> when the rollback ALSO fails, Execute records a durable act-recovery finding (pre-image
> ref in EvidenceRefs, ProducedBy internal/act) and names it in the error — the
> unreceipted-and-unreverted mutation is never swallowed. Mirrors act_test.go:509.

From `internal/act/remote_test.go:334-336`:

> A governed revert restores the exact pre-image bytes over the same target: Execute a
> forward append, then invoke ExecuteRevert's distinct restore path with the captured
> pre-image and prove the remote file returns to its prior content.

## Consequences

The code carries no comment that points here; this record points at the code. A change to one of these transports updates the section it changes. No excuse comments were found in this slice, so no issues were filed with this record.
