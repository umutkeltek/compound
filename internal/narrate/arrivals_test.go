package narrate

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestSourceTimeoutDoesNotWaitForBlockedReader(t *testing.T) {
	ctx := context.Background()
	release := make(chan struct{})
	defer close(release)
	slow := startNarrateRead(ctx, "reviews", 20*time.Millisecond, func(context.Context) (int, error) {
		<-release
		return 1, nil
	}, func(int) { t.Error("applied timed-out data") })
	broken := startNarrateRead(ctx, "mail", time.Second, func(context.Context) (int, error) {
		return 0, errors.New("bad input")
	}, func(int) { t.Error("applied corrupt data") })
	var loaded int
	healthy := startNarrateRead(ctx, "findings", time.Second, func(context.Context) (int, error) {
		return 42, nil
	}, func(value int) { loaded = value })
	if result := slow(); result.applied || result.issue == nil || result.issue.Source != "reviews" || result.issue.Reason != "timed out" {
		t.Fatalf("slow source result %+v", result)
	}
	if result := broken(); result.applied || result.issue == nil || result.issue.Source != "mail" || result.issue.Reason != "could not read" {
		t.Fatalf("broken source result %+v", result)
	}
	if result := healthy(); !result.applied || loaded != 42 {
		t.Fatalf("healthy source result %+v, read %d", result, loaded)
	}
}

func TestChangesPutOldUnactionedItemsFirst(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	at := func(id string, hours time.Duration) Arrival {
		return Arrival{ID: id, Source: "Mail", Summary: id, ArrivedAt: now.Add(-hours * time.Hour)}
	}
	items := []Arrival{at("new", 1), at("oldest", 40), at("next oldest", 30), at("work", 25), at("decision", 28), at("outside", 169), at("exactly 24", 24)}
	work := map[string][]Outcome{"work": {{ID: "work_saved", Summary: "Respond to the note"}}}
	decisions := map[string][]Outcome{"decision": {{ID: "DEC-1", Summary: "Keep the current price"}}}
	report := BuildChanges(now.Add(-48*time.Hour), now, items, work, decisions, false, nil)
	want := []string{"oldest", "next oldest", "new", "exactly 24", "work", "decision"}
	if len(report.Items) != len(want) {
		t.Fatalf("wrong number of items: %+v", report.Items)
	}
	for i, row := range report.Items {
		if row.ID != want[i] || row.Overdue != (i < 2) {
			t.Fatalf("row %d = %+v, want %s", i, row, want[i])
		}
		if i < 4 && row.Status != "nothing yet" {
			t.Fatalf("unhandled row claims action: %+v", row)
		}
	}
	if report.Items[4].Work[0].ID != "work_saved" || report.Items[5].Decisions[0].ID != "DEC-1" {
		t.Fatalf("missing outcome links: %+v", report.Items)
	}
	defaultWindow := BuildChanges(now.Add(-24*time.Hour), now, items, work, decisions, false, nil)
	if len(defaultWindow.Items) != 4 || defaultWindow.Items[0].ID != "oldest" || !defaultWindow.Items[0].Overdue {
		t.Fatalf("default view lost the unhandled backlog: %+v", defaultWindow.Items)
	}

	partial := BuildChanges(now.Add(-48*time.Hour), now, items, work, nil, true, nil)
	for _, row := range partial.Items {
		if row.Status == "nothing yet" {
			t.Fatalf("false absence with a skipped outcome source: %+v", row)
		}
	}
}

func TestChangesKeepFailedWorkAndNormalizeEvidenceRefs(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	item := Arrival{ID: "mail", ArrivedAt: now.Add(-25 * time.Hour), Refs: []string{"candidate://memory/cand_note"}}
	work := map[string][]Outcome{"cand_note": {{ID: "work_reply", State: "failed"}}}
	report := BuildChanges(now.Add(-24*time.Hour), now, []Arrival{item}, work, nil, false, nil)
	if len(report.Items) != 1 || len(report.Items[0].Work) != 1 || !report.Items[0].Overdue || report.Items[0].Status != "nothing yet" {
		t.Fatalf("failed work should not clear an item: %+v", report.Items)
	}
}
