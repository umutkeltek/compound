# compound-agent

A small coding agent in one file. It works on a task in a terminal and checks its own
result against the task before it says it is done. It works with any model behind a
Chat Completions address.

**It runs commands without asking.** Use it in a container or another place where
that is acceptable.

```bash
go build ./cmd/compound-agent
export COMPOUND_AGENT_API_KEY=...
./compound-agent run --base-url https://api.example.com/v1 --model some-model < task.md
```

The answer goes to standard output, progress to standard error. Exit code 0 means the
agent finished, 1 that it was stopped, 2 that an option is wrong.

## Options

| Option | Meaning | Default |
|---|---|---|
| `--base-url`, `--model` | where the model is and what it is called | required |
| `--key-env` | the environment variable that holds the key | `COMPOUND_AGENT_API_KEY` |
| `--effort` | reasoning effort to ask for | the model's own |
| `--context-window`, `--max-output-tokens` | the model's limits | 131072, 32768 |
| `--images` | the model can see images | off |
| `--rechecks` | how often it must check the result before it may finish | 1 |
| `--command-timeout` | limit for a command that sets none | 5m |
| `--task-file`, `--dir` | the task, the folder to work in | standard input, here |
| `--trajectory` | write the run record (ATIF) here | off |
| `--config` | a JSON file with any of these options by name | none |

## What it does differently

- **A first "done" is not the end.** It gets the task again, word for word, and must show
  each requirement with a command. [ADR-0073](adr/0073-done-is-a-claim-the-coding-agent-must-check.md)
  has the reason, and what it did and did not change when measured.
- **Broken replies do not end a run.** An empty reply, a cut reply, or a tool call written
  as text is sent back.
- **A time limit stops the command, not the servers.** Jobs started with `&` keep running,
  also after the agent has ended.
- **One long line cannot hide the others.** Each long line is cut by itself, and the whole
  output stays in a file.
- **The key stays out of reach.** Commands do not see it, and it is removed from tool
  results and from the run record.

## Release

`scripts/release-agent.sh VERSION OUT_DIR` builds the Linux archive and its SHA-256 from a
committed tree. The same commit and Go version give the same archive. It is released under
its own tag, `agent-vVERSION`, apart from Compound itself.

It reads `AGENTS.md`, or `CLAUDE.md` where there is none, from the working folder and the
folders above it. It has four tools: `bash`, `read`, `edit` and `write`. It has no memory
between runs and does not use a Compound home folder.
