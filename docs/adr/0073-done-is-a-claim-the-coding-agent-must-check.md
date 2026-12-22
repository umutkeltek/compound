# ADR-0073: Done is a claim the coding agent must check

**Status:** Accepted
**Date:** 2026-12-22
**Supersedes:** none
**Related:** `internal/agentloop`, `cmd/compound-agent`, `docs/compound-agent.md`, ADR-0008

## Context

Compound directs coding agents that other people build. It had no agent loop of
its own, so its main rule, that landed is not the same as working, could only be
asked of an agent in text and never built into the loop.

The Harness Leaderboard publishes every trial of 25 agents on the same models. We
split its 137 light tasks in two by a hash of the task name and read only one half.
In that half, on three models at the light setting, its then leading agent failed
182 times:

| How the failed run ended | Runs |
|---|---|
| The agent said it was finished | 124 |
| The time ran out | 46 |
| A tool call written as text, or an empty reply, was taken as the end | 5 |
| Other | 7 |

## Decision

Compound ships its own small agent as a separate binary, `compound-agent`.

1. **A first "done" does not end a run.** The loop sends the task back word for word
   and asks for each requirement to be shown by a command. Only the next "done" ends
   the run. `--rechecks 0` turns this off, so its effect can be measured.
2. **Only a finished reply can end a run.** An empty reply, a reply cut at the length
   limit, or a tool call written as text is sent back, at most three times in a row.
3. **What a tool shows must not hide what matters.** Long lines are cut one by one
   before the middle of the output is cut, and the whole output stays in a file.
4. **A time limit stops the command, not the servers it started.**
5. **It stands alone.** `internal/agentloop` imports no other Compound package and
   reads no `COMPOUND_HOME`. It owns no meaning, memory or policy. When Compound
   starts it, it is one more rented executor behind the same gates.

## Measured

Terminal-Bench 2.1, DeepSeek V4.1 Flash at low effort, one attempt per task, on our own
machine, against the published trials of the 25 agents on the same tasks.

| Tasks | Passed | Best published agent on the same tasks |
|---|---|---|
| The half that was not read, 38 of 48 tasks run | 34 (89.5%) | 86.8% |
| The half that was read, 24 tasks, with the recheck | 21 (87.5%) | 86.1% |
| The half that was read, 27 tasks, without it | 24 (88.9%) | 87.7% |

- This puts the agent level with the best published ones, not ahead of them: against
  the leading four the difference is within the noise.
- Our spending limit cut the other ten unread tasks and the end of both tuning runs.
  Those tasks tend to be the slow ones.
- **The recheck has not been shown to raise the score.** On 23 tasks run both ways it
  passed 21 against 20, and the one difference did not come from the recheck. It wrote
  1.9 times the output tokens. It stays on because it found real defects that the hidden
  tests do not cover, and because `--rechecks 0` is one option away.
- DeepSWE and the board's other models have not been measured, apart from six tasks on
  Inkling 2 Mini, which all passed.

## Consequences

- The agent runs commands without asking. It belongs in a container or another place
  where that is acceptable, and its guide says so.
- A recheck costs extra model calls on every task, also when the first answer was right.
- Anything tuned on the half we read counts only after it holds on the other half.
