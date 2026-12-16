# ADR-0018 Typed knowledge notes live in the finding home

Accepted.

## Context

Agents saved private notes with `compound finding record`, but no agent was
ever shown them: a finding is evidence, never ambient recall. Work that spans
products, channels and campaigns needs the opposite for a small, typed subset
of notes: what the operator said, what was tried, what failed, and what an
agent only guessed, shown to the next agent when related work starts.

## Decision

A finding may carry an optional `knowledge` block: the kind of statement
(objective, instruction, decision, idea, suggestion, assumption, observation,
result), who said it (`operator` with the exact words and a source, or
`agent:<name>`), how sure it is, when the thing happened, a review date, an
outcome for results, links (`contradicts`, `supports`, `supersedes` with a
correction) and facets (product, problem, audience, offer, channel,
experiment, moment, competitor, area, pipeline, objective, campaign).
Dimensions, weights, aliases and staleness defaults are data
(`internal/finding/knowledge_facets.yaml`, overlay
`COMPOUND_HOME/config/knowledge-facets.yaml`).

The record stays in the finding home. No new store and no new package:
`internal/finding` validates who may say what, writes a derived index
(`indexes/finding-knowledge.jsonl`, rebuildable at any time) and reads an
optional read-only outside feed (`state/knowledge-projection.jsonl`) written by
private tools. `internal/contract` owns one recall function used by
`compound orient --brief`, `compound memory prompt-check`, the record
acknowledgement and `compound finding recall`. It scores facets (with rarity),
words, meaning (`knowledge:<id>` in the brief's meaning index) and one hop
through a shared non-product facet, then time and kind. It keeps a campaign or
experiment note inside its scope, hides superseded notes, flags stale, disputed
and conflicting notes, flags notes from another product, and mixes the result
so the operator's statements cannot crowd out evidence. A line is shown only when it shares
a tag with the work (a `pipeline` value counts only when the caller names it),
is one hop from such a line, or has a meaning match above the threshold,
with independent evidence. A shared product and a word from the note can
confirm a meaning match. A word-ranked note can also match a named source file.
When the task gives a directory, the citation must identify that directory.
Numbers, dotted versions (including prerelease and build metadata), and Git ranges anchored by a commit, HEAD or a standard branch reference alone do not name files. Without a named file,
a ranked note can match two words in its topic or cited path, a topic word
and two source terms, the same opening word plus a second term in the opening
clause, or a consecutive pair of task
words in its body. The last group applies only within the task's named product
boundary. A note filed under a different product can still match when its body
explicitly names the requested product and repeats four consecutive task words,
with distinct search terms at both ends. The served record identifies the reason for each match.

The brief shows these notes in their own section with a reason per line
(240 bytes at most; the body gives way first, then the source, never the id,
the reason or a warning for most notes). A method line keeps its rule and
complete objections before secondary reasons, and compacts a study citation
with its evidence grade. If objection identifiers would cut the rule within its 120-byte allowance, the
line shows a dispute warning and the structured flags retain the identifiers. The notes use their own 1,500-byte room; the brief cap rises
from 6,000 to 7,500 bytes by exactly that room. Inside its limit of 6 the brief
keeps at most 2 operator statements and 2 open commitments, and at least 1 open
commitment (overdue first), 1 failed result and 2 evidence lines when they
exist. With no matching note the brief is byte-for-byte what it was. Each brief
logs which notes it showed, why, the recall time and the bytes added.

The latest correction for each note is also projected to
`indexes/finding-knowledge-corrections.json`. Recall and `finding show` read the
whole map so older corrections still apply beyond the 4 MiB note-body window.
Readers collect pending rows before reading the index. This keeps a note
visible if its marker is cleared as the index is published. They check for
new pending rows again after the index read so a correction published during
that read can still apply. The finding ID joins the three results.
The existing reindex job rebuilds both projections from the finding records.
Before publication, a rebuild checks previously indexed corrections against the records it read. A missing or unreadable correction or target, or a lost correction relationship, keeps the previous index and correction map in place until the records are restored.
The map records which index prefix it covers. Recall reads any uncovered
corrections that would fall outside the note window. An older home without a
map uses the full legacy index for those edges until the job rebuilds it.

The brief and prompt-check never build the index. If it is missing, they can
show pending notes and log the missing index. A writer can initialize it from at most
16 directory entries. Writers wait up to 200 ms for the index lock and check
only the last 128 KiB when appending. A busy lock or a larger missing index
leaves the new finding durable and appends its clipped index row to the pending
marker. This derived row adds no write sync. Recall can open the finding if
the marker has only an ID or the clipped row was interrupted. An empty marker from a duplicate
retry signals index repair without bringing an older note back into recall.
The meaning-index job
owns the full rebuild when the index is missing, older than the newest finding,
or a published finding still has a pending marker. Reads require a regular file.
Lists, history, show, explicit recall and the meaning-index job read the
entire local index one line at a time. The reader limits each line to 1 MiB and reports damaged
lines. Status checks and sorting still need the decoded entries in memory.
Brief and prompt recall read the newest 4 MiB of note bodies and report
when that window excludes older rows. Recall has a deadline (300 ms in the brief, 150 ms in
prompt-check) and shows nothing past it, with the reason in the served record.
Before it publishes a note that changes recall (a typed note, or a finding that
supersedes one) a writer leaves a marker in `indexes/finding-knowledge.pending/`
and removes it once its index line is written. The job can pick up a published
pending finding at any age, even after an unrelated append. A rebuild clears
markers it covered. It leaves other markers available to writers publishing
without the index lock. `finding doctor` reports missing index rows and lists
markers that have lasted over 2 minutes, including abandoned reservations.
Feed rows pass the same typed rules as a record and can never supersede
a finding. The feed participates in local-note status for the brief,
`finding list --knowledge`, and `finding doctor`. The doctor reports malformed
feed rows even when the home has no local findings. Note text enters the meaning index only when the embedder runs on
this machine (a loopback address), through a client that follows no redirect
and checks the address it actually dials.

## Consequences

A typed note is shown as labelled evidence with its source. It is still never
a promoted Claim and never a ledger byte; promotion stays the governed memory
door. A finding without the block behaves exactly as before and is never shown
in a brief. The index is a projection: losing it costs one rebuild, and
`compound finding doctor` reports parity between the home and the index.

## Amendment 2026-12-01: methods, held and missed

A ninth kind, `method`, holds a checked rule an agent can act on ("When
<situation>: <move>"). A method is refused unless it has a visible source,
certainty `measured` or `observed` (an untested claim is an `assumption`), a
check-again date (`review_by`), a `wrong_if` line (the result that would show
it wrong; only a method or an assumption may carry one) and at least one
`area` facet. The embedded catalog maps the words an agent uses for an area of
growth work (paywall, price change, store listing, churn) to the growth-catalog
area ids; it leaves engineering words alone.

A method never fades with age; only its check-again date marks it stale. Its
line reads `Method, <certainty>: <body>`. With floors on, the brief keeps the
first ranked method that shares an `area` tag with the work before every other
floor; a method admitted only by meaning or by a hop gets no floor. With the mix
on, a brief shows at most two methods.

A current `result` that lists a note in `supports` counts as one test it held,
in `contradicts` as one it missed; notes of other kinds count nothing. A line
with tests carries `held in H of N own tests`, and its score gets one more
factor, `1 + 0.1 x (held - missed)`, kept inside 0.7 to 1.3 (`x tests F` in
`compound finding recall`). The served record logs the task's facets
(`task_facets`, `dim=value`, never the task text), so a reader can find areas of
work that had no method.
