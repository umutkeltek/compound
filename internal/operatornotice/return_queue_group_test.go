package operatornotice

import (
	"slices"
	"strings"
	"testing"
	"time"

	"compound/internal/attention"
)

func heldGroup(ids ...string) attention.Group {
	return attention.Group{
		Key:             "workbench:blocked-on-you",
		Area:            "workbench-blocked-on-you",
		Band:            attention.BandNeedsYou,
		Source:          attention.SourceWorkbench,
		Kind:            attention.KindGateAdmit,
		Count:           len(ids),
		OperatorSummary: strings.Repeat("I", len(ids)) + " held for your answer.",
		ItemIDs:         ids,
		OldestCreatedAt: "2026-08-01T00:00:00Z",
	}
}

func watchHolds(t *testing.T) *[]string {
	t.Helper()
	var calls []string
	previous := holdFn
	holdFn = func(homePath, workID, through string, now time.Time) *WorkHold {
		calls = append(calls, workID)
		return previous(homePath, workID, through, now)
	}
	t.Cleanup(func() { holdFn = previous })
	return &calls
}

func onlyRow(t *testing.T, homePath, id string) ReturnQueueEntry {
	t.Helper()
	var found []ReturnQueueEntry
	for _, e := range readQueue(t, homePath) {
		if e.Status == ReturnQueueQueued || e.ID == id {
			found = append(found, e)
		}
	}
	if len(found) != 1 || found[0].ID != id {
		t.Fatalf("want one note %s, got %+v", id, found)
	}
	return found[0]
}

func TestAwayFlushKeepsOneHeldNotePerGroupAndUpdatesItsCount(t *testing.T) {
	homePath := seedHeldHome(t, "work_a", "work_b", "work_c")
	installPresence(t, homePath, awayFrom, awayWindowEnd)
	calls := watchHolds(t)
	group := heldGroup("work_a", "work_b")
	id := returnQueueRowID(group, "work_a")
	if id != ReturnQueueIDFor(HoldIDFor(group), group.Kind) {
		t.Fatalf("group note id must follow the group, not a member: %s", id)
	}
	captureCards(t, homePath, reportWith(group), fixedNow)
	first := onlyRow(t, homePath, id)
	if first.Summary != "II held for your answer." || first.WorkID != "work_a" || !slices.Equal(first.Members, []string{"work_a", "work_b"}) {
		t.Fatalf("first note: %+v", first)
	}
	if first.Holds["work_a"] == nil || first.Holds["work_b"] == nil || first.Holds["work_b"].Outcome != holdOutcomeAlreadyHeld {
		t.Fatalf("each member keeps its own hold record: %+v", first.Holds)
	}
	group = heldGroup("work_a", "work_b", "work_c")
	captureCards(t, homePath, reportWith(group), fixedNow.Add(time.Minute))
	grown := onlyRow(t, homePath, id)
	if grown.Summary != "III held for your answer." || grown.At != first.At || len(grown.Members) != 3 {
		t.Fatalf("a bigger count must update the same note: %+v", grown)
	}
	group = heldGroup("work_c")
	captureCards(t, homePath, reportWith(group), fixedNow.Add(2*time.Minute))
	shrunk := onlyRow(t, homePath, id)
	if shrunk.Summary != "I held for your answer." || shrunk.WorkID != "work_c" || !slices.Equal(shrunk.Members, []string{"work_c"}) {
		t.Fatalf("a smaller count must update the same note: %+v", shrunk)
	}
	if !slices.Equal(*calls, []string{"work_a", "work_b", "work_c"}) {
		t.Fatalf("only members new to the group are parked: %v", *calls)
	}
}

func TestAwayFlushQueuesNewWorkBehindAnAcknowledgedGroupMember(t *testing.T) {
	homePath := seedHeldHome(t, "work_first", "work_later")
	installPresence(t, homePath, awayFrom, awayWindowEnd)
	group := heldGroup("work_first", "work_later")
	id := returnQueueRowID(group, "work_first")
	captureCards(t, homePath, reportWith(group), fixedNow)
	if code, _, stderr := runRQ(t, homePath, fixedNow.Add(time.Minute), "ack", id, "--by", "lane:test"); code != 0 {
		t.Fatalf("ack exit %d: %s", code, stderr)
	}
	group = heldGroup("work_first")
	captureCards(t, homePath, reportWith(group), fixedNow.Add(2*time.Minute))
	if fewer := onlyRow(t, homePath, id); fewer.Status != ReturnQueueAcked || fewer.Summary != "I held for your answer." {
		t.Fatalf("a member leaving updates an acknowledged note without reopening it: %+v", fewer)
	}
	group = heldGroup("work_first", "work_later")
	captureCards(t, homePath, reportWith(group), fixedNow.Add(3*time.Minute))
	back := onlyRow(t, homePath, id)
	if back.Status != ReturnQueueQueued || back.AckedBy != "lane:test" || back.Summary != "II held for your answer." {
		t.Fatalf("new work in the group must reopen the one note: %+v", back)
	}
	if len(readQueue(t, homePath)) != 1 {
		t.Fatalf("the group must keep exactly one note: %+v", readQueue(t, homePath))
	}
}

