# ADR-0022 A freshness warning rides beside the note description

Accepted. 2026-12-09.

## Context

With a `validity:` section a note whose verdict says a newer reading changed part of it keeps its place in the brief and carries a short warning. The warning and the description shared one line limit of 190 bytes, so a warning of about 80 bytes cut about 80 bytes from the end of the description, and a longer warning was cut as well.

A warning says that part of a note changed. The rest still holds, and the cut took that rest. On 2026-12-06 the line of a storage rule ended right before the part that says what fills first. The note was in the brief and the nightly memory check lost that fact.

## Decision

1. The warning is printed before the description and the description keeps the room it has without one. A line with a warning is longer by the warning and one space.
2. The brief's size cap stays. The brief checks its cap before it adds the note picker's picks, the corrections line and the newest-handoff block, so those give way first. A ranked note or a memory line gives way only as before, when the brief without those additions is over the cap.
3. The warning's wording and length limits do not change.

## Consequences

A brief at the cap has less room for what it adds last. Measured on 2026-12-09 with the same notes, tasks and cap, with and without the change: one warning cost the corrections line in one brief and four warnings cost the newest-handoff block in another. No ranked note and no rule, decision or lesson line was lost in any of the six benchmark briefs.

Rejected: cutting the start of the description, which hides what the note is about; a shorter warning vocabulary, which hides why the note may be stale; a larger cap, which grows the prompt.

## Tests

`TestAFreshnessWarningRidesBesideTheDescription` fails on the old line, where the warning and the whole description did not fit. It checks the whole description after the warning, that the line grows by the warning and one space only, that a note without a warning keeps the line limit and that the brief keeps its cap. `TestALongMarkerIsClippedAndTheBriefKeepsItsCap` checks that a warning longer than its own limit is clipped and that the description after it starts inside the line it has without a warning.
