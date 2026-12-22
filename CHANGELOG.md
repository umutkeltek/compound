# Changelog

All notable changes are recorded here. Compound follows semantic versioning
for tagged releases, subject to the public-alpha compatibility policy in
[`SUPPORT.md`](SUPPORT.md).

## [Unreleased]

### Fixed
- In Linux containers with a very high open-file limit, checking whether a work folder is still in use could take
  minutes, so Compound refused to retire it. The check now takes well under a second there.

## [0.1.5] - 2026-12-22

A faster and quieter Compound. The checks that run while your assistant works do less, the first briefing can come
by itself, and what the assistant is shown about earlier work is chosen better. A new working method helps you say
how much checking a task deserves.

### Added
- An optional first briefing. With `prompt_briefing: true` in `config/home.yaml`, Claude Code gets the short
  `compound orient --brief` text once per chat, at the first message that is a real task. It is off by default.
  The steps to switch it on and off are in [Getting started](docs/getting-started.md#6-daily-use).
- A ninth working method, `right-amount-of-checking`: three levels of care for a task, four lines to put in a
  request, and when a second look is worth its cost. If you installed the methods before, say "Run compound
  skills install working-methods" to your assistant to get it.
- For scripts: `compound machine admit --kind build --holder NAME -- COMMAND` runs the command only when the
  computer has room, and returns its exit code. If there is no room, it runs nothing and exits 75. A stray argument
  that is not after `--` is now refused.
- `compound browser guard` runs the `agent-browser` or `browse` program and masks card numbers, expiry dates and
  security codes in its output. It is used only where you call it; other browser commands are not masked.

### Changed
- Less waiting. Slow rebuilds of Compound's own summary files now run in the background instead of inside a step
  of your assistant. `compound orient`, `compound doctor` and the per-step checks read less and do independent
  parts at the same time. The gain grows with the size of your Compound home; a new home was already quick.
- A briefing that has to be shortened keeps its best matching notes, shows an out-of-date warning beside a note
  instead of in place of its text, and leaves finished jobs out of the unfinished list.
- The example answers in `compound rules questions` now show how to keep an assistant to the task and how often to
  run tests.
- `compound rules add` and `set` use the heading names and section numbers in your rules file. Both refuse an
  unknown section.
- The standard instructions Compound writes for assistants are a little shorter.
- Only the installed program, `~/.local/bin/compound`, can change the settings of your real assistants, so a test
  copy in another folder cannot do it by accident. The installer makes a link there when you chose another folder
  with `GOBIN`. See "Other folders" in [Getting started](docs/getting-started.md#option-a-prebuilt-binary).

### Fixed
- Three places where a new user's assistant got stuck on the first day: how to save a decision, the exact
  `compound orient` command, and two false warnings from `compound doctor` right after an install.
- In oh-my-pi, a search over the whole disk (`find`, `fd` or `bfs` from the top folder) is stopped and the assistant
  is told why, because it can slow the computer down for a long time. In Claude Code, Codex and OpenCode, Compound
  does not stop it.
- OpenCode is given time to start before its plugin is called missing, and more small OpenCode chats are read
  each time. Codex history is read when one of its database side files is absent.
- Private items are refused in a search lane that is not marked private.
- Backups handle files that change or disappear while the backup runs.
- Clearing away a finished git worktree now works with git older than 2.44, the version Debian 12 and Ubuntu 24.04
  come with. Before, it stopped before the last step and kept the branch.
- With git older than 2.43, a question about a branch that is already gone no longer stays in the list of things that
  need you.

## [0.1.4] - 2026-12-03

Compound can now be added to Claude Code as a plugin; the steps to add it follow right after this release is out.
With the plugin, each chat is recorded once, and when the program is missing the assistant asks you before it sets anything up.
A long rules file now reaches every chat by its headings, `compound rules show` prints one rule, and `compound ask` answers more questions.

### Added
- A Claude Code plugin, `compound` (folder `plugins/compound`). Once this release is out, it can be added from
  Claude Code's plugin screen. Its hooks run a small launcher that passes each event to the installed `compound`
  program with `--source plugin`; it adds the `working-methods` and `product-pipeline` skills and a `compound-setup`
  skill. When no usable program is found, the launcher tells the assistant once per Claude profile (once per
  version for a program that is too old) to ask before setting anything up; it never downloads anything itself,
  and the setup skill runs each step only after the one before it worked. A real chat ran with Claude Code 2.1.332
  on macOS: the assistant received the plugin's note, and one chat gave one record. The desktop app and Cowork are
  not tried here yet.
- One connection at a time, per event: a plugin call does nothing for an event that the direct connection
  (user or project settings) already has, so a chat gets one receipt and each tool call one record. The plugin's
  state belongs to one Claude profile. `compound init --plugin` sets up the data folder, saves the choice and
  connects nothing, no other assistant either; plain `init` respects it, and otherwise writes none for 7 days after a plugin chat, unless Claude
  Code's own records say the plugin is switched off or removed. `compound init --check` and `compound doctor`
  report Claude Code as connected through the plugin. `compound hook uninstall` with no assistant named also turns the
  plugin off in every Claude profile (`--harness claude-code`: only this profile), and fails when it cannot;
  `compound init --plugin` turns it on again. The launcher always exits 0, so the plugin never stops a tool call.
- When the rules file is longer than the session start has room for, every heading and every rule still reach the
  chat: short rules whole, long ones cut and ending in a pointer such as `[2.1]`. `compound rules show 2.1` prints that
  one rule whole and `compound rules show 2` its section.
- `compound ask` answers a question that no entry of its list matches from what Compound already recalls (the rules,
  the memory notes) and names the command that shows the source.

### Fixed
- `compound orient --brief` no longer stops with a crash on a rule part whose line is 344 to 363 bytes long; such a
  part is served whole.

## [0.1.3] - 2026-12-02

Install Compound with one line, and the next session starts from where the last one stopped: what was decided
and what is left to do. A new home starts with a rules file and eight starter lessons, keeps light step records
(names and fingerprints, not the text of your documents), and turns off with one command. `compound help` prints a
short list of first commands, the working methods come as skills, a plain guide explains Compound to people who
never open a terminal, and the documented check of a downloaded release is corrected.

### Added
- A one-line installer: `curl -fsSL https://raw.githubusercontent.com/umutkeltek/compound/main/scripts/get.sh | sh`.
  It downloads the newest release, checks the signing key, the signature and the checksums, installs nothing if a
  check fails, runs `compound init`, and prints a short summary. `COMPOUND_VERSION` pins a release and
  `COMPOUND_GET_DIR` installs from files copied to a machine with no network.
- A first chat that is not empty. `compound init` writes a rules file (`config/operator-model.md` in the Compound
  home) from a template when there is none, and every connected assistant reads it when a chat starts. Until you
  write your own rules, the template tells the assistant to ask for your yes before spending money, sending or
  publishing in your name, deleting or overwriting files that existed before the chat, or doing anything that
  cannot be undone; it is an instruction, not a lock.
  The start text also tells the assistant where a decision, a fixed mistake and the state of the work go, offers to
  fill the rules while the file is still the template, and names the full path of `compound` when the bare name does
  not reach this program. `docs/first-ten-minutes.md` says what a new user gets and how to turn each part off.
- `compound rules show|questions|set|add`: `questions` prints five plain questions that fill the rules file;
  `set --section N --stdin` replaces one section and `add --section N "<line>"` adds one line, each keeping every
  other byte of the file. A missing section heading is added at the end of the file. They refuse a read-only file
  and a file whose sections cannot be told apart (an underlined heading, a code block, HTML comment or raw HTML block
  that is never closed); a heading inside a code block, an HTML comment or a raw HTML block is text, and a section
  ends before a comment or block that holds such a line, so a section the person commented out stays as it is.
- Eight starter lessons: general tips an assistant sees before matching shell and git commands, turned on by
  `compound init` when the home has no lessons yet. The person's own lessons come first and are counted apart.
  `compound memory lesson starter list` shows them and `compound memory lesson starter off` turns them off.
- One way to turn Compound off: `compound hook uninstall` with no `--harness` disconnects every assistant it is
  connected to, and `compound init` connects them again. `compound help` and `compound ask "turn off compound"`
  name it, and `compound init` prints it.
- Light step records for new homes. A new home keeps, per step of the assistant, only short single-line names
  (tool name, time, chat id, folder, file paths, search pattern, web address; at most 400 bytes each, lists of at
  most 50) and the beginning of each command, up to the first quoted text or `<<`, at most 120 bytes of its first
  line. Any other text (what was written to a file, what it replaced, a notebook cell, a message, an odd property
  name) is kept only as its size, plus a sha256 fingerprint when it is 32 bytes or longer. Step record day files in
  `observed/hook-spool/` older than 30 days are removed by the hooks; only regular files, and nothing when the
  folder is a link. `compound init` saves this setting for a home that holds no step records yet, also one the
  install script made. A damaged `config/records.json` records light and removes nothing. A home that already holds
  step records keeps full records, unchanged, until its owner switches. Compound's own session log (no document
  text) is not trimmed. New verb `compound records show|light|full|steps [--keep-days N]` (one verb per call; also
  `compound init records ...`); `compound init` prints one line naming the active kind. Switching does not rewrite
  old records.
- `compound help`, `compound --help` and `compound -h` print a short list of the first commands to stdout and exit 0.
  `compound help --all` prints every command. An unknown command prints two lines that point at both.
- `compound handoff write|show`: a handoff is what a session decided and what is left to do. The session start asks
  the agent to save one. The next session in the same folder is shown the newest one when the start text has room;
  `compound orient --brief` and `compound handoff show` print it at any time. Unattended (enforced) sessions do not
  get it at session start. Handoffs are kept per checkout under `observed/handoffs` in the Compound home and are
  part of `compound home backup`. A fresh home's session start no longer points at an empty door map or
  capability graph, and it names the full path of `compound` when the program is not on the PATH.
- `skills/working-methods/`: an optional bundle of eight plain-language skills for anyone who hands work to an AI
  assistant or agent (one rules file for every agent, plain writing, what may interrupt you, maker-critic-check,
  a spend gate script, saving what the work taught, when to add a second agent, judgment rules). The
  architecture doctor's doc-leak check refuses common written forms of money amounts, e-mail and IP addresses,
  private host names (`.local`, `.internal`, `.lan`, `.home.arpa`, `.ts.net`), personal home or drive paths and
  phone numbers in that folder; a plain number with no currency is not read as money.
- `compound skills list|install|remove`: the `working-methods` and `product-pipeline` bundles are built into the
  program, so a user who has only the installed program can add them. `install <bundle>` writes each skill folder,
  with its templates and scripts, into Claude Code's personal skills folder (`~/.claude/skills`, or `skills` under
  `CLAUDE_CONFIG_DIR` when that is set); `--dir PATH` writes the plain files to any folder. A list of what it wrote
  (`.compound-skills.json` beside the skills, saved before each write) lets it never overwrite or delete a file or
  folder it did not make, and `remove` leaves a file you changed after the install; its summary counts the files it
  removed and names the skills it kept. A run that stopped part way is finished by the next `install` or taken out
  by `remove`; a half-written temporary list is named, with the advice that deleting it is safe. It touches nothing
  behind a link inside the skills folder (a linked skills folder itself is fine), and a second run at the same time
  waits, then says one is in progress. For other agents it prints where the plain files are. The build ceremonies
  in `skills/` are not offered.
