package gitrepository

import (
	"fmt"
	"path/filepath"
	"strings"

	"compound/internal/policy"
)

// RetirementClosureSubject identifies one completed effect and its custody manifest.
// It conveys no authority to apply a retirement.
type RetirementClosureSubject struct {
	WorkID              string `json:"work_id"`
	PlanID              string `json:"plan_id"`
	PlanDigest          string `json:"plan_digest"`
	AuthorizationDigest string `json:"authorization_digest"`
	ResultDigest        string `json:"result_digest"`
	ActionID            string `json:"action_id"`
	ReceiptID           string `json:"receipt_id"`
	EvidenceRef         string `json:"evidence_ref"`
}

const RetirementClosureReviewSchema = "compound.completed_retirement_closure_review.v0.1"

type RetirementClosureReview struct {
	SchemaVersion string `json:"schema_version"`
	RetirementClosureSubject
	Status       string `json:"status"`
	BindingActor string `json:"binding_actor"`
	Decision     string `json:"decision"`
	ReviewedBy   string `json:"reviewed_by"`
	Rationale    string `json:"rationale"`
}

func (d RetirementDelivery) ClosureSubject(evidenceRef string) RetirementClosureSubject {
	return RetirementClosureSubject{
		WorkID: d.Plan.OwnerProof.WorkID, PlanID: d.Plan.ID, PlanDigest: d.Plan.PlanDigest,
		AuthorizationDigest: d.Authorization.AuthorizationDigest, ResultDigest: d.Result.ResultDigest,
		ActionID: d.Result.ActionIntentID, ReceiptID: d.Result.ReceiptID, EvidenceRef: evidenceRef,
	}
}

func (r RetirementClosureReview) Validate(subject RetirementClosureSubject) error {
	if r.SchemaVersion != RetirementClosureReviewSchema || r.Status != "authorization_recorded" || r.Decision != "authorize_completed_retirement_closure" || !policy.HasOperatorProvenance(r.ReviewedBy) || strings.TrimSpace(r.Rationale) == "" || r.BindingActor == "" || r.BindingActor != strings.TrimSpace(r.BindingActor) {
		return fmt.Errorf("explicit operator closure decision and rationale required")
	}
	if r.RetirementClosureSubject != subject || !strings.HasPrefix(subject.PlanID, "wtr_") || filepath.Base(subject.PlanID) != subject.PlanID ||
		!ValidRetirementDigest(subject.PlanDigest) || !ValidRetirementDigest(subject.AuthorizationDigest) || !ValidRetirementDigest(subject.ResultDigest) ||
		!strings.HasPrefix(subject.WorkID, "work_") || !strings.HasPrefix(subject.ActionID, "act_") || !strings.HasPrefix(subject.ReceiptID, "rec_") ||
		!strings.HasPrefix(subject.EvidenceRef, "artifact:") || !ValidRetirementDigest(strings.TrimPrefix(subject.EvidenceRef, "artifact:")) {
		return fmt.Errorf("closure review differs from completed retirement and captured evidence")
	}
	return nil
}

// Resolve only the native review area of the captured authorization, never a caller-selected file.
func (d RetirementDelivery) ClosureReviewPath(home string) (string, error) {
	dir := filepath.Dir(d.Authorization.PlanPath)
	if filepath.Base(d.Authorization.PlanPath) != d.Plan.ID+".retirement.json" ||
		(dir != filepath.Join(home, "reviews", "worktree-retirement") && dir != filepath.Join(home, "reviews", "source-control-cleanup")) {
		return "", fmt.Errorf("retirement plan is outside its owned review area")
	}
	return filepath.Join(dir, d.Plan.ID+".retirement.closure.json"), nil
}
