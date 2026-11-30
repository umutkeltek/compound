package routeevidence

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"compound/internal/work"
)

func relawWriteWallAndDeath(c *relawCase, t *testing.T, paths LaneCapacityPaths, now time.Time) (bool, bool) {
	t.Helper()
	_ = os.Remove(paths.QuotaCachePath)
	_ = os.Remove(paths.AccountProjectionPath)
	walled, dead := false, false
	if c.chance(4) {
		status := c.pickInt(200, 429)
		body, _ := json.Marshal(map[string]any{"byAccountId": map[string]any{"acct-a": map[string]int{"status": status}}})
		if err := os.WriteFile(paths.QuotaCachePath, body, 0o644); err != nil {
			t.Fatal(err)
		}
		age := time.Duration(c.pickInt(-10, -4, 0, 60, 359, 361)) * time.Minute
		stamp := now.Add(-age)
		if err := os.Chtimes(paths.QuotaCachePath, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		walled = status == 429 && age >= -5*time.Minute && age <= 6*time.Hour
	}
	if c.chance(4) {
		healthy := c.pickInt(0, 1)
		total := c.pickInt(0, 2)
		age := time.Duration(c.pickInt(-10, 0, 30, 359, 361)) * time.Minute
		projection := AccountProjection{
			SchemaVersion: "fixture",
			ImportedAt:    now.Add(-age).Format(time.RFC3339),
			Providers: map[string]AccountProjectionEntry{
				c.pick("codex", "claude"): {HealthyAccountCount: healthy, TotalAccountCount: total},
			},
		}
		body, _ := json.Marshal(projection)
		if err := os.WriteFile(paths.AccountProjectionPath, body, 0o644); err != nil {
			t.Fatal(err)
		}
		entry, ok := projection.Providers["codex"]
		dead = ok && entry.TotalAccountCount > 0 && entry.HealthyAccountCount == 0 && age >= -5*time.Minute && age <= 6*time.Hour
	}
	return walled, dead
}

func relawLedgerLines(t *testing.T, home string) int {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(home, "ledger", executionRouteEvidenceLedger))
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Count(data, []byte("\n"))
}

func TestLaw_LaneCapacityGuard_RefusesOnlyWalledOrDeadAndReadOnlyWritesNothing(t *testing.T) {
	c := relawStart(t)
	home := relawHome(t)
	sources := relawHome(t)
	paths := relawCapacityPaths(sources)
	cfg := LaneCapacityConfig{Paths: paths}
	production := WorkLaneCapacityGuard(cfg)
	if err := os.WriteFile(paths.QuotaCachePath, []byte(`{"byAccountId":{"acct-a":{"status":429}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	now := relawNow()
	for _, age := range []time.Duration{6*time.Hour - time.Second, 6 * time.Hour, 6*time.Hour + time.Second} {
		stamp := now.Add(-age)
		if err := os.Chtimes(paths.QuotaCachePath, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		got, err := production(work.LaneCapacityGuardRequest{HomePath: home, Lane: "codex", ReadOnly: true, Now: now, Alternatives: []string{"fixture-alt"}})
		if want := age <= 6*time.Hour; err != nil || got.Refused != want {
			c.fatalf("quota wall at age %s: refused=%t err=%v, want refused=%t", age, got.Refused, err, want)
		}
	}
	for i := 0; i < c.iterations(50); i++ {
		now := relawNow().Add(time.Duration(i) * time.Second)
		world := relawCapacityWorldGen(c, now, true)
		relawWriteCapacityWorld(t, paths, world)
		walled, dead := relawWriteWallAndDeath(c, t, paths, now)
		req := work.LaneCapacityGuardRequest{
			HomePath:        home,
			Lane:            c.pick("codex", "Codex:fast"),
			ExpectedMinutes: world.expected,
			Confirm:         c.coin(),
			ReadOnly:        c.coin(),
			Alternatives:    []string{"fixture-alt"},
			Now:             now,
		}
		read, err := ReadLaneCapacityWithConfig(req.Lane, now, LaneCapacityConfig{Paths: paths, ExpectedMinutes: world.expected})
		if err != nil {
			c.fatalf("iteration %d: read capacity: %v", i, err)
		}
		switch {
		case dead && read.State != CapacityDead:
			c.fatalf("iteration %d: a fresh all-unhealthy account projection read state=%s", i, read.State)
		case !dead && walled && read.State != CapacityWalled:
			c.fatalf("iteration %d: a fresh 429 quota cache read state=%s", i, read.State)
		}
		before := relawTreeDigest(t, home)
		linesBefore := relawLedgerLines(t, home)
		got, err := production(req)
		if err != nil {
			c.fatalf("iteration %d: production guard: %v", i, err)
		}
		if got.Capacity.State != string(read.State) {
			c.fatalf("iteration %d: guard state %s differs from the capacity read %s", i, got.Capacity.State, read.State)
		}
		wantRefused := read.State == CapacityWalled || read.State == CapacityDead
		wantConfirm := !wantRefused && !req.Confirm && (read.State == CapacityExpiring || (read.State == CapacityUnknown && read.SourceInstalled))
		if got.Refused != wantRefused || got.ConfirmationRequired != wantConfirm {
			c.fatalf("iteration %d: state=%s installed=%t confirm=%t gave refused=%t confirmation=%t, want refused=%t confirmation=%t (%s)",
				i, read.State, read.SourceInstalled, req.Confirm, got.Refused, got.ConfirmationRequired, wantRefused, wantConfirm, got.Message)
		}
		diff := relawTreeDiff(before, relawTreeDigest(t, home))
		added := relawLedgerLines(t, home) - linesBefore
		if req.ReadOnly || !got.Refused {
			for _, change := range diff {
				if !strings.HasPrefix(change, "added lock") {
					c.fatalf("iteration %d: read_only=%t refused=%t guard changed the home: %v", i, req.ReadOnly, got.Refused, diff)
				}
			}
		} else {
			if added != 1 {
				c.fatalf("iteration %d: a refused mutating guard added %d ledger rows, want 1 (diff %v)", i, added, diff)
			}
			for _, change := range diff {
				if !strings.Contains(change, "ledger/") && !strings.Contains(change, "lock") {
					c.fatalf("iteration %d: a refused mutating guard changed more than its ledger row: %v", i, diff)
				}
			}
		}

		observation := NewCoordinationCapacityObservation(cfg, home, now)
		snapshot := relawTreeDigest(t, home)
		coordinated, cerr := observation.Guard()(req)
		if !req.ReadOnly {
			if cerr == nil {
				c.fatalf("iteration %d: the coordination observation answered a mutating request: %+v", i, coordinated)
			}
		} else {
			if cerr != nil {
				c.fatalf("iteration %d: coordination observation: %v", i, cerr)
			}
			if !reflect.DeepEqual(coordinated, got) {
				c.fatalf("iteration %d: coordination observation and production guard disagree\n production   %+v\n coordination %+v", i, got, coordinated)
			}
		}
		other := req
		other.ReadOnly = true
		switch c.rng.IntN(2) {
		case 0:
			other.Now = now.Add(time.Duration(c.pickInt(1, -1)) * time.Nanosecond)
		default:
			other.HomePath = home + c.pick("/", "/other")
		}
		if _, err := observation.Guard()(other); err == nil {
			c.fatalf("iteration %d: the coordination observation answered for another home or instant: home=%q now=%s", i, other.HomePath, other.Now)
		}
		if diff := relawTreeDiff(snapshot, relawTreeDigest(t, home)); len(diff) > 0 {
			c.fatalf("iteration %d: the coordination observation changed the home: %v", i, diff)
		}
	}
}
