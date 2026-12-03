# Your first ten minutes with Compound

This page says what you get right after you install Compound, how to make it yours, and how to
turn each part off. It assumes you use a coding assistant such as Claude Code, Codex, OpenCode or
oh-my-pi.

## 1. What `compound init` does

`compound init` is the one setup command, and the one-line installer runs it for you. It sets
Compound up for your user account on this computer, not for one project. It:

- creates the Compound home (a folder, `~/.compound` unless you chose another place);
- connects each supported assistant it finds on this computer: Claude Code, Codex, OpenCode and
  oh-my-pi. It finds one by its settings folder (`~/.claude`, `~/.codex`, `~/.config/opencode`,
  `~/.omp`) or by its program on your search path. "Connects" means it adds Compound's hooks to
  that assistant's settings. They call Compound when a chat starts and, for every supported
  assistant except OpenCode (it has no end event), when a chat ends;
- writes **your rules file** from a template, if you do not have one yet;
- turns on a few **starter lessons**, if this home has no lessons yet.

To connect only one assistant, run `compound init --harness claude-code` (or `codex`, `opencode`,
`oh-my-pi`) instead. An existing rules file is kept as it is. Running `compound init` again keeps
what is there; it writes a missing template and connects again an assistant you disconnected.

Its output says what it did. For a new home with only Claude Code it starts like this (shortened):

```text
Compound home: ~/.compound (created)
Records: light (no text of your documents; step records older than 30 days are removed). See or change: compound records show
Your rules: ~/.compound/config/operator-model.md (new, from the template; ...)
Starter lessons: on (8 general tips your assistant sees before matching shell and git commands; ...)
Claude Code: wired (~/.claude/settings.json)
Codex: not found
```

A chat that was already open when you ran it does not get the start text described below; start a new chat.

Your assistant does not need `compound` on your search path: the hooks call the program by its
full path, and when the bare name does not work, the start text tells the assistant the full path.

## 2. What your assistant reads when a chat starts

When a connected assistant starts a new chat, Compound hands it a short text before your first
message. This text is input for the assistant; you do not type it, and your assistant may not show
it to you. In a new home it has four parts:

1. Two commands the assistant can run: `compound orient`, for more context on a task, and
   `compound ask`, to ask Compound a question.
2. **Your rules.** The rules file, so every connected assistant gets the same rules. Put no
   passwords or other secrets in it: every connected assistant gets it.
3. **Keep for next time.** One paragraph that tells the assistant where three things go: a decision
   you make that should hold in later chats (after your yes, one line in your rules file with
   `compound rules add`), a mistake it found and fixed (`compound memory lesson`), and where the
   work stands when you stop (`compound handoff write`).
4. While your rules file is still exactly the template: one sentence that asks the assistant to
   offer to set it with you.

When `compound` is not on your search path, one more sentence near the top gives the full path.
Assistants that Compound itself runs unattended get a shorter text without parts 3 and 4.

The text has a size limit. Your rules come first. When the text is too long, the handoff and the
keep paragraph give way first. In a very long rules file, the background sections (such as "About
me") and then the last rule sections are left out, and a closing line names what was left out.
So keep the file short and put the most important rules first.

## 3. Your rules

The template grants nothing. Until you write rules of your own, it holds one paragraph: ask for
your yes before spending money, sending or publishing anything in your name, deleting or
overwriting files that existed before the chat, or doing anything that cannot be undone. A budget
you write there is a limit, not a yes to a payment. Under each of the five headings is one comment
line that says what belongs there:

1. Done without asking
2. Ask me first
3. Writing to me
4. Already decided
5. About me

To fill it by talking, say to your assistant: "Help me set my rules." The start text asks it to
offer this, and to run `compound rules questions`, which prints one question per heading with a
few examples. The examples show the form only; they are not your rules. The assistant is asked to
turn each answer into a few short rules, show them to you, and save only after your yes, with
`compound rules set` (a whole section) or `compound rules add` (one line). Compound cannot see your
yes; it is part of what the assistant is told. Pass the heading name or its number in file order with `--section`. To check the fifth section,
run `compound rules show 5`. Both edit commands refuse an unknown section.

To read the file: `compound rules show`. To edit it yourself, open
`~/.compound/config/operator-model.md` in any text editor. If you make the file read-only,
`compound rules set` and `add` refuse to change it.

## 4. "Where were we?"

When you stop, tell your assistant what you decided and what is left, and ask it to save a
handoff. It runs `compound handoff write` with your words. The next chat you start in the same
folder gets the newest handoff in its start text when there is room for it; sessions that Compound
runs unattended do not get it at the start. To see it yourself, in that folder:

```sh
compound handoff show
```

## 5. Starter lessons

Compound ships eight general lessons about common shell and git traps, for example a pipe that
hides a failing test, or a forced push. When your assistant is about to run a shell command that
matches one, the lesson is shown to the assistant as advice, marked as Compound's, not yours. A
lesson is advice, not a yes and not a block. Compound matches the text of the command, so a tip can
appear for a harmless command, or not appear for a risky one. Starter lessons are not stored in
your own lessons, and no count shows them as yours.

```sh
compound memory lesson starter list
```

Your assistant adds your own lessons with `compound memory lesson` when it finds and fixes a
mistake. Your own lessons are shown before the starter ones.

## 6. Turn parts off

| Part | Turn it off | Turn it on again |
| --- | --- | --- |
| Starter lessons | `compound memory lesson starter off` | `compound memory lesson starter on` |
| Your rules in the start text | Move `operator-model.md` out of the `config` folder of your Compound home. The rest of the start text stays. | Put the file back. If `compound init` ran meanwhile, it wrote a new template there; compare the two before you replace it. |
| The "not set yet" sentence | Change anything in your rules file. | It shows again only if the file is again exactly the template. |
| Compound, for every assistant | `compound hook uninstall` | `compound init` (connects every assistant it finds) |
| Compound, for one assistant | `compound hook uninstall --harness claude-code` (or `codex`, `opencode`, `oh-my-pi`) | `compound init --harness claude-code` (the same name) |

The keep paragraph has no switch of its own; it stops when you disconnect Compound. Disconnecting
removes only Compound's hooks from the assistant's settings; your Compound home and its files stay.
