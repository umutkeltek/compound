package product

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/work"
)

func TestReviewedReleaseCardRefusesUntilTheReleaseFactsArePresent(t *testing.T) {
	home := t.TempDir()
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	plan := ActionPlan{
		SchemaVersion: ActionPlanSchemaVersion,
		ID:            "pacp_release_gate",
		CreatedAt:     now.Format(time.RFC3339),
		Status:        "review_required",
		ProductID:     "product:gate",
		CardID:        "card_release",
		CardKind:      "growth_release",
		CardTitle:     "Ship the release",
		ActionSummary: "Record the release once its store identity is known",
		Command:       []string{"compound", "product", "growth"},
		Proof:         "version id, build id, and release type",
		EvidenceRefs:  []string{"fixture:release-gate"},
		Admission:     &work.EvidenceAdmission{Move: "release"},
		ReviewDraft:   ActionPlanDraft{ReviewID: "review_release_gate"},
	}
	if err := writeActionPlanFixture(home, plan); err != nil {
		t.Fatal(err)
	}
	report, err := ApplyActionReview(home, ActionReview{
		SchemaVersion: ActionReviewSchemaVersion,
		ID:            "review_release_gate",
		PlanID:        plan.ID,
		ProductID:     plan.ProductID,
		CardID:        plan.CardID,
		Decision:      "propose_work",
		Rationale:     "The release card is the next move.",
		Confidence:    0.8,
		EvidenceRefs:  []string{"fixture:release-gate"},
		ReviewedBy:    "codex",
	}, "review_release_gate.yaml", now)
	if err != nil {
		t.Fatal(err)
	}
	draft, err := BuildActionWorkDraft(home, report.ReviewedPath)
	if err != nil {
		t.Fatal(err)
	}
	if draft.Admission == nil || draft.Admission.Move != "release" {
		t.Fatalf("draft lost the release gate: %+v", draft.Admission)
	}
	if err := RefuseUngroundedActionWork(draft); err == nil || !strings.Contains(err.Error(), "version_id") || !strings.Contains(err.Error(), "build_id") || !strings.Contains(err.Error(), "release_type") {
		t.Fatalf("red release card was not refused: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "create-plans")); err == nil {
		t.Fatal("red release card recorded a create-plan")
	}

	recorded, err := loadActionPlanArtifact(home, plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	recorded.Admission = &work.EvidenceAdmission{
		Move:      "release",
		VersionID: "ver-1", VersionIDState: "present",
		BuildID: "build-9", BuildIDState: "present",
		ReleaseType: "AFTER_APPROVAL", ReleaseTypeState: "present",
	}
	if err := writeActionPlanFixture(home, recorded); err != nil {
		t.Fatal(err)
	}
	draft, err = BuildActionWorkDraft(home, report.ReviewedPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := RefuseUngroundedActionWork(draft); err != nil {
		t.Fatal(err)
	}
	store, err := work.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	created, err := store.CreatePlan(work.CreateInput{
		WorkID:           draft.WorkID,
		Owner:            draft.WorkOwner,
		Actor:            "codex",
		State:            "proposed",
		SuccessPredicate: draft.SuccessPredicate,
		DesiredOutcome:   draft.DesiredOutcome,
		NonGoals:         draft.NonGoals,
		EvidenceRefs:     draft.EvidenceRefs,
	}, now, work.CreatePlanOptions{
		Actor:         "codex",
		Capability:    "product.action_review",
		Action:        "plan_work_from_reviewed_product_action",
		MutationClass: "local_reversible",
		Reversibility: "easy",
		BlastRadius:   "local",
		TargetKind:    "product_action_review",
		TargetID:      draft.ReviewReportID,
		ActionContext: &work.WorkActionContext{
			Kind:          "product_action_review",
			SourceID:      draft.ReviewReportID,
			Title:         draft.CardTitle,
			ActionSummary: draft.ActionSummary,
			Command:       draft.ActionCommand,
			Proof:         draft.Proof,
			EvidenceRefs:  draft.EvidenceRefs,
		},
		Admission: draft.Admission,
		Record:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	admitted, err := store.AdmitCreatePlan(created, created.PlanPath, now.Add(time.Minute), work.AdmitCreatePlanOptions{Actor: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	if admitted.Status != "admitted" || admitted.WorkState != "proposed" {
		t.Fatalf("admission = %+v", admitted)
	}
	if _, err := store.Get(draft.WorkID); err != nil {
		t.Fatal(err)
	}
}

func TestRouteAndOutcomeCardsAdmitOnlyWhenTheirFactsArePresent(t *testing.T) {
	home := t.TempDir()
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	store, err := work.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	immature := false
	mature := true
	reds := []work.EvidenceAdmission{
		{Move: "route", DependsOnPrice: true, CostPriced: 1, CostMatched: 2},
		{Move: "outcome", Window: "7d before vs 7d after release", WindowMature: &immature},
	}
	for _, gate := range reds {
		gate := gate
		workID := "work_gate_red_" + gate.Move
		plan, err := admitGatePlan(t, store, workID, &gate, now)
		if err != nil {
			t.Fatal(err)
		}
		_, err = store.AdmitCreatePlan(plan, plan.PlanPath, now.Add(time.Minute), work.AdmitCreatePlanOptions{Actor: "codex"})
		if err == nil {
			t.Fatalf("%s card admitted on a red gate", gate.Move)
		}
		if gate.Move == "route" && !strings.Contains(err.Error(), "unpriced") {
			t.Fatal(err)
		}
		if gate.Move == "outcome" && !strings.Contains(err.Error(), "awaiting_window") {
			t.Fatal(err)
		}
		if _, err := store.Get(workID); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("red %s card opened work: %v", gate.Move, err)
		}
	}
	greens := []work.EvidenceAdmission{
		{Move: "route", DependsOnPrice: true, CostPriced: 2, CostMatched: 2},
		{Move: "outcome", Window: "7d before vs 7d after release", WindowMature: &mature},
	}
	for _, gate := range greens {
		gate := gate
		workID := "work_gate_" + gate.Move
		plan, err := admitGatePlan(t, store, workID, &gate, now)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.AdmitCreatePlan(plan, plan.PlanPath, now.Add(time.Minute), work.AdmitCreatePlanOptions{Actor: "codex"}); err != nil {
			t.Fatalf("%s admit: %v", gate.Move, err)
		}
	}
}

func admitGatePlan(t *testing.T, store *work.Store, workID string, gate *work.EvidenceAdmission, now time.Time) (work.CreatePlan, error) {
	t.Helper()
	return store.CreatePlan(work.CreateInput{
		WorkID:           workID,
		Owner:            "product:gate",
		Actor:            "codex",
		State:            "proposed",
		SuccessPredicate: "the " + gate.Move + " fact is present",
	}, now, work.CreatePlanOptions{
		Actor:         "codex",
		ActionContext: &work.WorkActionContext{Kind: "product_action_review", Title: gate.Move, Proof: "fact present"},
		Admission:     gate,
		Record:        true,
		MutationClass: "local_reversible",
		Reversibility: "easy",
		BlastRadius:   "local",
	})
}

func writeActionPlanFixture(home string, plan ActionPlan) error {
	dir := filepath.Join(home, "reviews", ProductActionReviewArea)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(plan, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, plan.ID+".json"), append(data, '\n'), 0o644)
}
