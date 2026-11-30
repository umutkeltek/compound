package routeevidence

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type relawUsageRow struct {
	provider string
	kind     string
	minutes  int
	used     float64
	resetsAt string
	sampled  time.Time
	garbage  bool
	inSupp   bool
}

type relawCapacityWorld struct {
	rows        []relawUsageRow
	wireHistory bool
	wireSupp    bool
	expected    int
}

type relawCapacityWant struct {
	state       LaneCapacityState
	remaining   float64
	resetsAt    time.Time
	lastProven  time.Time
	installed   bool
	allExpired  bool
	staleOrNone bool
}

func relawCapacityWorldGen(c *relawCase, now time.Time, distinctUsed bool) relawCapacityWorld {
	world := relawCapacityWorld{wireHistory: !c.chance(6), wireSupp: c.chance(3), expected: c.pickInt(0, 30, 60, 120)}
	usedPool := []float64{0, 12.5, 49.5, 50, 99.5, 100, 120, -5}
	if distinctUsed {
		c.rng.Shuffle(len(usedPool), func(i, j int) { usedPool[i], usedPool[j] = usedPool[j], usedPool[i] })
	}
	offsetPool := []int{-50 * 60, -31 * 60, -29 * 60, -16 * 60, -15 * 60, -14 * 60, -10 * 60, -5 * 60, -61, -1, 0, 59, 4*60 + 59, 6 * 60}
	c.rng.Shuffle(len(offsetPool), func(i, j int) { offsetPool[i], offsetPool[j] = offsetPool[j], offsetPool[i] })
	n := c.rng.IntN(7)
	for i := 0; i < n; i++ {
		row := relawUsageRow{
			provider: c.pick("codex", "codex", " Codex ", "codex:fast", "claude", "zai"),
			kind:     c.pick("session", "weekly"),
			minutes:  c.pickInt(300, 10080),
			resetsAt: c.pick(
				now.Add(-time.Hour).Format(time.RFC3339),
				now.Format(time.RFC3339),
				now.Add(time.Second).Format(time.RFC3339),
				now.Add(30*time.Minute).Format(time.RFC3339),
				now.Add(60*time.Minute).Format(time.RFC3339),
				now.Add(61*time.Minute).Format(time.RFC3339),
				now.Add(5*time.Hour).Format(time.RFC3339),
				"not-a-time",
			),
			sampled: now.Add(time.Duration(offsetPool[i%len(offsetPool)]) * time.Second),
			garbage: c.chance(10),
			inSupp:  c.coin(),
		}
		if distinctUsed {
			row.used = usedPool[i%len(usedPool)]
		} else {
			row.used = usedPool[c.rng.IntN(len(usedPool))]
		}
		world.rows = append(world.rows, row)
	}
	return world
}

func relawCapacityPaths(dir string) LaneCapacityPaths {
	return LaneCapacityPaths{
		UsageHistoryPath:      filepath.Join(dir, "usage-history.jsonl"),
		QuotaCachePath:        filepath.Join(dir, "absent-quota-cache.json"),
		AccountProjectionPath: filepath.Join(dir, "absent-account-projection.json"),
		AliasesPath:           filepath.Join(dir, "absent-lane-aliases.json"),
		SupplementUsagePath:   filepath.Join(dir, "usage-supplement.jsonl"),
	}
}

