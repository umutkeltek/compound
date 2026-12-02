package tooltopology

// Door map: one cached, evidence-class snapshot of "what doors, tools and MCP
// servers does this machine offer a harness, and what changed lately".
//
// The snapshot is OBSERVED, never executed: it reads files that other owners
// already publish (a door-doctor JSON report, harness MCP configs, harness
// binaries on PATH, the launch owner's lane projection) and never starts a
// door, an MCP server or a harness. It carries names and short recipes, never
// credential values: MCP configs are read for server NAMES only.
//
// The snapshot lives at COMPOUND_HOME/observed/door-map/ and is served to a
// harness at session start as a size-capped block. A stale or missing snapshot
// is served as a visible notice, never as silence and never as confident
// door status.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode"

	homepkg "compound/internal/home"
)

const (
	// DoorMapSchema names the snapshot shape.
	DoorMapSchema = "compound.door_map.v0.1"
	// DefaultDoorMapTTL is how long door status stays trustworthy enough to
	// serve. Doors flip on login expiry and device unplugging, so a day is the
	// outer bound; beyond it the block stops asserting statuses.
	DefaultDoorMapTTL = 24 * time.Hour
	// MaxServedBytes is the hard cap on the block injected at session start.
	// It leaves room for every door recipe of a ~15-door machine uncut: a
	// recipe cut by "…" is a door the harness must rediscover by hand.
	MaxServedBytes = 3000

	doorMapDir        = "observed/door-map"
	doorMapCurrent    = "snapshot.json"
	doorMapPrevious   = "previous.json"
	maxDoorMapRead    = 1 << 20
	recentChangeTTL   = 72 * time.Hour
	maxRecentChanges  = 12
	maxFieldBytes     = 240
	StatusPass        = "pass"
	StatusFail        = "fail"
	StatusHuman       = "human"
	StatusListed      = "listed"
	StatusUnknown     = "unknown"
	servedRefreshHint = "compound doors refresh"
)

// Door is one standard way a harness acts on the machine, as last observed.
type Door struct {
	Name         string   `json:"door"`
	Status       string   `json:"status"`
	Detail       string   `json:"detail,omitempty"`
	Use          string   `json:"use,omitempty"`
	UseStatus    string   `json:"use_status,omitempty"`
	Version      string   `json:"version,omitempty"`
	LastCheckAt  string   `json:"last_check_at,omitempty"`
	CheckSource  string   `json:"check_source,omitempty"`
	LastProofAt  string   `json:"last_proof_at,omitempty"`
	ProofVersion string   `json:"proof_version,omitempty"`
	ProofSource  string   `json:"proof_source,omitempty"`
	Jobs         []string `json:"jobs,omitempty"`
	JobScope     string   `json:"job_scope,omitempty"`
}

// MCPSet is the MCP server NAMES one harness (or bridge) config declares.
type MCPSet struct {
	Harness string   `json:"harness"`
	Source  string   `json:"source"`
	Servers []string `json:"servers"`
}

// HarnessVersion is a harness binary version inferred WITHOUT running it.
type HarnessVersion struct {
	Harness string `json:"harness"`
	Binary  string `json:"binary"`
	Version string `json:"version"`
}

// ModelLane is one launcher's route (vendor/model) from the launch owner's projection.
type ModelLane struct {
	Launcher string `json:"launcher"`
	Route    string `json:"route"`
	Harness  string `json:"harness,omitempty"`
}

// Change is one observed difference, stamped with when it was first seen.
type Change struct {
	What string `json:"what"`
	At   string `json:"at"`
}

