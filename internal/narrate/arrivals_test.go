package narrate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"compound/internal/finding"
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

func TestArrivalWindowUsesSevenDaysWhenCursorIsOld(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	cutoff := now.Add(-backlogWindow)
	got := arrivalSince(time.Time{}, now.AddDate(0, -2, 0), now)
	if !got.Equal(cutoff) {
		t.Fatalf("old cursor used %s, want %s", got, cutoff)
	}
	for _, since := range []time.Time{got, now.Add(-time.Hour)} {
		items := []Arrival{
			{ID: "too old", ArrivedAt: cutoff.Add(-time.Nanosecond)},
			{ID: "boundary", ArrivedAt: cutoff},
			{ID: "future", ArrivedAt: now.Add(time.Nanosecond)},
		}
		report := BuildChanges(since, now, items, nil, nil, false, nil)
		if len(report.Items) != 1 || report.Items[0].ID != "boundary" || !report.BacklogSince.Equal(cutoff) {
			t.Fatalf("bad window: %+v", report)
		}
	}
	explicit := now.AddDate(0, 0, -14)
	if got := arrivalSince(explicit, cutoff, now); !got.Equal(explicit) {
		t.Fatalf("explicit since changed to %s", got)
	}
}

func TestArrivalCapKeepsOldUnansweredAndCountsHiddenRows(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	var items []Arrival
	for i := range 25 {
		items = append(items, Arrival{ID: fmt.Sprintf("recent-%d", i), ArrivedAt: now.Add(-time.Duration(i) * time.Minute)})
	}
	items = append(items,
		Arrival{ID: "older", ArrivedAt: now.Add(-48 * time.Hour)},
		Arrival{ID: "old", ArrivedAt: now.Add(-26 * time.Hour)},
		Arrival{ID: "observation", ArrivedAt: now.Add(-time.Hour), Fold: true},
		Arrival{ID: "answered", ArrivedAt: now.Add(-time.Hour), Work: []Outcome{{ID: "work-1", State: "ready"}}},
	)
	report := BuildChanges(now.Add(-24*time.Hour), now, items, nil, nil, false, nil)
	if len(report.Items) != 20 || report.Items[0].ID != "older" || report.Items[1].ID != "old" || report.Items[2].ID != "recent-0" {
		t.Fatalf("bad display order or cap: %+v", report.Items)
	}
	want := ArrivalCounts{TotalArrived: 27, Backlog: 2, WithAction: 1, NothingYet: 28, Folded: 9}
	if report.Counts != want {
		t.Fatalf("counts = %+v, want %+v", report.Counts, want)
	}
}

func TestNarrateFindingKindsAndExactNightlyLinks(t *testing.T) {
	homePath := t.TempDir()
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	makeFinding := func(topic, body string, knowledge *finding.Knowledge) finding.Finding {
		t.Helper()
		row, err := finding.Record(homePath, finding.Finding{Topic: topic, Body: body, Knowledge: knowledge}, now)
		if err != nil {
			t.Fatal(err)
		}
		return row
	}
	quote := "Please fix that label."
	words := makeFinding("operator", quote, &finding.Knowledge{
		Kind: finding.KindInstruction, By: finding.ByOperator, Quote: quote, Source: "his-words:one",
	})
	suggestion := makeFinding("suggestion", "Consider another label.", &finding.Knowledge{
		Kind: finding.KindSuggestion, By: "agent:codex",
	})
	observation := makeFinding("observation", "A decision is required.", &finding.Knowledge{
		Kind: finding.KindObservation, By: "agent:codex",
	})
	raw := makeFinding("untyped", "Please fix this today.", nil)
	dir := t.TempDir()
	t.Setenv("OPERATOR_STATEMENTS_DIR", dir)
	t.Setenv("COS_DUE_FILE", filepath.Join(dir, "due", "due.jsonl"))
	write := func(name, body string) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("ledger.jsonl", `{"id":"S1","v":1,"words":"Please fix that label.","source":{"ref":"his-words:one"}}
{"id":"S2","v":1,"words":"Please fix that label.","source":{"ref":"his-words:two"}}
{"id":"S3","v":1,"words":"A completed sentence.","date":"2026-12-22","job":{"row":"words-fix-2026-12-20","verdict":"PASS","result":"It works."}}
{"id":"S4","v":1,"words":"A different sentence.","date":"2026-12-15","source":{"ref":"his-words:old"}}
{"id":"S5","v":1,"words":"The sentence actually picked.","date":"2026-12-22","class":"need","family":"different"}
broken`)
	write("due/due.jsonl", `{"key":"words-fix-2026-12-22","what":"Family fix. Read the current sentence packet at packet.md. Lead S1 (operator quote): \"Please fix that label.\"","status":"open"}
{"key":"words-different-2026-12-20","what":"Family different. Read the current sentence packet at packet.md. Lead S4 (operator quote): \"A different sentence.\"","status":"replaced by another row"}
{"key":"words-different-2026-12-21","what":"Family different. Read the current sentence packet at packet.md. Lead S4 (operator quote): \"A different sentence.\"","status":"done 2026-12-21 11:00Z: WORDS PASS"}`)
	write("product-loop/artifacts/words-different-2026-12-21/family-run.md", "SENTENCE: S5\nRESULT: It was fixed.")
	outcomes, err := loadOperatorOutcomes(homePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(outcomes.warnings) != 1 {
		t.Fatalf("malformed ledger row was not reported: %+v", outcomes.warnings)
	}
	completed := outcomes.forArrival(Arrival{quote: "A completed sentence.", ArrivedAt: now})
	if len(completed) != 1 || completed[0].State != "completed" || completed[0].Summary != "It works." {
		t.Fatalf("lost verified writeback: %+v", completed)
	}
	if links := outcomes.forArrival(Arrival{quote: "A different sentence.", Refs: []string{"his-words:old"}, ArrivedAt: now}); len(links) != 0 {
		t.Fatalf("closed and replaced rows linked as open: %+v", links)
	}
	picked := outcomes.forArrival(Arrival{quote: "The sentence actually picked.", ArrivedAt: now})
	if len(picked) != 1 || picked[0].State != "completed" || picked[0].ID != "words-different-2026-12-21" {
		t.Fatalf("verified Due result did not follow the sentence named by the result: %+v", picked)
	}
	if links := outcomes.forArrival(Arrival{quote: "A completed sentence.", Refs: []string{"his-words:new"}, ArrivedAt: now}); len(links) != 0 {
		t.Fatalf("different source linked by quote: %+v", links)
	}

	found, err := loadNarrateFindings(homePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range found.items {
		switch row.ID {
		case words.ID:
			linked := outcomes.forArrival(row)
			if row.Source != "Your words" || row.Fold || len(linked) != 1 || linked[0].ID != "words-fix-2026-12-22" {
				t.Fatalf("operator row %+v, links %+v", row, linked)
			}
			row.Refs = nil
			if links := outcomes.forArrival(row); len(links) != 0 {
				t.Fatalf("ambiguous quote received links: %+v", links)
			}
		case suggestion.ID:
			if row.Fold {
				t.Fatalf("typed suggestion was folded: %+v", row)
			}
		case observation.ID, raw.ID:
			if !row.Fold || row.Summary != "" {
				t.Fatalf("informational finding was rendered: %+v", row)
			}
		default:
			t.Fatalf("unexpected row: %+v", row)
		}
	}
}
