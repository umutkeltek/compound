# Harness Wiring — connect Compound to your agent

> Compound is **agent-agnostic**: it works with Claude Code, Codex, OpenCode,
> oh-my-pi, or any harness that can call a CLI at lifecycle boundaries. `compound init`
> wires every one of the four it finds on your machine; this guide shows what each
> wiring does, how to do it by name, and what each harness can and cannot promise.

## How it works

Compound exposes **lifecycle hooks** — CLI commands your harness calls at
session boundaries. Each hook produces a typed spine object:

```text
session-start      → ContextPack (what the agent should know right now)
user-prompt-submit → ContextPack (refreshed context mid-session)
pre-tool-use       → PolicyDecision evidence (blocking only under explicit enforcement)
post-tool-use      → ToolEvent (evidence of what happened)
session-end        → Receipt + Transition (what was learned, what changed)
```

In interactive hook mode, the harness calls Compound. Governed delegate
execution is separate: Compound can launch an enrolled executor through its
adapter, policy and RunAttempt owners. Interactive hooks are
**hooks-as-clients**: the harness is the client, Compound is the authority.

Every task-scoped CLI orientation path (`orient`, `contract compile`, and
`intent plan`) validates its client identity before repo detection or runtime
materialization. Dashed aliases resolve to the canonical HarnessRegistry name,
and the requested working directory must resolve to an existing directory.
Unknown harnesses and fictitious workspaces fail without persisting a
ContextPack or EffectiveContract. Operator orientation is a separate aggregate
view and intentionally does not impersonate a task harness or project root.

## One semantic front door

Choose the posture in Compound terms, not in vendor event names:

```sh
compound harness posture-plan --harness claude-code
compound harness posture-plan --harness claude-zai
compound harness posture-plan --harness codex
compound harness posture-plan --harness opencode
```

The stable intentions are `prepare_context`, `prepare_turn_context`,
`observe_action`, `guard_mutation`, `observe_outcome`, and `record_receipt`.
Session orientation and per-turn injection are two intentions, not one, because a
harness can want one without the other. The selected adapter
owns native events, settings schema, matchers, and limitations. For
Claude-family harnesses, `record_receipt` maps the native `SessionEnd` event to
the bounded receipt adapter. Every compiled intention says `native`, `fallback`,
`degraded`, or `unsupported` and cites the harness attestation revision.

Default postures select the subset appropriate to their role. Interactive
Claude Code and Codex select `observe_action`: `PreToolUse` records the
ActionIntent and PolicyDecision but cannot publish a native permission decision
or a blocking exit. Isolated Claude-family executor profiles select
`guard_mutation` and install `PreToolUse` with explicit `--enforce`.
Interactive Claude Code does not select `prepare_turn_context`: it takes
orientation once at `SessionStart` and installs no `UserPromptSubmit` binding.
Codex and the isolated Claude-family profiles select both context intentions.
If an observation-only live hook cannot record its evidence, it reports the
runtime error but still exits zero without a native permission decision; that
path makes no containment claim. Explicitly enforced profiles remain blocking.

Enforcement is never claimed from configuration alone. An enforcement claim
requires behavioral proof for the exact launch profile: `compound doctor`
probes the installed binary with a nonce-bound fixture before the posture
counts as mutation-blocking, and a harness that cannot synchronously deny
before tool execution is never mutation-ready. The supported scope for what a
wired harness may claim is defined in
[`security/supported-scope.md`](./security/supported-scope.md).

Claude-family and Codex `compound hook install` consume this projection when
they write managed hooks. The OpenCode installer asks Compound for the same
projection and refuses adapter drift before writing its config/plugin. OpenCode
currently reports `guard_mutation=unsupported`; its before-tool callback cannot
deny, so Compound will not call it mutation-ready.

Each non-check native install also records only that compiled managed roster in
`compound://config/installed-hooks`; sequential harness installs preserve the
other harness rosters. `--check` does not mutate native config or authority.
Mutating `compound hook install` and legacy hook-authority imports share the
Compound admission lock, so cooperating CLI writers serialize the native-config
and authority transaction. External config editors do not take that advisory
lock; preimage validation refuses drift it observes, without claiming mandatory
filesystem exclusion.

The vendor-shaped examples below are adapter evidence and troubleshooting
fallbacks. They are not the operator contract.

## Claude Code

Claude Code supports hooks in `.claude/settings.json` (project-level) or
`~/.claude/settings.json` (global).

### Option A: managed interactive posture (recommended)

