# ADR-0020 A recall backlog is degraded only when it lasts

Accepted. 2026-12-05.

## Context

`compound corpus backend-health` reduces every source lane to one word, `indexing_status`. A watchdog samples it about once an hour and raises an alarm on any value other than `ready`.

A refresh pass is bounded: a directory pass captures at most 128 files or 128 MiB, and native capture has its own budgets. On a busy lane a changed file sometimes does not fit, is counted in `pending_files`, and is captured by the next pass about five minutes later. Health read any pending file or unembedded chunk as `degraded`. So the alarm fired whenever the hourly sample fell between two passes, and stayed up for the hour.

Measured on one home in December 2026, from the transcripts of 412 consecutive refresh runs:

| Health at the start of a run | Runs |
|---|---:|
| ready | 376 |
| a failed capture (a real fault, fixed separately) | 18 |
| a file left for the next pass | 16 |
| stale | 2 |

In those runs a backlog began five times and cleared by itself after 4, 5, 5, 5 and 74 minutes.

This was the third alarm in 24 hours from the same shape: a normal moment of the indexer read as damage. The first two were a refresh in progress and a reader error. Each fix removed one moment. The alarm text never said which lane or which number, so each investigation started from zero.

## Decision

1. The refresh records, as `backlog_since`, when an unbroken run of passes that each ended with pending files or unembedded chunks began. The first pass that leaves nothing clears it. A pass that failed before it could count keeps the earlier start, because it has not shown the backlog gone. A start that is unreadable or later than the pass is replaced by the time of the pass.
2. Health reads a backlog as `degraded` only when it is older than two hours, or when its start is missing, unreadable or in the future. Inside the limit the lane keeps its other reading and shows `pending_files`, `index_pending_chunks` and `backlog_age_seconds` in the open. Two hours is a judgment: it sits above the longest backlog that cleared by itself in that record, with room to spare.
3. The limit excuses a backlog and nothing else. A hard refresh failure, an unexplained `capture_incomplete`, an unknown status, an unreadable report, an interrupted refresh and a stale lane read as before.
4. Every lane that keeps `indexing_status` from `ready` carries a `problem` sentence. The report repeats them as `indexing_issues`, one `lane: reason` per entry, so a one-line alarm can name the lane and the number.

The reader owns `backlog_age_seconds` and `problem`: it computes them and never trusts those fields from the report file.

## Consequences

A lane that falls behind is reported up to two hours later than before. Recall can miss the newest content of that lane for that long without an alarm. A large live transcript already waits up to an hour for its next version by design, so this is the same order of delay.

A report written before this change has no `backlog_since`. A backlog in such a report reads `degraded` with "since an unrecorded time" until that lane's next pass.

A source can also go fifteen minutes without a refresh when its hooks are idle. The read-only probe reports the age and sets `indexing_recheck` only if every issue is an old, dated sample with no known pending files or chunks. An active guard can request `compound-memory-service tick --confirm-idle` with its usual binary, home and workspace. The service checks again under the refresh lock and runs one admitted pass if still needed. The guard samples again for its verdict. Newly arrived input is discovered by the normal capture path. Failed, undated or overdue backlogged coverage stays visible immediately.

## Tests

The tests fail if a one-pass carry-over produced by the real capture path reads anything but `ready`, during the next pass or after it; if a backlog renewed by every pass loses its first date or stays `ready` past the limit; if a backlog with a missing, unreadable or future start is excused; if a hard failure, an unexplained limit or a stale lane is excused by a recent backlog; or if a lane that is not ready reaches the report without its name and reason.