// DoorMap is the whole snapshot.
type DoorMap struct {
	fleet                string
	SchemaVersion        string           `json:"schema_version"`
	GeneratedAt          string           `json:"generated_at"`
	DoorsObservedAt      string           `json:"doors_observed_at,omitempty"`
	DoorsObservedStamped bool             `json:"doors_observed_stamped,omitempty"`
	Doors                []Door           `json:"doors"`
	MCP                  []MCPSet         `json:"mcp"`
	Harnesses            []HarnessVersion `json:"harnesses"`
	Models               []ModelLane      `json:"models"`
	// ChangedSinceLast is the pure diff against the immediately previous snapshot.
	ChangedSinceLast []string `json:"changed_since_last"`
	// RecentChanges rolls ChangedSinceLast forward for 72h so a refresh that
	// observes nothing new does not erase the fact that something changed.
	RecentChanges []Change `json:"recent_changes,omitempty"`
	// Gaps names what this snapshot could not observe.
	Gaps []string `json:"gaps,omitempty"`
}

// ParseDoorDoctor adapts a door-doctor JSON report (an array of
// {door,status,detail,use}) into Doors. Unknown statuses become "unknown"
// rather than being guessed. An empty or malformed report is an error: a
// snapshot must not claim "no doors" when the source simply failed.
func ParseDoorDoctor(data []byte) ([]Door, error) {
	doors, _, err := parseDoorDoctor(data)
	return doors, err
}

func parseDoorDoctor(data []byte) ([]Door, time.Time, error) {
	var rows []struct {
		Door
		ReportObservedAt json.RawMessage `json:"report_observed_at"`
	}
	observed := time.Time{}
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil, observed, fmt.Errorf("parse door report: %w", err)
	}
	if len(rows) == 0 {
		return nil, observed, fmt.Errorf("door report has no doors")
	}
	doors := make([]Door, 0, len(rows))
	for i, raw := range rows {
		if len(raw.ReportObservedAt) != 0 {
			var stamp string
			if i != 0 || json.Unmarshal(raw.ReportObservedAt, &stamp) != nil {
				return nil, observed, fmt.Errorf("invalid report_observed_at in door row %d", i+1)
			}
			var err error
			observed, err = time.Parse(time.RFC3339Nano, stamp)
			if err != nil || observed.IsZero() {
				return nil, observed, fmt.Errorf("invalid report_observed_at in door row %d", i+1)
			}
		}
		row := raw.Door
		row.Name = cleanField(row.Name, 48)
		if row.Name == "" {
			return nil, observed, fmt.Errorf("door report row without a door name")
		}
		row.Status = normalizeStatus(row.Status)
		if row.UseStatus != "" {
			row.UseStatus = normalizeStatus(row.UseStatus)
		}
		row.Detail = cleanField(row.Detail, maxFieldBytes)
		row.Use = cleanField(row.Use, maxFieldBytes)
		row.Version = doorVersion(row.Version)
		check, checkErr := time.Parse(time.RFC3339Nano, strings.TrimSpace(row.LastCheckAt))
		row.CheckSource = cleanField(row.CheckSource, 160)
		if checkErr == nil && !check.IsZero() && row.CheckSource != "" && (row.Status == StatusPass || row.Status == StatusFail) {
			row.LastCheckAt = check.UTC().Format(time.RFC3339Nano)
		} else {
			row.LastCheckAt, row.CheckSource = "", ""
		}
		proof, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(row.LastProofAt))
		row.ProofVersion = doorVersion(row.ProofVersion)
		row.ProofSource = cleanField(row.ProofSource, 160)
		row.LastProofAt = ""
		if err == nil && !proof.IsZero() && row.ProofVersion != "" && row.ProofSource != "" {
			row.LastProofAt = proof.UTC().Format(time.RFC3339Nano)
		} else {
			row.ProofVersion, row.ProofSource = "", ""
		}
		jobs := make([]string, 0, len(row.Jobs))
		for _, job := range row.Jobs {
			if label := cleanField(strings.ToLower(job), 40); label != "" {
				jobs = append(jobs, label)
			}
		}
		row.Jobs = uniqueStrings(jobs)
		sort.Strings(row.Jobs)
		row.JobScope = cleanField(row.JobScope, 64)
		doors = append(doors, row)
	}
	return doors, observed, nil
}