```sh
compound init    # or, by name: compound hook install --harness claude-code --scope global
compound hook install --harness claude-code --scope global --check --json
compound hook install --harness claude-code --scope project   # this project only (its .claude local settings)
compound hook uninstall --harness claude-code                 # remove only Compound's entries
```

The managed default includes this observation-only binding. Its equivalent
vendor-shaped entry is:

```json
{
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "*",
        "hooks": [
          {
            "type": "command",
            "command": "compound hook pre-tool-use --live --harness claude_code"
          }
        ]
      }
    ]
  }
}
```

The CLI accepts the operator-facing installer label `claude-code`, but the
managed command uses the HarnessRegistry identity `claude_code`. The two names
are deliberately distinct: dashed names select an installer/profile; snake-case
names are what live hooks pass to ContextPack and policy compilation.

The same install also reconciles `SessionEnd` to exactly one bounded adapter:
`compound hook session-end-adapter --live --harness claude_code`. It retires
the legacy `SessionReceipt.hook.ts` shim and old direct Compound SessionEnd
commands while preserving unrelated SessionEnd hooks, including foreign hooks
co-located in the same group.

### Claude Code plugin

The repository holds a plugin, `compound` (folder `plugins/compound`). The plugin is a second way
to connect Claude Code. Its four hooks (session start, before and after each tool call, session
end) run `/bin/sh` on a small launcher script inside the plugin. The launcher looks for the
program at `~/.local/bin/compound`, then in the absolute folders of the search path, never in the
chat's own folder, and passes each event to `compound hook <event> --live --harness claude_code
--source plugin`. The plugin also adds the skill bundles that `compound skills` offers
(`working-methods` and `product-pipeline`) and one setup skill, `compound-setup`, never the
ceremonies for building Compound. It needs Compound 0.1.4 or newer.

The repository is its own plugin marketplace. To add the plugin, type these chat commands in a
Claude Code chat (they are not terminal commands); for this way, do not also run the install line
from the README:

```text
/plugin marketplace add umutkeltek/compound
/plugin install compound@compound
```

Then say "set up Compound" in the chat; the assistant asks before it installs or changes anything.

The same two steps from a terminal are `claude plugin marketplace add umutkeltek/compound` and
`claude plugin install compound@compound`; they were proved from a local copy of the repository.
In the desktop app, use [the plugin screen](https://code.claude.com/docs/en/desktop.md#install-plugins);
that has not been tried here yet.

- **One Claude profile at a time.** The plugin's state belongs to one Claude config folder
  (`CLAUDE_CONFIG_DIR`, or `~/.claude`): small files in
  `~/.compound/config/claude-code-plugin/<folder>/` say when the plugin last started a chat
  (`last-seen`), whether it was chosen with `compound init --plugin` (`chosen`), and whether it
  is turned off (`off`). Each file is replaced in one step, never written through a link.
- **Program missing, not set up, or not usable.** At one session start per Claude profile, the
  launcher gives the assistant a short note: no program was found (or it is there but Compound is
  not set up yet), ask the user once whether they want help, and use the `compound-setup` skill
  only after a yes. A program that refuses plugin calls (probably older than the plugin needs)
  gets one note per program version and never receives a plugin call. Every other event does
  nothing. The launcher never downloads or installs anything. The skill asks first, downloads the
  installer to a file and explains it before running it, runs each step only after the one before
  it worked, and says Compound works only when `compound init --check` shows the plugin
  connection. `sh <plugin folder>/scripts/compound-hook.sh decline` hides the note; `ask-again`
  brings it back; both say so when they cannot save the choice.
- **Time limits.** Each hook has a time limit: 10 seconds for the session start, 5 for the others.
  The launcher's check of the program stops after 3 seconds, and it stops a plugin call itself
  after 9 seconds (session start) or 4 seconds (the others), so a program that hangs costs at most
  that. Claude Code gives the chat-end hooks 1.5 seconds in total unless its settings raise that,
  and a plugin's own time limit does not raise it; the chat-end step usually takes well under a
  second, but the receipt of a very long chat can be cut off. `CLAUDE_CODE_SESSIONEND_HOOKS_TIMEOUT_MS`
  raises that budget.
- **Never a blocked tool call.** Whatever the program's exit status, the launcher exits 0 on every
  event and drops the program's error text; what the program printed for the chat is passed on
  unchanged. A guard that must be able to stop a tool call needs the direct connection.
- **Both connections.** For each event, the plugin's call does nothing when the direct connection
  of `compound init` or `compound hook install` has that event, in the profile's
  `settings.json` or in the chat project's `.claude/settings.json` or its local settings file.
  The project folder is `CLAUDE_PROJECT_DIR`, which Claude Code gives to plugin hooks, or else the
  hook's own folder; the hook input's `cwd` is not used, because it can be a subfolder. Each chat
  still gets one receipt and each tool call one record. `compound init --check` names both.
- **init and the plugin.** `compound init --plugin` sets up the data folder (the rules file, the
  starter tips, the records setting), saves the choice at once, and connects nothing: no direct
  Claude Code connection, no other assistant (it names the ones it found and that `compound init`
  connects them). Plain `compound init` writes none either while the
  plugin is chosen or started a chat in this profile in the last 7 days; 7 days is only the
  fallback for a plugin that was never chosen. When Claude Code's own records exist (the
  `enabledPlugins` entry in the profile's `settings.json`, `plugins/installed_plugins.json`) and
  say the plugin is switched off or not installed, Compound does not count it as a connection;
  Compound only reads those files. `compound init --check` and `compound doctor` then report
  Claude Code as connected through the plugin, with the time of its last chat and the way to
  connect directly: `compound init --harness claude-code`.
- **Turn off.** `compound hook uninstall` with no assistant named turns Compound off everywhere
  on this computer: every direct connection, and the plugin in every Claude profile this data
  folder knows (it writes each profile's `off` file). `--harness claude-code` turns off only Claude
  Code in the current profile, and `--config-dir <folder>` only that profile. The launcher and the
  program then stay silent for every event, and an `off` state that cannot be read counts as off.
  The `off` file is written first; `compound hook uninstall` fails and says where when Compound is not off somewhere (the `off` file could not be saved, or a direct
  connection could not be removed from a settings file). While a profile's `off` file exists,
  `compound init --check` says so and names `compound init`, which (or `init --plugin`) turns the
  plugin on again.
- **Remove.** Uninstall the plugin in Claude Code's plugin screen; its hooks go with it. The program
  and `~/.compound` stay until you remove them.
- **What was tried.** Claude Code 2.1.332 in the terminal on macOS 27 with an Apple chip: its own
  plugin commands accept, install, switch off and remove the plugin. Hook calls played by hand
  through the launcher: with the program missing, too old or not set up, nothing is recorded and
  the assistant gets one note; with the program installed, one played chat gives one record (the
  launcher and program tests also run on Linux). Real chats ran with Claude Code
  2.1.332 on macOS: with no program the assistant received the plugin's note; with the program set
  up, one chat that ran one command gave one receipt, one start, one end and one record of the tool
  call; after `decline` a new chat got no note. The desktop app and Cowork have not been tried here
  yet.

### Isolated Claude-family profiles

Only an isolated guarded executor profile should install the blocking binding.
`CLAUDE_PROFILE_DIR` must identify that profile's separate config directory:

```sh
compound hook install --harness claude-zai \
  --config-dir "${CLAUDE_PROFILE_DIR}"
