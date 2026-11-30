package routeevidence

import (
	"testing"
	"time"

	"compound/internal/work"
)

func TestLaw_CapacityRefusal_SameInstantRefusalsFromTwoSourcesBothRefuse(t *testing.T) {
	c := relawStart(t)
	for i := 0; i < c.iterations(8); i++ {
		now := relawNow().Add(time.Duration(i) * time.Minute)
		home := relawHome(t)
		paths := relawCapacityPaths(relawHome(t))
		guard := WorkLaneCapacityGuard(LaneCapacityConfig{Paths: paths})
		sampled := now.Add(-time.Duration(c.pickInt(0, 1, 60, 14*60)) * time.Second)
		row := relawUsageRow{provider: "codex", kind: c.pick("session", "weekly"), minutes: c.pickInt(300, 10080), used: float64(c.pickInt(100, 101, 150)), resetsAt: now.Add(time.Hour).Format(time.RFC3339), sampled: sampled}
		order := []bool{false, true}
		if c.coin() {
			order = []bool{true, false}
		}
		for step, inSupp := range order {
			placed := row
			placed.inSupp = inSupp
			relawWriteCapacityWorld(t, paths, relawCapacityWorld{rows: []relawUsageRow{placed}, wireHistory: true, wireSupp: true})
			req := work.LaneCapacityGuardRequest{HomePath: home, Lane: c.pick("codex", "Codex", "codex:fast"), Now: now, Alternatives: []string{"fixture-alt"}}
			for range 2 {
				got, err := guard(req)
				if err != nil {
					c.fatalf("iteration %d step %d (row in supplement=%t, sampled %s): a walled lane errored instead of refusing: %v", i, step, inSupp, sampled.Format(time.RFC3339), err)
				}
				if !got.Refused || got.Capacity.State != string(CapacityWalled) {
					c.fatalf("iteration %d step %d: a walled lane was not refused: %+v", i, step, got)
				}
				if lines := relawLedgerLines(t, home); lines != step+1 {
					c.fatalf("iteration %d step %d: refusal ledger has %d rows, want %d", i, step, lines, step+1)
				}
			}
		}
	}
}