- `docs/plain-guide.md`, "Compound in plain words": a short guide for people who use an AI assistant for office
  work and never open a terminal. It first says who can use Compound (computer, assistant, cost, a shared login),
  what Compound records for each step the assistant takes and what installing changes (every supported assistant
  found is connected). Only then does it give the sentence to paste: the assistant downloads the install script into
  a file, says where it saved it, reads and explains that file, and asks; the reply "Yes, run the copy you just
  read." runs that same file. Then come a check the reader does alone (save a note, read it back in a new chat),
  what to say for notes, rules and records, turning Compound off for every assistant at once, and removal only after
  the assistant lists what it would delete. The README's "Not a terminal person?" pointer stands above the install
  command, its install heading names the supported systems, "Everything stays in `~/.compound`" now says that the
  chat still goes to the agent's company, and "Irreversible actions stay with you." became an exact sentence: as
  installed, Compound never asks for approval before an action; the harness's permission settings decide.
- A stranger check, `scripts/stranger-check.mjs`, in the test suite and in release acceptance: it installs the
  built program in a new home twice, with and without its folder on the search path, sends the hooks that
  `compound init` wrote, and fails when the first chat's start text is empty, confusing or names a command that does
  not run.
- A repository map in `docs/overview.md` (one line per top-level folder, with who it is for). The maintainer's
  own operations code and internal history (a disk watchdog, a vault-session bridge, an activity sensor, old release
  run records, dated journals and internal notes) left the public tree, and `compound release export-public` refuses
  a tree that contains the private `operator/` folder.
