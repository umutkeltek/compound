package main

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"compound/internal/authority"
	"compound/internal/authority/gitrepository"
	"compound/internal/home"
	"compound/internal/work"
)

func TestRetirementApprovalReachesClosure(t *testing.T) {
	parallelProcessGroup(t)
	for _, decision := range []string{gitrepository.AuthorizeRetirementAndClose, "authorize_retirement"} {
		runProcessCase(t, decision, func(t *testing.T) {
			root := t.TempDir()
			t.Setenv("COMPOUND_HOME", root)
			releaseRetirementRecoveryStore(t, root)
			if err := home.Init(root, "test", cliTestNow); err != nil {
				t.Fatal(err)
			}
			fixture := newWorktreeRetirementCLIFixture(t, root)
			previous := worktreeRetirementCLILiveness
			worktreeRetirementCLILiveness = cliUnusedWorktreeLiveness{}
			t.Cleanup(func() { worktreeRetirementCLILiveness = previous })
			now := cliTestNow.Add(10 * time.Minute)
			run := func(want int, args ...string) []byte {
				t.Helper()
				now = now.Add(time.Second)
				var out, diag bytes.Buffer
				code := runAuthorityWorktreeRetire(root, args, &out, &diag, now)
				if (want == 0) != (code == 0) {
					t.Fatalf("%s returned %d: %s %s", args[0], code, diag.String(), out.String())
				}
				return out.Bytes()
			}
			var planned struct {
				Plan  authority.WorktreeRetirementPlan
				Paths authority.WorktreeRetirementPlanPaths
			}
			if err := json.Unmarshal(run(0, recoveryPreflightCLIPlanArgs(fixture, []string{fixture.recoveryRef})...), &planned); err != nil {
				t.Fatal(err)
			}
			var review authority.WorktreeRetirementReviewReport
			if err := json.Unmarshal(run(0, "review", planned.Paths.ReviewYAMLPath, "--decision", decision, "--reviewed-by", "operator:test", "--rationale", "Review the exact fixture.", "--json"), &review); err != nil {
				t.Fatal(err)
			}
			initial := run(0, "apply", planned.Paths.PlanPath, "--actor", "codex:test", "--json")
			recoveryPath := strings.SplitN(fixture.recoveryRef, ":", 3)[2]
			if err := os.Rename(recoveryPath, recoveryPath+".moved"); err != nil {
				t.Fatal(err)
			}
			store, err := work.Open(root)
			if err != nil {
				t.Fatal(err)
			}
			var closure work.CloseResult
			if decision == "authorize_retirement" {
				var result authority.WorktreeRetirementResult
				if err := json.Unmarshal(initial, &result); err != nil {
					t.Fatal(err)
				}
				run(1, "finish", planned.Paths.PlanPath, "--actor", "codex:test")
				w, err := store.Get(fixture.ownerWorkID)
				if err != nil || w.State != "running" {
					t.Fatalf("removal-only review changed state: %s %v", w.State, err)
				}
				req := work.WorktreeRetirementDeliveryCaptureRequest{SchemaVersion: work.WorktreeRetirementDeliveryCaptureSchema, CaptureID: "fixture", PlanPath: planned.Paths.PlanPath, ReviewReportPath: review.ReviewPath, ResultPath: result.ResultPath, ExpectedWorkState: w.State, ExpectedPolicyDecisionID: w.PolicyDecisionID, ExpectedActionIntentID: w.ActionIntentIDs[len(w.ActionIntentIDs)-1]}
				capture, err := store.CaptureWorktreeRetirementDelivery(w.ID, req, "codex:test", now)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = store.Advance(w.ID, work.AdvanceInput{Actor: "codex:test", To: "verifying", ArtifactID: capture.Delivery.EvidenceRef, VerificationID: result.ReceiptID}, now); err != nil {
					t.Fatal(err)
				}
				finish := []string{"finish", planned.Paths.PlanPath, "--actor", "codex:test", "--json"}
				run(1, finish...)
				original, err := os.ReadFile(review.ReviewPath)
				if err != nil {
					t.Fatal(err)
				}
				approve := []string{"review-closure", planned.Paths.PlanPath, "--action", result.ActionIntentID, "--delivery-evidence", capture.Delivery.EvidenceRef, "--reviewed-by", "operator:test", "--rationale", "Close this completed fixture.", "--binding-actor", "codex:coordinator", "--json"}
				bad := append([]string(nil), approve...)
				bad[5] = "artifact:sha256:" + string(bytes.Repeat([]byte("a"), 64))
				run(1, bad...)
				bad = append([]string(nil), approve...)
				bad[7] = "codex:test"
				run(1, bad...)
				var recorded struct {
					ReviewPath string `json:"review_path"`
				}
				if err := json.Unmarshal(run(0, approve...), &recorded); err != nil {
					t.Fatal(err)
				}
				run(0, approve...)
				w, err = store.Get(w.ID)
				if err != nil {
					t.Fatal(err)
				}
				binding := work.AdvanceInput{Actor: "codex:coordinator", To: "verifying", Steal: true, StealReason: "Attach only the approved fixture receipt", ExpectedWorkState: "verifying", ExpectedPolicyDecisionID: w.PolicyDecisionID, ExpectedActionIntentID: w.ActionIntentIDs[len(w.ActionIntentIDs)-1], NonSourceDelivery: &capture.Delivery}
				now = now.Add(time.Second)
				other := binding
				other.Actor = "codex:unlisted"
				if _, err := store.Advance(w.ID, other, now); err == nil {
					t.Fatal("unlisted actor could bind")
				}
				if _, err := store.Advance(w.ID, binding, now); err != nil {
					t.Fatal(err)
				}
				lease := retirementFixtureLease(t, store, w.ID)
				if lease != "codex:test" {
					t.Fatalf("evidence attachment transferred the lease to %s", lease)
				}
				before, err := os.ReadFile(recorded.ReviewPath)
				if err != nil {
					t.Fatal(err)
				}
				changed := bytes.Replace(before, []byte("Close this completed fixture."), []byte("Different recorded rationale."), 1)
				if bytes.Equal(changed, before) {
					t.Fatal("fixture did not change")
				}
				if err := os.WriteFile(recorded.ReviewPath, changed, 0600); err != nil {
					t.Fatal(err)
				}
				run(1, finish...)
				if err := os.WriteFile(recorded.ReviewPath, before, 0600); err != nil {
					t.Fatal(err)
				}
				current, err := os.ReadFile(review.ReviewPath)
				if err != nil || !bytes.Equal(current, original) {
					t.Fatal("historical removal review changed")
				}
				if err := json.Unmarshal(run(0, finish...), &closure); err != nil {
					t.Fatal(err)
				}
			} else {
				var response struct{ Closure work.CloseResult }
				if err := json.Unmarshal(initial, &response); err != nil {
					t.Fatal(err)
				}
				closure = response.Closure
			}
			var replay work.CloseResult
			if err := json.Unmarshal(run(0, "finish", planned.Paths.PlanPath, "--actor", "codex:test", "--json"), &replay); err != nil {
				t.Fatal(err)
			}
			if closure.Work.State != "completed" || len(closure.Work.NonSourceDelivery) != 1 || closure.Work.NonSourceDelivery[0].RetirementClosureAuthority == "" || closure.Receipt.ID == "" || closure.Transition.ID == "" || replay.Receipt.ID != closure.Receipt.ID || replay.Transition.ID != closure.Transition.ID {
				t.Fatalf("terminal proof mismatch: %s vs %s", closure.Receipt.ID, replay.Receipt.ID)
			}
		})
	}
}

func retirementFixtureLease(t *testing.T, store *work.Store, workID string) string {
	t.Helper()
	leases, err := store.ListLeases()
	if err != nil {
		t.Fatal(err)
	}
	for _, lease := range leases {
		if lease.WorkID == workID {
			return lease.By
		}
	}
	t.Fatalf("work %s lost its lease", workID)
	return ""
}
