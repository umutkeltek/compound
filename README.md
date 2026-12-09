# Compound

Coding agents forget. A new session does not know what you decided yesterday. It redoes work that
already happened and asks you the same question again. Compound keeps your goals, decisions, work
and evidence in local files, so the next session starts from what is already known.

**Status: public alpha, version 0.1.4.** One user, one machine, plain files. Compound works with
Claude Code, Codex, OpenCode and oh-my-pi. Compound does not yet prove that your later work got easier.

## Install (one line; macOS on Apple chips, Linux on x86-64; not Windows)

**Not a terminal person?** Start with [Compound in plain words](docs/plain-guide.md). It says who can
use Compound, what it records, and the sentence that asks your assistant to explain the install before
anything runs.

```sh
curl -fsSL https://raw.githubusercontent.com/umutkeltek/compound/main/scripts/get.sh | sh
```

**In Claude Code, instead of that line:** type the chat commands `/plugin marketplace add umutkeltek/compound`, then `/plugin install compound@compound`, then say "set up Compound"; the assistant asks before it installs the program ([details](docs/harness-wiring.md#claude-code-plugin)).
A real chat ran with Claude Code 2.1.332 on macOS: the assistant received the plugin's note, and one chat gave one record. In the desktop app, use [the plugin screen](https://code.claude.com/docs/en/desktop.md#install-plugins); not tried here yet.

This works on macOS 15 or newer with an Apple chip, and on Linux on x86-64 (Intel or AMD
64-bit). Windows is not supported yet. You need no Go, no account and no cloud service. The script:

1. downloads the newest release and checks its signature and checksums; if a check fails, it
   installs nothing;
2. puts `compound` in `~/.local/bin` and creates `~/.compound`, the folder where Compound keeps
   everything;
3. connects each supported coding agent it finds (Compound calls an agent a *harness*) and prints one
   line per agent: wired, already wired, or not found;
4. tells you what it changed and how to undo it.

The script is short: [read it first](scripts/get.sh) if you like. Building from source, pinning a
version and installing on a machine with no network are in
[Getting started](docs/getting-started.md). What you get right after the install, and how to turn
each part off, is in [Your first ten minutes](docs/first-ten-minutes.md).

Wiring adds hooks: commands the harness runs at fixed points in a session, such as session start.
Your other settings stay as they were.

| Harness | Available from | What `compound init` writes |
|---|---|---|
| Claude Code | v0.1.1 | hook entries in `~/.claude/settings.json` |
| Codex | v0.1.1 | hook entries in `~/.codex/hooks.json` |
| OpenCode | v0.1.2 | a plugin file, `~/.config/opencode/plugins/compound.ts`, which OpenCode loads on its own |
| oh-my-pi | v0.1.2 | a hook file, `~/.omp/agent/hooks/pre/compound.ts` |

If no harness is installed, `compound init` prints `No supported harness found.` and names the harnesses
that version supports. Install one, open it once, then run `compound init` again.

Now start your harness in any project, the way you always do. At session start, Compound tells the
agent how to get a briefing for its task. While the agent works, Compound records each tool call.
When the session ends, Compound writes a receipt: the record of what the session did. OpenCode has
no session-end event, so OpenCode sessions get the briefing and the tool record but no receipt.
Compound sends nothing anywhere; what it keeps is in `~/.compound`. The agent reads your rules
and notes into the chat, and the chat goes to the agent's company as always.

- `compound receipt last` shows what the last session did.
- `compound orient --harness claude-code --brief`, run in a project folder, shows what the next
  session there is told at its start: your rules and the newest handoff.
- `compound init --check` checks the setup again. It changes nothing, and exits 1 if something still
  needs `compound init`.
- `compound hook uninstall --harness claude-code` removes Compound's hooks and leaves the rest of
  your settings alone. It also accepts `codex`, `opencode` and `oh-my-pi` (the last two from v0.1.2).
- `compound help` shows the short list of commands.

## What it is not

- **Not a cloud service.** Compound needs no account or server. Your harness keeps its own login.
- **Not multi-user.** One trusted OS user on one local disk. Shared or remote setups are unsupported.
- **Not a guard by default.** Hooks record what the agent does. They do not replace your harness's
  own permission settings.
- **Not an agent.** Your harness does the work. Compound gives it context and keeps the record.

## How it works

Your harness calls Compound at fixed points in each session, through the hooks `compound init`
installed.

1. **Session start.** The agent learns how to ask for a briefing on its task (`compound orient`):
   the rules, the decisions you recorded, and what was left out and why.
2. **During the session.** Each tool call is recorded as evidence.
3. **Work that spans sessions** gets a work item: one job with an owner and a test for done. A later
   session can pick it up instead of starting again.
4. **Session end.** Compound writes a receipt: what changed, and where the transcript is. The
   session start asks the agent to save a handoff before it stops: what was decided and what is
   left to do. The next session in the same folder is shown the newest handoff when the start text
   has room. `compound handoff show` prints it at any time, and
   `compound orient --harness claude-code --brief` prints the whole start text. Unattended
   (enforced) sessions do not get it at session start.

Nothing becomes a shared fact on a model's word alone. As `compound init` installs it, Compound never
asks for your approval before an action: your harness's own permission settings decide what waits for you.

## Day to day

- Work in your harness as usual. Give the agent one goal and its limits.
- To keep a decision for later sessions, ask the agent to record it, or record it yourself:
  `compound handoff write --decided "Tasks stay in one JSON file"` keeps it for this folder, and
  `compound rules add --section "Already decided" "<one line>"` keeps it for every project. The
  next session is shown both at its start.
- For a job that spans sessions, ask the agent to track it as a Compound work item.
- `compound workbench` shows open and finished work.
- `compound init --check` is the short setup check. `compound doctor` is the long report: it also
  checks harnesses that are installed but not wired.
  `compound home doctor` checks the Compound home.
- `compound home backup` saves your Compound home to one archive. Restore and upgrades are in
  [Recovery](docs/operations/recovery.md).

## Supported Scope (Public Alpha)

- **One user, one machine.** One trusted OS account on a local disk. Shared homes, servers, teams
  and remote access are not supported.
- **Plain files.** State lives in `~/.compound`, or in the folder you name with `--home` or
  `COMPOUND_HOME`. Compound never picks up a `.compound` folder from a parent directory
  (an ambient ancestor folder) on its own. Files are the only storage backend.
- **Hooks observe.** In Claude Code, Codex and OpenCode they record and never stop the agent. The
  oh-my-pi hook file can block a tool call that Compound's policy denies. No setup counts as a
  guard without behavioral proof for that exact setup.
- **The dashboard is optional and read-only.** It needs a source checkout, Bun and Node 20+.

The full boundary, with the gaps that are still open, is in
[docs/security/supported-scope.md](docs/security/supported-scope.md).

## Learn more

- [Getting started](docs/getting-started.md): verified install, harness wiring, one job walked
  through by hand, daily use.
- [Harness wiring](docs/harness-wiring.md): what each hook does, harness by harness.
- [Memory quickstart](docs/memory-quickstart.md): optional semantic search over your docs.
- [Dashboard](docs/console.md): the optional local web view.
- [The placebo test](docs/placebo-test/README.md): a blind on/off trial for anything you load into
  your agent, with the run that changed how Compound starts a session.
- [Where were we?](docs/where-were-we/README.md): what a brand-new session knows after the last one,
  tested with two agents, and the prompt that makes the answer the same for both.
- [Skills for your agent](skills/README.md#for-your-own-work-optional-bundles): two optional bundles,
  working methods and a product pipeline. `compound skills list` shows them, and
  `compound skills install <bundle>` adds one to Claude Code.
- [Repository map](docs/overview.md#what-is-in-this-repository): what each top-level folder holds and who it is for.
- [Support policy](SUPPORT.md), [security policy](SECURITY.md) and [changelog](CHANGELOG.md).

**For contributors:** build and test rules are in [CONTRIBUTING.md](CONTRIBUTING.md). How Compound
is built, where its state lives, the command map and project status are in
[docs/overview.md](docs/overview.md).

## License

Apache License 2.0. See [LICENSE](LICENSE).