- `compound finding record` takes an optional typed knowledge block (`--kind`, `--by operator --quote --source`,
  `--certainty`, `--facet dim=value`, `--scope`, `--when`, `--review-by`, `--outcome`, `--supersedes --correction`,
  `--contradicts`, `--supports`) and refuses notes that break who-may-say-what before writing anything. Such notes
  are shown in `compound orient --brief` (cap 7,500 bytes, 1,500 of them for these notes) and in
  `compound memory prompt-check` as labelled evidence with the reason each was shown. New verbs: `finding history`,
  `finding recall`, `finding served`, `finding reindex`, `finding list --knowledge`; `orient --facet`;
  `finding show` prints a note's knowledge block and current status, also for an outside feed line. ADR-0018.
- A knowledge note is shown only when it shares a tag with the work, is one hop from such a note, or meaning admits
  it; shared words alone no longer show a note in a brief or prompt-check.

### Changed
- `compound init` and `compound hook install` write the program's full path into the OpenCode plugin and the
  oh-my-pi hook file, as they already did for Claude Code and Codex, so those hooks run when the program's folder
  is not on the PATH. The plugin falls back to the PATH and the hook to `~/.local/bin/compound` when that file is
  gone. The files move to `opencode-plugin@2` and `oh-my-pi-hook-shim@3`; `compound init` refreshes earlier
  versions in place, and `compound doctor` checks against the file `init` would write.
