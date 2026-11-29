# opencode adapter

This adapter enrolls opencode as a Compound context-injection and post-tool observation lane. The
installer first runs:

```sh
compound harness posture-plan --harness opencode --json
```

It validates the adapter-owned native projection (`session.context`, `tool.execute.after`, and an
explicitly unsupported mutation guard) before touching config. Operators choose the semantic
posture; they do not maintain OpenCode event names in Compound core. opencode's
tool.execute.before callback cannot deny a tool call, so this adapter does not register that
callback and does not provide a mutation-control boundary.

The plugin targets OpenCode 2.x, which loads only a default export shaped `{ id, setup }`.
`setup` starts the session briefing on `session.created` (only in the plugin instance at that
session's location), runs user-prompt-submit from the session `prompt` hook, and appends both
contexts to the `system` array from the session `context` hook. Each prepared prompt receives an
opaque reference in message metadata. The plugin selects the last tagged user message in the
actual request and checks its message ID. Context bodies stay in memory for the session.
A queued prompt, a failed preparation or a retry with the same ID cannot replace the active
turn’s context. Tool calls
are recorded from the tool `execute.after` hook. Every callback fails open with one stderr line;
PostToolUse dispatch is fire-and-forget.

Most users do not run this folder: `compound init` installs the same plugin from the copy
embedded in the binary (`internal/hookplan/opencode_plugin.ts`, kept byte-identical to
`compound.ts` here by a Go test) into `~/.config/opencode/plugins/compound.ts`, where OpenCode
loads it on its own. `compound hook install --harness opencode --check` reports its state and
`compound hook uninstall --harness opencode` removes it. Edit the plugin here, run `bun test`,
then copy the file over the embedded one.

The bun installer below is the development path. It installs the same plugin and also
registers it in `opencode.jsonc` and imports the installed-hook declarations into Compound
authority:

    bun adapters/opencode/install.ts

The installer resolves HOME at runtime and uses flock or lockf to exclude concurrent
development installs. It preserves the first overwritten config and plugin in .bak files.
It copies the plugin to $HOME/.config/opencode/plugins/compound.ts, registers the relative plugin
path in opencode.jsonc, then invokes compound contract import-hooks --hook-registration-ts with this
adapter's registration source. If the import fails, the installer restores the prior files while
their installed generations still match. It reports any intervening edit and preserves both files
for reconciliation. Updates exchange whole files on Darwin and Linux. A create requires an unused
path. If a writer races with recovery, the error names the retained copy. If a future OpenCode version gains a callback that can deny
execution, its adapter attestation and compiler mapping change here. Until then,
`guard_mutation=unsupported` keeps delegated mutation readiness closed.

Verification:

    cd adapters/opencode
    bun install --frozen-lockfile
    bun run typecheck
    bun test
