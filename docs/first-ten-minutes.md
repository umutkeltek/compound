# Your first ten minutes with Compound

This page says what you get right after you install Compound, how to make it yours, and how to
turn each part off. It assumes you use a coding agent such as Claude Code, Codex, OpenCode or
oh-my-pi.

## 1. What `compound init` does

`compound init` is the one setup command. It:

- creates the Compound home (a folder, `~/.compound` unless you chose another place);
- connects every supported agent it finds, so Compound can talk to it when a session starts;
- writes **your rules file** from a template, if you do not have one yet;
- turns on a few **starter lessons**, if this home has no lessons yet.

It never overwrites a rules file that is already there, and running it again changes nothing
that it already set up. The last lines of its output name the files it wrote:

```text
Your rules: ~/.compound/config/operator-model.md (new, from the template; ...)
Starter lessons: on (8 general tips shown before risky shell and git commands; ...)
```

## 2. What your agent sees when a session starts

When you open your agent in any folder, Compound gives it a short text before your first message.
In a new home that text has four parts:

1. Two commands the agent can run to get more context or to ask Compound a question.
2. **Your rules.** The whole rules file, so every agent works by the same rules.
3. **Keep for next time.** One paragraph that tells the agent where three things go:
   a decision you make that should hold later (`compound decisions record`), a mistake it found
   and fixed (`compound memory lesson`), and where the work stands when you stop
   (`compound handoff write`).
4. While your rules are still the unchanged template: one sentence that asks the agent to offer
   to set them with you.

When the text gets long, the parts that are newest give way first, so your rules always fit.

## 3. Set your rules by talking

Say to your agent: "Help me set my rules." It runs `compound rules questions`, which prints five
questions, one for each part of the file:

1. Done without asking
2. Ask me first
3. Writing to me
4. Already decided
5. About me

The agent asks them one at a time, turns each answer into a few short rules, shows them to you,
and saves a part only after your yes, with `compound rules set --section <number> --stdin`. Only
that part of the file changes. Once you have changed the file, the "not set yet" sentence stops.

You can also read or edit the file yourself:

```sh
compound rules show
```

The file is `config/operator-model.md` in your Compound home. Keep it to about one page and put
the most important rules first.

## 4. "Where were we?"

When you stop, ask your agent to save a handoff, or let it do so on its own:

```sh
compound handoff write --decided "send the report on Fridays" --open "add the sales figures"
```

When you come back to this folder, your agent starts with that handoff. To see it yourself:

```sh
compound handoff show
```

## 5. Starter lessons

Compound ships eight general lessons about common shell and git traps, for example a pipe that
hides a failing test, or a force push. When your agent is about to run a matching command, the
lesson is shown to it as advice, marked as Compound's, not yours. They never enter your own
memory.

```sh
compound memory lesson starter list
```

Your agent adds your own lessons with `compound memory lesson` when it finds and fixes a mistake.
Your own lessons are shown before the starter ones.

## 6. Turn each part off

| Part | How to turn it off | How to turn it back on |
| --- | --- | --- |
| Starter lessons | `compound memory lesson starter off` | `compound memory lesson starter on` |
| Your rules at session start | Move the rules file out of the `config` folder; nothing is shown when it is missing. `compound init` writes the template again if you run it later. | Put the file back. |
| The "not set yet" sentence | Change anything in your rules file. | It does not come back. |
| Keep for next time | It is part of the session start and cannot be turned off on its own. To disconnect Compound from an agent: `compound hook uninstall --harness <name>`. | `compound init` |
