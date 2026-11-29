package eventsource

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"compound/internal/envelope"
	"compound/internal/eventstore"
)

func TestEventImportBindsRowsToPinnedSourceRevision(t *testing.T) {
	homePath := t.TempDir()
	source := filepath.Join(t.TempDir(), "events.ndjson")
	staged := filepath.Join(filepath.Dir(source), "replacement.ndjson")
	body := eventSnapshotRow("first") + eventSnapshotRow("second")
	if err := os.WriteFile(source, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(staged, []byte(eventSnapshotRow("replacement")), 0o600); err != nil {
		t.Fatal(err)
	}
	original := persistImportedTrace
	t.Cleanup(func() { persistImportedTrace = original })
	var writes int
	persistImportedTrace = func(store *eventstore.Store, trace envelope.TraceEnvelope) (bool, error) {
		writes++
		if writes == 1 {
			if err := os.Rename(staged, source); err != nil {
				t.Fatal(err)
			}
		}
		return original(store, trace)
	}
	report, err := ImportOSEvents(homePath, source, ImportOptions{}, time.Now())
	if err != nil || report.Imported != 2 || report.SourceAuthority.SourceRevision != fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(body))) {
		t.Fatalf("rows and revision diverged: %+v, %v", report, err)
	}
	for _, id := range report.TraceIDs {
		trace, err := ShowTrace(homePath, id)
		if err != nil || trace.Source.SourceID == "replacement" {
			t.Fatalf("replacement contaminated captured rows: %+v, %v", trace, err)
		}
	}
}

func TestEventImportNamespacesPartialCoverageAndReplaysExactly(t *testing.T) {
	homePath := t.TempDir()
	source := filepath.Join(t.TempDir(), "events.ndjson")
	body := eventSnapshotRow("first") + eventSnapshotRow("second")
	if err := os.WriteFile(source, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	partial, err := ImportOSEvents(homePath, source, ImportOptions{Limit: 1}, now)
	if err != nil || partial.Imported != 1 || !partial.SourceAuthority.Partial || partial.SourceAuthority.Retires != "" {
		t.Fatalf("prefix import overclaimed coverage: %+v, %v", partial, err)
	}
	full, err := ImportOSEvents(homePath, source, ImportOptions{}, now.Add(time.Second))
	if err != nil || full.Imported != 1 || full.Skipped != 1 || full.SourceAuthority.Partial || full.SourceAuthorityID == partial.SourceAuthorityID ||
		full.SourceAuthority.SourceRevision != partial.SourceAuthority.SourceRevision || full.SourceAuthority.CoverageCount != 2 {
		t.Fatalf("complete import did not bind its distinct coverage: %+v, %v", full, err)
	}
	replayed, err := ImportOSEvents(homePath, source, ImportOptions{}, now.Add(time.Minute))
	if err != nil || replayed.Imported != 0 || replayed.Skipped != 2 || replayed.SourceAuthorityID != full.SourceAuthorityID {
		t.Fatalf("exact replay changed outcome authority: %+v, %v", replayed, err)
	}
	records, err := LoadSourceAuthority(homePath)
	if err != nil || len(records) != 2 {
		t.Fatalf("expected one record per distinct coverage: %+v, %v", records, err)
	}
}

func eventSnapshotRow(id string) string {
	return strings.ReplaceAll(`{"schema_version":1,"id":"ID","ts":"2026-11-01T01:00:00Z","kind":"fixture.tick","event_class":"lifecycle","metadata_quality":"complete","mutation_class":"read_only","summary":"tick ID"}`, "ID", id) + "\n"
}

func TestEventImportPublishesEmptyFirstSourceOnce(t *testing.T) {
	root := t.TempDir()
	homePath := filepath.Join(root, "new-home")
	source := filepath.Join(root, "events.ndjson")
	if err := os.WriteFile(source, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	errs := make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			report, err := ImportOSEvents(homePath, source, ImportOptions{}, time.Now())
			if err == nil && (report.SourceAuthorityID == "" || report.SourceAuthority.CoverageCount != 0 || report.SourceAuthority.Partial) {
				err = fmt.Errorf("unexpected empty source coverage: %+v", report)
			}
			errs <- err
		}()
	}
	close(start)
	for range 2 {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	records, err := LoadSourceAuthority(homePath)
	if err != nil || len(records) != 1 || records[0].SourceRevision != fmt.Sprintf("sha256:%x", sha256.Sum256(nil)) {
		t.Fatalf("expected one authority record for the empty source: %+v, %v", records, err)
	}
}

func TestEventImportRetriesLegacyStreamPublication(t *testing.T) {
	homePath := t.TempDir()
	source := filepath.Join(t.TempDir(), "events.ndjson")
	if err := os.WriteFile(source, []byte(eventSnapshotRow("first")), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(homePath, "events", "traces.ndjson")
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportOSEvents(homePath, source, ImportOptions{}, time.Now()); err == nil {
		t.Fatal("failed compatibility publication reported success")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	done := make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			_, err := ImportOSEvents(homePath, source, ImportOptions{}, time.Now())
			done <- err
		}()
	}
	close(start)
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	lines := readLines(t, path)
	if len(lines) != 1 {
		t.Fatalf("replayed legacy trace stream has %d rows", len(lines))
	}
	var published envelope.TraceEnvelope
	if err := json.Unmarshal([]byte(lines[0]), &published); err != nil {
		t.Fatal(err)
	}
	stored, err := ShowTrace(homePath, published.ID)
	if err != nil || !reflect.DeepEqual(stored.Trace, published) {
		t.Fatalf("compatibility row differs from the stored trace: %v", err)
	}
}

func TestEventImportRejectsContradictoryTraceReplay(t *testing.T) {
	homePath := t.TempDir()
	source := filepath.Join(t.TempDir(), "events.ndjson")
	body := eventSnapshotRow("same")
	if err := os.WriteFile(source, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := ImportOSEvents(homePath, source, ImportOptions{}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(body, "tick same", "changed", 1)
	if err := os.WriteFile(source, []byte(changed), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportOSEvents(homePath, source, ImportOptions{}, time.Now()); err == nil {
		t.Error("different event was accepted as an exact replay")
	}
	records, err := LoadSourceAuthority(homePath)
	if err != nil || len(records) != 1 || records[0].ID != before.SourceAuthorityID {
		t.Fatalf("conflict changed source authority: %+v, %v", records, err)
	}
}