func doorVersion(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > maxFieldBytes || cleanField(s, maxFieldBytes) != s || strings.HasSuffix(s, "…") {
		return ""
	}
	return s
}

func normalizeStatus(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "pass", "ok":
		return StatusPass
	case "fail":
		return StatusFail
	case "human":
		return StatusHuman
	case "listed":
		return StatusListed
	}
	return StatusUnknown
}

// cleanField removes control characters, collapses whitespace, and caps bytes
// on a rune boundary so a hostile or noisy report cannot reshape the block.
func cleanField(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	return truncBytes(s, max)
}

func truncBytes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if len(s) <= max {
		return s
	}
	const ell = "…"
	if max <= len(ell) {
		return ""
	}
	cut := max - len(ell)
	for cut > 0 && !isRuneStart(s[cut]) {
		cut--
	}
	return strings.TrimRight(s[:cut], " ") + ell
}

func isRuneStart(b byte) bool { return b&0xC0 != 0x80 }

// Diff lists human-readable differences between two snapshots. prev may be nil.
func Diff(prev *DoorMap, next DoorMap) []string {
	if prev == nil {
		return nil
	}
	var out []string
	pd := map[string]Door{}
	for _, d := range prev.Doors {
		pd[d.Name] = d
	}
	nd := map[string]Door{}
	for _, d := range next.Doors {
		nd[d.Name] = d
		if old, ok := pd[d.Name]; !ok {
			out = append(out, fmt.Sprintf("door %s appeared (%s)", d.Name, d.Status))
		} else {
			if old.Status != d.Status {
				out = append(out, fmt.Sprintf("door %s %s->%s", d.Name, old.Status, d.Status))
			}
			if old.Version != d.Version {
				out = append(out, fmt.Sprintf("door %s version %s->%s", d.Name, firstNonEmpty(old.Version, "unknown"), firstNonEmpty(d.Version, "unknown")))
			}
			if old.LastProofAt != "" && d.LastProofAt == "" {
				out = append(out, fmt.Sprintf("door %s proof no longer supplied", d.Name))
			}
			if strings.Join(old.Jobs, "\x00") != strings.Join(d.Jobs, "\x00") || old.JobScope != d.JobScope {
				out = append(out, fmt.Sprintf("door %s job options changed", d.Name))
			}
		}
	}
	for _, d := range prev.Doors {
		if _, ok := nd[d.Name]; !ok {
			out = append(out, fmt.Sprintf("door %s disappeared", d.Name))
		}
	}
	out = append(out, diffMCP(prev.MCP, next.MCP)...)
	pv := map[string]string{}
	for _, h := range prev.Harnesses {
		pv[h.Harness] = h.Version
	}
	for _, h := range next.Harnesses {
		if old, ok := pv[h.Harness]; ok && old != h.Version {
			out = append(out, fmt.Sprintf("%s version %s->%s", h.Harness, old, h.Version))
		}
	}
	pm := map[string]string{}
	for _, m := range prev.Models {
		pm[m.Launcher] = m.Route
	}
	nm := map[string]string{}
	for _, m := range next.Models {
		nm[m.Launcher] = m.Route
		if old, ok := pm[m.Launcher]; !ok {
			out = append(out, fmt.Sprintf("launcher %s appeared (%s)", m.Launcher, m.Route))
		} else if old != m.Route {
			out = append(out, fmt.Sprintf("launcher %s model %s->%s", m.Launcher, old, m.Route))
		}
	}
	for l := range pm {
		if _, ok := nm[l]; !ok {
			out = append(out, fmt.Sprintf("launcher %s disappeared", l))
		}
	}
	sort.Strings(out)
	return out
}