func relawWriteCapacityWorld(t *testing.T, paths LaneCapacityPaths, world relawCapacityWorld) {
	t.Helper()
	var history, supp strings.Builder
	for _, row := range world.rows {
		line := ""
		if row.garbage {
			line = `{"provider":"codex","usedPercent":`
		} else {
			body, err := json.Marshal(map[string]any{
				"provider":      row.provider,
				"windowKind":    row.kind,
				"windowMinutes": row.minutes,
				"usedPercent":   row.used,
				"resetsAt":      row.resetsAt,
				"sampledAt":     row.sampled.UTC().Format(time.RFC3339),
			})
			if err != nil {
				t.Fatal(err)
			}
			line = string(body)
		}
		target := &history
		if row.inSupp && world.wireSupp {
			target = &supp
		}
		target.WriteString(line + "\n")
	}
	for _, path := range []string{paths.UsageHistoryPath, paths.SupplementUsagePath} {
		_ = os.Remove(path)
	}
	if world.wireHistory {
		if err := os.WriteFile(paths.UsageHistoryPath, []byte(history.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if world.wireSupp {
		if err := os.WriteFile(paths.SupplementUsagePath, []byte(supp.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func relawCapacityModel(world relawCapacityWorld, now time.Time) relawCapacityWant {
	installed := world.wireHistory || world.wireSupp
	want := relawCapacityWant{state: CapacityUnknown, installed: installed, staleOrNone: true}
	if !installed {
		return want
	}
	expected := world.expected
	if expected <= 0 {
		expected = defaultExpectedMinutes
	}
	var live []relawUsageRow
	for _, row := range world.rows {
		if !world.wireHistory && !(row.inSupp && world.wireSupp) {
			continue
		}
		if row.garbage || row.sampled.After(now.Add(5*time.Minute)) {
			continue
		}
		p := strings.ToLower(strings.TrimSpace(row.provider))
		if p != "codex" && !strings.HasPrefix(p, "codex:") {
			continue
		}
		live = append(live, row)
	}
	if len(live) == 0 {
		return want
	}
	newest := live[0].sampled
	for _, row := range live {
		if row.sampled.After(newest) {
			newest = row.sampled
		}
	}
	age := now.Sub(newest)
	if age < 0 || age > 15*time.Minute {
		want.lastProven = newest
		return want
	}
	groups := map[string]relawUsageRow{}
	for _, row := range live {
		if row.sampled.Before(newest.Add(-30 * time.Minute)) {
			continue
		}
		key := fmt.Sprintf("%s|%d|%s", row.kind, row.minutes, row.resetsAt)
		if prev, ok := groups[key]; !ok || row.sampled.After(prev.sampled) {
			groups[key] = row
		}
	}
	expiredAt := func(row relawUsageRow) (time.Time, bool, bool) {
		reset, err := time.Parse(time.RFC3339, row.resetsAt)
		if err != nil {
			return time.Time{}, false, false
		}
		return reset, true, !reset.After(now)
	}
	var winner relawUsageRow
	found := false
	for _, row := range groups {
		if _, _, expired := expiredAt(row); expired {
			continue
		}
		if !found || row.used > winner.used {
			winner, found = row, true
		}
	}
	if !found {
		want.allExpired = true
		for _, row := range groups {
			if !found || row.used > winner.used {
				winner, found = row, true
			}
		}
	}
	want.staleOrNone = false
	want.remaining = min(max(100-winner.used, 0), 100)
	want.lastProven = winner.sampled
	reset, parsed, expired := expiredAt(winner)
	if !parsed || expired {
		return want
	}
	want.allExpired = false
	want.resetsAt = reset
	switch {
	case winner.used >= 100:
		want.state = CapacityWalled
	case !reset.After(now.Add(time.Duration(expected) * time.Minute)):
		want.state = CapacityExpiring
	default:
		want.state = CapacityAlive
	}
	return want
}

func TestLaw_LaneCapacity_WindowDecisionMatchesModel(t *testing.T) {
	c := relawStart(t)
	now := relawNow()
	paths := relawCapacityPaths(relawHome(t))
	check := func(i int, world relawCapacityWorld) {
		t.Helper()
		relawWriteCapacityWorld(t, paths, world)
		got, err := ReadLaneCapacityWithConfig(c.pick("codex", "Codex", " codex:spark "), now, LaneCapacityConfig{Paths: paths, ExpectedMinutes: world.expected})
		if err != nil {
			c.fatalf("iteration %d: read capacity: %v (world %+v)", i, err, world)
		}
		want := relawCapacityModel(world, now)
		mismatch := got.State != want.state ||
			got.SourceInstalled != want.installed ||
			!got.ResetsAt.Equal(want.resetsAt) ||
			!got.LastProven.Equal(want.lastProven) ||
			(!want.staleOrNone && got.Remaining != want.remaining) ||
			strings.HasSuffix(got.DataRef, "; all_windows_expired") != want.allExpired
		if mismatch {
			c.fatalf("iteration %d: capacity differs from the model\n got  state=%s remaining=%v resets=%s proven=%s installed=%t ref=%q\n want state=%s remaining=%v resets=%s proven=%s installed=%t all_expired=%t\n world %+v",
				i, got.State, got.Remaining, got.ResetsAt, got.LastProven, got.SourceInstalled, got.DataRef,
				want.state, want.remaining, want.resetsAt, want.lastProven, want.installed, want.allExpired, world)
		}
		if got.State == CapacityAlive || got.State == CapacityExpiring || got.State == CapacityWalled {
			if !got.ResetsAt.After(now) {
				c.fatalf("iteration %d: an expired window constrains a decided lane: state=%s resets=%s", i, got.State, got.ResetsAt)
			}
		}
	}
	for i := 0; i < c.iterations(150); i++ {
		check(i, relawCapacityWorldGen(c, now, true))
	}
	for i, age := range []time.Duration{30*time.Minute - time.Second, 30 * time.Minute, 30*time.Minute + time.Second} {
		reset := now.Add(5 * time.Hour).Format(time.RFC3339)
		check(-i-1, relawCapacityWorld{wireHistory: true, rows: []relawUsageRow{
			{provider: "codex", kind: "session", minutes: 300, used: 50, sampled: now, resetsAt: reset},
			{provider: "codex", kind: "weekly", minutes: 10080, used: 100, sampled: now.Add(-age), resetsAt: reset},
		}})
	}
}
