# Working methods: nine skills for working well with AI assistants

Short, plain-language methods for anyone who hands work to an AI assistant or a coding
agent, in an office as much as in software. Each method is one folder with a `SKILL.md`
file. An agent that supports skills reads the file's top lines (its name, and a
description of when to use it) and loads the rest when a task matches. A person can read
the same file as a one-page guide.

None of the methods needs a paid service, an account or one particular agent. One role
works best with a second company's assistant: the critic in maker-critic-check. It may be
left out only for a job whose registry row says it runs without one (a low-stakes job
the team chose to run with maker and check alone). Three methods come with extras: a
template to fill in, two page templates, or a small script you can run.

## The nine skills

| Skill | What you get | Extras |
|---|---|---|
| [my-rules](my-rules/SKILL.md) | One rules file every agent reads first: what it may do alone, what waits for your yes, how to write to you. Five questions help you fill it in. | [template](my-rules/template.md) |
| [plain-writing](plain-writing/SKILL.md) | Six rules for answers a busy person can act on, a shape for work reports, and a before-and-after example. | |
| [only-three-things-reach-me](only-three-things-reach-me/SKILL.md) | What may interrupt you (a payment outside your budget, an action with no way back, a decision or step only you can take) and what an agent settles alone. Three modes: parked, draft first, agreed. | |
| [maker-critic-check](maker-critic-check/SKILL.md) | A repeated job gets a maker, a critic from a different AI company, and a fixed check that can say no. Nothing goes out without a PASS. | [recipe](maker-critic-check/recipe-template.md), [registry](maker-critic-check/registry-template.md) |
| [right-amount-of-checking](right-amount-of-checking/SKILL.md) | How much testing and review a task deserves, chosen before the work starts: three levels, four lines for the request, and when to stop. | |
| [reserve-before-paying](reserve-before-paying/SKILL.md) | A spending gate: a budget file, a reservation that must be granted before any payment, and a record of every payment. | [script](reserve-before-paying/spend_gate.py), [example budget](reserve-before-paying/budget.example.json) (invented numbers) |
| [save-what-the-work-taught](save-what-the-work-taught/SKILL.md) | When and how to leave a short note the next agent can use: what is known, how sure you are, where it came from, which result would disprove it. | |
| [when-to-add-a-second-agent](when-to-add-a-second-agent/SKILL.md) | When one agent is enough, when a helper pays off, and what a helper's brief must hold; also with a single chat assistant. | |
| [judgment-rules](judgment-rules/SKILL.md) | Twenty rules of good judgment for agents: look before you say "missing", reproduce before you fix, match care to risk, and more. | |

## How to use them

- **With Claude Code and Compound installed:** run `compound skills install working-methods`.
  It writes the nine skill folders into Claude Code's personal skills folder and never
  overwrites or deletes a file it did not write; `compound skills remove working-methods`
  takes them out again and keeps any file you changed. If you already have a skill folder
  of the same name, it leaves yours and says so. `--dir PATH` writes them to another folder.
- **With another agent that loads skills:** copy a skill's folder into the agent's skills
  folder. Claude Code, for example, reads personal skills from
  `~/.claude/skills/<skill-name>/SKILL.md`. Your agent's documentation names its folder.
- **With an assistant that has an instructions field:** paste the parts you want: from
  a `SKILL.md` file, everything after the second `---` line (the lines above it are
  only for agents that load skills). Start with `my-rules` and `plain-writing`; they
  change the most for the least effort.
- **With Compound:** the generic skill manifest generator turns this folder into
  capability nodes (see [the generator's guide](../../scripts/skillmanifest/README.md)):
  `go run ./scripts/skillmanifest --root skills/working-methods`. Importing them into a
  Compound home is a separate, deliberate step.

Each method works on its own, with one exception: the rule in only-three-things-reach-me
that lets an agent pay inside a budget without asking assumes the reservation step of
reserve-before-paying (its script or its spreadsheet). The other links between methods
are pointers for further reading: reserve-before-paying and save-what-the-work-taught
point to only-three-things-reach-me, plain-writing names its three kinds and links it,
when-to-add-a-second-agent and right-amount-of-checking point to maker-critic-check for
review rounds and repeated jobs, and
judgment-rules points to plain-writing and my-rules.

## Planned, not built yet

These need more code than a skill file, so they are listed here and not shipped:

- **"Said before" reminder:** when a request repeats one you made before, the agent first
  learns what became of the first request, and picks up from there rather than starting
  a second try.
- **How sessions ended:** a short report of how recent agent sessions finished (done,
  stopped at a limit, left a question open) and what happened next.
- **Door check:** a health check that tells an agent which tools and machine features it
  can use right now (disk room, web search, browser, permission prompts) before it tries.

## Where this comes from

Every sentence in this bundle was written for it, in general words; no personal detail
from the daily work these methods came out of is included. [SOURCES.md](SOURCES.md)
credits published ideas that shaped a method. The text is under the repository's
[Apache-2.0 license](../../LICENSE).

A check keeps it that way: the repository's architecture doctor refuses any file in this
folder that contains common written forms of money amounts, e-mail addresses, IP
addresses, private host names, personal home or drive paths, or phone numbers. A plain
number with no currency is not read as money, which is why the example budget holds
plain numbers.