func diffMCP(prev, next []MCPSet) []string {
	index := func(sets []MCPSet) map[string]map[string]bool {
		m := map[string]map[string]bool{}
		for _, s := range sets {
			set := map[string]bool{}
			for _, n := range s.Servers {
				set[n] = true
			}
			m[s.Harness] = set
		}
		return m
	}
	p, n := index(prev), index(next)
	var out []string
	for h, set := range n {
		for name := range set {
			if !p[h][name] {
				out = append(out, fmt.Sprintf("mcp %s added to %s", name, h))
			}
		}
	}
	for h, set := range p {
		for name := range set {
			if !n[h][name] {
				out = append(out, fmt.Sprintf("mcp %s removed from %s", name, h))
			}
		}
	}
	return out
}

// MergeRecent carries recent changes forward and stamps new ones.
func MergeRecent(prev *DoorMap, changed []string, now time.Time) []Change {
	seen := map[string]bool{}
	var out []Change
	stamp := now.UTC().Format(time.RFC3339)
	for _, w := range changed {
		seen[w] = true
		out = append(out, Change{What: w, At: stamp})
	}
	if prev != nil {
		for _, c := range prev.RecentChanges {
			t, err := time.Parse(time.RFC3339, c.At)
			if err != nil || now.Sub(t) > recentChangeTTL || seen[c.What] {
				continue
			}
			seen[c.What] = true
			out = append(out, c)
		}
	}
	if len(out) > maxRecentChanges {
		out = out[:maxRecentChanges]
	}
	return out
}

// Dir returns the snapshot directory under a Compound home.
func doorMapPath(home, name string) string {
	return filepath.Join(home, filepath.FromSlash(doorMapDir), name)
}

// SnapshotPath is the drilldown path served in the block.
func SnapshotPath(home string) string { return doorMapPath(home, doorMapCurrent) }

// LoadDoorMap reads the current snapshot. os.ErrNotExist is returned (wrapped)
// when none was produced yet.
func LoadDoorMap(home string) (DoorMap, error) {
	return readDoorMap(doorMapPath(home, doorMapCurrent))
}

func readDoorMap(path string) (DoorMap, error) {
	f, err := os.Open(path)
	if err != nil {
		return DoorMap{}, err
	}
	defer f.Close()
	var m DoorMap
	dec := json.NewDecoder(&limitedReader{r: f, n: maxDoorMapRead})
	if err := dec.Decode(&m); err != nil {
		return DoorMap{}, fmt.Errorf("parse door map %s: %w", path, err)
	}
	if m.SchemaVersion != DoorMapSchema {
		return DoorMap{}, fmt.Errorf("door map %s: unsupported schema %q", path, m.SchemaVersion)
	}
	for i := range m.Doors {
		d := &m.Doors[i]
		d.Version = doorVersion(d.Version)
		if doorVersion(d.ProofVersion) == "" {
			d.LastProofAt, d.ProofVersion, d.ProofSource = "", "", ""
		}
	}
	return m, nil
}

type limitedReader struct {
	r interface{ Read([]byte) (int, error) }
	n int64
}

func (l *limitedReader) Read(p []byte) (int, error) {
	if l.n <= 0 {
		return 0, fmt.Errorf("door map exceeds %d bytes", maxDoorMapRead)
	}
	if int64(len(p)) > l.n {
		p = p[:l.n]
	}
	n, err := l.r.Read(p)
	l.n -= int64(n)
	return n, err
}

// WriteDoorMap rotates the current snapshot to previous.json and replaces it
// atomically (temp file + rename), so a concurrent session-start never reads a
// torn file.
func WriteDoorMap(home string, m DoorMap) error {
	return withDoorMapLock(home, func() error { return writeDoorMap(home, m) })
}

func withDoorMapLock(home string, fn func() error) error {
	dir := filepath.Dir(SnapshotPath(home))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	lock, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	return fn()
}

