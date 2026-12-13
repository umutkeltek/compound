package machine

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func containsFold(s, sub string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(sub))
}

type HogTrack struct {
	Name      string    `json:"name"`
	PID       int       `json:"pid"`
	StartUnix int64     `json:"start_unix"`
	Ticks     int       `json:"ticks"`
	Since     time.Time `json:"since"`
	SeenAt    time.Time `json:"seen_at"`
}

type Incident struct {
	ID         string    `json:"id"`
	StartedAt  time.Time `json:"started_at"`
	EndedAt    time.Time `json:"ended_at,omitempty"`
	PeakLoad   float64   `json:"peak_load"`
	PeakSwapGB float64   `json:"peak_swap_gb"`
	PeakWired  float64   `json:"peak_wired_gb"`
	MinDiskGB  float64   `json:"min_disk_gb"`
	MaxSims    int       `json:"max_simulators"`
	Reasons    []string  `json:"reasons"`
	Actions    []string  `json:"actions"`
	Kept       []string  `json:"kept_held,omitempty"`
	Refusals   int       `json:"refusals"`
}

type State struct {
	Level            string               `json:"level"`
	Raw              string               `json:"raw"`
	Since            time.Time            `json:"since"`
	Streak           int                  `json:"streak"`
	StreakAt         time.Time            `json:"streak_at"`
	LastOverloadedAt time.Time            `json:"last_overloaded_at,omitempty"`
	UpdatedAt        time.Time            `json:"updated_at"`
	Reasons          []string             `json:"reasons,omitempty"`
	Undriven         map[string]time.Time `json:"undriven,omitempty"`
	Hogs             map[string]HogTrack  `json:"hogs,omitempty"`
	Demoted          map[string]int64     `json:"demoted,omitempty"`
	LastAdmit        map[string]time.Time `json:"last_admit,omitempty"`
	LastRefusalLog   map[string]time.Time `json:"last_refusal_log,omitempty"`
	Restarted        map[string]time.Time `json:"restarted,omitempty"`
	WorkHeartbeatAt  time.Time            `json:"work_heartbeat_at,omitempty"`
	Incident         *Incident            `json:"incident,omitempty"`
	ClosedIncident   *Incident            `json:"closed_incident,omitempty"`
	ReportedIncident string               `json:"reported_incident,omitempty"`
}

const streakSpacing = 45 * time.Second

func Dir(home string) string { return filepath.Join(home, "machine") }

func statePath(home string) string { return filepath.Join(Dir(home), "state.json") }

func (st *State) init() {
	if st.Level == "" {
		st.Level = LevelOK
	}
	if st.Undriven == nil {
		st.Undriven = map[string]time.Time{}
	}
	if st.Hogs == nil {
		st.Hogs = map[string]HogTrack{}
	}
	if st.Demoted == nil {
		st.Demoted = map[string]int64{}
	}
	if st.LastAdmit == nil {
		st.LastAdmit = map[string]time.Time{}
	}
	if st.LastRefusalLog == nil {
		st.LastRefusalLog = map[string]time.Time{}
	}
	if st.Restarted == nil {
		st.Restarted = map[string]time.Time{}
	}
}

func LoadState(home string) (State, error) {
	var st State
	data, err := os.ReadFile(statePath(home))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return st, err
	}
	if len(data) > 0 {
		if err := json.Unmarshal(data, &st); err != nil {
			st = State{}
		}
	}
	st.init()
	return st, nil
}

func saveState(home string, st State) error {
	if err := os.MkdirAll(Dir(home), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := statePath(home) + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, statePath(home))
}