- A rule quoted in the session brief carries its section heading. A rule cut to fit ends with
  "… (cut: read the whole rule with `compound rules show`)", and one part of a longer rule says so, so a restriction
  at the end of a rule is never dropped without a sign. A rule that fits is quoted as before.
- `compound ask` names `compound handoff write` for "save a note for next time" and `compound home where` for
  "where is compound's folder", and finds the rules, turn-off, reconnect and skills commands from plain questions.
- `compound home doctor` on a release build no longer requires Go: Go is only needed to build from source. An
  optional check that is absent prints `not installed (optional)` instead of `MISSING`. Source builds print as before.
- The release installer keeps the home check output to itself and prints one line, `home check: ok`; it shows the
  full output only when the check fails. Its `next:` block names `compound init` first.
- Release notes are the version's section of this changelog, the one-line install command and the verification
  facts. The publisher stops before it transfers or creates anything when the section is missing.

### Security
- The documented download check could be passed by a crafted `allowed_signers` file: the fingerprint was taken
  from the file one way and `ssh-keygen -Y verify` read it another way, so a file with the right fingerprint could
  still let a different key's signature pass. The installer and the documented steps now take the one key from
  the file, check its fingerprint, and verify the signature against that pinned key itself. Releases 0.1.1 and
  0.1.2 are not changed, and their files were not affected.

## [0.1.2] - 2026-11-29

Four harnesses from one `compound init` (Claude Code, Codex, OpenCode and oh-my-pi), a memory that
can be browsed as a tree and corrected, a shorter session brief, and a long list of fixes that
make commands refuse bad input instead of guessing.