```

The named guarded installers are `claude-zai`, `claude-minimax`, and
`claude-qwen`. Their live hook commands use `claude_zai`, `claude_minimax`, and
`claude_qwen` respectively, matching Compound's HarnessRegistry. Installation
preserves profile-owned `model` and `effortLevel` settings.

The managed `PreToolUse` entry for that isolated profile explicitly enforces
the decision:

```json
{
  "type": "command",
  "command": "compound hook pre-tool-use --enforce --live --harness claude_zai"
}
```

In this explicitly enforced posture, Compound returns policy gate exit codes:

- Exit 0 → allow (the tool call proceeds)
- Exit 3 → hold (the tool call waits for operator approval)
- Exit 4 → deny (the tool call is blocked and the agent sees the reason)

Some launch profiles, such as a GPT or full Z.ai profile, are model
selection identities rather than distinct Compound harness types. Enroll those
profiles through the canonical generic Claude posture instead of inventing a
new HarnessRegistry row for every model:

```sh
compound hook install --harness claude-code \
  --config-dir "${CLAUDE_PROFILE_DIR}"
```

That path installs observation-only `claude_code` context hooks and preserves
the launch-profile owner's model and effort settings. The profile id remains
visible in route evidence; the hook runtime identity remains `claude_code`.

### Record-only provider lanes

Every other Claude profile folder under the launcher's profile root
(`.switchback/config/claude/_providers/<label>/settings.json`) is a record-only
provider lane. `compound hook install` (all harnesses) and
`compound hook install --harness claude-provider-lanes` give each one the
session briefing, a `--spool` PreToolUse that records the call and never blocks,
PostToolUse, and a session-end receipt. The four governed lanes keep their own
folders and compiled posture. The lanes are read from the machine: the hooks
report as the registered name of the launch profile that starts Claude in that
folder, else `claude_<label>` (or `claude_<lane>` for a `gateway-<lane>`
folder). Each name belongs to one home: a name two homes claim goes to neither,
and a home left without a registered name of its own is reported `not wired` and
gets no hooks; nothing records as `claude_code`, the operator's own seats. The
registry gives every such registered name the record-only floor (session start,
tool calls and session end recorded; nothing blocks). `--check` reports every
lane. An unreadable lane file or launch profiles file is an `error` row; the run
goes on for every other harness and fails only when `--harness
claude-provider-lanes` was named. `compound hook uninstall --harness
claude-provider-lanes` removes only Compound's entries.

When a source installation refreshes an enrolled provider, it checks the registered
name against the discovered home and refreshes that profile with the same four
record-only hooks. A missing or ambiguous enrolled home fails preflight before
publication. The remaining profiles keep their own bindings.

### Compare models and efforts published by the profile owner

`route experiment-plan` reads the owner's non-secret conformance projection.
Repeat `--role` to expand one subscription profile into trials for its actual
Claude aliases, for example Qwen's `opus`, `sonnet`, `haiku`, and `subagent`
routes:

```sh
compound route experiment-plan \
  --profiles-root "${PROFILE_CONFORMANCE_ROOT}" \
  --profile claude-qwen \
  --role opus \
  --role sonnet \
  --role haiku \
  --role subagent \
  --json
