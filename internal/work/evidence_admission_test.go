package work

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestEvidenceAdmissionRefusesAMoveUntilItsFactIsPresent(t *testing.T) {
	mature := true
	immature := false
	presentRelease := &EvidenceAdmission{
		Move:      "release",
		VersionID: "ver-1", VersionIDState: "present",
		BuildID: "build-9", BuildIDState: "present",
		ReleaseType: "MANUAL", ReleaseTypeState: "present",
	}
	absentRelease := &EvidenceAdmission{
		Move:           "release",
		VersionIDState: "absent", BuildIDState: "absent", ReleaseTypeState: "absent",
	}
	cases := []struct {
		name    string
		gate    *EvidenceAdmission
		admit   bool
		wantErr string
	}{
		{name: "nil gate stays open", admit: true},
		{name: "release facts missing", gate: &EvidenceAdmission{Move: "release"}, wantErr: "version_id"},
		{name: "release facts present", gate: presentRelease, admit: true},
		{name: "release facts explicitly absent", gate: absentRelease, admit: true},
		{name: "route without a price dependency", gate: &EvidenceAdmission{Move: "route"}, admit: true},
		{name: "route price missing", gate: &EvidenceAdmission{Move: "route", DependsOnPrice: true, CostPriced: 1, CostMatched: 2}, wantErr: "unpriced"},
		{name: "route price covered", gate: &EvidenceAdmission{Move: "route", DependsOnPrice: true, CostPriced: 2, CostMatched: 2}, admit: true},
		{name: "outcome window immature", gate: &EvidenceAdmission{Move: "outcome", Window: "7d before vs 7d after release", WindowMature: &immature}, wantErr: "awaiting_window"},
		{name: "outcome window undeclared", gate: &EvidenceAdmission{Move: "outcome"}, wantErr: "awaiting_window"},
		{name: "outcome window mature", gate: &EvidenceAdmission{Move: "outcome", Window: "7d before vs 7d after release", WindowMature: &mature}, admit: true},
		{name: "unknown move", gate: &EvidenceAdmission{Move: "factory"}, wantErr: "unknown"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			s := newStore(t)
			workID := "work_gate_" + strings.ReplaceAll(tt.name, " ", "_")
			plan := admissionPlan(t, s, workID, tt.gate)
			report, err := s.AdmitCreatePlan(plan, plan.PlanPath, fixedNow.Add(time.Minute), AdmitCreatePlanOptions{Actor: "codex"})
			if tt.admit {
				if err != nil {
					t.Fatal(err)
				}
				if report.Status != "admitted" || report.WorkState != "proposed" {
					t.Fatalf("report = %+v", report)
				}
				got, err := s.Get(workID)
				if err != nil || got.State != "proposed" {
					t.Fatalf("admitted work = %+v err=%v", got, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want %q", err, tt.wantErr)
			}
			if tt.gate != nil && tt.gate.Move == "release" && tt.wantErr == "version_id" {
				for _, fact := range []string{"version_id", "build_id", "release_type"} {
					if !strings.Contains(err.Error(), fact) {
						t.Fatalf("refusal did not name %s: %v", fact, err)
					}
				}
			}
			if tt.gate != nil && tt.gate.DependsOnPrice && !strings.Contains(err.Error(), "1/2") {
				t.Fatalf("unpriced refusal dropped the coverage: %v", err)
			}
			if _, err := s.Get(workID); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("red gate opened work: %v", err)
			}
		})
	}
}

func admissionPlan(t *testing.T, s *Store, workID string, gate *EvidenceAdmission) CreatePlan {
	t.Helper()
	ctx := &WorkActionContext{
		Kind:          "product_action_review",
		SourceRef:     "compound://reviews/product-action-cards/" + workID + ".json",
		SourceID:      "parr_" + workID,
		Title:         "Gated product move",
		ActionSummary: "admit only when the named fact is present",
		Command:       []string{"compound", "product", "growth"},
		Proof:         "the admission gate names the fact",
		EvidenceRefs:  []string{"product_action_review:" + workID},
	}
	plan, err := s.CreatePlan(CreateInput{
		WorkID:           workID,
		Owner:            "product:gate",
		Actor:            "codex",
		State:            "proposed",
		SuccessPredicate: "the gate matches the fact",
		EvidenceRefs:     []string{"product_action_review:" + workID},
	}, fixedNow, CreatePlanOptions{
		Actor:         "codex",
		Capability:    "product.action_review",
		Action:        "plan_work_from_reviewed_product_action",
		TargetKind:    "product_action_review",
		TargetID:      "parr_" + workID,
		ActionContext: ctx,
		Admission:     gate,
		Record:        true,
		MutationClass: "local_reversible",
		Reversibility: "easy",
		BlastRadius:   "local",
	})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Status != "create_policy_allowed" {
		t.Fatalf("plan status = %s", plan.Status)
	}
	return plan
}
