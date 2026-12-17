package work

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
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
			result, runErr := w.s.RunPresubmitProducer(context.Background(), w.request, nativePresubmitSuccessfulReport)
			mu.Lock()
			defer mu.Unlock()
			if len(seen) > 0 {
				t.Fatalf("prepare delay %s: a hold was published already expired (run err=%v): %s", delay, runErr, strings.Join(seen, "; "))
			}
			if delay < presubmitLeaseTTL && runErr != nil {
				t.Fatalf("prepare delay %s inside the hold: run failed: %v", delay, runErr)
			}
			if delay >= presubmitLeaseTTL && (runErr == nil || result.Status == "succeeded") {
				t.Fatalf("prepare delay %s outlived the hold but the run succeeded: %+v", delay, result)
			}
		})
	}
}