### Release verification
- The installed-artifact acceptance now exercises ambiguous ordinary decision statuses, unknown
  maintenance flags with a byte-for-byte home snapshot, failing home-doctor exits, and all four
  documented harness setup commands in isolated profiles. It runs against the packaged executable.
- Existing release tags and artifacts stay immutable; v0.1.1 is unchanged.

### Added
- `compound retention pack --class artifacts|memory-candidate-archive` packs files older than the
  class floor (30 days; in the archive class counted from the later of the content change and the move in) into
  one tar bundle per day under `archives/packs/<class>/`, with an index of offsets and SHA-256 sums
  and a 256-way lookup. It is a dry run unless `--yes`, and the dry run reports exact store entry
  counts before and after. Each bundle is read back member by member and compared by SHA-256 before
  any original goes; a commit journal lets the next run finish or roll back an interrupted one, and
  one run per class holds a lock. Artifact store and artifact reader reads, verify, materialize and
  put, and operational archive restore and archive-history, resolve packed files transparently. A
  file present both loose and packed with no commit in progress fails loudly. Packed archive history
  is read-only: restore-history refuses a packed entry and names its bundle. Home backup, verify and
  restore carry bundles unchanged, so the backup entry count drops by the packed files.
- `compound retention compress --class events-segments` gzips sealed event segments older than the
  class age floor (30 days) in place, as `<day>.jsonl.gz`. It is a dry run unless `--yes`, and the dry
  run reports exact bytes before and after. Each segment is verified (full SHA-256 of the inflated copy)
  before the plain file goes, every step is journaled to `state/retention-receipts/compress.jsonl`, and an
  interrupted run is finished or rolled back by the next one. A family's newest segment and recent days
  stay plain. Every event-store reader reads compressed segments transparently, keeping indexes, scan
  cursors and recorded segment coordinates; one segment present in both forms fails closed. Home backup,
  verify and restore carry compressed segments unchanged.
- `claude_unattended` (installer label `claude-unattended`): a first-party Claude lane for unattended
  governed work that runs from its own launcher profile, like the provider lanes. `compound hook install
  --harness claude-unattended` writes a blocking PreToolUse (`--enforce`) and the other lifecycle hooks into
  that profile only; readiness, installed-hook authority, the governed roster gate and the doctor read the
  same profile. The interactive Claude Code config (`claude-code`) keeps its watch-only binding.

- `compound init` wires OpenCode and oh-my-pi as well as Claude Code and Codex. OpenCode gets one
  Compound-owned plugin file at `~/.config/opencode/plugins/compound.ts`, which OpenCode loads on
  its own; oh-my-pi gets its hook file at `~/.omp/agent/hooks/pre/compound.ts`. Both are refreshed
  in place when Compound owns them and never overwritten when someone else wrote them.
  `compound hook install|uninstall --harness opencode|oh-my-pi` work by name, and `init --check`
  reports all four harnesses. The `init` footer names the harness it just wired and says when a
  harness writes no session receipt (OpenCode has no session-end callback).
- `compound doctor` lists OpenCode and oh-my-pi in its hooks section when their config folder
  exists, and warns when an installed harness is not wired.

- `compound orient --brief` prints a plain-text brief of at most 6,000 bytes instead of the JSON pack (57-77 KB measured): the checkout's own facts from an optional `state/repo-briefs.json` projection, up to five task-matched memory lines, up to five capability offers with what to read or invoke, and the command for the full pack. Outside Compound's own repo it leaves out Compound's internal state. The orient instruction line and the session-start pointer now say `--brief`.
- `compound orient --brief` now has facts for a checkout that `state/repo-briefs.json` does not cover, which is every checkout in a new home. It prints the last session that ended in the checkout (time, tool calls, changed files, and the transcript path on a line of its own so it is never cut), and the last session that changed files when that is an older one. Both come from the session receipts Compound already writes, read from a fixed recent window, so an old session is not shown. A checkout with a projection entry prints exactly what it printed before. With no session recorded the line reads `no sessions recorded for this checkout yet`; a receipt store that cannot be read prints why.