func writeDoorMap(home string, m DoorMap) error {
	data, err := json.MarshalIndent(m, "", " ")
	if err != nil {
		return err
	}
	path := SnapshotPath(home)
	prior, err := os.ReadFile(path)
	if err == nil {
		if err := homepkg.WriteFileAtomic(doorMapPath(home, doorMapPrevious), prior, 0o600); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return homepkg.WriteFileAtomic(path, append(data, '\n'), 0o600)
}

// Inputs are everything Refresh observes. All of it is data already published
// by another owner; nothing here is executed.
type Inputs struct {
	// DoorsJSON is a door-doctor report; nil carries the previous doors forward
	// with their ORIGINAL observation time (so staleness keeps counting).
	DoorsJSON       []byte
	DoorsObservedAt time.Time
	MCPSources      []MCPSource
	Binaries        []BinarySpec
	PathDirs        []string
	HomeDir         string
	Models          []ModelLane
	// ModelsObserved is false when no lane projection was available, so the
	// snapshot records a gap instead of an empty fleet.
	ModelsObserved bool
}

// Refresh observes Inputs, diffs against the stored snapshot, and writes the result.
func Refresh(home string, in Inputs, now time.Time) (DoorMap, error) {
	var result DoorMap
	err := withDoorMapLock(home, func() error {
		var err error
		result, err = refreshDoorMap(home, in, now)
		return err
	})
	return result, err
}

func doorCheckTime(d Door, observed time.Time) time.Time {
	check, err := time.Parse(time.RFC3339Nano, d.LastCheckAt)
	if err != nil || check.After(observed) || d.CheckSource == "" || (d.Status != StatusPass && d.Status != StatusFail) {
		return time.Time{}
	}
	return check
}

func doorProofTime(d Door, observed, check time.Time) time.Time {
	proof, err := time.Parse(time.RFC3339Nano, d.LastProofAt)
	if err != nil || proof.After(observed) || doorVersion(d.ProofVersion) == "" || d.ProofSource == "" || contradictsDoorFailure(d, d.ProofVersion, proof, check) {
		return time.Time{}
	}
	return proof
}

func contradictsDoorFailure(d Door, proofVersion string, proof, check time.Time) bool {
	return d.Status == StatusFail && (d.Version == "" || d.Version == proofVersion) && !check.IsZero() && !proof.Before(check)
}

func mergeDoorEvidence(source []Door, sourceObserved time.Time, current []Door, observed time.Time) bool {
	if sourceObserved.After(observed) {
		sourceObserved = observed
	}
	byName := make(map[string]Door, len(source))
	for _, door := range source {
		byName[door.Name] = door
	}
	changed := false
	for i := range current {
		door := &current[i]
		prior, exists := byName[door.Name]
		if !exists {
			continue
		}
		check := doorCheckTime(*door, observed)
		priorCheck := doorCheckTime(prior, sourceObserved)
		if !check.IsZero() && priorCheck.After(check) &&
			prior.Version == door.Version && prior.CheckSource == door.CheckSource && prior.JobScope == door.JobScope {
			door.Status, door.Detail, door.LastCheckAt = prior.Status, prior.Detail, prior.LastCheckAt
			check = priorCheck
			changed = true
		}
		proof := doorProofTime(*door, observed, check)
		if proof.IsZero() && door.LastProofAt != "" {
			door.LastProofAt, door.ProofVersion, door.ProofSource = "", "", ""
			changed = true
		}
		priorProof := doorProofTime(prior, sourceObserved, priorCheck)
		if priorProof.After(proof) && !contradictsDoorFailure(*door, prior.ProofVersion, priorProof, check) {
			door.LastProofAt, door.ProofVersion, door.ProofSource = prior.LastProofAt, prior.ProofVersion, prior.ProofSource
			changed = true
		}
	}
	return changed
}

func refreshDoorMap(home string, in Inputs, now time.Time) (DoorMap, error) {
	var prev *DoorMap
	snapshotTime := now
	if p, err := LoadDoorMap(home); err == nil {
		if generated, err := time.Parse(time.RFC3339Nano, p.GeneratedAt); err == nil && generated.After(now) {
			if in.DoorsJSON == nil {
				return p, nil
			}
			snapshotTime = generated
		}
		prev = &p
	} else if !errors.Is(err, os.ErrNotExist) {
		return DoorMap{}, err
	}
	m := DoorMap{
		SchemaVersion: DoorMapSchema,
		GeneratedAt:   snapshotTime.UTC().Format(time.RFC3339Nano),
	}
	staleRefresh := snapshotTime.After(now)
	if staleRefresh {
		m = *prev
	}
	switch {
	case in.DoorsJSON != nil:
		doors, observed, err := parseDoorDoctor(in.DoorsJSON)
		if err != nil {
			return DoorMap{}, err
		}
		stamped := !observed.IsZero()
		if stamped && observed.After(now) {
			return DoorMap{}, fmt.Errorf("door report observation is in the future")
		}
		if !stamped {
			observed = in.DoorsObservedAt
			if observed.IsZero() || observed.After(now) {
				observed = now
			}
		}
		for i := range doors {
			door := &doors[i]
			check := doorCheckTime(*door, observed)
			if check.IsZero() {
				door.LastCheckAt, door.CheckSource = "", ""
			}
			if doorProofTime(*door, observed, check).IsZero() {
				door.LastProofAt, door.ProofVersion, door.ProofSource = "", "", ""
			}
		}
		if prev != nil && len(prev.Doors) > 0 {
			if _, previous, valid := observedAge(*prev, snapshotTime); valid && !previous.After(snapshotTime) {
				keepPrevious := previous.After(observed) || (staleRefresh && previous.Equal(observed))
				if stamped != prev.DoorsObservedStamped {
					keepPrevious = prev.DoorsObservedStamped
				}
				if keepPrevious {
					m.Doors, m.DoorsObservedAt = slices.Clone(prev.Doors), prev.DoorsObservedAt
					m.DoorsObservedStamped = prev.DoorsObservedStamped
					if !mergeDoorEvidence(doors, observed, m.Doors, previous) && staleRefresh {
						return *prev, nil
					}
					break
				}
				mergeDoorEvidence(prev.Doors, previous, doors, observed)
			}
		}
		m.Doors = doors
		m.DoorsObservedAt = observed.UTC().Format(time.RFC3339Nano)
		m.DoorsObservedStamped = stamped
	case prev != nil && len(prev.Doors) > 0:
		m.Doors, m.DoorsObservedAt = prev.Doors, prev.DoorsObservedAt
		m.DoorsObservedStamped = prev.DoorsObservedStamped
	default:
		m.Gaps = append(m.Gaps, "doors: no door report supplied")
	}
	if !staleRefresh {
		var mcpGaps []string
		m.MCP, mcpGaps = ScanMCP(in.MCPSources)
		m.Gaps = append(m.Gaps, mcpGaps...)
		m.Harnesses = ResolveVersions(in.Binaries, in.PathDirs, in.HomeDir)
		if in.ModelsObserved {
			m.Models = append(m.Models, in.Models...)
			sort.Slice(m.Models, func(i, j int) bool { return m.Models[i].Launcher < m.Models[j].Launcher })
		} else if prev != nil && len(prev.Models) > 0 {
			m.Models = prev.Models
		} else {
			m.Gaps = append(m.Gaps, "models: no lane projection supplied")
		}
	}
	m.ChangedSinceLast = Diff(prev, m)
	if m.ChangedSinceLast == nil {
		m.ChangedSinceLast = []string{}
	}
	m.RecentChanges = MergeRecent(prev, m.ChangedSinceLast, snapshotTime)
	if err := writeDoorMap(home, m); err != nil {
		return DoorMap{}, err
	}
	return m, nil
}

// semverRe finds a version-looking path component or file name.
var semverRe = regexp.MustCompile(`\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.]+)?`)
