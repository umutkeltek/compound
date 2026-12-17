# ADR-0072: A phone yes moves only the item it names, once

**Status:** Accepted
**Date:** 2026-12-17
**Supersedes:** none
**Related:** `internal/work/phone_answer_release.go`, `internal/operatornotice/phone_release.go`, `internal/operatornotice/return_queue.go`, `internal/reviewqueue/phone_answer.go`, `internal/reviewartifact/resolution.go`, ADR-0008

## Context

The operator answers questions on the phone, through a signed answer from a
paired device (Pocket) or a reply to a Telegram message. Before this change, an
answer was recorded but nothing moved: the held job stayed held, and the review
item stayed under "needs you". The only exit from `held` was an operator actor,
which an agent may never claim. So agents parked work behind answers that had
already been given.

A second problem: the away flush wrote one "N held" note per member of the held
group. When the count changed, a new note appeared next to the old ones.

## Decision

### A yes is a key for one door, used once

`compound work advance <work_id> --to ready --phone-answer rq_X [--device-scope SCOPE]`
releases a held item when all of these hold:

1. `rq_X` is a phone question in the return queue that is not withdrawn and
   has a recorded `yes` or `no`.
2. `rq_X` is the id the queue derives for the item
   (`ReturnQueueIDFor(item, "phone")`), and the question's item is `<work_id>`.
3. The answer verifies (see below).
4. The answer is `yes`, and the move is `held -> ready`. Nothing else. A `no`
   moves nothing; to cancel, use the normal close path.
5. The item's evidence does not already hold `phone_answer:rq_X`.

The release records `phone_answer:rq_X` and `phone_answer_route:<route>` in the
item's evidence. The default note names the answer. The actor is the agent that
runs the command; it never becomes an operator name. Point 5 makes a second use
of the same answer fail, even after the item goes back to `held`.

The answer cannot approve more than the question asked. It cannot release a
different item, skip `ready`, or close the work.

### How an answer verifies

- **Device answers** (route `device:<id>`). The asking work item must hold the
  policy-allowed action whose id is derived from the item, the device
  destination, and the exact signed body (answer, message id, signed time,
  signature), under the device scope given with `--device-scope`. An edited
  answer, another scope, or the same key with another expiry does not match.
- **Reply answers** (Telegram or the plain phone route). The asking item must
  hold both the policy-allowed record that the question was sent and the record
  that this reply was recorded, by the same actor and at the same time. The
  reply must also fall inside the question's issue-to-deadline window. A hand-written
  `"answer": "yes"` in the queue file has no such record, so it is refused.

`compound notice return-queue phone check [--device-scope SCOPE] rq_X` runs the
same check read-only.

**Known weakness.** A reply answer carries no signature. The record that it was
received is written by the agent that holds the reply lane's lease. Anyone who
can run that lane can therefore record a reply. A device answer does not have
this weakness. Closing it needs a signed or provider-verified reply receipt,
which is separate work.

### Review items: same answer, exact mapping only

`compound reviews resolve ... --decision reviewed --phone-answer rq_X [--device-scope SCOPE]`
resolves a review item when:

- the answer verifies as above, is `yes`, and its question names this review
  item's id;
- the review file names the question in `phone_id`, and when it has
  `phone_line_sha256`, that matches the SHA-256 of the question line as asked.
  So a question reworded after it was asked does not count;
- the decision is `reviewed`. A phone `no` has no exact meaning for a review
  (park? dismiss?), so it is refused.

The resolution actor is `phone-answer:rq_X`, not `operator`. The receipt id is
derived from the question (`rec_` + hash of `phone-answer-use`, `rq_X`).
`ResolutionInput.OnceReceiptID` refuses a receipt id that already exists, so an
undo followed by a second resolve with the same answer fails.

Resolving clears "needs you" only. Any follow-up work that the review asked
for (a scanner allowlist entry, a rerun) stays separate work.

### One held note per group

The away flush now keys the gate-admit note on the group's hold id, not on a
member. The one row keeps `members` and a hold record per member
(`work_holds`). When the count changes, the same row changes in place. When a
new member joins an acknowledged note, the note opens again. When a member
leaves, an acknowledged note stays acknowledged. Older per-member rows of the
same group are closed by `compound:operator-notice` with the reason "merged
into group note …", and their hold records move to the group row, so those
members are not held again.

## Consequences

- An agent can act on an answer the operator already gave, without asking
  again, and the evidence shows which answer it used.
- No agent can release a hold without a verified yes for that exact item.
- Reply answers are only as trustworthy as the reply lane's lease (see the
  weakness above).
- `compound reviews resolve` without `--phone-answer` still defaults its actor
  to `operator`. This was already the case and is outside this change.
