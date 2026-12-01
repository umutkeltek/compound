# Working methods: eight skills for working well with AI assistants

These are short, plain-language methods for anyone who hands work to an AI assistant or a
coding agent. They fit office work as well as software work. Each method is one folder
with a `SKILL.md` file. An agent that supports skills reads the file's top lines (its
name and a description of when to use it) and loads the rest when a task matches. A
person can read the same file as a one-page guide.

Nothing here needs a paid service, an account, or a particular agent. Two methods come
with a small file you fill in or a small script you can run.

## The eight skills

| Skill | What you get | Extras |
|---|---|---|
| [my-rules](my-rules/SKILL.md) | One rules file that every agent reads first: what it may do alone, what needs your yes, how to write to you. Five questions help you fill it in. | [template](my-rules/template.md) |
| [plain-writing](plain-writing/SKILL.md) | Seven rules for answers a busy person can act on, with a before and after example. | |
| [only-three-things-reach-me](only-three-things-reach-me/SKILL.md) | What may interrupt you (money past your limit, a step that cannot be undone, a step only you can do) and what an agent settles alone. Three modes: standing, propose, capture. | |
| [maker-critic-check](maker-critic-check/SKILL.md) | A repeated job gets a maker, a critic from a different AI company, and a fixed check that can say no. Nothing goes out without a pass. | [recipe](maker-critic-check/recipe-template.md), [registry](maker-critic-check/registry-template.md) |
| [reserve-before-paying](reserve-before-paying/SKILL.md) | A spending gate: a budget file, "reserve first, pay only after ALLOW", and a log of every payment. | [script](reserve-before-paying/spend_gate.py), [example budget](reserve-before-paying/budget.example.json) |
| [save-what-the-work-taught](save-what-the-work-taught/SKILL.md) | When and how to save a short note the next agent can use: what happened, how sure you are, where it came from, when it would be wrong. | |
| [when-to-add-a-second-agent](when-to-add-a-second-agent/SKILL.md) | When one agent is enough, when a second one pays, and what a brief for a helper must contain. | |
| [judgment-rules](judgment-rules/SKILL.md) | Twenty rules of good judgment for agents: look before you say "missing", reproduce before you fix, match care to risk, and more. | |

## How to use them

- **With an agent that loads skills:** copy a skill's folder into the agent's skills
  folder. For example, Claude Code reads personal skills from
  `~/.claude/skills/<skill-name>/SKILL.md`. Check your agent's own documentation for its
  folder.
- **With an assistant that has an instructions field:** paste the parts you want. Start
  with `my-rules` and `plain-writing`; they change the most for the least effort.
- **With Compound:** the generic skill manifest generator turns this folder into
  capability nodes (see [the generator's guide](../../scripts/skillmanifest/README.md)):
  `go run ./scripts/skillmanifest --root skills/working-methods`. Importing them into a
  Compound home is a separate, deliberate step.

Take what helps. The methods do not depend on each other, although some link to each
other where they fit together.

## Planned, not built yet

These need more code than a skill file, so they are listed here and not shipped:

- **"Said before" reminder:** when you ask for something you asked for earlier, the agent
  is shown the earlier attempt and how it ended, instead of starting over.
- **How sessions ended:** a short report of how recent agent sessions finished (done,
  stopped at a limit, left a question open) and what happened next.
- **Door check:** a health check that tells an agent which tools and machine features it
  can use right now (disk room, web search, browser, permission prompts) before it tries.

## Where this comes from

Every sentence in this bundle was written for it, in general words. The methods were
first used in one person's daily work with agents; no personal detail from that work is
included. [SOURCES.md](SOURCES.md) credits public ideas that shaped a method. The text
is under the repository's [Apache-2.0 license](../../LICENSE).

A check keeps it that way: the repository's architecture doctor refuses any file in this
folder that contains a money amount, an e-mail address, an IP address, a private host
name, a personal home or drive path, or a phone number.
