---
name: my-rules
description: "Use when a person wants every assistant or agent they use to follow the same personal rules (who they are, how to write to them, what may be done without asking, what needs their yes), when such a rules file exists and must be read before acting, or when the person says an agent ignored or forgot one of their rules."
license: Apache-2.0
---

# My rules: one rules file for every agent

Most people repeat the same instructions to every assistant: "keep it short", "never send
mail for me", "ask before you buy anything". This method puts those instructions in one
file that every agent reads at the start of a session. You write each rule once and
change it in one place.

## What goes in the file

Five sections, in this order. Rules come first: an agent reads from the top, and a long
file may be cut at the end.

1. **What you may do without asking.** Work that is safe and expected.
2. **What needs my yes.** Anything that costs money, cannot be undone, speaks in my name,
   or needs my own hands (a signature, a sign-in, a phone call).
3. **How to write to me.** Length, tone, format, language.
4. **Standing decisions.** Choices already made, so agents do not reopen them.
5. **About me.** Role, work hours, time zone, everyday tools. Background, not rules.

Start from the [template](template.md). Keep the file to about one page. A rule that an
agent cannot apply in the moment does not belong in it.

## Five questions to fill it in

An agent that helps a person write the file asks these one at a time, and turns each
answer into one or two short rules:

1. "Which jobs do you want done without being asked first?"
2. "What must never happen without your yes? Think of money, sending, deleting, and
   anything in your name."
3. "How do you want answers written? Short or full, lists or prose, which language?"
4. "Which decisions are already made, so nobody should ask about them again?"
5. "What should an agent know about your work to make good guesses? Role, hours, tools."

Write each rule as an order a stranger could follow. "Ask before any payment" works;
"be careful with money" does not. When a rule is not obvious, add the reason in a few
words. Agents apply a rule better when they know why it exists.

## Rules for the agent that reads the file

- Read the whole file before your first action in a session.
- The person's newest instruction in the conversation wins over the file. Follow it, say
  in one line that it differs from the file, and offer to update the file.
- A rule in the file wins over your own habits and defaults.
- When a rule is unclear for the case in front of you, take the safer reading and say
  which reading you took.
- Never change the file without the person's yes. Propose the exact new line instead.
- The file is personal. Do not copy it into shared documents, public pages or messages
  to other people.

## Where to keep it

- One file, in one place, that the person owns. For example a `my-rules.md` in their
  documents folder, or the instructions field of their assistant.
- Many coding agents read a fixed file at session start (for example `AGENTS.md` or
  `CLAUDE.md` in a project). Point that file at the rules file, or keep the rules only
  there. Two copies drift apart.
- With Compound, put the file at `config/operator-model.md` inside the Compound home
  folder. Compound shows it to every connected agent at session start. A section whose
  heading starts with "About", "Who", "Background", "Context", "Notes", "History",
  "Examples" or "Reference" counts as background and is left out first when space is
  short; every other section is a rule section and is shown whole.

## Example (made up)

Dana runs the office of a small architecture firm. Part of her file:

```markdown
## What needs my yes
- Any order or payment. Prepare it, then ask.
- Any message to a client. Drafts are fine.

## How to write to me
- Answer first, then the reason. Five lines at most unless I ask for more.
```

An agent that prepares a supplier order for Dana stops before sending it and asks one
line: "The order for 40 binders from the usual supplier is ready. Send it?"

## Keep it alive

- When the person corrects agents twice for the same thing, propose a new rule.
- When a rule has not mattered for months, propose to remove it. A short file gets read.
- Keep dates out of rules unless the date changes what the rule means.
