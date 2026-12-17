package work

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"compound/internal/landlease"
)

type psrSteppedClock struct {
	mu      sync.Mutex
	before  time.Time
	after   []time.Time
	stepped bool
	reads   int
}

func (c *psrSteppedClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.stepped {
		return c.before
	}
	at := c.after[min(c.reads, len(c.after)-1)]
	c.reads++
	return at
}

func (c *psrSteppedClock) step() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stepped = true
}

func psrStepAtBarrierCheck(t *testing.T, step func()) {
	prior := presubmitAttestExecution
	presubmitAttestExecution = func(resource *landlease.Resource, holder string) error {
		err := prior(resource, holder)
		step()
		return err
	}
	t.Cleanup(func() { presubmitAttestExecution = prior })
}

func psrLostLiveHold(t *testing.T) (*psrWorld, string, time.Time, time.Time) {
	t.Helper()
	w := psrPresubmitWorld(t)
	attemptID := lostPresubmitFixture(t, w.s, w.request, "pre-child", nil)
	record, ok := w.slot()
	if !ok || !strings.Contains(record.Holder, attemptID) {
		t.Fatalf("lost run left no hold: %+v", record)
	}
	acquired, err := time.Parse(time.RFC3339Nano, record.AcquiredAt)
	if err != nil {
		t.Fatal(err)
	}
	expires, err := time.Parse(time.RFC3339Nano, record.ExpiresAt)
	if err != nil {
		t.Fatal(err)
	}
	return w, attemptID, acquired, expires
}

func TestLaw_ProofSlot_HoldEndingDuringTheBarrierCheck(t *testing.T) {
	t.Run("door/live-hold-ends-during-the-check", func(t *testing.T) {
		w, attemptID, acquired, expires := psrLostLiveHold(t)
		clock := &psrSteppedClock{before: acquired.Add(time.Second), after: []time.Time{expires.Add(time.Second)}}
		w.s.presubmitRecoveryClock = clock.now
		psrStepAtBarrierCheck(t, clock.step)
		slotBefore, err := os.ReadFile(w.slotPath)
		if err != nil {
			t.Fatal(err)
		}
		_, err = w.s.RecoverPresubmitProducer(w.request.WorkID, w.request.Actor, attemptID, "hold ends during the barrier check")
		if err == nil || !strings.Contains(err.Error(), "refusing late finalized release") {
			t.Fatalf("door must judge the release by a clock read after the barrier check and refuse a hold that ended during it: %v", err)
		}
		if after, _ := os.ReadFile(w.slotPath); !bytes.Equal(after, slotBefore) {
			t.Fatalf("door changed the slot when it refused:\n%s\n%s", slotBefore, after)
		}
		w.s.presubmitRecoveryClock = func() time.Time { return expires.Add(time.Minute) }
		if _, err = w.s.RecoverPresubmitProducer(w.request.WorkID, w.request.Actor, attemptID, "later attempt"); err != nil || w.slotNames(holderOf(w, attemptID)) {
			t.Fatalf("a later attempt must free the expired hold: %v", err)
		}
	})
	t.Run("door/rearmed-hold-ends-before-the-release-read", func(t *testing.T) {
		w, attemptID, _, expires := psrLostLiveHold(t)
		rearm := expires.Add(time.Minute)
		clock := &psrSteppedClock{before: rearm, after: []time.Time{rearm, rearm.Add(presubmitLeaseTTL + time.Second)}}
		w.s.presubmitRecoveryClock = clock.now
		psrStepAtBarrierCheck(t, clock.step)
		_, err := w.s.RecoverPresubmitProducer(w.request.WorkID, w.request.Actor, attemptID, "re-armed hold ends before the release")
		if err == nil || !strings.Contains(err.Error(), "refusing late finalized release") {
			t.Fatalf("door must read the clock again for the release after a re-arm and refuse a re-armed hold that ended: %v", err)
		}
		record, ok := w.slot()
		if !ok || record.AcquiredAt != rearm.UTC().Format(time.RFC3339Nano) {
			t.Fatalf("door did not re-arm at the clock read after the barrier check: %+v", record)
		}
	})
	t.Run("run-end/own-hold-ends-during-the-check", func(t *testing.T) {
		w := psrPresubmitWorld(t)
		clock := &psrClock{start: psrStart}
		clock.install(t)
		psrStepAtBarrierCheck(t, func() { clock.pin(psrStart.Add(presubmitLeaseTTL + time.Second)) })
		result, runErr := w.s.RunPresubmitProducer(context.Background(), w.request, func(context.Context, PresubmitExecutionRequest) (ProofCheckReport, error) {
			return ProofCheckReport{}, errors.New("synthetic gate failure")
		})
		if runErr == nil {
			t.Fatal("synthetic failing run succeeded")
		}
		if w.slotNames(result.Holder) || !result.Released || !result.Quiescent {
			t.Fatalf("a run must release its own hold judged at the one clock read before its barrier check, even if the hold ends during the check: released=%v quiescent=%v err=%v", result.Released, result.Quiescent, runErr)
		}
	})
}

func holderOf(w *psrWorld, attemptID string) string {
	return "proof:presubmit:" + attemptID + ":" + w.request.WorkID + ":" + w.request.Actor
}
