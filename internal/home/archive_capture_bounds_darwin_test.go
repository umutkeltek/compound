//go:build darwin

package home

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestCapturedBulkFallbackRetainsOriginalDirectoryFence(t *testing.T) {
	parent := t.TempDir()
	if err := os.Mkdir(filepath.Join(parent, "selected"), 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(parent)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	previous := captureReadBulk
	defer func() { captureReadBulk = previous }()
	captureReadBulk = func(*os.File, []byte) (int, error) {
		if err := root.Rename("selected", "original"); err != nil {
			t.Fatal(err)
		}
		if err := root.Mkdir("selected", 0700); err != nil {
			t.Fatal(err)
		}
		if err := root.WriteFile("selected/substitute", []byte("not selected"), 0600); err != nil {
			t.Fatal(err)
		}
		return 0, syscall.ENOTSUP
	}
	err = walkCaptureRootBulk(root, "selected", func(string, fs.FileInfo) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "identity changed") {
		t.Fatalf("replaced fallback directory accepted: %v", err)
	}
}

func TestCapturedCacheRejectsResizedFilesBeforeHash(t *testing.T) {
	for _, name := range []string{"cache-index", "warm-journal"} {
		t.Run(name, func(t *testing.T) {
			root, err := os.OpenRoot(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			cache, err := newArchiveCaptureCache(root)
			if err != nil {
				t.Fatal(err)
			}
			defer cache.index.Close()
			if err := root.WriteFile("journal", nil, 0600); err != nil {
				t.Fatal(err)
			}
			if name == "cache-index" {
				if err := cache.index.Truncate(1); err != nil {
					t.Fatal(err)
				}
			} else {
				f, err := root.OpenFile("journal", os.O_RDWR, 0)
				if err != nil {
					t.Fatal(err)
				}
				err = f.Truncate(archiveCaptureJournalBytes + 1)
				f.Close()
				if err != nil {
					t.Fatal(err)
				}
			}
			if err := cache.seal(root, "unused"); err == nil {
				t.Fatal("resized cache accepted")
			}
			if cache.indexHash != "" {
				t.Fatal("invalid sizes were discovered only after hashing")
			}
			if _, err := root.Stat("journal"); err != nil {
				t.Fatalf("invalid input renamed before refusal: %v", err)
			}
		})
	}
}

func TestCapturedShardRejectsReplacementBeforeFirstClone(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	shards, err := newArchiveCaptureShards(root)
	if err != nil {
		t.Fatal(err)
	}
	defer shards.close()
	previous := captureOpenShard
	defer func() { captureOpenShard = previous }()
	captureOpenShard = func(stage *os.Root, name string) (*os.Root, error) {
		if err := stage.Rename(name, name+"-original"); err != nil {
			return nil, err
		}
		if err := stage.Mkdir(name, 0700); err != nil {
			return nil, err
		}
		if err := stage.WriteFile(name+"/sentinel", []byte("outside selected shard"), 0600); err != nil {
			return nil, err
		}
		return stage.OpenRoot(name)
	}
	if err := shards.ensure(1); err == nil {
		t.Fatal("substituted shard accepted for first clone")
	}
	if _, err := root.Stat(captureShardName(0) + "/" + captureBodyLeaf(1)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("body appeared before identity check: %v", err)
	}
	data, err := root.ReadFile(captureShardName(0) + "/sentinel")
	if err != nil || string(data) != "outside selected shard" {
		t.Fatalf("substitution was modified: %q %v", data, err)
	}
}

// The captured backup writes one journal record per included entry and one
// cache slot per regular file. Both must hold a home at the streamed entry cap,
// or raising that cap only moves the refusal into the capture.
func TestCapturedJournalAndCacheHoldTheStreamEntryCap(t *testing.T) {
	if archiveCaptureJournalBytes != 4<<30 || captureCacheSlots != 1<<23 || archiveCaptureReconcileBudget != 300*time.Second {
		t.Fatalf("capture limits changed: journal=%d slots=%d budget=%s", archiveCaptureJournalBytes, captureCacheSlots, archiveCaptureReconcileBudget)
	}
	// Linear probing stays short only while the table is at most half full.
	if captureCacheSlots < 2*archiveStreamMaxEntries {
		t.Fatalf("capture cache has %d slots for %d entries", captureCacheSlots, archiveStreamMaxEntries)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "body"), []byte("synthetic"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(filepath.Join(dir, "body"))
	if err != nil {
		t.Fatal(err)
	}
	header, err := archiveFileInfoHeader(info, "")
	if err != nil {
		t.Fatal(err)
	}
	header.Name = "contracts/effective/2026-11-20/synthetic-session-0000000000000000/contract.json"
	record, err := marshalArchiveCaptureRecord(archiveCaptureRecord{SourceKey: strings.Repeat("a", 64), Header: *header, Body: 4_000_000, Stamp: captureStamp(info)})
	if err != nil {
		t.Fatal(err)
	}
	if need := int64(archiveStreamMaxEntries) * int64(len(record)); need > archiveCaptureJournalBytes {
		t.Fatalf("entry cap needs %d journal bytes (%d per record), journal cap is %d", need, len(record), archiveCaptureJournalBytes)
	}
}

// A warm journal past the earlier 1 GiB limit is accepted; one past the
// current limit is still refused before hashing.
func TestCapturedWarmJournalAdmitsPastOldCapAndRefusesPastNewCap(t *testing.T) {
	for _, tc := range []struct {
		size int64
		ok   bool
	}{
		{1<<30 + 1, true},
		{archiveCaptureJournalBytes, true},
		{archiveCaptureJournalBytes + 1, false},
	} {
		path := filepath.Join(t.TempDir(), "warm-journal")
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		err = f.Truncate(tc.size)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := validateCaptureCacheFile("warm-journal", info); (err == nil) != tc.ok {
			t.Fatalf("warm journal of %d bytes: ok=%v err=%v", tc.size, tc.ok, err)
		}
	}
}
