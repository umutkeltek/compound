---
name: compound-setup
description: Use when the user asks to set up, install, update, check, turn off, turn on or remove Compound, or after the Compound plugin's note said the program is missing or could not be used. Asks first, runs each step only after the one before it worked, and stops on any problem.
---

# Set up, check, turn off or remove Compound

Compound keeps notes and records of the assistant's work in a folder on this computer, so a later
chat can pick up where an earlier one stopped. The plugin is only the connector; the Compound
program does the work. Never install, update, turn off or delete anything without a clear yes for
that step. If a step fails, is refused, or asks a question you did not expect: stop, say in plain
words what happened, and do not try a workaround.

## Before you ask

1. Check the computer: run `uname -s` and `uname -m`. Compound runs on a Mac with an Apple chip
   (`Darwin` and `arm64`, macOS 15 or newer) or on Linux with an Intel or AMD 64-bit processor
   (`Linux` and `x86_64`). Anything else, Windows included: say Compound does not run here yet,
   and stop.
2. If `"$HOME/.local/bin/compound" version` already prints a version, this is an update.

## What to tell the user before the yes

Say these points in your own plain words:

- The setup downloads the project's installer script from github.com/umutkeltek/compound and
  runs it with the user's own permissions. That script downloads
  the Compound program from the project's release page and checks its signature and checksums
  before it installs anything; if a check fails, it installs nothing.
- It puts the program in `~/.local/bin` and a data folder, `~/.compound`, in the home folder.
- Compound writes down each step the assistant takes: the time, the kind of step, the folder, the
  names of the files it opens or changes, the words it searches for, the web addresses it opens,
  and the beginning of each command. With a new install it does not copy what documents say, what
  a command prints, or the assistant's answers, and it deletes these step records after 30 days.
- Compound itself sends nothing anywhere. But its saved rules and the newest note for the folder
  are added to each new chat, so they reach the assistant's company with the rest of the chat.
- It can be turned off at any time by asking you to turn Compound off.

Then ask one question: should you set it up (or update it)? Wait for a clear yes.

## Set up or update, only after the yes

Run each command through the normal permission prompt, one at a time, and run a step only if the
one before it succeeded:

1. `command -v curl`. If it prints nothing, say that the download tool curl is missing on this
   computer, and stop.
2. Download the installer to a file:
   `curl -fsSL -o "${TMPDIR:-/tmp}/compound-get.sh" https://raw.githubusercontent.com/umutkeltek/compound/main/scripts/get.sh`.
   If the download fails, say so and stop.
3. Read that file, and tell the user in two sentences what it will do. Go on only if they still
   agree.
4. `GOBIN= COMPOUND_NO_INIT=1 sh "${TMPDIR:-/tmp}/compound-get.sh"` installs or updates the
   program in `~/.local/bin` and connects nothing. Then `rm "${TMPDIR:-/tmp}/compound-get.sh"`.
   If it reports the same version as before, the newer release is not out yet: say so and stop.
5. `"$HOME/.local/bin/compound" init --plugin` sets up the data folder (the rules file from its
   template, the starter tips, the records setting) and leaves Claude Code to this plugin. It
   connects no other assistant. When it names other assistants it found, you may offer to connect
   them as a separate question later, never as part of this yes.
6. Check: `"$HOME/.local/bin/compound" init --check`. Only when it shows
   `Claude Code: connected through the Compound plugin` say that it works. Recording can begin in
   this chat; the rules and notes reach a new chat from the next chat on.

## Check

- Is it working? `"$HOME/.local/bin/compound" init --check`
- What did the last chat do? `"$HOME/.local/bin/compound" receipt last`

## Turn off and on again

- Off (nothing is recorded, nothing is deleted):
  `"$HOME/.local/bin/compound" hook uninstall --harness claude-code`
- On again: `"$HOME/.local/bin/compound" init --plugin`

## Remove

Ask for each part separately, in this order; each needs its own yes.

1. Turn it off first (above).
2. The plugin: the user removes it in Claude Code's plugin screen, or types `/plugin` in the chat
   and uninstalls `compound` there.
3. The data folder, only after a yes that names the folder, and while the program is still there:
   show the folder with `"$HOME/.local/bin/compound" home where`. Deleting it erases the user's
   notes, rules and records for every folder, and cannot be undone. If they say no, keep it.
4. The program files, which the installer put in `~/.local/bin`:
   `rm "$HOME/.local/bin/compound" "$HOME/.local/bin/compound-breadth-engine"` and
   `rm -r "$HOME/.local/bin/.compound-install-state"` (the installer's own record of the install).
