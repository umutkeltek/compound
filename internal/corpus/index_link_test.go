package corpus

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIndexFolderLinkToMissingDiskFailsClearlyAndWritesNothing(t *testing.T) {
	hp, _, lane := incrementalFixture(t, 3)
	runIncremental(t, hp, lane)
	laneDir := filepath.Dir(IndexDir(hp, lane))
	other := filepath.Join(t.TempDir(), "other-disk")
	if err := os.Mkdir(other, 0o700); err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(other, filepath.Base(laneDir))
	if err := os.Rename(laneDir, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, laneDir); err != nil {
		t.Fatal(err)
	}
	e := &fakeEmbedder{identity: lane.Embedder.Identity(), dim: lane.Embedder.Dims}
	if _, err := Query(context.Background(), hp, lane, e, "synthetic fact", 3); err != nil {
		t.Fatalf("query through a reachable link: %v", err)
	}
	away := other + ".unmounted"
	if err := os.Rename(other, away); err != nil {
		t.Fatal(err)
	}
	_, err := Query(context.Background(), hp, lane, e, "synthetic fact", 3)
	if !errors.Is(err, ErrIndexFolderUnreachable) || !strings.Contains(err.Error(), "is its disk mounted?") {
		t.Fatalf("query with the disk gone = %v, want a plain 'not reachable' error", err)
	}
	if _, err := Index(context.Background(), hp, lane, e, IndexOptions{Incremental: true}); !errors.Is(err, ErrIndexFolderUnreachable) {
		t.Fatalf("index with the disk gone = %v, want a plain 'not reachable' error", err)
	}
	if _, err := acquireShardRead(context.Background(), IndexDir(hp, lane)); !errors.Is(err, ErrIndexFolderUnreachable) {
		t.Fatalf("shard read with the disk gone = %v", err)
	}
	if _, err := os.Lstat(other); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a writer recreated the missing disk's folder: %v", err)
	}
	if info, err := os.Lstat(laneDir); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the lane folder link was replaced: %v %v", info, err)
	}
	if err := os.Rename(away, other); err != nil {
		t.Fatal(err)
	}
	if _, err := Query(context.Background(), hp, lane, e, "synthetic fact", 3); err != nil {
		t.Fatalf("query after the disk is back: %v", err)
	}
}