func TestAwayFlushMergesOlderPerItemHeldNotesIntoTheGroupNote(t *testing.T) {
	homePath := seedHeldHome(t, "work_old_queued", "work_old_acked", "work_fresh")
	installPresence(t, homePath, awayFrom, awayWindowEnd)
	group := heldGroup("work_old_queued", "work_old_acked", "work_fresh")
	legacy := func(workID, status string) ReturnQueueEntry {
		return ReturnQueueEntry{
			ID: ReturnQueueIDFor(workID, group.Kind), At: fixedNow.Add(-time.Hour).Format(time.RFC3339), Kind: group.Kind,
			WorkID: workID, HoldID: HoldIDFor(group), Summary: "II held for your answer.", Status: status,
			Hold: &WorkHold{Outcome: holdOutcomeHeld, PolicyDecisionID: "pd_" + workID},
		}
	}
	other := ReturnQueueEntry{ID: "rq_other", Kind: "adjudicate", WorkID: "work_old_queued", HoldID: "opnotice_other", Status: ReturnQueueQueued}
	writeQueueLines(t, homePath, legacy("work_old_queued", ReturnQueueQueued), legacy("work_old_acked", ReturnQueueAcked), other)
	calls := watchHolds(t)
	captureCards(t, homePath, reportWith(group), fixedNow)
	id := returnQueueRowID(group, "work_old_queued")
	byID := map[string]ReturnQueueEntry{}
	for _, e := range readQueue(t, homePath) {
		byID[e.ID] = e
	}
	merged := byID[ReturnQueueIDFor("work_old_queued", group.Kind)]
	if merged.Status != ReturnQueueAcked || merged.AckedBy != awayHoldActor || !strings.Contains(merged.AckReason, id) {
		t.Fatalf("an older per-item note is closed into the group note by the system: %+v", merged)
	}
	if acked := byID[ReturnQueueIDFor("work_old_acked", group.Kind)]; acked.AckedBy != "" || acked.Status != ReturnQueueAcked {
		t.Fatalf("an older acknowledgement stays as it was: %+v", acked)
	}
	if byID["rq_other"].Status != ReturnQueueQueued {
		t.Fatalf("a note from another group is untouched: %+v", byID["rq_other"])
	}
	note := byID[id]
	if note.Status != ReturnQueueQueued || note.Holds["work_old_queued"].PolicyDecisionID != "pd_work_old_queued" || note.Holds["work_old_acked"].PolicyDecisionID != "pd_work_old_acked" {
		t.Fatalf("the group note carries the older hold records: %+v", note)
	}
	if !slices.Equal(*calls, []string{"work_fresh"}) {
		t.Fatalf("members parked under an older note are not parked again: %v", *calls)
	}
}

func TestAwayCardNamesTheGroupNote(t *testing.T) {
	homePath := seedHeldHome(t, "work_a", "work_b")
	installPresence(t, homePath, awayFrom, awayWindowEnd)
	group := heldGroup("work_a", "work_b")
	body := captureCards(t, homePath, reportWith(group), fixedNow)
	if !strings.Contains(body, "return-queue show "+returnQueueRowID(group, "work_a")) || strings.Contains(body, ReturnQueueIDFor("work_a", group.Kind)) {
		t.Fatalf("the away card must point at the group note: %s", body)
	}
}

func TestAwayFlushReopensTheGroupNoteWhenTheGroupReturns(t *testing.T) {
	homePath := seedHeldHome(t, "work_a", "work_b")
	installPresence(t, homePath, awayFrom, awayWindowEnd)
	calls := watchHolds(t)
	group := heldGroup("work_a", "work_b")
	id := returnQueueRowID(group, "work_a")
	captureCards(t, homePath, reportWith(group), fixedNow)
	if code, _, stderr := runRQ(t, homePath, fixedNow.Add(time.Minute), "ack", id, "--by", "lane:test"); code != 0 {
		t.Fatalf("ack exit %d: %s", code, stderr)
	}
	captureCards(t, homePath, reportWith(group), fixedNow.Add(2*time.Minute))
	if still := onlyRow(t, homePath, id); still.Status != ReturnQueueAcked {
		t.Fatalf("an unchanged group keeps its acknowledgement: %+v", still)
	}
	captureCards(t, homePath, reportWith(), fixedNow.Add(3*time.Minute))
	captureCards(t, homePath, reportWith(group), fixedNow.Add(4*time.Minute))
	back := onlyRow(t, homePath, id)
	if back.Status != ReturnQueueQueued || back.Holds["work_b"] == nil {
		t.Fatalf("a group that returns after acknowledgement reopens its one note: %+v", back)
	}
	if !slices.Equal(*calls, []string{"work_a", "work_b", "work_a", "work_b"}) {
		t.Fatalf("a returning group parks its members again: %v", *calls)
	}
}