- `compound memory tree build|check|find`: one generated tree over the note folders. The note
  files stay the record. The root index lists every branch within its byte cap, each branch gets a
  page, and a large topic gets its own page. The same notes always give the same bytes, only changed
  files are written, and a hand-written index is replaced only with `--adopt` after a kept copy.
  Every session start rebuilds the tree, so every harness finds the same index.
- `compound memory note-validity judge|show|mark|undo` records whether a memory note is still true
  (`current`, `replaced`, `partly` or `ended`). `judge` asks two models from two different
  providers and records a verdict only when both are sure and agree; `undo` pins a note current
  until it changes. A judged note is marked, never hidden, and the brief follows the verdict.
  `compound memory changes --since <time|Nd|Nh>` lists recent corrections first, then new or
  changed notes, and writes nothing.
- `compound memory prompt-check [--words] [--json] < message` reads one message and prints the open
  work items and memory notes that match it, in at most about 1,600 bytes. A short reply or injected
  text gives nothing. Open work counts only when its title or done-test shares at least three words
  with the message. It is a command for a per-message hook to call; Compound itself installs no
  per-message hook for Claude Code, and Codex keeps its full per-message pack.
- `compound orient --brief` also matches memory by meaning, not only by words, from an index built
  ahead of time with `compound memory meaning-index`. A slow or missing embedder falls back to word
  matching within its time budget and says so in one line. An optional note picker (a chat model
  behind an OpenAI-compatible address, configured in `config/memory-notes.yaml`) can add up to two
  notes to the brief; it never removes one, sends only note file names and descriptions, and is off
  unless configured.
- `compound machine admit|status|contain`: one reading of memory pressure, swap, disk, load per core,
  running simulators and builds. `admit` tells heavy work to start or wait (exit 75). `contain
  --apply --work <id>` stops orphan helpers, shuts idle simulators, lowers the priority of long CPU
  hogs and can restart a configured service whose memory keeps growing. Each step is a reversible
  governed action with a receipt and a rollback.
- `compound work close --acknowledge-failed` closes a completed work item that also holds an
  already-failed attempt. The receipt names the acknowledged attempt; the attempt itself is never
  rewritten.

### Removed

- `compound game`, `compound terminal`, `compound behavioral-lens`, `compound executor-lens`,
  `compound lens-modulate` and `compound intent`, with their packages. No script, skill,
  console page or scheduled job called them.
- The nine Gen-1 tombstone commands (`distill`, `scope`, `promote`, `build`, `reconcile`,
  `timeline`, `recall`, `pack`, `ledger`). They printed a pointer and exited 2; they are now
  unknown commands. Use `compound memory ...` and `compound distiller run`.
- The `sessions job plan|review|apply` code and the `credential exec|bind|list` code. Neither
  was ever reachable from the CLI.
- The experimental Postgres+pgvector store: the `compound store` command, `internal/store` and
  `internal/persist/pg`, and five module dependencies (pgx, pgvector-go, puddle, pgpassfile,
  pgservicefile). It was fenced off, unsupported, and had no caller. File is the only backend.
  `COMPOUND_STORE=postgres`, any other non-file value, and a leftover `COMPOUND_DSN` or other
  variable of that adapter are still refused instead of being served from files, and the
  refusal never prints the rejected value. ADR-0005 is marked superseded.

### Fixed

- Commands refuse input they used to accept and misread:
  - `compound work list` and `compound work show` open the store read-only. They used to create
    files in an empty home.
  - A single-value flag given twice (`--predicate`, `--by`, `--to`, `--outcome`, `--tip` on the work
    commands, `--holder` on `land-lease`, `--kind` on `machine admit`, and the `machine status` and
    `contain` flags) is refused with exit 2. One of the two values used to be dropped silently.
  - The work commands check their arguments before they open the store for writing, so a refused
    `work create`, `claim`, `advance`, `close` or `land-check` leaves nothing behind.
  - `compound work advance --execute --timeout ""` is refused before anything launches.
  - Every command with a fixed set of flags refuses an unknown flag.
- Recovery after an interrupted write: the event, activity, memory, review, registry, retention,
  notice, scheduler, hook spool, console and OpenCode installer paths now finish or roll back a
  half-done step on the next run instead of losing or duplicating a record.
