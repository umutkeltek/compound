package activity

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestActivityDrainTracksSameDaySpoolsIndependently(t *testing.T) {
	homePath := newTestHome(t)
	now := time.Now().UTC()
	cfg := enableSensor(t, homePath, now)
	first := writeSpool(t, []Event{evAt(1, now.Format(time.RFC3339), KindAppActivated, "example.first", "First")})
	second := writeSpool(t, []Event{evAt(1, now.Format(time.RFC3339), KindAppActivated, "example.other", "Other")})
	for i, pass := range []struct {
		spool    string
		appended int
	}{{first, 1}, {second, 1}, {first, 0}, {second, 0}} {
		report, err := Drain(homePath, pass.spool, cfg, "work_distinct_spool", now)
		if err != nil || report.SegmentLinesAdded != pass.appended {
			t.Fatalf("drain %d confused same-day spool roots: %+v, %v", i, report, err)
		}
	}
}

func TestActivityDrainReadsSamePathReplacementFromStart(t *testing.T) {
	for _, shorten := range []bool{false, true} {
		t.Run(map[bool]string{false: "same_size", true: "truncated"}[shorten], func(t *testing.T) {
			homePath := newTestHome(t)
			now := time.Now().UTC()
			cfg := enableSensor(t, homePath, now)
			eventAt := now.Format(time.RFC3339)
			first := evAt(1, eventAt, KindAppActivated, "example.old", "First")
			replacement := evAt(2, eventAt, KindAppActivated, "example.new", "Other")
			if shorten {
				replacement.AppName = "New"
			}
			spool := writeSpool(t, []Event{first})
			report, err := Drain(homePath, spool, cfg, "work_spool_replaced", now)
			if err != nil || report.SegmentLinesAdded != 1 {
				t.Fatalf("first drain failed: %+v, %v", report, err)
			}
			raw, err := json.Marshal(replacement)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(spool, now.Format("2006-01-02")+".ndjson")
			if err := os.WriteFile(path, append(raw, '\n'), 0o600); err != nil {
				t.Fatal(err)
			}
			report, err = Drain(homePath, spool, cfg, "work_spool_replaced", now)
			if err != nil || report.SegmentLinesAdded != 1 {
				t.Fatalf("new generation was skipped: %+v, %v", report, err)
			}
			body, err := os.ReadFile(SegmentPath(homePath, now.Format("2006-01-02")))
			if err != nil || strings.Count(string(body), "\n") != 2 || !strings.Contains(string(body), "example.new") {
				t.Fatalf("replacement was not published exactly once: %q, %v", body, err)
			}
		})
	}
}

func TestActivityDrainAdoptsLegacyCursorWithoutRepublishing(t *testing.T) {
	homePath := newTestHome(t)
	now := time.Now().UTC()
	cfg := enableSensor(t, homePath, now)
	event := evAt(1, now.Format(time.RFC3339), KindAppActivated, "example.app", "Example")
	spool := writeSpool(t, []Event{event})
	day := now.Format("2006-01-02")
	name := day + ".ndjson"
	path := filepath.Join(spool, name)
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(SegmentsRoot(homePath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(SegmentPath(homePath, day), body, 0o600); err != nil {
		t.Fatal(err)
	}
	legacy, err := json.Marshal(Cursor{SchemaVersion: "compound.activity_cursor.v0.1", Files: map[string]FileCursor{
		name: {Offset: int64(len(body)), LastSeq: 1},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(CursorPath(homePath), legacy, 0o600); err != nil {
		t.Fatal(err)
	}
	report, err := Drain(homePath, spool, cfg, "work_legacy_spool", now)
	if err != nil || report.SegmentLinesAdded != 0 {
		t.Fatalf("legacy cursor replayed old bytes: %+v, %v", report, err)
	}
	cursor, err := loadCursor(homePath)
	if err != nil {
		t.Fatal(err)
	}
	key, err := spoolCursorKey(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cursor.Files) != 1 || cursor.Files[key].PrefixSHA256 == "" || cursor.Files[key].Offset != int64(len(body)) {
		t.Fatalf("legacy cursor was not bound to source generation: %+v", cursor)
	}
}

func TestActivityDrainRejectsBatchThatWouldGoOverByteCap(t *testing.T) {
	homePath := newTestHome(t)
	now := time.Now().UTC()
	cfg := enableSensor(t, homePath, now)
	if err := os.MkdirAll(ActivityRoot(homePath), 0o700); err != nil {
		t.Fatal(err)
	}
	padding := filepath.Join(ActivityRoot(homePath), "existing")
	file, err := os.Create(padding)
	if err != nil {
		t.Fatal(err)
	}
	current, err := dirSize(ActivityRoot(homePath))
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(ByteCapBytes - current - 1); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	spool := writeSpool(t, []Event{evAt(1, now.Format(time.RFC3339), KindAppActivated, "example.app", "Example")})
	report, err := Drain(homePath, spool, cfg, "work_spool_cap", now)
	if err != nil || !report.Refused || report.Reason != "byte_cap_exceeded" || report.BytesUnderRoot >= ByteCapBytes {
		t.Fatalf("batch was not refused before crossing the cap: %+v, %v", report, err)
	}
	for _, path := range []string{SegmentPath(homePath, now.Format("2006-01-02")), CursorPath(homePath), drainJournalPath(homePath)} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("refused batch left %s: %v", path, err)
		}
	}
}
