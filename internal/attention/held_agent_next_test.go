package attention

import (
	"testing"
	"time"

	"compound/internal/work"
)

// A held item whose next step is an open agent task moves to watching with
// the task named. Only a direct phone question keeps a held item under
// needs_you; any other held item is paused work that asks him nothing.
func TestHeldWorkWithOpenAgentTaskWatchesInsteadOfAsking(t *testing.T) {
	now := time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC)
	open := []work.WorkbenchItem{
		{WorkID: "work_upload_a", State: "held"},
		{WorkID: "work_upload_b", State: "held"},
		{WorkID: "work_superseded_parent", State: "held"},
		{WorkID: "work_asked", State: "held"},
		{WorkID: "work_gated_next", State: "held"},
		{WorkID: "work_upload", State: "held"},
		{WorkID: "work_proofs", State: "ready", Owner: "agent:coordinator", SuccessPredicate: "Reconcile proof for work_upload_a and work_upload_b, then work_asked."},
		{WorkID: "work_gate", State: "ready", Owner: "agent", SuccessPredicate: "Settle work_gated_next.", ActionContext: &work.WorkActionContext{RequiresOperator: true}},
		{WorkID: "work_waiting", State: "held", Owner: "agent", SuccessPredicate: "Retry work_superseded_parent later."},
	}
	report := Build(Inputs{
		Workbench:             &work.WorkbenchReport{GeneratedAt: now.Format(time.RFC3339), Open: open},
		OperatorQuestionItems: []string{"work_asked"},
	}, now)

	watching := groupByKey(t, report, "workbench:held-agent-next")
	if watching.Band != BandWatching || watching.Kind != KindWaitingOnOthers || !sameStringSet(watching.ItemIDs, []string{"work_upload_a", "work_upload_b"}) {
		t.Fatalf("agent-next group = %+v", watching)
	}
	for _, ref := range watching.Items {
		if ref.Ref != "work:work_proofs" || ref.Context != "agent:coordinator" {
			t.Fatalf("owning task not named: %+v", ref)
		}
	}
	needsYou := groupByKey(t, report, "workbench:blocked-on-you")
	want := []string{"work_asked", "work_gate"}
	if needsYou.Band != BandNeedsYou || !sameStringSet(needsYou.ItemIDs, want) {
		t.Fatalf("needs_you held = %v, want %v", needsYou.ItemIDs, want)
	}
	paused := groupByKey(t, report, "workbench:held-unasked")
	wantPaused := []string{"work_superseded_parent", "work_gated_next", "work_upload", "work_waiting"}
	if paused.Band != BandWatching || !sameStringSet(paused.ItemIDs, wantPaused) {
		t.Fatalf("paused unasked = %v, want %v", paused.ItemIDs, wantPaused)
	}
	if report.Counts.BlockedOnYou != len(want) {
		t.Fatalf("totals = %+v counts = %+v", report.Totals, report.Counts)
	}
}

func TestNamesWorkIDMatchesWholeTokensOnly(t *testing.T) {
	for _, tc := range []struct {
		text string
		want bool
	}{
		{"reconcile work_a.", true},
		{"work_a", true},
		{"(work_a,work_b)", true},
		{"reconcile work_a_2 only", false},
		{"prefixwork_a", false},
		{"work_a-v2", false},
	} {
		if got := namesWorkID(tc.text, "work_a"); got != tc.want {
			t.Errorf("namesWorkID(%q) = %v, want %v", tc.text, got, tc.want)
		}
	}
}
