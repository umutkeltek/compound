package home

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestBrowserBackupIncludesAuditAndExcludesProfiles(t *testing.T) {
	h := initializedArchiveHealthTestHome(t)
	const audit = "browser/credential-audit.jsonl"
	const profile = "browser-profiles/example/Default/marker"
	writeHomeFile(t, h, audit, "{}")
	writeHomeFile(t, h, profile, "synthetic")
	inventory, err := InspectHabitat(h)
	if err != nil || !inventory.OK {
		t.Fatalf("browser inventory = %+v, %v", inventory, err)
	}
	formats := []string{"v1", ArchiveFormatStreamedV2, ArchiveFormatStreamedV3}
	if runtime.GOOS == "darwin" {
		formats = append(formats, ArchiveFormatStreamedV3EventSnapshot, ArchiveFormatStreamedV4BlobsApart)
	}
	for _, format := range formats {
		t.Run(format, func(t *testing.T) {
			archive := filepath.Join(t.TempDir(), "backup.tar.gz")
			report, err := BackupWithFormat(h, archive, format, archiveTestNow)
			if err != nil || !slices.Contains(report.Skipped, "browser-profiles") {
				t.Fatalf("backup skipped %v, err %v", report.Skipped, err)
			}
			for _, name := range archiveNames(t, archive) {
				root, _, _ := strings.Cut(name, "/")
				if root == "browser-profiles" {
					t.Fatalf("archived excluded member %q", name)
				}
			}
			target := filepath.Join(t.TempDir(), "restored")
			if _, err := RestoreArchive(archive, target, archiveTestNow); err != nil {
				t.Fatal(err)
			}
			if data, err := os.ReadFile(filepath.Join(target, audit)); err != nil || string(data) != "{}" {
				t.Fatalf("restored audit = %q, %v", data, err)
			}
			assertMissing(t, filepath.Join(target, "browser-profiles"))
		})
	}
}

func TestStreamedArchiveReadsPreBrowserExclusions(t *testing.T) {
	archive := filepath.Join(t.TempDir(), "backup.tar.gz")
	if _, err := BackupWithFormat(initializedArchiveHealthTestHome(t), archive, ArchiveFormatStreamedV2, archiveTestNow); err != nil {
		t.Fatal(err)
	}
	rows := readStreamedRawRows(t, archive)
	last := &rows[len(rows)-1]
	var index archiveStreamIndex
	if last.hdr.Name != archiveStreamIndexName {
		t.Fatalf("last member = %s", last.hdr.Name)
	}
	if err := json.Unmarshal(last.body, &index); err != nil {
		t.Fatal(err)
	}
	index.ExcludedRoots = []string{"env", "exports", "indexes", "lock", "projections", "secrets", "social-profiles", "tmp"}
	for _, valid := range []bool{true, false} {
		if !valid {
			index.ExcludedRoots = index.ExcludedRoots[1:]
		}
		var err error
		last.body, err = json.Marshal(index)
		if err != nil {
			t.Fatal(err)
		}
		_, err = VerifyArchive(writeRestoreRawTarGz(t, rows))
		if (err == nil) != valid {
			t.Fatalf("valid historical backup profile = %t, verify error = %v", valid, err)
		}
	}
}
