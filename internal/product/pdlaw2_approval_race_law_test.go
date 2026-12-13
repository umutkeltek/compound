package product

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"compound/internal/candidates"
)

func TestLaw_HypothesisApproval_LostRaceResumeStaysOpenUntilSettledExplicitly(t *testing.T) {
	c := pdlawStart(t)
	for i := 0; i < c.iterations(3); i++ {
		home, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		id := mintHypothesisDraftFixture(t, home, pdlaw2ApprovalProduct, "synthetic onboarding change", []string{"activation"})
		race := true
		run := pdlaw2Approve(c, home, id, pdlaw2ApprovalInput(c), 2, &race, "lost race with failed refusal recording")
		if race || run.err == nil || !strings.Contains(run.err.Error(), "recording that refusal also failed") || run.result.Status != "recovery_required" || run.result.ApprovalID == "" {
			c.fatalf("fixture did not lose the race and fail to record its refusal: status=%q approval=%q err=%v", run.result.Status, run.result.ApprovalID, run.err)
		}
		if trail := pdlaw2ReadApprovalState(t, home, id).kinds(); !slices.Equal(trail, []string{"product_hypothesis_approve_intent"}) {
			c.fatalf("failed refusal recording left trail %v; want only the intent", trail)
		}
		before, err := candidates.ReadRecord(home, candidates.ProductHypothesis, id)
		if err != nil {
			t.Fatal(err)
		}
		files := pdlawTreeDigest(t, home)
		for attempt := 1; attempt <= 3; attempt++ {
			res, err := HypothesisApprove(home, HypothesisApproveInput{CandidateID: id, ResumeApprovalID: run.result.ApprovalID}, tProduct)
			if err == nil || res.Status != "recovery_required" || res.ApprovalID != run.result.ApprovalID || res.TransitionID != "" {
				c.fatalf("resume %d of ambiguous approval %s returned status=%q approval=%q transition=%q err=%v; want recovery_required without an outcome", attempt, run.result.ApprovalID, res.Status, res.ApprovalID, res.TransitionID, err)
			}
			after, err := candidates.ReadRecord(home, candidates.ProductHypothesis, id)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before.Body, after.Body) || before.CustodyToken != after.CustodyToken {
				c.fatalf("resume %d of ambiguous approval %s rewrote the candidate", attempt, run.result.ApprovalID)
			}
			if diff := pdlawTreeDiff(files, pdlawTreeDigest(t, home)); len(diff) > 0 {
				c.fatalf("resume %d of ambiguous approval %s changed stored state: %v", attempt, run.result.ApprovalID, diff)
			}
		}
		approvalID := run.result.ApprovalID
		settle := HypothesisApproveInput{CandidateID: id, SettleApprovalID: approvalID, ReviewedBy: "reviewer-b", Reason: "The original writer cannot establish the result."}
		settled, err := HypothesisApprove(home, settle, tProduct.Add(time.Hour))
		if err != nil || settled.Status != "abandoned" || settled.ApprovalID != approvalID || settled.TransitionID == "" || settled.SnapshotRef != run.result.SnapshotRef {
			c.fatalf("settlement lost the original approval: %+v err=%v", settled, err)
		}
		trail := approvalTransitionTrail(t, home, id)
		intentID := stableID("tr_", "product_hypothesis_approve_intent", pdlaw2ApprovalProduct, approvalID)
		if len(trail) != 2 {
			c.fatalf("settlement left %d records, want original intent and abandonment", len(trail))
		}
		for _, tr := range trail {
			if tr.ID == intentID {
				continue
			}
			if tr.ID != settled.TransitionID || tr.Producer.LaneID != settle.ReviewedBy || !strings.Contains(tr.StateDelta, "abandoned, result unknown") ||
				!strings.Contains(tr.StateDelta, settle.Reason) || !slices.Contains(tr.ActionRefs, intentID) || !slices.Contains(tr.ActionRefs, run.result.SnapshotRef) ||
				!slices.Contains(tr.EvidenceRefs, before.Digest) || claimsCommittedApproval(tr) {
				c.fatalf("abandonment must preserve the review and evidence without claiming a write: %+v", tr)
			}
		}
		for _, fresh := range []bool{false, true} {
			if fresh {
				next, err := HypothesisApprove(home, HypothesisApproveInput{CandidateID: id, ExpectedEffect: "Activation increases."}, tProduct.Add(2*time.Hour))
				if err != nil || next.Status != "committed" || next.ApprovalID == approvalID {
					c.fatalf("fresh approval after settlement: %+v err=%v", next, err)
				}
				before, err = candidates.ReadRecord(home, candidates.ProductHypothesis, id)
				if err != nil {
					t.Fatal(err)
				}
			}
			files = pdlawTreeDigest(t, home)
			if _, err := HypothesisApprove(home, settle, tProduct.Add(3*time.Hour)); err == nil {
				c.fatalf("duplicate settlement was accepted")
			}
			res, err := HypothesisApprove(home, HypothesisApproveInput{CandidateID: id, ResumeApprovalID: approvalID}, tProduct.Add(4*time.Hour))
			if err != nil || res.Status != "abandoned" || res.TransitionID != settled.TransitionID || res.ApprovalID != approvalID || !strings.Contains(RenderHypothesisApprovalResult(res), "abandoned, result unknown") {
				c.fatalf("resume lost terminal settlement: %+v err=%v", res, err)
			}
			after, err := candidates.ReadRecord(home, candidates.ProductHypothesis, id)
			if err != nil || !bytes.Equal(before.Body, after.Body) || before.CustodyToken != after.CustodyToken || len(pdlawTreeDiff(files, pdlawTreeDigest(t, home))) != 0 {
				c.fatalf("settlement changed the candidate or replay changed stored state: %v", err)
			}
		}
	}
}
