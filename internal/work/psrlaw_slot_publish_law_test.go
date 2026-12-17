package work

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"compound/internal/landlease"
	"compound/internal/runattempt"
)

func TestLaw_ProofSlot_HoldIsNeverPublishedExpired(t *testing.T) {
	for _, delay := range psrPrepareDelays() {
		t.Run(delay.String(), func(t *testing.T) {
			w := psrPresubmitWorld(t)
			var mu sync.Mutex
			var seen []string
			clock := &psrClock{start: psrStart, delay: delay}
			clock.observe = func(at time.Time) {
				record, ok := w.slot()
				if !ok || !strings.HasPrefix(record.Holder, "proof:presubmit:") || !strings.Contains(record.Holder, ":"+w.request.WorkID+":") {
					return
				}
				expires, err := time.Parse(time.RFC3339Nano, record.ExpiresAt)
				mu.Lock()
				defer mu.Unlock()
				if err != nil || !at.Before(expires) {
					seen = append(seen, fmt.Sprintf("clock %s saw published hold %s expiring %s", at.Format(time.RFC3339), record.Holder, record.ExpiresAt))
				}
			}
			clock.install(t)
			producerCalls := 0
			result, runErr := w.s.RunPresubmitProducer(context.Background(), w.request, func(ctx context.Context, r PresubmitExecutionRequest) (ProofCheckReport, error) {
				producerCalls++
				return nativePresubmitSuccessfulReport(ctx, r)
			})
			mu.Lock()
			defer mu.Unlock()
			if len(seen) > 0 {
				t.Fatalf("prepare delay %s: a hold was published already expired (run err=%v): %s", delay, runErr, strings.Join(seen, "; "))
			}
			if delay < presubmitLeaseTTL {
				if runErr != nil || producerCalls != 1 {
					t.Fatalf("prepare delay %s inside the hold: run failed or producer calls %d: %v", delay, producerCalls, runErr)
				}
				return
			}
			if runErr == nil || result.Status == "succeeded" || !strings.Contains(runErr.Error(), "refusing to publish an expired hold") {
				t.Fatalf("prepare delay %s outlived the hold but the run was not refused for expiry: %+v %v", delay, result, runErr)
			}
			if producerCalls != 0 {
				t.Fatalf("prepare delay %s: refused hold still ran the producer %d times", delay, producerCalls)
			}
			if record, ok := w.slot(); ok && record.Holder == result.Holder {
				t.Fatalf("prepare delay %s: refused hold is in the slot: %+v", delay, record)
			}
			journal, err := w.s.readPresubmitExecution(result.RunAttemptID)
			if err != nil || journal.Status != "failed" || !journal.LeasePrepared || journal.Released {
				t.Fatalf("prepare delay %s: journal after a refused hold: status=%q prepared=%v released=%v err=%v", delay, journal.Status, journal.LeasePrepared, journal.Released, err)
			}
			attempt, err := w.s.runAttempts().Get(result.RunAttemptID)
			if err != nil || attempt.Status != runattempt.StatusFailed {
				t.Fatalf("prepare delay %s: run attempt after a refused hold: %q %v", delay, attempt.Status, err)
			}
		})
	}
}

func TestPresubmitHoldUnexpiredAtReadsTheRecordedExpiry(t *testing.T) {
	expires := psrStart.Add(presubmitLeaseTTL)
	lease := landlease.Lease{AcquiredAt: psrStart.Format(time.RFC3339Nano), ExpiresAt: expires.Format(time.RFC3339Nano)}
	if err := presubmitHoldUnexpiredAt(lease, expires.Add(-time.Nanosecond)); err != nil {
		t.Fatalf("a hold one nanosecond before its expiry was refused: %v", err)
	}
	for _, prepared := range []time.Time{expires, expires.Add(time.Second)} {
		if err := presubmitHoldUnexpiredAt(lease, prepared); err == nil || !strings.Contains(err.Error(), "refusing to publish an expired hold") {
			t.Fatalf("a hold prepared until %s was not refused: %v", prepared, err)
		}
	}
	now := time.Now()
	wallOnly := landlease.Lease{ExpiresAt: now.Add(-time.Millisecond).UTC().Format(time.RFC3339Nano)}
	if err := presubmitHoldUnexpiredAt(wallOnly, now); err == nil {
		t.Fatal("a monotonic clock reading past the recorded wall-clock expiry was accepted")
	}
	if err := presubmitHoldUnexpiredAt(landlease.Lease{ExpiresAt: "not-a-time"}, psrStart); err == nil || !strings.Contains(err.Error(), "unreadable") {
		t.Fatalf("an unreadable expiry was accepted: %v", err)
	}
}
