package work

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/envelope"
)

func TestCloseIgnoredActionTarget(t *testing.T) {
	repo, _ := initLandingRepo(t)
	writeDeliveryFile(t, repo, ".gitignore", "/private/\n")
	writeDeliveryFile(t, repo, "private/report-dir/body", "private")
	writeDeliveryFile(t, repo, "private/indexed/source", "tracked")
	writeDeliveryFile(t, repo, "private/file", "private")
	writeDeliveryFile(t, repo, "private/mixed/source", "tracked")
	landingGit(t, repo, "add", "-f", "--", "private/mixed/source")
	landingGit(t, repo, "commit", "-m", "track source")
	landingGit(t, repo, "rm", "--cached", "--", "private/mixed/source")
	landingGit(t, repo, "add", "-f", "--", "private/indexed/source")
	for _, tc := range []struct {
		path        string
		requiresGit bool
	}{
		{"private/file", false},
		{"private/report-dir", false},
		{"private/indexed", true},
		{"private/indexed/source", true},
		{"private/future/report", false},
		{"private/mixed", true},
		{"private/mixed/source", true},
		{"README.md", true},
		{"future-source", true},
		{".", true},
	} {
		t.Run(tc.path, func(t *testing.T) {
			s := newStore(t)
			w := governedActionRunningWork(t, s, "operator:test")
			action := deliveryTestAction(w, "act_report_write", "write_report", filepath.Join(repo, tc.path), "local_reversible", fixedNow.Add(time.Minute))
			action.Target.Kind = "file"
			if _, err := s.RecordAction(w.ID, action, deliveryTestDecision(t, s, action, fixedNow.Add(time.Minute)), fixedNow.Add(time.Minute)); err != nil {
				t.Fatal(err)
			}
			opts := ClosePlanOptions{Actor: "operator:test", Outcome: "completed", MoveType: "outward_delta", ProofRefs: []string{"check:consumer-readback"}}
			plan, err := s.ClosePlan(w.ID, fixedNow.Add(2*time.Minute), opts)
			if err != nil {
				t.Fatal(err)
			}
			if tc.requiresGit {
				if plan.Status != "not_closeable" || !strings.Contains(plan.NoAction, "requires git_delivery") {
					t.Fatalf("expected Git proof requirement, got %s: %s", plan.Status, plan.NoAction)
				}
				return
			}
			if plan.Status != "close_policy_allowed" {
				t.Fatalf("close plan %s: %s", plan.Status, plan.NoAction)
			}
			withoutEvidence := CloseInput{Actor: opts.Actor, Outcome: opts.Outcome, MoveType: opts.MoveType, Summary: "no evidence"}
			if _, err := s.Close(w.ID, withoutEvidence, fixedNow.Add(2*time.Minute)); err == nil {
				t.Fatal("completed an outward change without evidence")
			}
			closed, err := s.Close(w.ID, CloseInput{Actor: opts.Actor, Outcome: opts.Outcome, MoveType: opts.MoveType, Changed: true, Summary: "consumer read back the result", ProofRefs: opts.ProofRefs}, fixedNow.Add(3*time.Minute))
			if err != nil || closed.Work.State != "completed" || closed.Receipt.SchemaVersion != envelope.SVReceipt {
				t.Fatalf("close failed to produce a completion receipt: %v", err)
			}
		})
	}
}
