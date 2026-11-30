package routeevidence

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestLaw_LaneCapacity_DecisionIgnoresRowOrderAndRepeats(t *testing.T) {
	c := relawStart(t)
	now := relawNow()
	paths := relawCapacityPaths(relawHome(t))
	row := func(kind string, used float64, reset time.Duration) relawUsageRow {
		return relawUsageRow{provider: "codex", kind: kind, minutes: 300, used: used,
			sampled: now.Add(-time.Minute), resetsAt: now.Add(reset).Format(time.RFC3339)}
	}
	for _, tc := range []struct {
		name   string
		rows   []relawUsageRow
		winner relawUsageRow
		state  LaneCapacityState
	}{
		{"restrictive verdict", []relawUsageRow{row("session", 50, time.Hour), row("weekly", 50, 20*time.Minute)}, row("weekly", 50, 20*time.Minute), CapacityExpiring},
		{"heavier same-time reading", []relawUsageRow{row("session", 99, time.Hour), row("session", 100, time.Hour)}, row("session", 100, time.Hour), CapacityWalled},
		{"earlier reset", []relawUsageRow{row("session", 50, 25*time.Minute), row("weekly", 50, 20*time.Minute)}, row("weekly", 50, 20*time.Minute), CapacityExpiring},
		{"window name", []relawUsageRow{row("weekly", 50, time.Hour), row("session", 50, time.Hour)}, row("session", 50, time.Hour), CapacityAlive},
		{"expired fallback", []relawUsageRow{row("session", 50, -time.Minute), row("weekly", 50, -time.Hour)}, row("weekly", 50, -time.Hour), CapacityUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			world := relawCapacityWorld{rows: tc.rows, wireHistory: true, expected: 30}
			for _, rows := range [][]relawUsageRow{tc.rows, {tc.rows[1], tc.rows[0]}, {tc.rows[0], tc.rows[1], tc.rows[0]}} {
				world.rows = rows
				relawWriteCapacityWorld(t, paths, world)
				got, err := ReadLaneCapacityWithConfig("codex", now, LaneCapacityConfig{Paths: paths, ExpectedMinutes: world.expected})
				wantReset, _ := time.Parse(time.RFC3339, tc.winner.resetsAt)
				if tc.state == CapacityUnknown {
					wantReset = time.Time{}
				}
				if err != nil || got.State != tc.state || got.Remaining != 100-tc.winner.used || !got.ResetsAt.Equal(wantReset) || !strings.Contains(got.DataRef, "window="+tc.winner.kind+"/") {
					t.Errorf("[law seed=%d] capacity %+v err=%v, want %s from %s reset %s", c.seed, got, err, tc.state, tc.winner.kind, wantReset)
				}
			}
		})
	}
	for i := 0; i < c.iterations(150); i++ {
		world := relawCapacityWorldGen(c, now, false)
		world.wireHistory = true
		if len(world.rows) > 0 && c.coin() {
			twin := world.rows[c.rng.IntN(len(world.rows))]
			twin.used = 100 - twin.used
			twin.garbage = false
			world.rows = append(world.rows, twin)
		}
		cfg := LaneCapacityConfig{Paths: paths, ExpectedMinutes: world.expected}
		var first LaneCapacity
		for attempt := 0; attempt < 12; attempt++ {
			shuffled := world
			shuffled.rows = append([]relawUsageRow(nil), world.rows...)
			if attempt > 0 {
				c.rng.Shuffle(len(shuffled.rows), func(a, b int) { shuffled.rows[a], shuffled.rows[b] = shuffled.rows[b], shuffled.rows[a] })
			}
			if attempt == 1 && len(shuffled.rows) > 0 {
				shuffled.rows = append(shuffled.rows, shuffled.rows[0])
			}
			relawWriteCapacityWorld(t, paths, shuffled)
			got, err := ReadLaneCapacityWithConfig("codex", now, cfg)
			if err != nil {
				c.fatalf("iteration %d attempt %d: read capacity: %v", i, attempt, err)
			}
			if attempt == 0 {
				first = got
				continue
			}
			if !reflect.DeepEqual(got, first) {
				c.fatalf("iteration %d: the same usage rows gave two decisions\n first %+v\n later %+v\n rows %+v", i, first, got, shuffled.rows)
			}
		}
	}
}
