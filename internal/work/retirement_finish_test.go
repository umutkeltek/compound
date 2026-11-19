package work

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// Once terminal Work is visible, the exact input to the unfinished close still
// belongs to the verifying predecessor. Exercise the real lease-release boundary.
func TestRetirementCloseReplayUsesFrozenGeneration(t *testing.T) {
	s := newStore(t)
	id, _ := closeTerminalizeWork(t, s, "retirement-close-retry", fixedNow)
	w, err := s.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	const actor, plan, receipt, evidence = "codex", "wtr_fixture", "check:fixture-effect", "check:fixture-recovery"
	marker := &struct{}{}
	old := closeBeforeLeaseRelease
	closeBeforeLeaseRelease = func() { panic(marker) }
	t.Cleanup(func() { closeBeforeLeaseRelease = old })
	func() {
		defer func() {
			if recover() != marker {
				t.Fatal("close did not reach terminal publication")
			}
		}()
		if _, err := s.Close(id, retirementCloseInput(w, actor, plan, receipt, evidence), fixedNow.Add(5*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}()
	closeBeforeLeaseRelease = old
	terminal, err := s.Get(id)
	if err != nil || terminal.State != "completed" {
		t.Fatalf("expected published Work: %v", err)
	}
	pending, exists, err := s.loadClosePending(id)
	if err != nil || !exists {
		t.Fatalf("expected unfinished close: %v", err)
	}
	if _, err := s.Close(id, retirementCloseInput(terminal, actor, plan, receipt, evidence), fixedNow.Add(6*time.Minute)); err == nil {
		t.Fatal("terminal generation should not match the frozen input")
	}
	closed, err := s.replayRetirementClose(pending, actor, plan, receipt, evidence, fixedNow.Add(7*time.Minute))
	if err != nil || closed.Receipt.ID != pending.Receipt.ID || closed.Transition.ID != pending.Transition.ID || !strings.HasPrefix(closed.Receipt.ID, "rec_") {
		t.Fatalf("close recovery lost its original proof: %v", err)
	}
	if _, err := os.Stat(s.leasePath(id)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("lease survived terminal replay: %v", err)
	}
}