- The console moved to patched Next.js 15.5.29 and React 19.1.10.
- A hook that fails open because its context could not be built now records which of three things
  happened and how long it took. The stored hook record carries `context_failure` (`build_error`,
  `late_completion` or `budget_timeout`) beside `breaker_tripped`, and the event's `duration_ms`
  holds the elapsed time. Every such record used to store `duration_ms: 0` and no cause, so the
  failure could not be read back afterwards. No error text is stored, and no budget changed.
- Provider-lane hooks (`claude-minimax`, `claude-zai`, `claude-qwen`) are installed, read by
  `compound doctor`, checked by the governed roster gate and reconciled from the profile the lane
  launcher actually starts. They used an older profile tree nothing started, so doctor and launch
  records reported blocking for lanes whose live profile was watch-only. A reinstall now keeps a
  lane's PreToolUse posture; a watch-only lane becomes `--enforce-governed`, which blocks only inside
  governed runs (the harness runner now sets `COMPOUND_RUN_ATTEMPT_ID` on every launch) and observes
  in the operator's own sessions. Doctor probes it both ways.
- `compound home doctor` in text mode now exits 1 whenever it prints a failing verdict. A global
  home inside a Git checkout printed the failing verdict and still exited 0, while `--json`
  exited 1. Both installers run this check before they publish, so an install into such a home
  is now refused instead of completing with a failing verdict.
- `compound home compact`, `home archive-history` and `home restore-history` refuse an unknown
  flag with exit 2. A mistyped `--dry-run` used to be ignored, so the command ran for real.
- The top-level help no longer says that `retention` never reclaims or that `presence` writes
  nothing: `retention apply`, `retention empty-trash` and `presence announce` are governed writes.
- Parity fixtures enforce the stated limits on `orient_expectations` (negative ceilings, canary
  and private-ref counts and sizes); the check existed and was never called.
- The console accepts every work id the CLI accepts. The trace view and the advance, continue
  and dispatch actions refused any id with an underscore, a capital letter, a dot, a dash or a
  colon, which is most named work; they now share one check with the CLI's rule.
- `compound architecture doctor` run from a linked worktree applies the operator's private
  leak-token overlays from the main checkout. A linked worktree never carries them, so the
  private-name pass was skipped before a landing and failed on main after it.

### Documentation

- `docs/getting-started.md` is now a setup guide, not release engineering. It covers
  prerequisites, install, first run, wiring all four harnesses, a first session, the step-by-step
  lifecycle demonstration and daily use. The release drill, installer journal internals, source
  install locks and pre-tag gates were cut; [`docs/release.md`](docs/release.md) covers how
  releases are built.
- The prebuilt and source install blocks now run in their own `sh`, so a failed check no longer
  closes your terminal. The source block also works from zsh: zsh had read `$TAG:r` in
  `refs/tags/$TAG:refs/tags/$TAG` as a modifier and fetched a tag that does not exist. The prebuilt
  block downloads only the files the installer reads.
- The prerequisites say where to get Go 1.27.1 or newer (go.dev/dl), since the Go that Debian 13
  packages (1.24) is older.
- The lifecycle demonstration saves each ID in a shell variable (`CTX`, `WORK`, `TRANSITION`) with
  a one-line `python3` reader. It names the field to copy (`.id`), offers a throwaway home, and marks
  every placeholder.
- The README, `SUPPORT.md`, `docs/overview.md` and the getting-started guide now say that
  `compound init` wires Claude Code, Codex, OpenCode and oh-my-pi. Each page names the file `init`
  writes for each harness, notes that OpenCode writes no session receipt, and gives the message
  `init` prints when it finds no harness. The stale line "OpenCode is observed only" is gone.
- `SECURITY.md`, `SUPPORT.md` and `CONTRIBUTING.md` are shorter and use plain words. CI and release
  details moved behind a pointer to `docs/release.md`. `docs/overview.md` no longer says prebuilt
  binaries are missing.

## [0.1.1] - 2026-11-07

Setup in one command, and the first release with prebuilt, signed binaries for
macOS (Apple silicon) and Linux (x86-64).

