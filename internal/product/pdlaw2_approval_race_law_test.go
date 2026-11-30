package product

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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
	}
}
