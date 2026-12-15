package reviewartifact

import (
	"path/filepath"
	"testing"
	"time"

	"compound/internal/home"
)

var completedStatusTestNow = time.Date(2026, 8, 18, 2, 0, 0, 0, time.UTC)

func TestQueueCountsCompletedArtifactAsOK(t *testing.T) {
	homePath := filepath.Join(t.TempDir(), ".compound")
	if err := home.Init(homePath, "test", completedStatusTestNow); err != nil {
		t.Fatal(err)
	}
	if _, err := Write(homePath, "source-control-cleanup", "wtr_completed_fixture", map[string]any{
		"id":               "wtr_completed_fixture",
		"status":           "completed",
		"phase":            "verified",
		"worktree_removed": true,
	}, "  ", "# Worktree retirement result\n"); err != nil {
		t.Fatal(err)
	}

	report, err := Queue(homePath, QueueOptions{Area: "source-control-cleanup"}, completedStatusTestNow)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Items) != 1 {
		t.Fatalf("queue items = %d, want 1", len(report.Items))
	}
	if got := report.Items[0].Status; got != "completed" {
		t.Fatalf("item status = %q, want completed (fixture must survive the read)", got)
	}
	if report.Counts.OK != 1 {
		t.Fatalf("Counts.OK = %d, want 1: a completed artifact is finished work, not an open decision (counts=%+v)", report.Counts.OK, report.Counts)
	}
	if report.Counts.ReviewRequired != 0 {
		t.Fatalf("Counts.ReviewRequired = %d, want 0: completed work must not be billed to the operator as a pending review (counts=%+v)", report.Counts.ReviewRequired, report.Counts)
	}
}

func TestQueueOKStatusSetCoversEveryTerminalWord(t *testing.T) {
	terminal := []string{"ok", "applied", "resolved", "accepted", "recorded", "candidate_recorded", "completed"}
	for _, status := range terminal {
		t.Run(status, func(t *testing.T) {
			homePath := filepath.Join(t.TempDir(), ".compound")
			if err := home.Init(homePath, "test", completedStatusTestNow); err != nil {
				t.Fatal(err)
			}
			if _, err := Write(homePath, "parity", "parity_"+status, map[string]any{
				"id":     "parity_" + status,
				"status": status,
			}, "  ", "# Parity review\n"); err != nil {
				t.Fatal(err)
			}
			report, err := Queue(homePath, QueueOptions{Area: "parity"}, completedStatusTestNow)
			if err != nil {
				t.Fatal(err)
			}
			if report.Counts.OK != 1 || report.Counts.ReviewRequired != 0 {
				t.Fatalf("status %q counted as review-required: counts=%+v", status, report.Counts)
			}
		})
	}
}
