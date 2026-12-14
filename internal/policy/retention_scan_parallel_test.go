package policy

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"
)

func serialDirBytes(dir string, budget int) (int64, bool) {
	var total int64
	var seen int
	truncated := false
	_ = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		seen++
		if seen > budget {
			truncated = true
			return filepath.SkipAll
		}
		if entry.IsDir() || !entry.Type().IsRegular() {
			return nil
		}
		if info, statErr := entry.Info(); statErr == nil {
			total += info.Size()
		}
		return nil
	})
	return total, truncated
}

func writeSizedTree(t testing.TB, root string, dirs, filesPerDir int) {
	t.Helper()
	for d := range dirs {
		dir := filepath.Join(root, fmt.Sprintf("d%03d", d))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
		for f := range filesPerDir {
			size := 1 + (d*filesPerDir+f)%251
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%04d", f)), make([]byte, size), 0o644); err != nil {
				t.Fatalf("write file: %v", err)
			}
		}
	}
}

func TestDirBytesCountsTheSameEntriesAsASerialWalkPastTheBudget(t *testing.T) {
	root := t.TempDir()
	writeSizedTree(t, root, 12, 50)
	for _, budget := range []int{1, 2, 50, 51, 52, 333, 599, 612, 613} {
		want, wantTruncated := serialDirBytes(root, budget)
		got, truncated := dirBytesWithin(root, budget)
		if got != want || truncated != wantTruncated {
			t.Fatalf("budget %d: dirBytesWithin = (%d, %v), serial walk = (%d, %v)", budget, got, truncated, want, wantTruncated)
		}
		if truncated != (budget < 613) {
			t.Fatalf("budget %d: truncated = %v for a tree of 613 entries", budget, truncated)
		}
	}
	if got, truncated := dirBytes(root); truncated || got != mustSerial(t, root) {
		t.Fatalf("dirBytes = (%d, %v) under the real budget", got, truncated)
	}
}

func mustSerial(t *testing.T, root string) int64 {
	t.Helper()
	total, truncated := serialDirBytes(root, walkEntryBudget)
	if truncated {
		t.Fatal("fixture exceeds the real walk budget")
	}
	return total
}

func TestDirBytesUnderBudgetIsExactAndCountsOnlyRegularFiles(t *testing.T) {
	root := t.TempDir()
	writeSizedTree(t, root, 5, 40)
	outside := t.TempDir()
	writeDirOfSize(t, outside, 1<<20)
	if err := os.Symlink(filepath.Join(outside, "blob.bin"), filepath.Join(root, "d000", "link")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := syscall.Mkfifo(filepath.Join(root, "d001", "pipe"), 0o644); err != nil {
		t.Skipf("fifos unavailable: %v", err)
	}
	var want int64
	for i := range 5 * 40 {
		want += int64(1 + i%251)
	}
	got, truncated := dirBytes(root)
	if got != want || truncated {
		t.Fatalf("dirBytes = (%d, %v), want (%d, false)", got, truncated, want)
	}
	if serial := mustSerial(t, root); serial != got {
		t.Fatalf("dirBytes = %d, serial walk = %d", got, serial)
	}
}

func TestDirBytesSkipsAnUnreadableSubtree(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every directory")
	}
	root := t.TempDir()
	writeSizedTree(t, root, 3, 10)
	locked := filepath.Join(root, "d001")
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	got, truncated := dirBytes(root)
	want, wantTruncated := serialDirBytes(root, walkEntryBudget)
	if got != want || truncated != wantTruncated {
		t.Fatalf("dirBytes = (%d, %v), serial walk = (%d, %v)", got, truncated, want, wantTruncated)
	}
	if got == 0 {
		t.Fatal("the readable subtrees must still be counted")
	}
}

func TestDirBytesOfAMissingDirectoryIsZero(t *testing.T) {
	got, truncated := dirBytes(filepath.Join(t.TempDir(), "missing"))
	if got != 0 || truncated {
		t.Fatalf("dirBytes = (%d, %v), want (0, false)", got, truncated)
	}
}

func TestMeasureCandidatesKeepsCandidateOrderAndSerialAnswers(t *testing.T) {
	root := newScanRepo(t, "mystery/\nnotes/\n")
	for i, name := range []string{"target", "node_modules", "dist", ".build", ".venv", "src", "mystery", "notes", "empty-ignored"} {
		writeDirOfSize(t, filepath.Join(root, name), 1024*(i+1))
	}
	if err := os.MkdirAll(filepath.Join(root, ".cache"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	dirs := candidateDirs(root)
	if len(dirs) < 10 {
		t.Fatalf("fixture produced %d candidates", len(dirs))
	}
	got := measureCandidates(root, dirs)
	if len(got) != len(dirs) {
		t.Fatalf("got %d results for %d candidates", len(got), len(dirs))
	}
	sized := 0
	for i, dir := range dirs {
		want := measureCandidate(root, dir)
		want.instance.RecentlyActive = got[i].instance.RecentlyActive
		if !reflect.DeepEqual(got[i], want) {
			t.Fatalf("candidate %d (%s): got %+v, want %+v", i, dir, got[i], want)
		}
		if got[i].sized {
			sized++
			if got[i].instance.Path != dir {
				t.Fatalf("candidate %d reports path %s, want %s", i, got[i].instance.Path, dir)
			}
		}
	}
	if sized != 7 {
		t.Fatalf("want 7 sized candidates (5 build caches, 2 ignored), got %d", sized)
	}
	if empty := measureCandidates(root, nil); len(empty) != 0 {
		t.Fatalf("no candidates must give no results, got %+v", empty)
	}
}

func TestScanRetentionIsStableAcrossRuns(t *testing.T) {
	root := newScanRepo(t, "mystery/\n")
	writeDirOfSize(t, filepath.Join(root, "target"), 4096)
	writeDirOfSize(t, filepath.Join(root, "dist"), 4096)
	writeDirOfSize(t, filepath.Join(root, "mystery"), 2048)
	writeDirOfSize(t, filepath.Join(root, ".claude", "worktrees", "a", "node_modules"), 4096)
	first := ScanRetention([]string{root})
	for range 5 {
		if again := ScanRetention([]string{root}); !reflect.DeepEqual(again, first) {
			t.Fatalf("scan changed between runs:\nfirst %+v\nagain %+v", first, again)
		}
	}
	if len(first.Declared) != 4 {
		t.Fatalf("want 4 declared instances, got %+v", first.Declared)
	}
}

func BenchmarkDirBytes(b *testing.B) {
	root := b.TempDir()
	writeSizedTree(b, root, 40, 250)
	b.ResetTimer()
	for b.Loop() {
		dirBytes(root)
	}
}

func BenchmarkScanRetention(b *testing.B) {
	root := newScanRepo(b, "")
	for _, name := range []string{"target", "node_modules", "dist"} {
		writeSizedTree(b, filepath.Join(root, name), 10, 200)
	}
	b.ResetTimer()
	for b.Loop() {
		ScanRetention([]string{root})
	}
}
