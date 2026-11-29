package landlease

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func llawCheckWritten(c *llawCase, home, what string, got Lease, holder string, now time.Time, ttl time.Duration) {
	c.t.Helper()
	acq, err := time.Parse(time.RFC3339Nano, got.AcquiredAt)
	if err != nil || !acq.Equal(now) {
		c.fatalf("%s at %s wrote acquired_at %q", what, now.Format(time.RFC3339Nano), got.AcquiredAt)
	}
	exp, err := time.Parse(time.RFC3339Nano, got.ExpiresAt)
	if err != nil || !exp.Equal(now.Add(ttl)) || got.TTLSeconds != int64(ttl/time.Second) {
		c.fatalf("%s at %s ttl %s wrote expires_at %q ttl_seconds %d", what, now.Format(time.RFC3339Nano), ttl, got.ExpiresAt, got.TTLSeconds)
	}
	if got.Holder != holder {
		c.fatalf("%s wrote holder %q, want %q", what, got.Holder, holder)
	}
	data, err := os.ReadFile(filepath.Join(home, stateRelPath))
	if err != nil {
		c.fatalf("%s: read state: %v", what, err)
	}
	var stored Lease
	if err := json.Unmarshal(data, &stored); err != nil {
		c.fatalf("%s: decode state: %v", what, err)
	}
	if !llawSameLease(&stored, &got) {
		c.fatalf("%s returned %s but stored %s", what, llawLeaseText(&got), data)
	}
	again, err := json.MarshalIndent(stored, "", "  ")
	if err != nil || !bytes.Equal(append(again, '\n'), data) {
		c.fatalf("%s: stored bytes are not the stable encoding of their own decoding:\n%s\n%s", what, data, again)
	}
	st, err := Status(home, now)
	if err != nil || st.Holder != holder || st.AcquiredAt != got.AcquiredAt || st.ExpiresAt != got.ExpiresAt || !st.Held {
		c.fatalf("%s: status at the write instant %+v %v", what, st, err)
	}
	if got.StolenAt != "" {
		stolen, err := time.Parse(time.RFC3339Nano, got.StolenAt)
		if err != nil || stolen.After(now) || now.Sub(stolen) >= time.Second {
			c.fatalf("%s at %s wrote stolen_at %q outside the write second", what, now.Format(time.RFC3339Nano), got.StolenAt)
		}
	}
}

func llawCheckBoundary(c *llawCase, home, holder, other string, exp time.Time, ttl time.Duration) {
	c.t.Helper()
	cases := []struct {
		at        time.Time
		held      bool
		remaining int64
	}{
		{exp.Add(-ttl), true, int64(ttl / time.Second)},
		{exp.Add(-time.Second), true, 1},
		{exp.Add(-time.Second + time.Nanosecond), true, 0},
		{exp.Add(-time.Nanosecond), true, 0},
		{exp, false, 0},
		{exp.Add(time.Nanosecond), false, 0},
	}
	for _, tc := range cases {
		st, err := Status(home, tc.at)
		if err != nil || st.Held != tc.held || st.IsExpired == tc.held || st.RemainingSeconds != tc.remaining || st.Holder != holder {
			c.fatalf("status at expiry%+v: held=%t expired=%t remaining=%d holder=%q err=%v, want held=%t remaining=%d",
				tc.at.Sub(exp), st.Held, st.IsExpired, st.RemainingSeconds, st.Holder, err, tc.held, tc.remaining)
		}
		ro, err := StatusReadOnly(home, tc.at)
		if err != nil || ro != st {
			c.fatalf("read-only status at expiry%+v differs: %+v vs %+v (%v)", tc.at.Sub(exp), ro, st, err)
		}
	}
	before := llawDigest(c.t, home)
	var held *HeldError
	if _, err := Acquire(home, other, ttl, exp.Add(-time.Nanosecond)); !errors.As(err, &held) || held.Holder != holder || held.Remaining != 0 {
		c.fatalf("acquire by %s one nanosecond before expiry: %v", other, err)
	}
	llawUnchanged(c, home, "acquire one nanosecond before expiry", before)
}

func TestLaw_LandLease_SubsecondInstantsRoundTripAndExpiryIsExact(t *testing.T) {
	c := llawStart(t)
	holderA, holderB := llawHolderNames[0], llawHolderNames[1]
	for i := 0; i < c.iterations(32); i++ {
		home := t.TempDir()
		ttl := time.Duration(1+c.rng.IntN(600)) * time.Second
		t0 := c.instant()
		got, err := Acquire(home, holderA, ttl, t0)
		if err != nil {
			c.fatalf("acquire: %v", err)
		}
		llawCheckWritten(c, home, "acquire", got, holderA, t0, ttl)
		llawCheckBoundary(c, home, holderA, holderB, t0.Add(ttl), ttl)

		t1 := t0.Add(time.Duration(c.rng.IntN(int(ttl))))
		got, err = Refresh(home, holderA, ttl, t1)
		if err != nil {
			c.fatalf("refresh: %v", err)
		}
		llawCheckWritten(c, home, "refresh", got, holderA, t1, ttl)

		t2 := t1.Add(time.Duration(c.rng.IntN(int(time.Second))))
		again, err := Acquire(home, holderA, ttl, t2)
		if err != nil {
			c.fatalf("same-holder acquire: %v", err)
		}
		llawCheckWritten(c, home, "same-holder acquire", again, holderA, t2, ttl)
		if t2.Equal(t1) != (again.AcquiredAt == got.AcquiredAt) {
			c.fatalf("acquisitions at %s and %s share identity %q / %q", t1, t2, got.AcquiredAt, again.AcquiredAt)
		}
		llawCheckBoundary(c, home, holderA, holderB, t2.Add(ttl), ttl)

		t3 := t2.Add(time.Duration(c.rng.IntN(int(2 * ttl))))
		var stolen Lease
		if c.rng.IntN(2) == 0 {
			stolen, err = Steal(home, holderB, llawReason, t3)
		} else {
			stolen, err = StealExpected(home, holderB, holderA, llawReason, t3)
		}
		if err != nil {
			c.fatalf("steal: %v", err)
		}
		if stolen.PriorHolder != holderA || stolen.StealReason != llawReason {
			c.fatalf("steal audit: %+v", stolen)
		}
		llawCheckWritten(c, home, "steal", stolen, holderB, t3, ttl)
		llawCheckBoundary(c, home, holderB, holderA, t3.Add(ttl), ttl)

		successorAt := t3.Add(ttl)
		outcome, err := AcquireWithOutcome(home, holderA, ttl, successorAt)
		if err != nil || outcome.ExpiredPredecessor == nil || outcome.ExpiredPredecessor.Holder != holderB {
			c.fatalf("acquire exactly at expiry %s: %+v %v", successorAt, outcome, err)
		}
		llawCheckWritten(c, home, "acquire at expiry", outcome.Lease, holderA, successorAt, ttl)
	}
}
