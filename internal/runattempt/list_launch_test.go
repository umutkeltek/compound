package runattempt

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func listedLaunch(t testing.TB) (*Store, string) {
	t.Helper()
	store := Open(t.TempDir())
	now := time.Date(2026, 8, 14, 8, 0, 0, 0, time.UTC)
	attempt, err := store.Mint("work_launch_list", "actor:test", "harness:test", now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetOrigin(attempt.ID, OriginHarnessExecution); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CommitLaunch(attempt.ID, now.Add(time.Minute), func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	return store, attempt.ID
}

func TestListReadsLaunchLikeGetEvenForTerminalAttempts(t *testing.T) {
	store, id := listedLaunch(t)
	want, err := store.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := store.ListNonTerminal(); err != nil || !reflect.DeepEqual(got, []RunAttempt{want}) {
		t.Fatalf("list = %+v, %v; want %+v", got, err, want)
	}
	if _, err := store.Complete(id, StatusSucceeded, want.CreatedAt.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	path := launchEvidencePath(store.home, id, launchEvidenceCommitted)
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, getErr := store.Get(id)
	got, err := store.ListNonTerminal()
	var issues *UnreadableRunAttemptsError
	if getErr == nil || len(got) != 0 || !errors.As(err, &issues) || len(issues.Issues) != 1 {
		t.Fatalf("list = %+v, %v; want one issue", got, err)
	}
	if issues.Issues[0].ID != id || issues.Issues[0].Cause.Error() != getErr.Error() {
		t.Fatalf("list = %+v, %v; want Get error %v", got, err, getErr)
	}
}

func TestPinnedLaunchRejectsChangedPaths(t *testing.T) {
	for _, change := range []string{"parent", "directory", "mode", "file", "hardlink"} {
		t.Run(change, func(t *testing.T) {
			store, id := listedLaunch(t)
			dir := pinLaunchDirectory(store.home)
			if dir == nil {
				t.Fatal("launch directory not pinned")
			}
			defer dir.root.Close()
			path := launchEvidenceDirectory(store.home)
			file := launchEvidencePath(store.home, id, launchEvidencePrepared)
			switch change {
			case "mode":
				if err := os.Chmod(path, 0o755); err != nil {
					t.Fatal(err)
				}
			case "hardlink":
				if err := os.Link(file, file+".link"); err != nil {
					t.Fatal(err)
				}
			default:
				if change == "parent" {
					path = filepath.Dir(path)
				}
				if change == "file" {
					path = file
				}
				if err := os.Rename(path, path+".old"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(path+".old", path); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := store.get(id, dir.read); err == nil {
				t.Fatal("accepted changed path")
			}
			if _, err := store.List(); err == nil {
				t.Fatal("fresh list accepted changed path")
			}
		})
	}
}

func BenchmarkLaunchLifecycleRead(b *testing.B) {
	store, id := listedLaunch(b)
	dir := pinLaunchDirectory(store.home)
	if dir == nil {
		b.Fatal("launch directory not pinned")
	}
	defer dir.root.Close()
	for _, tc := range []struct {
		name string
		read launchEvidenceReader
	}{{"single", readLaunchEvidence}, {"pinned", dir.read}} {
		b.Run(tc.name, func(b *testing.B) {
			for b.Loop() {
				if got, err := loadLaunchLifecycle(store.home, id, tc.read); err != nil || got == nil || got.CommittedAt == nil {
					b.Fatalf("launch = %+v, %v", got, err)
				}
			}
		})
	}
}