```

The output names the concrete model alias and requested effort from the owner
projection; Compound does not maintain a duplicate model catalog. Repeat
`--profile` to compare providers. `--effort` filters to effort values already
published by those profiles:

```sh
compound route experiment-plan \
  --profiles-root "${PROFILE_CONFORMANCE_ROOT}" \
  --profile claude-qwen \
  --profile claude-minimax \
  --role opus \
  --effort xhigh \
  --json
```

An effort value that is not materialized by a selected launch profile is
refused. To test `high` against `xhigh`, the launch-profile owner must publish distinct
profiles for those efforts first; rewriting one shared profile between trials
would make the experiment identity unstable. The plan is a trial matrix, not
success evidence: execute each trial through governed work and import observed
provider/model/account route evidence before comparing results.

### Option B: import a generated hook roster

If you have a generated hooks JSON (e.g., from Codex's hook generation):

```sh
compound contract import-hooks --codex-hooks-json fixtures/harness/codex-hooks-json.json
compound contract hooks-authority   # verify the import
```

This installs the roster as `compound://config/installed-hooks`. After import,
`compound orient` and `compound contract compile` read the Compound-owned
manifest.

## Codex

```sh
compound harness posture-plan --harness codex
compound hook install --harness codex --scope global
compound hook install --harness codex --scope global --check --json
```

The Codex adapter compiles the stable intentions into the current native
`hooks.json` event schema and no-clobber merges Compound's bindings. Operators
do not maintain that schema directly. The default is observation-only and does
not claim mutation readiness: it installs `SessionStart`, `UserPromptSubmit`,
observation-only `PreToolUse`, and `PostToolUse`, while preserving unrelated
user hooks. Native blocking remains an explicit isolated-posture choice.

### Activate updated interactive posture

Active Codex and Claude Code processes cache hooks and permission posture at
session start. Installing hooks affects future processes, not the one already
running. Exit, start a fresh process with your existing permission and sandbox
settings, then resume your conversation.

Changing to `approval_policy = "never"`, unrestricted host access or
`bypassPermissions` is not an activation step. These are separate authority
decisions for deliberately scoped executor profiles. Removing prompts does not
expand a sandbox, and an observation hook does not make a broad permission profile
guarded. Require exact behavioral readiness before governed mutation.

## OpenCode

`compound init` wires OpenCode when it finds `~/.config/opencode` or the `opencode`
command. It writes one plugin file, `~/.config/opencode/plugins/compound.ts`, which
OpenCode loads on its own from that folder; no OpenCode config file changes. The
plugin asks Compound for the session briefing when a session is created, adds it to
the first message, refreshes context on each prompt, and reports each tool call after
it ran. By name:

```sh
compound hook install --harness opencode            # same file, one harness only
compound hook install --harness opencode --check    # reports: ok, drift or absent
compound hook uninstall --harness opencode          # removes Compound's file, nothing else
compound harness posture-plan --harness opencode    # the compiled posture
```

