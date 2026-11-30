package routeevidence

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

type relawSbWindow struct {
	Name      string   `json:"name"`
	Model     string   `json:"model,omitempty"`
	Used      *float64 `json:"used_percent"`
	Remaining *float64 `json:"remaining_percent,omitempty"`
	SampledAt string   `json:"sampled_at"`
	ResetsAt  *string  `json:"resets_at,omitempty"`
	State     string   `json:"state"`
	Scope     string   `json:"scope,omitempty"`
	Estimated bool     `json:"estimated,omitempty"`
	UsageKind string   `json:"usage_kind,omitempty"`
}

type relawSbAccount struct {
	Provider        string          `json:"provider"`
	Slot            string          `json:"slot"`
	Enabled         *bool           `json:"enabled,omitempty"`
	State           string          `json:"state"`
	RefreshError    *string         `json:"refresh_error,omitempty"`
	ReloginRequired bool            `json:"relogin_required,omitempty"`
	Estimated       bool            `json:"estimated,omitempty"`
	UsageKind       string          `json:"usage_kind,omitempty"`
	Windows         []relawSbWindow `json:"windows"`
}

type relawSbReport struct {
	Schema   string              `json:"schema"`
	Purpose  string              `json:"purpose"`
	Accounts []relawSbAccount    `json:"accounts"`
	Coverage []map[string]string `json:"coverage,omitempty"`
}

type relawSbCase struct {
	report      relawSbReport
	provider    string
	class       string
	textService bool
	freshness   time.Duration
	expected    int
}

func relawFloat(v float64) *float64 { return &v }
func relawString(v string) *string  { return &v }
func relawBool(v bool) *bool        { return &v }

func relawSbCaseGen(c *relawCase, now time.Time) relawSbCase {
	sc := relawSbCase{
		provider:  c.pick("minimax", "minimax", "codex"),
		class:     c.pick("build-implement", "classify-extract", "work.continue.unattended", "judge-critique"),
		freshness: time.Duration(c.pickInt(5, 15)) * time.Minute,
		expected:  c.pickInt(30, 60, 180),
	}
	sc.textService = sc.provider == "minimax" && sc.class != "judge-critique"
	sc.report = relawSbReport{Schema: "switchback/account-usage@1", Purpose: "usage_observation_not_admission_authority"}
	if c.chance(15) {
		sc.report.Coverage = append(sc.report.Coverage, map[string]string{"provider": c.pick(sc.provider, "other"), "state": "unavailable"})
	}
	accounts := 1 + c.rng.IntN(3)
	for a := 0; a < accounts; a++ {
		account := relawSbAccount{
			Provider: c.pick(sc.provider, sc.provider, sc.provider, "other"),
			Slot:     fmt.Sprintf("slot-%d", a),
			State:    c.pick("fresh", "fresh", "fresh", "stale"),
		}
		if c.chance(6) {
			account.Enabled = relawBool(c.coin())
		}
		if c.chance(8) {
			account.RefreshError = relawString(c.pick("", "token expired"))
		}
		account.ReloginRequired = c.chance(10)
		if c.chance(10) {
			account.Estimated = true
		}
		account.UsageKind = c.pick("", "", "measured", "estimated")
		if account.UsageKind == "estimated" && c.coin() {
			account.UsageKind = ""
		}
		names := []string{"general/interval", "general/weekly", "video/daily", "general/daily"}
		c.rng.Shuffle(len(names), func(i, j int) { names[i], names[j] = names[j], names[i] })
		for w, n := 0, c.rng.IntN(len(names)+1); w < n; w++ {
			name := names[w]
			window := relawSbWindow{Name: name, State: c.pick("fresh", "fresh", "fresh", "stale"), Scope: c.pick("generation", "generation", "general", "")}
			if sc.textService && window.Scope == "generation" {
				window.Model = name[:indexSlash(name)]
				if c.chance(12) {
					window.Model = c.pick("general", "video")
				}
			}
			if c.chance(15) {
				window.Scope = "weird"
			}
			used := float64(c.pickInt(0, 30, 70, 99, 100))
			if c.chance(15) {
				used = c.pick2Float(-1, 101)
			}
			window.Used = relawFloat(used)
			if c.chance(15) {
				window.Used = nil
			}
			if c.coin() {
				window.Remaining = relawFloat(100 - used)
			}
			window.SampledAt = now.Add(-time.Duration(c.pickInt(0, 60, 4*60, 14*60, 16*60, 40*60, -60, -6*60)) * time.Second).Format(time.RFC3339Nano)
			switch c.rng.IntN(5) {
			case 0:
			case 1:
				window.ResetsAt = relawString(now.Add(-time.Minute).Format(time.RFC3339))
			default:
				window.ResetsAt = relawString(now.Add(time.Duration(c.pickInt(20, 30, 59, 60, 61, 180, 300)) * time.Minute).Format(time.RFC3339))
			}
			if c.chance(12) {
				window.Estimated = true
			}
			if c.chance(12) {
				window.UsageKind = "estimated"
			}
			account.Windows = append(account.Windows, window)
		}
		if c.coin() {
			account.State, account.Enabled, account.RefreshError, account.ReloginRequired, account.Estimated, account.UsageKind = "fresh", nil, nil, false, false, ""
			account.Windows = nil
			for _, name := range names {
				used := float64(c.pickInt(0, 30, 70, 99, 100))
				window := relawSbWindow{Name: name, Scope: "generation", State: "fresh", Used: relawFloat(used), SampledAt: now.Add(-time.Minute).Format(time.RFC3339Nano)}
				window.ResetsAt = relawString(now.Add(time.Duration(c.pickInt(59, 60, 61, 180)) * time.Minute).Format(time.RFC3339))
				if sc.textService {
					window.Model = name[:indexSlash(name)]
				}
				account.Windows = append(account.Windows, window)
			}
			if c.coin() {
				account.Windows = account.Windows[:1+c.rng.IntN(len(account.Windows))]
			}
		}
		sc.report.Accounts = append(sc.report.Accounts, account)
	}
	return sc
}