func withStateLock(home string, fn func() error) error {
	if err := os.MkdirAll(Dir(home), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(Dir(home), "state.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return fn()
}

func UpdateState(home string, fn func(*State) error) (State, error) {
	var out State
	err := withStateLock(home, func() error {
		st, err := LoadState(home)
		if err != nil {
			return err
		}
		if err := fn(&st); err != nil {
			return err
		}
		out = st
		return saveState(home, st)
	})
	return out, err
}

func (st *State) Observe(r Reading, s Sample, l Limits, now time.Time) {
	st.init()
	level := r.Raw
	if level == LevelOverloaded {
		st.LastOverloadedAt = now
	} else if !st.LastOverloadedAt.IsZero() && now.Sub(st.LastOverloadedAt) < time.Duration(l.CooldownMinutes)*time.Minute {
		level = LevelRecovering
	}
	if level == st.Level && !st.UpdatedAt.IsZero() {
		if now.Sub(st.StreakAt) >= streakSpacing {
			st.Streak++
			st.StreakAt = now
		}
	} else {
		st.Level, st.Since, st.Streak, st.StreakAt = level, now, 1, now
	}
	st.Raw, st.UpdatedAt, st.Reasons = r.Raw, now, r.Reasons()
	if level == LevelOverloaded && st.Incident == nil {
		st.Incident = &Incident{ID: "incident_" + now.UTC().Format("20060102T150405Z"), StartedAt: now, MinDiskGB: -1}
	}
	if st.Incident != nil {
		inc := st.Incident
		inc.PeakLoad = maxf(inc.PeakLoad, s.Load1)
		inc.PeakSwapGB = maxf(inc.PeakSwapGB, gb(float64(s.SwapUsedBytes)))
		inc.PeakWired = maxf(inc.PeakWired, gb(float64(s.WiredBytes)))
		if disk := gb(float64(s.DataFreeBytes)); s.DataFreeBytes >= 0 && (inc.MinDiskGB < 0 || disk < inc.MinDiskGB) {
			inc.MinDiskGB = disk
		}
		if len(s.Simulators) > inc.MaxSims {
			inc.MaxSims = len(s.Simulators)
		}
		if r.Raw == LevelOverloaded {
			inc.Reasons = mergeStrings(inc.Reasons, r.Reasons())
		}
		if level == LevelOK {
			inc.EndedAt = now
			st.ClosedIncident, st.Incident = inc, nil
		}
	}
	st.trackSimulators(s, now)
	st.trackHogs(s, l, now)
}

func (st *State) trackSimulators(s Sample, now time.Time) {
	seen := map[string]bool{}
	for _, sim := range s.Simulators {
		seen[sim.UDID] = true
		if sim.Held() || sim.Driven() {
			delete(st.Undriven, sim.UDID)
			continue
		}
		if _, ok := st.Undriven[sim.UDID]; !ok {
			st.Undriven[sim.UDID] = now
		}
	}
	for udid := range st.Undriven {
		if !seen[udid] {
			delete(st.Undriven, udid)
		}
	}
}

func (st *State) trackHogs(s Sample, l Limits, now time.Time) {
	seen := map[string]bool{}
	for _, p := range s.Processes {
		if p.CPU < l.HogCPUPercent || !hogCandidate(p, l) {
			continue
		}
		key := strconv.Itoa(p.PID)
		start := p.StartUnix(now)
		seen[key] = true
		h := st.Hogs[key]
		if h.Ticks == 0 || !sameStart(h.StartUnix, start) {
			h = HogTrack{Name: p.Name(), PID: p.PID, StartUnix: start, Since: now, Ticks: 1, SeenAt: now}
		} else if now.Sub(h.SeenAt) >= streakSpacing {
			h.Ticks++
			h.SeenAt = now
		}
		st.Hogs[key] = h
	}
	for key := range st.Hogs {
		if !seen[key] {
			delete(st.Hogs, key)
		}
	}
	live := map[string]int64{}
	for _, p := range s.Processes {
		live[strconv.Itoa(p.PID)] = p.StartUnix(now)
	}
	for key, start := range st.Demoted {
		if cur, ok := live[key]; !ok || !sameStart(cur, start) {
			delete(st.Demoted, key)
		}
	}
}

func (st State) demoted(p Process, now time.Time) bool {
	start, ok := st.Demoted[strconv.Itoa(p.PID)]
	return ok && sameStart(start, p.StartUnix(now))
}

func hogCandidate(p Process, l Limits) bool {
	if l.protected(p) {
		return false
	}
	for _, name := range l.HogNames {
		if name != "" && containsFold(p.Name(), name) {
			return true
		}
	}
	return false
}

func (st State) Summary() string {
	return fmt.Sprintf("%s for %d check(s)", st.Level, st.Streak)
}

func maxf(a, b float64) float64 {
	if b > a {
		return b
	}
	return a
}
