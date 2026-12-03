# Compound plugin for Claude Code

## In plain words

- **What it is.** This plugin connects Claude Code to Compound, a program on your computer that
  keeps notes and records of your assistant's work, so a later chat can pick up where an earlier
  one stopped. The plugin is the connector; the program keeps the records.
- **What you get.** When a chat starts, your saved rules and the newest note for the folder you
  work in are added to it, when there are any. Compound records the steps the assistant takes with
  its tools, and saves a short summary of each chat (a receipt) when the chat ends. These records
  stay in a folder on your computer. The rules and the note added to a chat go to the assistant's
  company with the rest of that chat.
- **Optional instructions.** The plugin also adds skills: short written instructions the assistant
  can use, for example on plain writing. They change nothing by themselves.
- **The first time.** If the Compound program is not on your computer, the plugin records nothing.
  Say "set up Compound": the assistant explains what it would do and installs nothing before your
  yes. It is also told once to offer this by itself.
- **What to say.** For setup, a check, turning recording off or on, or removing Compound, ask the
  assistant in those words, for example "set up Compound", "is Compound working?", "turn Compound
  off", "remove Compound".
- **Where it runs.** A Mac with an Apple chip and macOS 15 or newer, or Linux on an Intel or AMD
  64-bit processor. Not Windows. It needs Compound 0.1.4 or newer.

## Technical reference

- The hooks (commands Claude Code runs at fixed points of a chat) call
  `scripts/compound-hook.sh`, which finds the program at `~/.local/bin/compound` or in an absolute
  folder of the search path (never in the chat's own folder), and passes each event to
  `compound hook <event> --live --harness claude_code --source plugin`.
- When `compound init` has also connected Claude Code directly, the plugin stays quiet for every
  event that connection covers, so nothing is recorded twice.
- Turning off: `compound hook uninstall --harness claude-code` stops the plugin's calls for this
  Claude profile; `compound init --plugin` starts them again. Removing the plugin in Claude Code
  removes its hooks; the program and its data folder stay until you remove them.
- Add it in a Claude Code chat with the chat commands `/plugin marketplace add umutkeltek/compound`
  and `/plugin install compound@compound`.
- Details: [docs/harness-wiring.md](https://github.com/umutkeltek/compound/blob/main/docs/harness-wiring.md).