### Added

- `compound init`: the one setup command after `make install`. It creates the Compound home if it
  is missing, looks for Claude Code and Codex on this machine, wires the hooks of each one it
  finds, and prints one line per harness: wired, already wired, or not found. When `~/.local/bin`
  is not on PATH it prints the exact line for your shell; it never edits shell profiles.
  `compound init --check` only reports and changes nothing.
- `compound hook uninstall`: the reverse of `hook install`. It removes only Compound's hook
  entries, leaves every other setting and hook, and records the removal.
- `compound receipt last`: the newest receipt, meaning what the last session (or closed work
  item) did and where its transcript is.

### Changed

- `compound hook install --scope project` now wires the current project (its own `.claude`
  local settings file). Before, it wrote to the home folder unless `--base` was also given. `hook install` now refuses an unknown flag instead of ignoring it.
- `compound doctor` lists only the harnesses this machine has. It no longer lists provider
  profiles and private lanes that a fresh machine never had.
- Session start no longer opens with "Door map: none produced yet" when no door map exists.
- `make install` now names `compound init` as the next step, and the README first run uses it.
- The README is now a short page for a first-time reader: a six-line first run
  from the release tag, how it works, day-to-day use and the supported scope.
  The maintainer detail it held moved unchanged to `docs/overview.md`.
  `SUPPORT.md` and `SECURITY.md` now name the published `v0.1.0` tag.

## [0.1.0] - 2026-11-07

First tagged public-alpha release: a file-backed, single-user developer preview.

### Added

- Plain-language review cards for every needs_you item: a cardless core
  review artifact now gets a derived operator card stating what the record
  is, why it sits in front of the operator, and one concrete action —
  composed from the artifact's own payload (title clause, status, blocked
  reason, next action) by `reviewartifact.DerivedOperatorCard`, gated by
  the operator-card grammar and a new shared deterministic eighth-grade
  readability ceiling (`reviewartifact.GradeLevel` /
  `narrate.CheckScriptReadability`). The daily digest letter renders each
  needs_you group's card and self-gates on the same ceiling, degrading a
  too-dense card to a plain count-and-reply line rather than shipping
  jargon.
- A file-backed, single-user public-alpha support and security contract.
- A fail-closed vulnerability-disclosure gate, compatibility policy, and
  recovery procedure. Private reporting remains a pre-tag operational gate
  until its reporter-side route is verified.
- Private artifact custody and explicit custody diagnosis/repair surfaces.

### Fixed

- The generic "a new record needs your read" fallback card is gone. Queue
  loads re-derive cards for artifacts already on disk that carry the
  retired sentence, attention's last-resort needs_you group prose now
  states the decision and carries an unlock action, and narrate's
  malformed-fixture beat fallback names the queue instead of returning the
  generic line. Narrate acknowledgements dropped the "Recorded —" lead
  that pushed them above the readability ceiling.
- The breadth vector cache is now constructed whenever a compound home
  exists, instead of only when the embedder's dimension was already known.
  OpenAI-compatible embedders learn their dimension lazily, so models
  outside the static inference table (e.g. `qwen3-embedding`) silently
  skipped the persistent cache and re-embedded the whole corpus on every
  sidecar spawn, blowing the transport deadline and degrading breadth to
  lexical recall. Cache load already validates dimensions against the
  manifest, so construction no longer depends on them; the dimension
  inference table also recognizes `qwen3-embedding`, `bge-m3`, and the
  `gemini-embedding` family.
- Backup collision, retention, archive-identity, and restore publication gaps.
- RunAttempt launch ambiguity gaps.
- Invented harness and working-directory identities no longer produce a false
  successful orientation.

### Changed

- Home authority no longer comes from ambient ancestor workspace markers.
- Backups publish transactionally and restores stage before publication.
- Interactive hook posture is reported as observing, enforcing, or fail-open
  from behavioral probes rather than configuration alone.
- The console is projection-only by default. Its unsupported mutation
  extension requires an explicit home and an out-of-band capability; direct
  private document reads are unavailable.
