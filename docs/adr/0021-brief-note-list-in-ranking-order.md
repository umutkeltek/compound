# ADR-0021 The brief's note list is in ranking order

Accepted. 2026-12-09.

## Context

`compound orient --brief` lists up to six notes for a task. They come from two rankings of the note folders: one by the words a note shares with the task, one by words plus meaning. The choice keeps the best word matches, adds up to two notes that only the meaning ranking serves, then the rest.

The list used to alternate the two parts: first word match, first meaning match, second word match, second meaning match, then the rest. The place of a note in the list followed its kind, not its score.

The brief prints the notes it keeps grouped by folder, in this order inside a folder. The size cap drops the last note of the ranked list first, down to three. So the list has to end with the note the ranking puts last, and it did not. Measured on 2026-12-09 with the same notes, task and cap for both orders: a note ranked second of six by words plus meaning stood fifth in the list. A brief cut to three notes lost it and kept two notes it outranked, and the nightly memory check lost the fact that only this note holds.

## Decision

1. The note list is in the order of the ranking that kept each note: the notes the words-plus-meaning ranking holds, in its order, then the notes only the word ranking kept, in its order.
2. The choice does not change: the same notes, the same number left out.
3. Decisions and lessons keep the alternating order. This was measured on notes only.

## Consequences

A note that only the meaning ranking serves no longer takes the second place by right of its kind; it takes the place its score gives it. With meaning off nothing changes. A brief that is not cut holds the same notes in another order, in the same bytes.

## Tests

`TestACutBriefKeepsTheNotesTheCombinedRankingPutsFirst` renders a brief that the size cap cuts to three notes and fails on the alternating order, which kept the second word match and lost the word match that ranks second by words plus meaning. `TestTheNoteListEndsWhereTheRankingEnds` checks at the ranking's level that the notes are the same as before, in the order of the ranking that kept them, and that decisions and lessons still alternate.
