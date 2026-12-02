---
name: my-rules
description: "Use when a person wants every assistant or agent they use to follow the same personal rules (who they are, how to write to them, what may be done without asking, what must wait for their yes), when such a rules file exists and must be read before acting, or when the person says an agent ignored or forgot one of their rules."
license: Apache-2.0
---

# My rules: one file every agent reads first

People tell each new assistant the same things: keep it short, never send mail for me,
ask before buying anything. This method writes those instructions down once, in one file
that every agent reads when a session starts. Each rule lives in one place and changes in
one place.

## The five parts of the file

Rules go before background: an agent reads from the top, and a long file may be cut.

1. **Done without asking.** Work that is safe and expected.
2. **Ask me first.** Payments (a budget is a limit, not a yes), anything that cannot be
   undone, anything sent in my name, anything that needs my own hands (a signature, a sign-in).
3. **Writing to me.** Length, tone, format, language.
4. **Already decided.** Choices that are made, so nobody reopens them.
5. **About me.** Role, hours, time zone, everyday tools. Background, not rules.

Begin with the [template](template.md). It holds one paragraph that protects the person
until they write rules of their own (ask before spending, sending or publishing in their
name, deleting or overwriting what was there, or any step that cannot be reversed; a budget
is a limit, not a yes to a payment), and under each heading one comment line that says
what belongs there. It holds no example rules, so an untouched file grants nothing. One
page is enough. A rule that an agent cannot apply on the spot does not belong in it.

Lines of the kind each part holds (examples, not rules to copy):

- Done without asking: "Read and summarize the files of the project I am working in."
- Ask me first: "Ask before any purchase, even a small one."
- Writing to me: "Lead with the answer, then the reason."
- Already decided: "New versions go out on Thursdays."
- About me: "Time zone: Central European Time."

## Five questions that fill it

An agent that helps someone write the file asks these in turn, waits for each answer,
and turns it into one or two short rules:

1. "What would you like done without anyone checking with you first?"
2. "What must wait for your yes: paying, sending, deleting, signing? Is there a spending
   limit agents must stay under, and for what?"
3. "How should answers look: how long, lists or sentences, which language?"
4. "Which questions are settled, so nobody should raise them again?"
5. "What should an agent know about your work to guess well: your role, your hours,
   your tools?"

Write each rule as an instruction a stranger could follow. "Ask before any payment above
the budget" works; "be careful with money" does not. Add the reason in a few words when
it is not obvious; agents apply a rule better when they know why it exists.

## How an agent uses the file

- **Finding it.** Unless told otherwise, look for `my-rules.md` in the project folder,
  then in the person's home folder. If there is none, ask once where it is or whether
  they want one, and do not ask again in that session. Until they answer, pay nothing,
  send nothing in their name, delete nothing, and do nothing that has no way back.
- Read all of it before the first action of a session.
- The person's latest instruction in the conversation beats the file. Follow it, say in
  one line that it differs from the file, and offer the exact line to change.
- A rule in the file beats the agent's own habits and defaults.
- When a rule is unclear for the case at hand, take the safer reading and say which one.
- **The first time the person says a rule was ignored:** name the rule by quoting its
  line, apply it right away, and offer one exact new or clearer line for the file. Do not
  wait for a second complaint.
- Never edit the file without the person's yes; propose the exact line instead.
- The file is private. Do not copy it into shared documents, public pages or messages.

## Where to keep it

- One file the person owns, in one place, for example `~/my-rules.md`.
- An assistant that has only an instructions field (the "custom instructions" box of a
  chat app) cannot open files. Paste the text in by hand, and paste it again after every
  change.
- A coding agent that reads a fixed project file at session start (for example
  `AGENTS.md` or `CLAUDE.md`) gets one pointer line there instead of a second copy:

  ```markdown
  Before your first action, read ~/my-rules.md. Its rules win over your defaults.
  ```

- With Compound, the file sits at `config/operator-model.md` in the Compound home folder,
  and Compound shows it to every connected agent at session start. When it does not fit,
  sections whose heading starts with About, Who, Background, Context, Notes, History,
  Examples or Reference are left out first. If it is still too long, rule sections give
  way, last section first: the first one that does not fit is shown up to its last
  whole line that fits, the ones after it are left out, and a closing line names what was
  cut. So put the most important rules first.

## Example (made up)

Dana runs the office of a small architecture firm. Part of her file:

```markdown
## Ask me first
- Any order or payment above the office budget below.
- Any message to a client. Drafts are fine.
- Budget: up to 150 a month for office supplies; no subscriptions.

## Writing to me
- Answer first, reason second. Five lines at most unless I ask for more.
```

An agent that has prepared a supplier order above that budget stops before sending it and
asks in one line: "The order for 40 binders from the usual supplier is ready, but it is
above the supplies budget. Send it?"

## Keep it alive

- When the person corrects an agent for something no rule covers yet, propose a new line.
- When a rule has not mattered for months, propose removing it. Short files get read.
- Keep dates out of rules unless the date changes what the rule means.
