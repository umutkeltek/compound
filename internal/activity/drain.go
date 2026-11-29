package activity

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"compound/internal/act"
	"compound/internal/envelope"
	homepkg "compound/internal/home"
	"compound/internal/policy"
)

// ByteCapBytes is the hard recursive size cap for observed/activity/. At or above it, drain REFUSES
// the whole run (no partial write); `activity sweep` is the remedy, drain never silently truncates.
const ByteCapBytes = 256 * 1024 * 1024 // 256 MiB

// CursorSchemaVersion versions the idempotency cursor.
const CursorSchemaVersion = "compound.activity_cursor.v0.1"

// FileCursor records how far a spool file has been consumed. Offset is the byte position after the
// last COMPLETE line ingested; LastSeq is the highest event seq seen from that file.
type FileCursor struct {
	Offset       int64  `json:"offset"`
	LastSeq      int64  `json:"last_seq"`
	PrefixSHA256 string `json:"prefix_sha256,omitempty"`
}

// Cursor makes re-drain idempotent: same spool input -> same spans, no duplicate segment lines.
type Cursor struct {
	SchemaVersion string                `json:"schema_version"`
	Files         map[string]FileCursor `json:"files"`
}

// DrainReport is the honest outcome of a drain. Refused=true with a Reason means ZERO rows were
// written (fail-closed); the CLI maps it to a non-zero exit. RefusedLines counts strict-decode
// rejections (unknown field/kind/forbidden meta) — an outage or bad line never reads as clean input.
type DrainReport struct {
	Refused           bool     `json:"refused"`
	Reason            string   `json:"reason,omitempty"`
	EventsIngested    int      `json:"events_ingested"`
	SegmentLinesAdded int      `json:"segment_lines_added"`
	RefusedLines      int      `json:"refused_lines"`
	DaysWritten       []string `json:"days_written"`
	BytesUnderRoot    int64    `json:"bytes_under_root"`
}

// Drain is the membrane: the sole reader of the collector's NDJSON spool. It is fail-closed on both
// gates (decision 9): (a) the config key must be enabled, AND (b) a live allowing PolicyDecision for
// DrainCapability must exist. Missing/expired grant, disabled key, or a non-allow outcome writes ZERO
// rows and returns Refused with an honest reason (F2, F3). It refuses at the byte cap with no partial
// write (F7). Ingestion is cursor-bounded, so a re-drain over the same spool is idempotent (F12).
func Drain(home, spoolDir string, cfg policy.Config, workID string, now time.Time) (DrainReport, error) {
	if activityHomeAbsent(home) {
		return disabledDrainReport(), nil
	}
	var report DrainReport
	err := homepkg.WithHomeMutationGuard(home, func(*homepkg.HomeMutationGuard) error {
		var err error
		report, err = drainActivity(home, spoolDir, cfg, workID, now)
		return err
	})
	return report, err
}

func activityHomeAbsent(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	_, err := os.Lstat(path)
	return os.IsNotExist(err)
}

func disabledDrainReport() DrainReport {
	return DrainReport{Refused: true, Reason: "activity sensor disabled (config key enabled!=true)"}
}

func drainActivity(home, spoolDir string, cfg policy.Config, workID string, now time.Time) (DrainReport, error) {
	// Gate 1: config enabled.
	enabled, err := Enabled(home)
	if err != nil {
		return DrainReport{}, err
	}
	if !enabled {
		return disabledDrainReport(), nil
	}
	// Gate 2: live allowing PolicyDecision for the drain capability (fail-closed on missing/expired).
	ai := buildDrainIntent(workID, home, now)
	pd := policy.Evaluate(ai, cfg, now)
	if gateErr := act.Gate(ai, pd); gateErr != nil {
		return DrainReport{Refused: true, Reason: "drain not granted: " + gateErr.Error()}, nil
	}

	if pending, err := loadDrainJournal(home); err != nil {
		return DrainReport{}, err
	} else if pending != nil {
		return applyDrainJournal(home, *pending, now)
	}

	// Byte cap: refuse the WHOLE run before any write (no partial write).
	size, err := dirSize(ActivityRoot(home))
	if err != nil {
		return DrainReport{}, err
	}
	if size >= ByteCapBytes {
		return DrainReport{Refused: true, Reason: "byte_cap_exceeded", BytesUnderRoot: size}, nil
	}

	cursor, err := loadCursor(home)
	if err != nil {
		return DrainReport{}, err
	}

	spoolFiles, err := listSpool(spoolDir)
	if err != nil {
		return DrainReport{}, err
	}

	report := DrainReport{DaysWritten: []string{}}
	byDay := map[string][]Event{}
	next := Cursor{SchemaVersion: CursorSchemaVersion, Files: maps.Clone(cursor.Files)}
	for _, path := range spoolFiles {
		key, err := spoolCursorKey(path)
		if err != nil {
			return report, err
		}
		fc, found := cursor.Files[key]
		legacyKey := filepath.Base(path)
		legacy, legacyFound := cursor.Files[legacyKey]
		if !found && legacyFound {
			fc = legacy
			delete(next.Files, legacyKey)
		}
		nextCursor, complete, err := readSpoolGeneration(path, fc)
		if err != nil {
			return report, err
		}
		if len(complete) == 0 && nextCursor.Offset == 0 && !found && !legacyFound {
			continue
		}
		dec := DecodeStrict(complete, 1)
		report.RefusedLines += len(dec.Refused)
		for _, event := range dec.Accepted {
			day := utcDay(event.TS)
			byDay[day] = append(byDay[day], event)
			nextCursor.LastSeq = max(nextCursor.LastSeq, event.Seq)
		}
		next.Files[key] = nextCursor
	}
	if maps.Equal(cursor.Files, next.Files) {
		report.BytesUnderRoot = size
		return report, nil
	}

	journal, err := prepareDrainJournal(home, cursor, next, byDay, report.RefusedLines, now)
	if err != nil {
		return report, err
	}
	projected, err := drainProjectedSize(home, journal, size, now)
	if err != nil {
		return report, err
	}
	if projected >= ByteCapBytes {
		return DrainReport{Refused: true, Reason: "byte_cap_exceeded", BytesUnderRoot: size}, nil
	}
	if err := saveDrainJournal(home, journal); err != nil {
		return report, err
	}
	return applyDrainJournal(home, journal, now)
}

