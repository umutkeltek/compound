package home

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestStreamedBackupVanishedEntry(t *testing.T) {
	const lock = "sim-01234567-89AB-CDEF-0123-456789ABCDEF.lock"
	for _, tc := range []struct {
		path            string
		directory, skip bool
	}{
		{"locks/" + lock, false, true},
		{"locks/" + lock, true, true},
		{"ledger/record.json", false, false},
		{"ledger/" + lock, false, false},
		{"locks/sim-project.lock", false, false},
	} {
		t.Run(tc.path, func(t *testing.T) {
			home := initializedArchiveHealthTestHome(t)
			victim := filepath.Join(home, tc.path)
			if tc.directory {
				if err := os.MkdirAll(victim, 0700); err != nil {
					t.Fatal(err)
				}
			} else {
				writeHomeFile(t, home, tc.path, "fixture")
			}
			removed := false
			read := archiveReadBatch
			defer func() { archiveReadBatch = read }()
			archiveReadBatch = func(dir *os.File, n int) ([]os.DirEntry, error) {
				batch, err := read(dir, n)
				for _, entry := range batch {
					if !removed && entry.Name() == filepath.Base(victim) {
						if err := os.Remove(victim); err != nil {
							t.Fatal(err)
						}
						removed = true
					}
				}
				return batch, err
			}
			target := filepath.Join(t.TempDir(), "home.tar.gz")
			format := ArchiveFormatStreamedV2
			if runtime.GOOS == "darwin" {
				format = ArchiveFormatStreamedV3EventSnapshot
			}
			_, err := BackupWithFormat(home, target, format, archiveTestNow)
			if !removed {
				t.Fatalf("fixture never listed, backup error = %v", err)
			}
			if !tc.skip {
				if !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("missing data should fail backup, got %v", err)
				}
				if _, err := os.Stat(target); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("failed backup published an archive: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if report, err := VerifyArchive(target); err != nil || !report.OK {
				t.Fatalf("verify = %+v, %v", report, err)
			}
		})
	}
}

func TestStreamedBackupSkipsOnlySimulatorLockTree(t *testing.T) {
	home := initializedArchiveHealthTestHome(t)
	const lock = "locks/sim-01234567-89ab-cdef-0123-456789abcdef.lock"
	const keep = "locks/sim-project.lock"
	writeHomeFile(t, home, lock+"/owner", "temporary")
	writeHomeFile(t, home, keep, "retain")
	formats := []string{ArchiveFormatStreamedV2}
	if runtime.GOOS == "darwin" {
		formats = append(formats, ArchiveFormatStreamedV4BlobsApart)
	}
	for _, format := range formats {
		t.Run(format, func(t *testing.T) {
			archive := filepath.Join(t.TempDir(), "backup.tar.gz")
			if _, err := BackupWithFormat(home, archive, format, archiveTestNow); err != nil {
				t.Fatal(err)
			}
			restored := filepath.Join(t.TempDir(), "restored")
			if _, err := RestoreArchive(archive, restored, archiveTestNow); err != nil {
				t.Fatal(err)
			}
			assertMissing(t, filepath.Join(restored, lock))
			if got := mustReadHomeFile(t, restored, keep); got != "retain" {
				t.Fatalf("restored sibling = %q", got)
			}
		})
	}
}