func indexSlash(name string) int {
	for i := range name {
		if name[i] == '/' {
			return i
		}
	}
	return len(name)
}

func (c *relawCase) pick2Float(a, b float64) float64 {
	if c.coin() {
		return a
	}
	return b
}

type relawSbOutcome struct {
	failed     bool
	state      LaneCapacityState
	remaining  float64
	resetsAt   time.Time
	lastProven time.Time
}

func relawSbParse(t *testing.T, sc relawSbCase, now time.Time) relawSbOutcome {
	t.Helper()
	body, err := json.Marshal(sc.report)
	if err != nil {
		t.Fatal(err)
	}
	got, err := parseSwitchbackAccountUsage(body, sc.provider, sc.class, now, sc.freshness, sc.expected)
	if err != nil {
		return relawSbOutcome{failed: true}
	}
	out := relawSbOutcome{state: got.State}
	if got.State == CapacityAlive || got.State == CapacityExpiring || (got.State == CapacityWalled && got.Remaining == 0 && !got.LastProven.IsZero()) {
		out.remaining, out.resetsAt, out.lastProven = got.Remaining, got.ResetsAt, got.LastProven
	}
	return out
}

func relawSbClone(sc relawSbCase) relawSbCase {
	var copied relawSbReport
	body, _ := json.Marshal(sc.report)
	_ = json.Unmarshal(body, &copied)
	sc.report = copied
	return sc
}

func relawSbEnabledMatched(sc relawSbCase) []int {
	var out []int
	for i, account := range sc.report.Accounts {
		if account.Provider == sc.provider && (account.Enabled == nil || *account.Enabled) {
			out = append(out, i)
		}
	}
	return out
}