The file starts with a `// compound-owned:` line. A file at that path without the
line is yours; Compound refuses to overwrite or remove it. The copy that the earlier
`bun adapters/opencode/install.ts` installer wrote is recognized and refreshed in place.
That installer still works and is the development path for the plugin itself.

OpenCode is a context-injection and outcome-observation lane. Its before-tool callback
cannot deny a tool call, so it is **not** a mutation-control harness, and it has no
session-end callback, so OpenCode sessions write no session receipt. Do not wire
`pre-tool-use --enforce` for OpenCode and do not use it for mutation-gated execution.
Use an explicitly enforced isolated Claude-family executor profile when Compound must
block an action before it runs. The plugin registers only the native lifecycle it can
honestly provide:

```text
session.created     → session-start (the briefing, awaited before the first model request)
session prompt hook → user-prompt-submit (context for the turn)
session context hook → both contexts appended to the system prompt of every model request
tool execute.after  → post-tool-use (outcome observation)
guard_mutation      → unsupported
record_receipt      → unsupported
```

## oh-my-pi

`compound init` wires oh-my-pi when it finds `~/.omp` or the `omp` command. It writes
one hook module, `~/.omp/agent/hooks/pre/compound.ts`, which oh-my-pi loads on its own.
The module maps `session_start`, `before_agent_start`, `tool_call`, `tool_result` and
`session_shutdown` to Compound's session-start, user-prompt-submit, pre-tool-use,
post-tool-use and session-end hooks, so an oh-my-pi session gets the briefing, has its
tool calls recorded, and writes a receipt when it ends. The tool boundary is the one
place this module fails closed: a policy deny blocks the tool with Compound's reason.
By name, and for an isolated profile:

```sh
compound hook install --harness oh-my-pi
compound hook install --harness oh-my-pi --config-dir "${OMP_PROFILE_DIR}"
compound hook uninstall --harness oh-my-pi
```

The same ownership line protects this file: a module Compound did not write is never
overwritten or removed.

## Other CLI harnesses

A custom harness may call Compound at lifecycle boundaries, but it is
mutation-ready only if it can synchronously propagate Compound's deny result
before tool execution. Model the harness attestation and inspect
`compound harness posture-plan --harness <name>` before relying on it as a
guard. Context injection and post-tool observation alone do not create a
mutation-control boundary.

## What each hook does

### session-start

Produces a **ContextPack**: task-scoped orientation for the agent.

```sh
compound hook session-start --live --harness claude_code
```

