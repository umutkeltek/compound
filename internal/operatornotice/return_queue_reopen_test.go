package operatornotice

import (
	"strings"
	"testing"
	"time"

	"compound/internal/attention"
)

func TestReturnQueueAckReasonAndManualReopen(t *testing.T) {
	homePath := t.TempDir()
	entry := ReturnQueueEntry{ID: "rq_example", Status: ReturnQueueQueued}
	phone := ReturnQueueEntry{ID: "rq_phone", Status: ReturnQueueAcked, Phone: &PhoneQuestion{}}
	writeQueueLines(t, homePath, entry, phone)
	if code, _, stderr := runRQ(t, homePath, fixedNow, "ack", entry.ID, "--by", "lane:test", "--reason", "   "); code != 2 {
		t.Fatalf("blank reason exit %d: %s", code, stderr)
	}
	if code, _, stderr := runRQ(t, homePath, fixedNow, "ack", entry.ID, "--by", "lane:test", "--reason", "The question was handled."); code != 0 {
		t.Fatalf("ack exit %d: %s", code, stderr)
	}
	if code, _, stderr := runRQ(t, homePath, fixedNow, "ack", entry.ID, "--by", "lane:second", "--reason", "Duplicate."); code != 0 {
		t.Fatalf("repeated ack exit %d: %s", code, stderr)
	}
	if code, _, stderr := runRQ(t, homePath, fixedNow, "reopen", phone.ID); code != 1 {
		t.Fatalf("phone reopen exit %d: %s", code, stderr)
	}
	if code, _, stderr := runRQ(t, homePath, fixedNow, "reopen", entry.ID); code != 0 {
		t.Fatalf("reopen exit %d: %s", code, stderr)
	}
	code, out, stderr := runRQ(t, homePath, fixedNow, "show", entry.ID)
	if code != 0 || !strings.Contains(out, `"status": "queued"`) ||
		!strings.Contains(out, `"acked_by": "lane:test"`) || !strings.Contains(out, `"ack_reason": "The question was handled."`) {
		t.Fatalf("reopen must preserve prior acknowledgement: exit %d\n%s\n%s", code, out, stderr)
	}
}

func TestAwayFlushReopensAnAcknowledgedAskAfterItReturns(t *testing.T) {
	homePath := seedHeldHome(t, "work_recurring_ask")
	installPresence(t, homePath, awayFrom, awayWindowEnd)
	group := needsYouGroup("example-review", "work_recurring_ask", true)
	frontier := reportWith(group)
	captureCards(t, homePath, frontier, fixedNow)
	entry := readQueue(t, homePath)[0]
	if code, _, stderr := runRQ(t, homePath, fixedNow.Add(time.Minute), "ack", entry.ID, "--by", "lane:test"); code != 0 {
		t.Fatalf("ack exit %d: %s", code, stderr)
	}
	captureCards(t, homePath, frontier, fixedNow.Add(2*time.Minute))
	if current := readQueue(t, homePath)[0]; current.Status != ReturnQueueAcked {
		t.Fatalf("same outstanding ask was re-queued: %+v", current)
	}
	captureCards(t, homePath, reportWith(), fixedNow.Add(3*time.Minute))
	group.OperatorSummary = "The review question came back."
	captureCards(t, homePath, reportWith(group), fixedNow.Add(4*time.Minute))
	captureCards(t, homePath, reportWith(group), fixedNow.Add(5*time.Minute))
	entries := readQueue(t, homePath)
	if len(entries) != 1 || entries[0].ID != entry.ID || entries[0].Status != ReturnQueueQueued ||
		entries[0].Summary != group.OperatorSummary || entries[0].At != entry.At || entries[0].AckedBy != "lane:test" {
		t.Fatalf("returning ask must reopen the same row once: %+v", entries)
	}
}

func TestAwayFlushReopensAskAcknowledgedAfterItDisappears(t *testing.T) {
	homePath := seedHeldHome(t, "work_returning")
	installPresence(t, homePath, awayFrom, awayWindowEnd)
	report := reportWith(needsYouGroup("example-review", "work_returning", true))
	captureCards(t, homePath, report, fixedNow)
	entry := readQueue(t, homePath)[0]
	captureCards(t, homePath, reportWith(), fixedNow.Add(time.Minute))
	if code, _, stderr := runRQ(t, homePath, fixedNow.Add(2*time.Minute), "ack", entry.ID, "--by", "lane:test"); code != 0 {
		t.Fatalf("ack exit %d: %s", code, stderr)
	}
	captureCards(t, homePath, report, fixedNow.Add(3*time.Minute))
	if current := readQueue(t, homePath)[0]; current.ID != entry.ID || current.Status != ReturnQueueQueued {
		t.Fatalf("returning ask should reopen its acknowledged row: %+v", current)
	}
}

func TestAwayFlushKeepsContinuouslyPresentGroupMemberAcknowledged(t *testing.T) {
	homePath := seedHeldHome(t, "work_first", "work_second")
	installPresence(t, homePath, awayFrom, awayWindowEnd)
	group := needsYouGroup("example-hold", "work_second", true)
	captureCards(t, homePath, reportWith(group), fixedNow)
	entry := readQueue(t, homePath)[0]
	if code, _, stderr := runRQ(t, homePath, fixedNow.Add(time.Minute), "ack", entry.ID, "--by", "lane:test"); code != 0 {
		t.Fatalf("ack exit %d: %s", code, stderr)
	}
	group.ItemIDs = []string{"work_first", "work_second"}
	group.Count = 2
	captureCards(t, homePath, reportWith(group), fixedNow.Add(2*time.Minute))
	group.ItemIDs = []string{"work_second"}
	group.Count = 1
	captureCards(t, homePath, reportWith(group), fixedNow.Add(3*time.Minute))
	for _, current := range readQueue(t, homePath) {
		if current.ID == entry.ID {
			if current.Status != ReturnQueueAcked {
				t.Fatalf("continuously present group member reopened: %+v", current)
			}
			return
		}
	}
	t.Fatalf("queue dropped %s", entry.ID)
}