func TestLaw_SwitchbackAccountUsage_OnlyMeasuredGenerationWindowsAdmit(t *testing.T) {
	c := relawStart(t)
	now := relawNow()
	for _, freshness := range []time.Duration{5 * time.Minute, 15 * time.Minute} {
		for _, age := range []time.Duration{freshness - time.Nanosecond, freshness, freshness + time.Nanosecond} {
			for _, enabled := range []bool{true, false} {
				sc := relawSbCase{
					provider: "codex", class: "build-implement", expected: 60, freshness: freshness,
					report: relawSbReport{
						Schema: "switchback/account-usage@1", Purpose: "usage_observation_not_admission_authority",
						Accounts: []relawSbAccount{{
							Provider: "codex", Slot: "slot-a", Enabled: relawBool(enabled), State: "fresh",
							Windows: []relawSbWindow{{
								Name: "session", Scope: "generation", State: "fresh", Used: relawFloat(30),
								SampledAt: now.Add(-age).Format(time.RFC3339Nano),
							}},
						}},
					},
				}
				want := CapacityAlive
				switch {
				case !enabled:
					want = CapacityDead
				case age > freshness:
					want = CapacityUnknown
				}
				if got := relawSbParse(t, sc, now); got.failed || got.state != want {
					c.fatalf("generation window enabled=%t age=%s freshness=%s: got %+v, want %s", enabled, age, freshness, got, want)
				}
			}
		}
	}
	admitted := 0
	for i := 0; i < c.iterations(600); i++ {
		sc := relawSbCaseGen(c, now)
		base := relawSbParse(t, sc, now)
		if base.state == CapacityAlive || base.state == CapacityExpiring {
			admitted++
		}

		tools := relawSbClone(sc)
		for a := range tools.report.Accounts {
			if len(tools.report.Accounts[a].Windows) > 0 && c.coin() {
				tools.report.Accounts[a].Windows = append(tools.report.Accounts[a].Windows, relawSbWindow{
					Name: fmt.Sprintf("tools/mcp-%d", a), Scope: "tools", Used: relawFloat(float64(c.pickInt(0, 100))),
					SampledAt: c.pick(now.Format(time.RFC3339Nano), "garbage"), State: c.pick("fresh", "stale"), Estimated: c.coin(),
				})
			}
		}
		if got := relawSbParse(t, tools, now); got != base {
			c.fatalf("iteration %d: a tool quota window changed the decision: %+v -> %+v", i, base, got)
		}

		shuffled := relawSbClone(sc)
		c.rng.Shuffle(len(shuffled.report.Accounts), func(x, y int) {
			shuffled.report.Accounts[x], shuffled.report.Accounts[y] = shuffled.report.Accounts[y], shuffled.report.Accounts[x]
		})
		for a := range shuffled.report.Accounts {
			ws := shuffled.report.Accounts[a].Windows
			c.rng.Shuffle(len(ws), func(x, y int) { ws[x], ws[y] = ws[y], ws[x] })
		}
		if got := relawSbParse(t, shuffled, now); got != base {
			c.fatalf("iteration %d: reordering accounts or windows changed the decision: %+v -> %+v", i, base, got)
		}

		if sc.textService {
			video := relawSbClone(sc)
			changed := false
			for a := range video.report.Accounts {
				for w := range video.report.Accounts[a].Windows {
					window := &video.report.Accounts[a].Windows[w]
					if window.Scope == "generation" && window.Model == "video" && indexSlash(window.Name) == len("video") && window.Name[:5] == "video" {
						window.Used = relawFloat(float64(c.pickInt(0, 100)))
						window.Remaining = nil
						window.State = c.pick("fresh", "stale")
						window.Estimated = c.coin()
						window.SampledAt = c.pick(now.Format(time.RFC3339Nano), "garbage")
						changed = true
					}
				}
			}
			if got := relawSbParse(t, video, now); changed && got != base {
				c.fatalf("iteration %d: a video quota window changed a text-service decision: %+v -> %+v", i, base, got)
			}
		}

		members := relawSbEnabledMatched(sc)
		if len(members) == 0 {
			continue
		}
		if sc.textService && (base.state == CapacityAlive || base.state == CapacityExpiring) {
			dropped := relawSbClone(sc)
			account := &dropped.report.Accounts[members[c.rng.IntN(len(members))]]
			drop := c.pick("general/interval", "general/weekly")
			kept := account.Windows[:0]
			removed := false
			for _, window := range account.Windows {
				if window.Name == drop && window.Scope == "generation" && window.Model != "" {
					removed = true
					continue
				}
				kept = append(kept, window)
			}
			account.Windows = kept
			if got := relawSbParse(t, dropped, now); removed && (got.state == CapacityAlive || got.state == CapacityExpiring) {
				c.fatalf("iteration %d: a text-service lane without its %s window was admitted: %+v -> %+v", i, drop, base, got)
			}
		}
		estimated := relawSbClone(sc)
		target := &estimated.report.Accounts[members[c.rng.IntN(len(members))]]
		var applicable []int
		for w, window := range target.Windows {
			if window.Scope == "tools" || (estimated.textService && window.Scope == "generation" && window.Model == "video") {
				continue
			}
			applicable = append(applicable, w)
		}
		switch {
		case len(applicable) == 0 || c.coin():
			if c.coin() {
				target.Estimated = true
			} else {
				target.UsageKind = "estimated"
			}
		default:
			window := &target.Windows[applicable[c.rng.IntN(len(applicable))]]
			if c.coin() {
				window.Estimated = true
			} else {
				window.UsageKind = "estimated"
			}
		}
		if got := relawSbParse(t, estimated, now); got.state == CapacityAlive || got.state == CapacityExpiring {
			c.fatalf("iteration %d: an estimated usage reading admitted the lane: base %+v -> %+v", i, base, got)
		}
	}
	if admitted == 0 {
		c.fatalf("the generator never produced an admitted lane; the law tested nothing")
	}
}
