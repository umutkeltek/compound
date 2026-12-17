package work

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/runattempt"
)

func TestRefusedLifecycleMutationLeavesForWorkMemberCacheUnwritten(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	w := claimedProofWork(t, s, "prepared close refusal stays write-free", proofActorAlpha, fixedNow)
	other := claimedProofWork(t, s, "successful mutation admits the member cache", proofActorAlpha, fixedNow.Add(time.Second))
	attempts := runattempt.Open(s.home)
	ra, err := attempts.Mint(w.ID, proofActorAlpha, "claude-code", fixedNow.Add(2*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	intent := runattempt.TerminalizationIntent{
		SchemaVersion:             runattempt.TerminalizationIntentSchemaVersion,
		Owner:                     runattempt.TerminalizationOwnerWorkClose,
		WorkID:                    w.ID,
		AuthorityActionIntentID:   "act_cache0000000000000000000000001",
		AuthorityPolicyDecisionID: "pol_cache000000000000000000000001",
		ExpectedWorkState:         "claimed",
		ExpectedWorkSHA256:        "sha256:" + strings.Repeat("0", 64),
		CloseInputSHA256:          "sha256:" + strings.Repeat("1", 64),
		CloseActionIntentID:       "act_cache0000000000000000000000002",
		ClosePolicyDecisionID:     "pol_cache000000000000000000000002",
		Outcome:                   "completed",
		TargetStatus:              runattempt.StatusSucceeded,
		ReceiptID:                 "rec_cache000000000000000000000001",
		TransitionID:              "tr_cache000000000000000000000001",
		PreparedAt:                fixedNow.Add(3 * time.Second),
	}
	if _, err := attempts.PrepareTerminalization(ra.ID, intent); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2100 * time.Millisecond)
	cache := filepath.Join(s.home, "state", "runs", "for-work-members.bin")
	before := snapshotHome(t, s.home)
	_, err = s.Advance(w.ID, AdvanceInput{To: "running", Actor: proofActorAlpha}, fixedNow.Add(4*time.Second))
	if err == nil || !strings.Contains(err.Error(), "has prepared close") {
		t.Fatalf("advance over a prepared close = %v, want prepared-close refusal", err)
	}
	if after := snapshotHome(t, s.home); after != before {
		t.Fatalf("refused lifecycle mutation changed the home:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	if _, err := os.Lstat(cache); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("refused lifecycle mutation left the member cache: %v", err)
	}
	if _, err := s.Advance(other.ID, AdvanceInput{To: "running", Actor: proofActorAlpha}, fixedNow.Add(5*time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(cache); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the work library wrote the member cache itself: %v", err)
	}
	attempts.WriteAdmittedMemberCache()
	if _, err := os.Lstat(cache); err != nil {
		t.Fatalf("an admitted member cache was not written at command exit: %v", err)
	}
}
