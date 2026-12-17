package attention

import (
	"testing"
	"time"

	"compound/internal/work"
)

func TestHeldWorkReplacedByFinishedWorkIsSetAside(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	open := []work.WorkbenchItem{
		{WorkID: "work_old_a", State: "held", ReplacedBy: "work_new_a"},
		{WorkID: "work_old_b", State: "held", ReplacedBy: "work_new_b"},
		{WorkID: "work_asked", State: "held", ReplacedBy: "work_new_c"},
		{WorkID: "work_real_ask", State: "held"},
		{WorkID: "work_claimed", State: "claimed", ReplacedBy: "work_ignored"},
	}
	report := Build(Inputs{
		Workbench:             &work.WorkbenchReport{GeneratedAt: now.Format(time.RFC3339), Open: open},
		OperatorQuestionItems: []string{"work_asked", "work_real_ask"},
	}, now)

	needsYou := groupByKey(t, report, "workbench:blocked-on-you")
	if !sameStringSet(needsYou.ItemIDs, []string{"work_asked", "work_real_ask"}) {
		t.Fatalf("needs_you = %v", needsYou.ItemIDs)
	}
	if report.Counts.BlockedOnYou != 2 {
		t.Fatalf("blocked_on_you = %d, want 2", report.Counts.BlockedOnYou)
	}
	var found *SetAside
	for i := range report.SetAside {
		if report.SetAside[i].SourceGroupKey == "workbench:held-replaced" {
			found = &report.SetAside[i]
		}
	}
	if found == nil {
		t.Fatalf("no replaced set-aside batch in %+v", report.SetAside)
	}
	if found.Reason != SetAsideFinishedChange || !found.Closed || found.Count != 2 || !sameStringSet(found.ItemIDs, []string{"work_old_a", "work_old_b"}) {
		t.Fatalf("set-aside = %+v", *found)
	}
	if len(found.Records) != 2 || found.Records[0].Status == "" {
		t.Fatalf("records = %+v", found.Records)
	}
	var wb *SourceTotal
	for i := range report.Totals.BySource {
		if report.Totals.BySource[i].Source == SourceWorkbench {
			wb = &report.Totals.BySource[i]
		}
	}
	if wb == nil || wb.Read != wb.Live+wb.SetAside+wb.WaitingOnOthers+wb.CoveredByRule || wb.SetAside != 2 || wb.Live != 2 {
		t.Fatalf("workbench totals = %+v", wb)
	}
	if report.Totals.ClosedWithoutYou < 2 {
		t.Fatalf("closed without you = %d", report.Totals.ClosedWithoutYou)
	}
}