func buildDrainIntent(workID, home string, now time.Time) envelope.ActionIntent {
	return envelope.ActionIntent{
		Header: envelope.Header{
			SchemaVersion: envelope.SVActionIntent,
			ID:            actID("act_", workID, DrainCapability, ActivityRoot(home)),
			CreatedAt:     now.UTC().Format(time.RFC3339),
			Producer:      envelope.Producer{Kind: "cli", Name: "compound"},
			IDs:           envelope.IDs{WorkID: workID},
			Authority:     envelope.Authority{SourceClass: "runtime", Status: "current"},
			Privacy:       "private",
			Risk:          "tier1",
			EvidenceRefs:  []string{},
			Uncertainty:   envelope.Uncertainty{Level: "known"},
		},
		Actor:         "activity",
		Capability:    DrainCapability,
		Action:        "drain_activity_spool",
		Target:        envelope.ActionTarget{Kind: "evidence_dir", ID: "observed/activity", Path: ActivityRoot(home)},
		MutationClass: "external_side_effect",
		Reversibility: "easy",
		BlastRadius:   "local",
		Preview:       "ingest validated activity events into observed/activity segments+spans",
		RollbackPlan:  "delete segment/span files written by this drain",
	}
}

// rewriteSpans re-reads a day's full segment file, re-segments it deterministically, and atomically
// rewrites <day>.json. Deterministic input -> byte-identical output (F12).
func rewriteSpans(home, day string, now time.Time) error {
	data, err := os.ReadFile(SegmentPath(home, day))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	body, err := renderActivitySpans(day, data, now)
	if err != nil {
		return err
	}
	return homepkg.WriteFileAtomic(SpanPath(home, day), body, 0o600)
}

func renderActivitySpans(day string, data []byte, now time.Time) ([]byte, error) {
	dec := DecodeStrict(data, 1)
	return json.MarshalIndent(&SpanFile{
		SchemaVersion: SpansSchemaVersion,
		Date:          day,
		GeneratedAt:   now.UTC().Format(time.RFC3339),
		Spans:         Segment(dec.Accepted),
	}, "", "  ")
}

// --- cursor + helpers ---

func loadCursor(home string) (Cursor, error) {
	data, err := os.ReadFile(CursorPath(home))
	if err != nil {
		if os.IsNotExist(err) {
			return Cursor{SchemaVersion: CursorSchemaVersion, Files: map[string]FileCursor{}}, nil
		}
		return Cursor{}, err
	}
	var c Cursor
	if err := json.Unmarshal(data, &c); err != nil {
		return Cursor{}, fmt.Errorf("activity cursor parse: %w", err)
	}
	if c.Files == nil {
		c.Files = map[string]FileCursor{}
	}
	c.SchemaVersion = CursorSchemaVersion
	return c, nil
}

func listSpool(spoolDir string) ([]string, error) {
	entries, err := os.ReadDir(spoolDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".ndjson") {
			continue
		}
		out = append(out, filepath.Join(spoolDir, e.Name()))
	}
	sort.Strings(out)
	return out, nil
}

// utcDay returns the YYYY-MM-DD UTC day of an RFC3339 timestamp (falls back to the raw prefix).
func utcDay(ts string) string {
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		if len(ts) >= 10 {
			return ts[:10]
		}
		return ts
	}
	return t.UTC().Format("2006-01-02")
}

// dirSize sums the recursive byte size under root (0 if absent).
func dirSize(root string) (int64, error) {
	var total int64
	err := filepath.Walk(root, func(_ string, info os.FileInfo, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if !info.IsDir() {
			total += info.Size()
		}
		return nil
	})
	if os.IsNotExist(err) {
		return 0, nil
	}
	return total, err
}
