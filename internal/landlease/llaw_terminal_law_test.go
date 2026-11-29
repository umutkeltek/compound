package landlease

import (
	"errors"
	"testing"
	"time"
)

func llawUnchanged(c *llawCase, home, what string, before map[string]string) {
	c.t.Helper()
	if diff := llawDigestDiff(before, llawDigest(c.t, home)); len(diff) != 0 {
		c.fatalf("%s changed stored bytes: %v", what, diff)
	}
}

func TestLaw_LandLease_ReleaseIsTerminalAndLateRefreshNeverRevives(t *testing.T) {
	c := llawStart(t)
	holderA, holderB := llawHolderNames[0], llawHolderNames[1]
	for i := 0; i < c.iterations(24); i++ {
		home := t.TempDir()
		t0 := c.instant()
		ttl := time.Duration(1+c.rng.IntN(90)) * time.Second
		exp := t0.Add(ttl)
		if _, err := Acquire(home, holderA, ttl, t0); err != nil {
			c.fatalf("acquire: %v", err)
		}
		if _, err := RequestExecutionTermination(home, holderA, llawRequester, llawTermReason, t0); err != nil {
			c.fatalf("termination request: %v", err)
		}

		beforeExpiry := exp.Add(-time.Nanosecond)
		refreshed, err := Refresh(home, holderA, ttl, beforeExpiry)
		if err != nil {
			c.fatalf("refresh one nanosecond before expiry %s refused: %v", exp, err)
		}
		if refreshed.TerminationRequestedBy != llawRequester {
			c.fatalf("live refresh dropped the pending termination request: %+v", refreshed)
		}
		exp = beforeExpiry.Add(ttl)

		lateAt := exp.Add([]time.Duration{0, time.Nanosecond, time.Duration(c.rng.IntN(int(time.Hour)))}[c.rng.IntN(3)])
		before := llawDigest(t, home)
		if _, err := Refresh(home, holderA, ttl, lateAt); err == nil {
			c.fatalf("refresh at %s after expiry %s succeeded", lateAt, exp)
		}
		llawUnchanged(c, home, "late refresh by the expired holder", before)
		if _, err := ReleaseAfter(home, holderA, lateAt, func() error { return nil }); err == nil {
			c.fatalf("finalized release at %s after expiry %s succeeded", lateAt, exp)
		}
		llawUnchanged(c, home, "late finalized release", before)
		if st, _ := Status(home, lateAt); st.Held || !st.IsExpired || st.Holder != holderA {
			c.fatalf("status after refused late refresh: %+v", st)
		}

		if c.rng.IntN(2) == 0 {
			outcome, err := AcquireWithOutcome(home, holderB, ttl, lateAt)
			if err != nil {
				c.fatalf("successor acquire after expiry: %v", err)
			}
			if outcome.ExpiredPredecessor == nil || outcome.ExpiredPredecessor.Holder != holderA {
				c.fatalf("successor did not observe expired predecessor: %+v", outcome)
			}
			if outcome.Lease.PriorHolder != "" || outcome.Lease.StealReason != "" || outcome.Lease.TerminationRequestedBy != "" {
				c.fatalf("expired takeover is not a clean record: %+v", outcome.Lease)
			}
			before = llawDigest(t, home)
			if _, err := Refresh(home, holderA, ttl, lateAt); err == nil {
				c.fatalf("expired holder refreshed over its successor")
			}
			var held *HeldError
			if _, err := Acquire(home, holderA, ttl, lateAt); !errors.As(err, &held) || held.Holder != holderB {
				c.fatalf("expired holder re-acquire over live successor: %v", err)
			}
			if _, err := Release(home, holderA, lateAt); err == nil {
				c.fatalf("expired holder released its successor")
			}
			llawUnchanged(c, home, "former holder against live successor", before)
			if st, _ := Status(home, lateAt); !st.Held || st.Holder != holderB {
				c.fatalf("successor lost the lease: %+v", st)
			}
			continue
		}

		reacquired, err := AcquireWithOutcome(home, holderA, ttl, lateAt)
		if err != nil {
			c.fatalf("same holder re-acquire after expiry: %v", err)
		}
		if reacquired.ExpiredPredecessor == nil || reacquired.Lease.TerminationRequestedBy != "" {
			c.fatalf("re-acquire after expiry must start a clean record and report the expired one: %+v", reacquired)
		}

		releaseAt := lateAt.Add(time.Duration(c.rng.IntN(int(2 * ttl))))
		before = llawDigest(t, home)
		if _, err := Release(home, holderB, releaseAt); err == nil {
			c.fatalf("non-holder release succeeded")
		}
		llawUnchanged(c, home, "non-holder release", before)
		res, err := Release(home, holderA, releaseAt)
		if err != nil || !res.Freed || res.Holder != holderA {
			c.fatalf("holder release: %+v %v", res, err)
		}
		if st, _ := Status(home, releaseAt); st.Held || st.Holder != "" || st.ExpiresAt != "" {
			c.fatalf("status after release still names a lease: %+v", st)
		}
		for _, again := range []string{holderA, holderB, holderA} {
			repeatAt := releaseAt.Add(time.Duration(c.rng.IntN(int(time.Minute))))
			before = llawDigest(t, home)
			res, err := Release(home, again, repeatAt)
			if err != nil || res.Freed {
				c.fatalf("repeat release by %s: %+v %v", again, res, err)
			}
			llawUnchanged(c, home, "repeat release", before)
			if _, err := Refresh(home, again, ttl, repeatAt); err == nil {
				c.fatalf("refresh after release by %s revived the lease", again)
			}
			if _, err := ReleaseAfter(home, again, repeatAt, func() error { return nil }); err == nil {
				c.fatalf("finalized release after release by %s succeeded", again)
			}
			if _, err := StealExpected(home, again, holderA, llawReason, repeatAt); err == nil {
				c.fatalf("expected steal of a released lease succeeded")
			}
			llawUnchanged(c, home, "operations on a released lease", before)
		}
	}
}
