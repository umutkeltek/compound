package activity

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"time"

	homepkg "compound/internal/home"
)

const drainJournalSchema = "compound.activity_drain_pending.v0.1"

type drainJournal struct {
	SchemaVersion string         `json:"schema_version"`
	At            string         `json:"at"`
	Before        Cursor         `json:"before"`
	After         Cursor         `json:"after"`
	Segments      []drainSegment `json:"segments"`
	RefusedLines  int            `json:"refused_lines"`
}

type drainSegment struct {
	Day        string   `json:"day"`
	BeforeSize int      `json:"before_size"`
	BeforeHash [32]byte `json:"before_hash"`
	Append     []byte   `json:"append"`
}

func drainJournalPath(home string) string {
	return filepath.Join(ActivityRoot(home), "pending-drain.json")
}

func loadDrainJournal(home string) (*drainJournal, error) {
	body, err := os.ReadFile(drainJournalPath(home))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var journal drainJournal
	if err := json.Unmarshal(body, &journal); err != nil {
		return nil, err
	}
	if journal.SchemaVersion != drainJournalSchema || journal.Before.SchemaVersion != CursorSchemaVersion ||
		journal.After.SchemaVersion != CursorSchemaVersion {
		return nil, fmt.Errorf("activity drain journal schema mismatch")
	}
	return &journal, nil
}

func prepareDrainJournal(home string, before, after Cursor, byDay map[string][]Event, refused int, now time.Time) (drainJournal, error) {
	journal := drainJournal{SchemaVersion: drainJournalSchema, At: now.UTC().Format(time.RFC3339), Before: before, After: after, RefusedLines: refused}
	for day, events := range byDay {
		current, err := readActivitySegment(home, day)
		if err != nil {
			return drainJournal{}, err
		}
		if len(current) != 0 && current[len(current)-1] != '\n' {
			return drainJournal{}, fmt.Errorf("activity segment %s has a partial final line", day)
		}
		segment := drainSegment{Day: day, BeforeSize: len(current), BeforeHash: sha256.Sum256(current)}
		var appendBytes bytes.Buffer
		encoder := json.NewEncoder(&appendBytes)
		for _, event := range events {
			if err := encoder.Encode(event); err != nil {
				return drainJournal{}, err
			}
		}
		segment.Append = appendBytes.Bytes()
		journal.Segments = append(journal.Segments, segment)
	}
	sort.Slice(journal.Segments, func(i, j int) bool { return journal.Segments[i].Day < journal.Segments[j].Day })
	return journal, nil
}

func saveDrainJournal(home string, journal drainJournal) error {
	body, err := json.Marshal(journal)
	if err != nil {
		return err
	}
	return homepkg.WriteFileAtomic(drainJournalPath(home), body, 0o600)
}

func applyDrainJournal(home string, journal drainJournal, now time.Time) (DrainReport, error) {
	report := DrainReport{DaysWritten: []string{}, RefusedLines: journal.RefusedLines}
	if journal.At != "" {
		at, err := time.Parse(time.RFC3339, journal.At)
		if err != nil {
			return report, fmt.Errorf("parse pending activity batch time: %w", err)
		}
		now = at
	}
	current, err := loadCursor(home)
	if err != nil {
		return report, err
	}
	sameBefore := maps.Equal(current.Files, journal.Before.Files)
	sameAfter := maps.Equal(current.Files, journal.After.Files)
	if !sameBefore && !sameAfter {
		return report, fmt.Errorf("activity drain cursor no longer matches pending batch")
	}
	for _, segment := range journal.Segments {
		_, err := time.Parse("2006-01-02", segment.Day)
		if err != nil || segment.BeforeSize < 0 || len(segment.Append) == 0 || segment.Append[len(segment.Append)-1] != '\n' {
			return report, fmt.Errorf("invalid pending activity segment %q", segment.Day)
		}
		decoded := DecodeStrict(segment.Append, 1)
		if len(decoded.Refused) != 0 || len(decoded.Accepted) == 0 {
			return report, fmt.Errorf("invalid pending activity events for %s", segment.Day)
		}
		for _, event := range decoded.Accepted {
			if utcDay(event.TS) != segment.Day {
				return report, fmt.Errorf("pending activity event is outside its day %s", segment.Day)
			}
		}
		body, err := readActivitySegment(home, segment.Day)
		if err != nil {
			return report, err
		}
		if len(body) < segment.BeforeSize || sha256.Sum256(body[:segment.BeforeSize]) != segment.BeforeHash ||
			!bytes.HasPrefix(segment.Append, body[segment.BeforeSize:]) {
			return report, fmt.Errorf("activity segment %s no longer matches pending batch", segment.Day)
		}
		if len(body)-segment.BeforeSize < len(segment.Append) {
			if sameAfter {
				return report, fmt.Errorf("activity cursor advanced before segment %s was complete", segment.Day)
			}
			replacement := append(body[:segment.BeforeSize], segment.Append...)
			if err := homepkg.WriteFileAtomic(SegmentPath(home, segment.Day), replacement, 0o600); err != nil {
				return report, err
			}
			report.SegmentLinesAdded += len(decoded.Accepted)
			report.EventsIngested += len(decoded.Accepted)
		} else if err := syncActivitySegment(SegmentPath(home, segment.Day)); err != nil {
			return report, err
		}
		if err := rewriteSpans(home, segment.Day, now); err != nil {
			return report, err
		}
		report.DaysWritten = append(report.DaysWritten, segment.Day)
	}
	if !sameAfter {
		body, err := json.MarshalIndent(journal.After, "", "  ")
		if err != nil {
			return report, err
		}
		if err := homepkg.WriteFileAtomic(CursorPath(home), body, 0o600); err != nil {
			return report, err
		}
	}
	path := drainJournalPath(home)
	if err := os.Remove(path); err != nil {
		return report, err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return report, err
	}
	defer dir.Close()
	if err := dir.Sync(); err != nil {
		return report, err
	}
	report.BytesUnderRoot, _ = dirSize(ActivityRoot(home))
	return report, nil
}

func drainProjectedSize(home string, journal drainJournal, currentSize int64, now time.Time) (int64, error) {
	size := currentSize
	for _, segment := range journal.Segments {
		current, err := readActivitySegment(home, segment.Day)
		if err != nil {
			return 0, err
		}
		size += int64(len(segment.Append))
		span, err := renderActivitySpans(segment.Day, append(current, segment.Append...), now)
		if err != nil {
			return 0, err
		}
		spanSize, err := activityFileSize(SpanPath(home, segment.Day))
		if err != nil {
			return 0, err
		}
		size += int64(len(span)) - spanSize
	}
	cursor, err := json.MarshalIndent(journal.After, "", "  ")
	if err != nil {
		return 0, err
	}
	cursorSize, err := activityFileSize(CursorPath(home))
	if err != nil {
		return 0, err
	}
	return size + int64(len(cursor)) - cursorSize, nil
}

func activityFileSize(path string) (int64, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if info.IsDir() {
		return 0, nil
	}
	return info.Size(), nil
}

func readActivitySegment(home, day string) ([]byte, error) {
	body, err := os.ReadFile(SegmentPath(home, day))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return body, err
}

func syncActivitySegment(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	syncErr := file.Sync()
	closeErr := file.Close()
	if syncErr != nil || closeErr != nil {
		return errors.Join(syncErr, closeErr)
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
