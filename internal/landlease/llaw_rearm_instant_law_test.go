package landlease

import (
	"testing"
	"time"
)

func TestLaw_LandLease_RearmHoldsFullTTLFromTheRearmInstant(t *testing.T) {
	c := llawStart(t)
	holder := llawHolderNames[0]
	whole := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	type rearmCase struct {
		acquiredAt time.Time
		ttl        time.Duration
		fraction   time.Duration
	}
	cases := []rearmCase{
		{whole, time.Second, 0},
		{whole, time.Second, time.Nanosecond},
		{whole, time.Second, 500 * time.Millisecond},
		{whole, time.Second, time.Second - time.Nanosecond},
	}
	for i := 0; i < c.iterations(16); i++ {
		cases = append(cases, rearmCase{c.instant(), time.Duration(1+c.rng.IntN(600)) * time.Second, time.Duration(c.rng.IntN(int(time.Second)))})
	}
	for _, tc := range cases {
		home := t.TempDir()
		if _, err := Acquire(home, holder, tc.ttl, tc.acquiredAt); err != nil {
			c.fatalf("acquire: %v", err)
		}
		rearmAt := tc.acquiredAt.Add(tc.ttl).Truncate(time.Second).Add(time.Second + tc.fraction)
		expired, err := Status(home, rearmAt)
		if err != nil || !expired.IsExpired {
			c.fatalf("status before rearm: %+v %v", expired, err)
		}
		rearmed, err := RearmExpiredExact(home, expired, rearmAt)
		if err != nil {
			c.fatalf("rearm at %s: %v", rearmAt.Format(time.RFC3339Nano), err)
		}
		acq, acqErr := time.Parse(time.RFC3339Nano, rearmed.AcquiredAt)
		exp, expErr := time.Parse(time.RFC3339Nano, rearmed.ExpiresAt)
		lastHeld := rearmAt.Add(tc.ttl - time.Nanosecond)
		st, err := Status(home, lastHeld)
		if acqErr != nil || expErr != nil || err != nil || !acq.Equal(rearmAt) || !exp.Equal(rearmAt.Add(tc.ttl)) || !st.Held {
			c.fatalf("rearm at %s with ttl %s wrote acquired_at %q expires_at %q; status one nanosecond before the full ttl: held=%t (want acquired_at %s, expires_at %s, held=true)",
				rearmAt.Format(time.RFC3339Nano), tc.ttl, rearmed.AcquiredAt, rearmed.ExpiresAt, st.Held,
				rearmAt.Format(time.RFC3339Nano), rearmAt.Add(tc.ttl).Format(time.RFC3339Nano))
		}
	}
}
