package home

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestLaw_PackAge_OnlyMovedArchiveMembersCountInodeAge(t *testing.T) {
	rng, trials := hmlawTrials(t, 10)
	path := hmlawTemp(t)
	t.Setenv("COMPOUND_HOME", path)
	for _, id := range []string{"artifacts", "memory-candidate-archive"} {
		class, ok := PackClassByID(id)
		if !ok {
			t.Fatalf("missing pack class %q", id)
		}
		dir := filepath.Join(path, filepath.FromSlash(class.Root))
		hmlawOK(t, os.MkdirAll(dir, 0o700))
		for i := range trials {
			name := fmt.Sprintf("%064x", i)
			if id == "memory-candidate-archive" {
				name = fmt.Sprintf("candidate-%d.json", i)
			}
			leaf := filepath.Join(dir, name)
			hmlawOK(t, os.WriteFile(leaf, []byte("fixture"), 0o600))
			mtime := time.Unix(int64(1000+rng.IntN(60)), 0)
			hmlawOK(t, os.Chtimes(leaf, mtime, mtime))
			info, err := os.Stat(leaf)
			hmlawOK(t, err)
			inodeTime := packStatChangeTime(info.Sys().(*syscall.Stat_t))
			if !inodeTime.After(mtime.Add(time.Second)) {
				hmlawFail(t, i, "fixture inode age %v does not follow content age %v", inodeTime, mtime)
			}
			effective := mtime
			if id == "memory-candidate-archive" {
				effective = inodeTime
			}
			for _, cutoff := range []time.Time{
				mtime.Add(-time.Nanosecond), mtime, mtime.Add(time.Nanosecond),
				inodeTime.Add(-time.Nanosecond), inodeTime, inodeTime.Add(time.Nanosecond),
			} {
				candidates, loose, recent, other, err := scanPackCandidates(path, class, cutoff)
				hmlawOK(t, err)
				want := 0
				if effective.Before(cutoff) {
					want = 1
				}
				exact := packCandidate{
					rel: class.Root + "/" + name, abs: leaf, size: info.Size(), mode: info.Mode().Perm(),
					mtime: info.ModTime(), dev: uint64(info.Sys().(*syscall.Stat_t).Dev), ino: uint64(info.Sys().(*syscall.Stat_t).Ino),
				}
				if loose != 1 || recent != 1-want || other != 0 || len(candidates) != want ||
					(want == 1 && candidates[0] != exact) {
					hmlawFail(t, i, "class=%s cutoff offset from effective age=%v: loose=%d recent=%d other=%d candidates=%v, want %d candidate(s)", id, cutoff.Sub(effective), loose, recent, other, candidates, want)
				}
			}
			hmlawOK(t, os.Remove(leaf))
		}
	}
}
