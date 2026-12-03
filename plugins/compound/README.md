# Compound plugin for Claude Code

This plugin connects Claude Code to the Compound program on your computer. Each new chat then
starts with a short text: your rules and the newest note saved for the folder you work in.
Compound records each step the assistant takes and writes a short receipt when the chat ends.
Everything stays on your computer.

The plugin also adds Compound's working methods as skills, for example plain writing and keeping
a budget record before anyone pays.

If the Compound program is not installed yet, the plugin does nothing except tell the assistant
to ask you first. Only after your yes does the assistant run the public installer, through the
normal permission prompt. If you say no, the note stops appearing.

- Add it: `/plugin install compound --marketplace umutkeltek/compound`
- Turn Compound off: ask the assistant to run `compound hook uninstall`; `compound init` turns it on.
- Remove the plugin: uninstall it in Claude Code's plugin screen.

More: [docs/harness-wiring.md](https://github.com/umutkeltek/compound/blob/main/docs/harness-wiring.md).
