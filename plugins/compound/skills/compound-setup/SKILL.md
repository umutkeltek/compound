---
name: compound-setup
description: Use when the user asks to set up, install, update, check, turn off, turn on or remove Compound, or after the Compound plugin's note said the program is missing or could not be used. Asks first, runs each step only after the one before it worked, and stops on any problem.
---

# Set up, check, turn off or remove Compound

Compound keeps notes and records of the assistant's work in a folder on this computer, so a later
chat can pick up where an earlier one stopped. The plugin is only the connector; the Compound
program does the work. Never install, update, turn off or delete anything without a clear yes for
that step. If a step fails, is refused, or asks a question you did not expect: stop, say in plain
words what happened, and do not try a workaround. Each command below runs in its own shell, so
reuse the paths a command printed rather than shell variables.

## Before you ask

1. Check the computer: run `uname -s` and `uname -m`. Compound runs on a Mac with an Apple chip
   (`Darwin` and `arm64`) or on Linux with an Intel or AMD 64-bit processor (`Linux` and
   `x86_64`). On a Mac also run `sw_vers -productVersion`: it must be 15 or higher. Anything else,
   Windows included: say Compound does not run here yet, and stop.
2. If `"$HOME/.local/bin/compound" version` prints a version, Compound is installed: this is an
   update. If that file is not there, run `command -v compound`: if it prints a path, a Compound
   program is already installed there. Say so, and do not install a second copy unless the user
   asks for one.

## What to tell the user before the yes

Say these points in your own plain words:

- It downloads the project's installer script from github.com/umutkeltek/compound. You will read
  it and tell them what it does before you run it, and it runs with their own permissions.
- Compound writes down each step the assistant takes: the time, the kind of step, the folder, the
  names of the files it opens or changes, the words it searches for, the web addresses it opens,
  and the beginning of each command. With a new install it does not copy what documents say, what
  a command prints, or the assistant's answers, and it deletes these step records after 30 days.
  A file name, a search, a web address or the beginning of a command can itself contain private
  words.
- Compound itself sends nothing anywhere. But its saved rules and the newest note for the folder
  are added to each new chat, so they reach the assistant's company with the rest of the chat.
- It can be turned off at any time by asking you to turn Compound off.

Then ask one question: should you set it up (or update it)? Wait for a clear yes.

## Set up or update, only after the yes

Run each command through the normal permission prompt, one at a time, and run a step only if the
one before it succeeded:

1. `command -v curl`. If it prints nothing, say that the download tool curl is missing on this
   computer, and stop.
2. `mktemp -d` makes a private folder and prints its path; use that path below.
3. `curl -fsSL -o "<that folder>/get.sh" https://raw.githubusercontent.com/umutkeltek/compound/main/scripts/get.sh`.
   If the download fails, say so and stop.
4. Read `<that folder>/get.sh`, and tell the user in two sentences what it will do. Go on only if
   they still agree.
5. `GOBIN= COMPOUND_NO_INIT=1 sh "<that folder>/get.sh"` installs or updates the program in
   `~/.local/bin` and connects nothing. Then `rm -r "<that folder>"`, and nothing else. If it
   reports the same version as before, the newer release is not out yet: say so and stop.
6. For a first setup only: `"$HOME/.local/bin/compound" init --plugin` sets up the data folder
   (the rules file from its template, the starter tips, the records setting) and leaves Claude
   Code to this plugin. It connects no other assistant. When it names other assistants it found,
   you may offer to connect them as a separate question later, never as part of this yes. After an
   update, skip this step: the setup is already there, and a Compound that was turned off stays off
   until the user asks to turn it on.
7. Check: `"$HOME/.local/bin/compound" init --check`. Only when it shows
   `Claude Code: connected through the Compound plugin` say that Compound is set up. Recording can
   begin in this chat; the rules and notes reach a new chat from the next chat on. Say that it
   records only after you have seen a record: after the next chat,
   `"$HOME/.local/bin/compound" receipt last` shows its receipt, or `init --check` shows a chat
   from today.

## Check

- Is it set up? `"$HOME/.local/bin/compound" init --check`
- What did the last chat do? `"$HOME/.local/bin/compound" receipt last`

## Turn off and on again

Nothing is deleted. Tell the user which of the two you ran.

- "Turn Compound off" means everywhere on this computer: every assistant connected to it and the
  plugin in every Claude profile: `"$HOME/.local/bin/compound" hook uninstall`
- Only Claude Code in this Claude profile, when the user asks for exactly that:
  `"$HOME/.local/bin/compound" hook uninstall --harness claude-code`. Other Claude profiles and
  other assistants stay as they are.
- On again: `"$HOME/.local/bin/compound" init --plugin` turns the plugin on again in this Claude
  profile; `"$HOME/.local/bin/compound" init` connects again the assistants that were connected
  directly.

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
