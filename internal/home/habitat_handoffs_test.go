package home

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHabitatCatalogOwnsHandoffsAsBackedUpEvidenceOlderHomesMayLack(t *testing.T) {
	entry, ok := HabitatForPath("observed/handoffs/0123456789abcdef.jsonl")
	if !ok || entry.ID != "observed.handoffs" || entry.Class != HabitatClassEvidence || !entry.Backup || entry.Compact || entry.Scaffold || !entry.PlacementAllowed {
		t.Fatalf("handoff store entry = %+v (found %v)", entry, ok)
	}
	h := filepath.Join(t.TempDir(), ".compound")
	if err := Init(h, "local", archiveTestNow); err != nil {
		t.Fatal(err)
	}
	dir, err := HabitatPath(h, "observed.handoffs")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("init must not create the handoff folder, so a home from an older binary looks the same: %v", err)
	}
	if report := Doctor(h); !report.OK {
		t.Fatalf("doctor on a home without the handoff folder: %+v", report)
	}
	const body = `{"schema_version":"compound.handoff.v1","created_at":"2026-03-04T08:30:00Z","checkout_root":"/synthetic/demo","decided":["ship on Friday"]}` + "\n"
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "0123456789abcdef.jsonl"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if report := Doctor(h); !report.OK {
		t.Fatalf("doctor on a home with a handoff: %+v", report)
	}
	archivePath := filepath.Join(t.TempDir(), "backup.tar.gz")
	if _, err := Backup(h, archivePath, archiveTestNow); err != nil {
		t.Fatal(err)
	}
	if v, err := VerifyArchive(archivePath); err != nil || !v.OK {
		t.Fatalf("verify = %+v, %v", v, err)
	}
	restored := filepath.Join(t.TempDir(), ".compound-restored")
	if _, err := RestoreArchive(archivePath, restored, archiveTestNow); err != nil {
		t.Fatal(err)
	}
	if got := mustReadHomeFile(t, restored, "observed/handoffs/0123456789abcdef.jsonl"); got != body {
		t.Fatalf("restored handoff = %q", got)
	}
}