func TestAwayFlushPreservesAbsenceAcrossAcknowledgementAndManualReopen(t *testing.T) {
	for _, reverse := range []bool{true, false} {
		name := "absence arrives after acknowledgement"
		if !reverse {
			name = "manual reopen preserves absence"
		}
		t.Run(name, func(t *testing.T) {
			homePath := seedHeldHome(t, "work_returning")
			installPresence(t, homePath, awayFrom, awayWindowEnd)
			report := reportWith(needsYouGroup("example-review", "work_returning", true))
			captureCards(t, homePath, report, fixedNow)
			entry := readQueue(t, homePath)[0]
			ack := func(at time.Time) {
				t.Helper()
				if code, _, stderr := runRQ(t, homePath, at, "ack", entry.ID, "--by", "lane:test"); code != 0 {
					t.Fatalf("ack exit %d: %s", code, stderr)
				}
			}
			ack(fixedNow.Add(2 * time.Minute))
			if reverse {
				captureCards(t, homePath, reportWith(), fixedNow.Add(time.Minute))
			} else {
				captureCards(t, homePath, reportWith(), fixedNow.Add(3*time.Minute))
				if code, _, stderr := runRQ(t, homePath, fixedNow.Add(4*time.Minute), "reopen", entry.ID); code != 0 {
					t.Fatalf("reopen exit %d: %s", code, stderr)
				}
				ack(fixedNow.Add(5 * time.Minute))
			}
			captureCards(t, homePath, report, fixedNow.Add(6*time.Minute))
			if current := readQueue(t, homePath)[0]; current.Status != ReturnQueueQueued {
				t.Fatalf("returning ask must reopen using the preserved absence: %+v", current)
			}
		})
	}
}

func TestAwayFlushRejectsAnOlderReportBeforeParkingFreshWork(t *testing.T) {
	homePath := seedHeldHome(t, "work_stale")
	installPresence(t, homePath, awayFrom, awayWindowEnd)
	captureCards(t, homePath, reportWith(), fixedNow.Add(2*time.Minute))
	captureCards(t, homePath, reportWith(needsYouGroup("example-review", "work_stale", true)), fixedNow)
	if entries := readQueue(t, homePath); len(entries) != 0 {
		t.Fatalf("older report queued a new row after a newer empty report: %+v", entries)
	}
}

func TestAwayFlushQueuesNewWorkBehindAnAcknowledgedGroupMember(t *testing.T) {
	homePath := seedHeldHome(t, "work_first", "work_later")
	installPresence(t, homePath, awayFrom, awayWindowEnd)
	group := needsYouGroup("example-hold", "work_first", true)
	group.Source, group.Kind = attention.SourceWorkbench, attention.KindGateAdmit
	captureCards(t, homePath, reportWith(group), fixedNow)
	first := readQueue(t, homePath)[0]
	if code, _, stderr := runRQ(t, homePath, fixedNow.Add(time.Minute), "ack", first.ID, "--by", "lane:test"); code != 0 {
		t.Fatalf("ack exit %d: %s", code, stderr)
	}
	group.ItemIDs = append(group.ItemIDs, "work_later")
	group.Count = len(group.ItemIDs)
	captureCards(t, homePath, reportWith(group), fixedNow.Add(2*time.Minute))
	entries := readQueue(t, homePath)
	if len(entries) != 2 || entries[0].ID != first.ID || entries[0].Status != ReturnQueueAcked ||
		entries[1].WorkID != "work_later" || entries[1].Status != ReturnQueueQueued {
		t.Fatalf("group must queue fresh work and leave the older acknowledgement in place: %+v", entries)
	}
}

func TestAwayFlushDoesNotReopenFromOutOfOrderObservations(t *testing.T) {
	type observation struct {
		after   time.Duration
		present bool
	}
	for _, tc := range []struct {
		name         string
		observations []observation
	}{
		{name: "late absence in same second", observations: []observation{
			{after: 3*time.Second + 900*time.Millisecond, present: true},
			{after: 3*time.Second + 500*time.Millisecond, present: false},
			{after: 4 * time.Second, present: true},
		}},
		{name: "late presence between two absences", observations: []observation{
			{after: 2 * time.Second, present: false},
			{after: 4 * time.Second, present: false},
			{after: 3 * time.Second, present: true},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			homePath := seedHeldHome(t, "work_recurring_ask")
			installPresence(t, homePath, awayFrom, awayWindowEnd)
			frontier := reportWith(needsYouGroup("example-review", "work_recurring_ask", true))
			captureCards(t, homePath, frontier, fixedNow)
			entry := readQueue(t, homePath)[0]
			if code, _, stderr := runRQ(t, homePath, fixedNow.Add(time.Second), "ack", entry.ID, "--by", "lane:test"); code != 0 {
				t.Fatalf("ack exit %d: %s", code, stderr)
			}
			for _, obs := range tc.observations {
				report := reportWith()
				if obs.present {
					report = frontier
				}
				captureCards(t, homePath, report, fixedNow.Add(obs.after))
			}
			if current := readQueue(t, homePath)[0]; current.Status != ReturnQueueAcked {
				t.Fatalf("stale observation reopened the row: %+v", current)
			}
		})
	}
}
