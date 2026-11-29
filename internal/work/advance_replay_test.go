package work

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestPendingAdvanceWillOnlyAcknowledgeTheOriginalRequest(t *testing.T) {
	s := newStore(t)
	w, err := s.Create(CreateInput{Owner: "fixture", SuccessPredicate: "keep both artifacts"}, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	original := AdvanceInput{Actor: "fixture", To: w.State, ArtifactID: "evidence:first"}
	pauseAdvancePublication(t, &advanceBeforeWorkCommit, func() { _, _ = s.Advance(w.ID, original, fixedNow.Add(time.Minute)) })
	other := original
	other.ArtifactID = "evidence:second"
	if _, err := s.Advance(w.ID, other, fixedNow.Add(2*time.Minute)); err == nil {
		t.Fatal("unrelated advance reported success")
	}
	if _, err := s.Advance(w.ID, original, fixedNow.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	current, err := s.Advance(w.ID, other, fixedNow.Add(4*time.Minute))
	if err != nil || len(current.ArtifactIDs) != 2 || current.ArtifactIDs[0] != original.ArtifactID || current.ArtifactIDs[1] != other.ArtifactID {
		t.Fatalf("artifacts %v, error %v", current.ArtifactIDs, err)
	}
}

func pauseAdvancePublication(t *testing.T, hook *func(), run func()) {
	t.Helper()
	original := *hook
	marker := errors.New("paused")
	*hook = func() { panic(marker) }
	defer func() {
		*hook = original
		if value := recover(); value != marker {
			t.Fatalf("advance did not reach publication boundary: %v", value)
		}
	}()
	run()
}

func TestAdvanceLeaseChangesOnlyWithItsTransition(t *testing.T) {
	for _, fault := range []string{"invalid input", "before work", "before lease"} {
		t.Run(fault, func(t *testing.T) {
			s := newStore(t)
			w, err := s.Create(CreateInput{Owner: "fixture", SuccessPredicate: "transfer in one transition"}, fixedNow)
			if err != nil {
				t.Fatal(err)
			}
			w, err = s.Claim(w.ID, "actor-a", fixedNow.Add(time.Minute))
			if err != nil {
				t.Fatal(err)
			}
			request := AdvanceInput{Actor: "actor-b", To: "running", Steal: true, StealReason: "fixture reassignment", ExpectedWorkState: "claimed", ExpectedPolicyDecisionID: w.PolicyDecisionID, ExpectedActionIntentID: latestActionIntentID(w)}
			if fault == "invalid input" {
				invalid := request
				invalid.RunAttemptIDs = []string{"invalid"}
				if _, err := s.Advance(w.ID, invalid, fixedNow.Add(2*time.Minute)); err == nil {
					t.Fatal("invalid request accepted")
				}
			} else {
				hook := &advanceBeforeWorkCommit
				if fault == "before lease" {
					hook = &advanceBeforeLeaseCommit
				}
				pauseAdvancePublication(t, hook, func() { _, _ = s.Advance(w.ID, request, fixedNow.Add(2*time.Minute)) })
				if _, err := s.Advance(w.ID, AdvanceInput{Actor: "actor-a", To: "running"}, fixedNow.Add(3*time.Minute)); err == nil {
					t.Fatal("another actor consumed a pending transfer")
				}
				if _, err := s.Close(w.ID, CloseInput{Actor: "actor-a", Outcome: "failed", MoveType: "audit_only"}, fixedNow.Add(3*time.Minute)); err == nil {
					t.Fatal("close overtook pending transfer")
				}
			}
			before, err := s.readLease(w.ID)
			if err != nil || before.By != "actor-a" {
				t.Fatalf("premature transfer %+v, %v", before, err)
			}
			advanced, err := s.Advance(w.ID, request, fixedNow.Add(4*time.Minute))
			if err != nil || advanced.State != "running" {
				t.Fatalf("exact transfer: %v %v", advanced.State, err)
			}
			after, err := s.readLease(w.ID)
			if err != nil || after.By != "actor-b" {
				t.Fatalf("lost lease change %+v, %v", after, err)
			}
			if _, err := os.Stat(s.advancePendingPath(w.ID)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("pending record retained: %v", err)
			}
			_, events, err := s.Show(w.ID)
			if err != nil {
				t.Fatal(err)
			}
			steals := 0
			for _, event := range events {
				if strings.Contains(event.Note, "lease stolen") {
					steals++
				}
			}
			if steals != 1 {
				t.Fatalf("%d durable lease overrides", steals)
			}
		})
	}
}