The agent receives:
- Relevant memory claims (only what's relevant to the task)
- Active capability offers (skills/tools that apply)
- Policy posture (what's allowed, what needs approval)
- Excluded context (what was deliberately left out and why)

### pre-tool-use

Evaluates an **ActionIntent** against policy before the tool runs.

```sh
compound hook pre-tool-use --live --harness claude_code
```

Interactive Claude Code records a **PolicyDecision**:

- `allow` → proceed
- `allow_with_obligations` → proceed with conditions
- `hold` → recorded as needing approval
- `deny` → recorded as denied

Without `--enforce`, the hook publishes no native permission decision and does
not turn `hold` or `deny` into a blocking process exit. The isolated
`claude-zai` profile above adds explicit enforcement: it publishes the
harness-native blocking decision and returns the policy gate exit (`3` for hold,
`4` for deny).

Enforcement posture is derived by the adapter from explicit `--enforce`, or
from `--enforce-governed` plus the `COMPOUND_RUN_ATTEMPT_ID` the harness runner
sets on a governed launch (blocking inside governed runs, observing in the
operator's own sessions on the same profile); hook input cannot claim it. Exact approval is eligible only for a direct,
single-action baseline hold. Observe-only and batch calls, denies, security
floors, placement blocks, dirty source-control state, and coordination holds
are excluded. The adapter persists the `ActionIntent` before minting or reusing
the plan, then carries the canonical plan reference in both the
`PolicyDecision` and `HookEvent`. An approved retry consumes that exact grant
once without mutating global harness permissions or configuration.

### session-end

Produces a **Receipt** (what was learned) and a **Transition** (what changed).

```sh
compound hook session-end-adapter --live --harness claude_code
```

The adapter durably accepts the exact input before starting the existing
`session-end` worker, bounds worker time, records a terminal outcome, and leaves
an exact-ID replay command on timeout or failure. Live hooks remain capped at
five seconds. The host-facing response is the generic empty JSON object (`{}`). Claude's
event-specific `hookSpecificOutput` union does not include `SessionEnd`; durable
acceptance, terminal status, and replay identity live in Compound's event store.

An explicit manual replay can use a separately bounded longer deadline (up to
30 seconds) without changing the accepted input identity:

```sh
compound hook session-end-adapter --replay hook_sessend_attempt_<id> --timeout 30s
```

The replay attempt records that deadline and its predecessor while preserving
the original input hash and artifact reference. This is where compounding
happens: the session's learnings become durable spine objects that the next
session's `session-start` will recall.

## Fixture mode (testing without a live harness)

You can test hooks without a running harness using fixtures:

```sh
# See available fixtures:
ls fixtures/hooks/

# Run a fixture:
compound hook session-start fixtures/hooks/session-start.json
compound hook pre-tool-use fixtures/hooks/pre-tool-use.claude.json
```

Fixtures are synthetic — no personal data, no live harness needed. They're the
same fixtures CI uses to prove hook behavior. Canonical fixture references are
compiled into the CLI, so installed readiness checks and fixture-mode commands
resolve them from any working directory.

## Verifying your wiring

```sh
# Check hook installation status:
compound contract hooks-authority

# Run the full orientation and see what context your agent would get:
compound orient --harness claude-code --cwd /path/to/your/project --task "my task"

# Check the harness registry (bundled registry; pass a registry.yaml to observe another):
compound harness observe
```

## The harness registry

Compound maintains a **HarnessRegistry** that records what each harness
actually supports (native blocking hooks, fallback adapters, etc.):

```sh
compound harness observe                     # observe the bundled harness registry
```

This is evidence-only — it observes what's installed, never configures or
mutates your harness.

### Where each harness is wired

The registry also owns each harness's wiring facts: the instruction files it
loads, its skill roots (and whether the loader looks inside sub-folders), the
file and key it reads MCP servers from, the file that owns its permissions, the
file that wires Compound's session context in, and the harness's own command
that lists what it loaded. A fact nobody verified says `unknown`.

```sh
compound harness map                    # every harness, each fact with its file
compound harness map --harness opencode # one harness
compound harness map --json
```

For the Claude family the map also lists the homes found on this machine: the
default home, other signed-in seats, and model lanes. They are found at run
time from the hook plan's lane homes, the lane registry file (`LANES_JSON`, or
`adapters/_lib/lanes.json` in the working repository) and the folder those
homes share; no list of homes is kept in Compound.

`compound harness check` proves the map against the machine. It prints one row
per fact (`PASS`, `FAIL`, `INFO` or `UNKNOWN`) with the file to fix, and exits 1
on any `FAIL`:

- **Context route.** The wiring file must exist, hold Compound's hook or plugin,
  and, where the harness can say so, the harness must report it loaded
  (`codex features list` for Codex hooks, `opencode api GET /api/plugin` for the
  OpenCode plugin). A file that only exists never passes; a harness that does
  not answer leaves the row `UNKNOWN`. A hook line whose program (its first
  word) is not an executable file fails and names that program. oh-my-pi cannot
  report what it loaded, so its row is `UNKNOWN` ("wired, not verified").
- **MCP servers.** `~/.claude.json` is the owner list for the Claude family. A
  signed-in seat whose list differs fails (it converges at its next mirrored
  launch); a model lane that differs is `INFO`. A model lane's own list is the
  file the launcher generates in its home at each start
  (`<home>/switchback-mcp.generated.json`), and its row names that file; a lane
  without one is read from its `.claude.json`. Every active harness that
  supports MCP must run the `compound` server. A server one family runs and
  another does not is `INFO`, with both files.
- **Claude permissions.** A home in bypass mode with an empty or missing
  `permissions.deny` fails; each row also says whether the pre-tool hook is
  absent, record-only or blocking, read with the hook plan's own reader, and a
  lane home the hook plan hooks names the plan's install command, so this check
  and `compound hook install --check` agree.
- **Skill adapters.** Each rendered skill adapter must open with strictly valid
  YAML frontmatter.

```sh
compound harness check                     # every harness
compound harness check --harness codex --json
```

## Governed execution and supervised sessions

### First model route

Managed hook registration and governed model execution have separate setup.
A healthy fresh home can have working hooks but no model-route authority.
Your chosen harness must already be installed and authenticated; Compound also
needs metadata matching its executable, provider/model route, permission posture,
and any declared capacity source.

Inspect the current authority without contacting a provider:

```sh
compound route model-capabilities --json
compound route lane-projection --harness codex --json
```

For Claude Code, use `--harness claude-code`. If the authority is absent, these
commands report the missing `registries/model-capabilities.yaml`. Use your
setup's existing model-capability manifest for the executor you intend to run:

```sh
compound route import-model-capabilities /absolute/path/to/your-model-capabilities.yaml
```

Importing enrolls that configuration in Compound's model-router authority; it
does not install a harness, authenticate an account, or call a model. The
[synthetic manifest](../fixtures/route/model-capabilities-tuple.yaml) shows the
format for integrators; it is not a working provider configuration. If you do
not have a manifest for your actual executor, stop model setup here and use the
local-command demonstration in [Getting Started](getting-started.md#2-orient-on-your-repo)
until that configuration is available. Do not import a synthetic fixture to
make readiness pass.

Once the harness has created and claimed the bounded task, check that work's
context and the intended executor's configuration:

```sh
compound harness readiness --harness codex --workspace /absolute/project --work <claimed-work-id> --json
```

Use the same runtime home, chosen harness and real project directory as the
claimed work. Resolve the reported prerequisites before launch. This is a
read-only readiness check, not a provider authentication test or permission to
execute. Without `--work`, task-context readiness remains unproven.

The registry says what a harness can do; `compound://registries/model-router`
owns the executable lane tuple used to run it. A tuple binds the harness id,
wrapper aliases, requested provider route, optional `provider_route_kind`,
permission posture, and optional capacity source. The two explicit route kinds
are `provider_class` (compare the selected route with the launch owner's
`provider_lane`) and `direct_model` (compare it with the launch owner's concrete
`route`); Compound never infers the kind from route spelling or model identity.
Legacy tuples without the field remain valid for delegation that does not select
an owner launch profile. `--launch-profile` fails closed until the tuple
authority publishes a known kind. Compound resolves the tuple before moving work
to `running` and re-resolves it immediately before RunAttempt mint. An unknown
or ambiguous tuple, missing wrapper, invalid posture, stale/exhausted declared
capacity, or launch-profile tuple missing an explicit route kind leaves the work
`claimed` and creates no execution RunAttempt.

Current spawned bindings and launch snapshots use paired v0.2 schemas. The
reader preserves paired v0.1 launch records created before route-kind identity
was persisted, but never upgrades them by inference or accepts a mixed-version
downgrade as a new admission.

Run a bounded task inline:

Delegation readiness also checks the Claude-family adapter's declared capacity
using its read-only process-start revalidation. Expiring, exhausted, or unknown
capacity cannot report ready when inline execution would refuse it. The preview
records no refusal evidence or RunAttempt and grants no permission to launch;
execution still revalidates the live authorities immediately before starting. For
tuple-backed lanes, readiness compares the adapter's revalidated executable,
model, provider route, harness, and lane with the selected request: rotation
between reads cannot report capacity for a different tuple as ready. Raw Claude's
non-tuple command normalization remains unchanged.

Check a particular work item's configuration and immutable context with
`compound harness readiness --harness claude_minimax --workspace /path/to/project --work <work_id> --json`.
The command resolves the canonical executor tuple and reads the selected work;
it neither claims nor launches it. Without `--work`, context readiness remains
unproven; missing or mismatched work context never becomes ready by inference.

```sh
compound work advance <work_id> --to running --execute \
  --harness claude_minimax --workspace /path/to/project \
  --prompt "implement the claimed slice"
```

The governed inline rail accepts exactly one `claimed → running` execution
reservation, compare-and-setting the claimed state, PolicyDecision, and last
ActionIntent after workspace/preflight resolution. For Claude-family adapters
an omitted permission mode resolves to
prompt-free `bypass` only when the prospective PolicyDecision allows the
advance, the build autonomy halt is clear, and the permission posture plus
mutation-blocking hook have one current revision each. Explicit `default`,
`acceptEdits`, and `bypass` require the same evidence; `acceptEdits` is never
chosen automatically. Missing or stale authority resolves to read-only `plan`.
For every Claude-family mode the rail re-resolves the model lane tuple,
executable, and declared capacity; mutation modes additionally revalidate the
exact harness-bound permission/hook authority tuple and halt at the
process-start boundary. Every governed adapter checks its exact running state,
PolicyDecision, and last ActionIntent immediately around `cmd.Start`, then uses
the same three-field compare-and-set when finalizing. Drift, revocation,
exhaustion, or a newly engaged halt terminalizes the attempt without starting
the child, while a later reservation change preserves the newer lifecycle
generation byte-for-byte. The CLI explicitly reports that the durable refused
attempt is reverse-linked only by `work_id` and `action_intent_id`; it never
mints a same-state policy/action generation merely to manufacture a forward
link. The RunAttempt durably records immutable, content-free event sidecars
beneath `run_attempts/launch/`: `prepared` before `cmd.Start`, then exactly one
terminal disposition: `committed` after success or `start_error` when the
callback returned an error before a successful start. Prepared-only and
committed stale launches remain ambiguous; an exact content-free `start_error`
may be recovered as side-effect-free.
Readers materialize `LaunchLifecycle` from those sidecars; the v0.1 main JSON
does not carry the evidence, so an old whole-record decoder cannot erase it.
Malformed or mode-unsafe sidecars on a valid `ratt_*` never disappear from a
successful directory walk: list returns the readable partial set with a typed
unreadable error, sweep counts the affected ids as scanned/skipped/unreadable,
and doctor names them instead of claiming every attempt is terminal. The
operator-facing list and sweep commands emit their readable/partial result
before exiting nonzero; public errors name attempt ids without rendering the
private underlying path cause.
The canonical per-attempt lock spans the callback, while the legacy
`lock/runattempts.lock` fence is held only around short main-JSON transactions.
A start-capable caller must enter that boundary before its external side effect;
this includes both direct harness `cmd.Start` and delegated session `Create`.
A stale current-version sweep therefore cannot abandon an attempt and then let
its child start, and one slow launch does not block unrelated heartbeats or
terminalization.
If delegated `Create` succeeds but later evidence attachment fails, cleanup
terminalizes only after it proves the owned session stopped. A session that
cannot be stopped remains visible as a live binding with its lock and
non-terminal attempt intact; recovery forward-links that attempt through the
same-state WorkEnvelope advance when possible, and returns both the live
binding and an explicit error when the forward link itself cannot commit.

The sidecar boundary is a one-way home-runtime cutover. Before the first
sidecar-backed launch, stop pre-sidecar Compound processes and sweepers; do not
run an older binary against that home afterward. The legacy fence safely drains
an in-flight v0.1 JSON writer, but an old sweeper does not know the per-attempt
launch lock and is not supported in a rolling old/new mix. Every Claude-family
execution RunAttempt persists the resolved mode, actual running PolicyDecision
id, and exact authority revisions.

Delegated tmux mutation is experimental and unsupported in the v0.1 product
contract. The supported governed execution path is `compound work advance
--execute`. For private experiments, every process must opt into delegate
mutation explicitly; status and attach remain read-only:

```sh
compound work delegate <work_id> --harness claude_qwen \
	--experimental-delegate-mutations \
  --workspace /path/to/project --prompt "process the remaining batch"
compound work delegate status <work_id>
compound work delegate progress <work_id> \
	--experimental-delegate-mutations \
  --done 12 --empty 2 --failed 1 --remaining 5
compound work steer <work_id> --experimental-delegate-mutations \
	--text "finish the current item, then stop" --enter
compound work attach <work_id>
```

A raw command after `--` replaces only the executable. It cannot bypass tuple
existence, provider attribution, or capacity admission. RunAttempt stores the
requested tuple separately from observed `model_id`/`provider_route`; those
observed fields remain empty until route evidence attests what actually ran.
The console reads the same binding and RunAttempt, including cumulative
done/empty/failed/remaining progress.

Idle schedulers are not supported clients of delegated mutation in v0.1. A
supported scheduler must enter through `work advance --execute`; private
experiments may select lanes from Compound's capability route plan and invoke
the explicitly gated delegate surface. Provider thresholds, wrapper tables,
STOP files, local attempt logs, and task receipts do not belong in the
scheduler. A terminal delegated experiment still closes through the same
WorkEnvelope Receipt + Transition chain as an interactive run.

<a id="agent-agnosticism-proof"></a>
## Cross-harness continuation and its limits

Compound preserves work lineage and evidence across supported harnesses; each
executor still needs its own [configured route](#first-model-route). The
[installed acceptance drill](../scripts/installed-release-acceptance.mjs)
exercises interruption and resume with a synthetic Codex-compatible worker,
as described in the [release guide](release.md). It does not
establish Claude-to-Codex model handoff or guarantee that every task's ContextPack
contains all necessary context. Verify the receiving executor's actual
continuation outcome.

## Troubleshooting

| Symptom | Fix |
|---|---|
| `compound: command not found` in hook | Ensure `~/.local/bin` is on PATH |
| Hook returns empty context | Run `compound home doctor` — home may not be initialized |
| Policy always denies | Check `compound policy operator-authority` — operator state may not be imported |
| ContextPack has no memory | Run `compound memory doctor` — memory may be empty (expected on fresh home) |
