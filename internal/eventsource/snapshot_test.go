package eventsource

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/envelope"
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
	persistImportedTrace = func(home string, trace envelope.TraceEnvelope) (bool, error) {
		writes++
		if writes == 1 {
			if err := os.Rename(staged, source); err != nil {
				t.Fatal(err)
			}
		}
		return original(home, trace)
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
