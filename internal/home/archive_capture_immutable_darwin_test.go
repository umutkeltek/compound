package home

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestCapturedBackupImmutableSource(t *testing.T) {
	for _, name := range []string{"restore", "source moved during capture"} {
		t.Run(name, func(t *testing.T) {
			captureTestHooks(t)
			root, target := captureTestHome(t)
			source := filepath.Join(root, "ledger", "a.json")
			if err := os.Chmod(source, 0444); err != nil {
				t.Fatal(err)
			}
			if err := unix.Chflags(source, unix.UF_IMMUTABLE); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := unix.Chflags(source, 0); err != nil {
					t.Error(err)
				}
			})
			original, err := os.Stat(source)
			if err != nil {
				t.Fatal(err)
			}
			drift := name != "restore"
			if drift {
				archiveCaptureBeforeClone = func(rel string) error {
					if rel != "ledger/a.json" {
						return nil
					}
					if err := os.Rename(filepath.Dir(source), filepath.Join(root, "moved")); err != nil {
						return err
					}
					source = filepath.Join(root, "moved", "a.json")
					return nil
				}
			}
			_, err = BackupWithFormat(root, target, ArchiveFormatStreamedV4BlobsApart, time.Now())
			if drift {
				if !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("expected source disappearance, got %v", err)
				}
				if _, err := os.Stat(target); !os.IsNotExist(err) {
					t.Fatalf("published after source disappeared: %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			requireCaptureClean(t, root)
			live, err := os.Stat(source)
			if err != nil || !captureStamp(original).matches(live) || live.Sys().(*syscall.Stat_t).Flags&unix.UF_IMMUTABLE == 0 {
				t.Fatalf("protected source changed: %v, %v", live, err)
			}
			if drift {
				return
			}
			restored := filepath.Join(t.TempDir(), "restored")
			if _, err := RestoreArchiveWithBlobStore(target, restored, t.TempDir(), time.Now()); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(restored, "ledger", "a.json")
			if data, err := os.ReadFile(path); err != nil || string(data) != "before" {
				t.Fatalf("restored body: %q, %v", data, err)
			}
			if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0444 {
				t.Fatalf("restored mode: %v, %v", info, err)
			}
		})
	}
}

func TestCaptureCloneRejectsAliases(t *testing.T) {
	root := t.TempDir()
	dir, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	path := filepath.Join(root, "source")
	if err := os.WriteFile(path, []byte("protected"), 0444); err != nil {
		t.Fatal(err)
	}
	source, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("source", filepath.Join(root, "symlink")); err != nil {
		t.Fatal(err)
	}
	if link, err := openCaptureClone(dir, "symlink"); err == nil {
		link.Close()
		t.Fatal("opened a symlink")
	}
	body, err := openCaptureClone(dir, "source")
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	if _, err := sealCaptureClone(body, source); err == nil {
		t.Fatal("accepted original file as clone")
	}
	if err := os.Link(path, filepath.Join(root, "hardlink")); err != nil {
		t.Fatal(err)
	}
	other, err := dir.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sealCaptureClone(body, other); err == nil {
		t.Fatal("accepted a multiply linked file")
	}
	if info, err := body.Stat(); err != nil || info.Mode().Perm() != source.Mode().Perm() {
		t.Fatalf("source mode changed: %v, %v", info, err)
	}
}
