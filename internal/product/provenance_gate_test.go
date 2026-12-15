package product

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"compound/internal/mem"
)

func validActionReviewWithActor(actor string) ActionReview {
	return ActionReview{
		SchemaVersion: ActionReviewSchemaVersion,
		ID:            "pacr_input_x",
		PlanID:        "plan_x",
		ProductID:     "product:x",
		CardID:        "card_x",
		Decision:      "propose_work",
		Rationale:     "reviewed action card before any work admission",
		Confidence:    0.7,
		EvidenceRefs:  []string{"product_action_card:card_x"},
		ReviewedBy:    actor,
	}
}

func TestValidateActionReviewRequiresReviewedBy(t *testing.T) {
	ok := validActionReviewWithActor("operator")
	if err := ValidateActionReview(ok); err != nil {
		t.Fatalf("action review with reviewed_by should validate: %v", err)
	}
	missing := validActionReviewWithActor("")
	if err := ValidateActionReview(missing); err == nil {
		t.Fatal("action review without reviewed_by must be refused (unattributed judgment)")
	}
}

func seedFocusHypothesis(t *testing.T) (string, *mem.Store) {
	t.Helper()
	home := t.TempDir()
	store, err := mem.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := Load("../../fixtures/product/market-loop.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(home, store, bundle, "fixtures/product/market-loop.yaml", tProduct); err != nil {
		t.Fatal(err)
	}
	return home, store
}

func readProductReviewRecordByReviewID(t *testing.T, home, reviewID string) ReviewArtifactRecord {
	t.Helper()
	dir := filepath.Join(home, "reviews", "product-reviews")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read product-reviews dir: %v", err)
	}
	for _, e := range entries {
		if e.IsDir() || !bytes.HasSuffix([]byte(e.Name()), []byte(".reviewed.json")) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		var rec ReviewArtifactRecord
		if json.Unmarshal(data, &rec) != nil {
			continue
		}
		if rec.ReviewID == reviewID {
			return rec
		}
	}
	t.Fatalf("no prr_ record found for review %s in %s", reviewID, dir)
	return ReviewArtifactRecord{}
}

func TestProductReviewProvenanceLandsInAllThreeSinks(t *testing.T) {
	home, store := seedFocusHypothesis(t)
	review, err := LoadReview("../../fixtures/product/review.yaml")
	if err != nil {
		t.Fatal(err)
	}
	review.ReviewedBy = "probe-lane"
	report, err := ApplyReview(home, store, review, "fixture/focus-visuals.review.yaml", tProduct.Add(14*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if report.ReviewedBy != "probe-lane" {
		t.Fatalf("review report actor = %q, want probe-lane", report.ReviewedBy)
	}
	rec := readProductReviewRecordByReviewID(t, home, report.ReviewID)
	if rec.ReviewedBy != "probe-lane" {
		t.Fatalf("prr_ record reviewed_by = %q, want probe-lane", rec.ReviewedBy)
	}
	ev, ok, err := store.GetEvidence(report.EvidenceID)
	if err != nil || !ok {
		t.Fatalf("evidence %s not found (ok=%v err=%v)", report.EvidenceID, ok, err)
	}
	if ev.Actor != "probe-lane" {
		t.Fatalf("evidence actor = %q, want probe-lane", ev.Actor)
	}
	tr := readTransition(t, home, report.TransitionID)
	if tr.Producer.LaneID != "probe-lane" {
		t.Fatalf("transition producer lane_id = %q, want probe-lane", tr.Producer.LaneID)
	}
}

func plantProductReviewRecord(t *testing.T, home, id, productID, actor string) string {
	t.Helper()
	dir := filepath.Join(home, "reviews", "product-reviews")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	rec := ReviewArtifactRecord{
		SchemaVersion: "compound.product_review_record.v0.1",
		ID:            id,
		CreatedAt:     "2026-07-02T09:00:00Z",
		Status:        "recorded",
		ProductID:     productID,
		HypothesisID:  "hyp_focus_visuals_conversion",
		ReviewID:      "review_" + id,
		Result:        "supported",
		ReviewedBy:    actor,
	}
	data, err := json.MarshalIndent(rec, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, id+".reviewed.json")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAgentAttributedProductJudgmentIsAnnotationNotAdjudication(t *testing.T) {
	if !OperatorAdjudicated("operator") {
		t.Fatal("operator actor must count as operator adjudication")
	}
	if OperatorAdjudicated("codex") {
		t.Fatal("agent lane actor must NOT count as operator adjudication (annotation only)")
	}
	if OperatorAdjudicated("") {
		t.Fatal("unattributed actor must NOT count as operator adjudication")
	}
	home, _ := seedFocusHypothesis(t)
	plantProductReviewRecord(t, home, "prr_agent_planted", "product:focus-notes", "codex")
	doc, err := Doctor(home, "product:focus-notes")
	if err != nil {
		t.Fatal(err)
	}
	if doc.AgentAnnotatedJudgments < 1 || !hasString(doc.AgentAnnotatedJudgmentIDs, "prr_agent_planted") {
		t.Fatalf("agent-attributed judgment must surface as operator-pending annotation: %+v", doc)
	}
	if hasString(doc.UnattributedJudgmentIDs, "prr_agent_planted") {
		t.Fatalf("agent record is attributed, must not be counted as unattributed: %+v", doc)
	}
}

func TestUnattributedProductJudgmentCountedWithoutRewrite(t *testing.T) {
	home, _ := seedFocusHypothesis(t)
	path := plantProductReviewRecord(t, home, "prr_4b69f447184d", "product:focus-notes", "")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := Doctor(home, "product:focus-notes")
	if err != nil {
		t.Fatal(err)
	}
	if doc.UnattributedJudgments < 1 || !hasString(doc.UnattributedJudgmentIDs, "prr_4b69f447184d") {
		t.Fatalf("null-actor record must be counted as unattributed judgment: %+v", doc)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("doctor must not rewrite existing null-actor records (no history laundering)")
	}
}
