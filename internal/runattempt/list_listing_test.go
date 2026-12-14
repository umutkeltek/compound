package runattempt

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestReadAttemptRecordsVisitsEachIndexOnceWithinReaderBound(t *testing.T) {
	for _, tc := range []struct{ readers, count int }{{attemptListReaders, 0}, {attemptListReaders, 3}, {attemptListReaders, 500}, {attemptProbeReaders, 500}} {
		visits := make([]int32, tc.count)
		var active, peak atomic.Int32
		readAttemptRecords(tc.readers, tc.count, func(i int) {
			now := active.Add(1)
			for {
				seen := peak.Load()
				if now <= seen || peak.CompareAndSwap(seen, now) {
					break
				}
			}
			atomic.AddInt32(&visits[i], 1)
			runtime.Gosched()
			active.Add(-1)
		})
		for i, n := range visits {
			if n != 1 {
				t.Fatalf("readers=%d count=%d: index %d visited %d times", tc.readers, tc.count, i, n)
			}
		}
		if got := int(peak.Load()); got > tc.readers {
			t.Fatalf("readers=%d count=%d: %d reads ran at once", tc.readers, tc.count, got)
		}
	}
}

func launchListingFixture(t testing.TB, extra int) (*Store, []string) {
	t.Helper()
	store := Open(t.TempDir())
	now := time.Date(2026, 8, 14, 8, 0, 0, 0, time.UTC)
	shapes := []string{"none", "committed", "prepared", "start_error", "torn", "orphan", "record", "upper"}
	for range extra {
		shapes = append(shapes, "none", "committed")
	}
	var ids []string
	for i, shape := range shapes {
		attempt, err := store.Mint("work_launch_listing", "actor:test", "harness:test", now.Add(time.Duration(i)*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, attempt.ID)
		evidence := func(kind string) launchEvidence {
			return launchEvidence{SchemaVersion: launchEvidenceSchemaVersion, AttemptID: attempt.ID, Kind: kind, At: now.Add(time.Hour)}
		}
		write := func(kind string) {
			if err := writeLaunchEvidence(store.home, evidence(kind)); err != nil {
				t.Fatal(err)
			}
		}
		switch shape {
		case "committed", "torn":
			write(launchEvidencePrepared)
			write(launchEvidenceCommitted)
			if shape == "torn" {
				if err := os.WriteFile(launchEvidencePath(store.home, attempt.ID, launchEvidenceCommitted), []byte(`{"schema_version":`), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		case "prepared":
			write(launchEvidencePrepared)
		case "start_error":
			write(launchEvidencePrepared)
			write(launchEvidenceStartError)
		case "orphan", "upper":
			body, err := json.Marshal(evidence(launchEvidenceCommitted))
			if err != nil {
				t.Fatal(err)
			}
			name := launchEvidencePath(store.home, attempt.ID, launchEvidenceCommitted)
			if shape == "upper" {
				name = filepath.Join(filepath.Dir(name), strings.ToUpper(filepath.Base(name)))
			}
			if err := os.WriteFile(name, body, 0o600); err != nil {
				t.Fatal(err)
			}
		case "record":
			if err := os.WriteFile(store.path(attempt.ID), []byte("{broken"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	return store, ids
}

func withLaunchListingMinimum(t testing.TB, minimum int) {
	original := launchListingMinimum
	launchListingMinimum = minimum
	t.Cleanup(func() { launchListingMinimum = original })
}

func listingSnapshot(t *testing.T, store *Store, minimum int) string {
	t.Helper()
	original := launchListingMinimum
	launchListingMinimum = minimum
	defer func() { launchListingMinimum = original }()
	got, err := store.List()
	body, marshalErr := json.Marshal(got)
	if marshalErr != nil {
		t.Fatal(marshalErr)
	}
	return string(body) + "\n" + fmt.Sprint(err)
}

func TestListedLaunchMatchesPerAttemptReads(t *testing.T) {
	store, ids := launchListingFixture(t, 0)
	listed := listingSnapshot(t, store, 0)
	if single := listingSnapshot(t, store, len(ids)+1); listed != single {
		t.Fatalf("listed launch reads changed List:\n%s\nwant:\n%s", listed, single)
	}
	var want []RunAttempt
	var issues []string
	for _, id := range ids {
		ra, err := store.Get(id)
		if err != nil {
			issues = append(issues, id+": "+err.Error())
			continue
		}
		want = append(want, ra)
	}
	withLaunchListingMinimum(t, 0)
	got, err := store.List()
	var unreadable *UnreadableRunAttemptsError
	if !errors.As(err, &unreadable) || !reflect.DeepEqual(got, want) {
		t.Fatalf("List = %+v, %v; want %+v", got, err, want)
	}
	var gotIssues []string
	for _, issue := range unreadable.Issues {
		gotIssues = append(gotIssues, issue.ID+": "+issue.Cause.Error())
	}
	sort.Strings(issues)
	if !reflect.DeepEqual(gotIssues, issues) {
		t.Fatalf("issues = %q; want %q", gotIssues, issues)
	}
	if len(issues) < 3 {
		t.Fatalf("fixture produced %d issues; want torn, orphan and record failures", len(issues))
	}
}

func TestLaunchListingDeclinesNonASCIINames(t *testing.T) {
	store, _ := listedLaunch(t)
	dir := pinLaunchDirectory(store.home)
	if dir == nil {
		t.Fatal("launch directory not pinned")
	}
	defer dir.root.Close()
	if present := dir.names(); len(present) != 2 {
		t.Fatalf("names = %v; want prepared and committed", present)
	}
	if err := os.WriteFile(filepath.Join(launchEvidenceDirectory(store.home), "ratt_K.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if present := dir.names(); present != nil {
		t.Fatalf("names = %v; want nil for a non-ASCII entry", present)
	}
}

func TestListedReadProbesPreparedBehindListedDisposition(t *testing.T) {
	store, id := listedLaunch(t)
	dir := pinLaunchDirectory(store.home)
	if dir == nil {
		t.Fatal("launch directory not pinned")
	}
	defer dir.root.Close()
	committed := strings.ToLower(filepath.Base(launchEvidencePath(store.home, id, launchEvidenceCommitted)))
	read := dir.listedRead(map[string]bool{committed: true})
	if evidence, err := read(store.home, id, launchEvidencePrepared); err != nil || evidence.Kind != launchEvidencePrepared {
		t.Fatalf("prepared = %+v, %v; want a real read", evidence, err)
	}
	read = dir.listedRead(map[string]bool{})
	if _, err := read(store.home, id, launchEvidencePrepared); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unlisted prepared = %v; want not exist", err)
	}
}

func TestListedLaunchRejectsChangedDirectory(t *testing.T) {
	store, _ := listedLaunch(t)
	withLaunchListingMinimum(t, 0)
	path := launchEvidenceDirectory(store.home)
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := store.List(); err == nil {
		t.Fatal("listed launch reads accepted a changed directory")
	}
}

func TestListedLaunchRereadsAfterDirectorySwap(t *testing.T) {
	swap := func(t *testing.T, path string) {
		if err := os.Rename(path, path+".moved"); err != nil {
			t.Error(err)
		}
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Error(err)
		}
	}
	loosen := func(t *testing.T, path string) {
		if err := os.Chmod(path, 0o755); err != nil {
			t.Error(err)
		}
	}
	for _, seam := range []struct {
		name   string
		hook   *func()
		change func(*testing.T, string)
	}{
		{"swap before reads", &launchListingAfterNames, swap},
		{"swap after reads", &launchListingAfterRead, swap},
		{"mode change after reads", &launchListingAfterRead, loosen},
	} {
		t.Run(seam.name, func(t *testing.T) {
			store, ids := launchListingFixture(t, 0)
			withLaunchListingMinimum(t, 0)
			reference := pinLaunchDirectory(store.home)
			if reference == nil {
				t.Fatal("launch directory not pinned")
			}
			defer reference.root.Close()
			path := launchEvidenceDirectory(store.home)
			swapped := false
			original := *seam.hook
			*seam.hook = func() {
				swapped = true
				seam.change(t, path)
			}
			t.Cleanup(func() { *seam.hook = original })
			_, err := store.List()
			if !swapped {
				t.Fatal("listing seam did not run")
			}
			var unreadable *UnreadableRunAttemptsError
			if !errors.As(err, &unreadable) {
				t.Fatalf("List error = %v; want unreadable attempts", err)
			}
			got := map[string]string{}
			for _, issue := range unreadable.Issues {
				got[issue.ID] = issue.Cause.Error()
			}
			for _, id := range ids {
				_, wantErr := store.get(id, reference.read)
				if wantErr == nil {
					t.Fatalf("%s: reference read accepted the swapped directory", id)
				}
				if got[id] != wantErr.Error() {
					t.Fatalf("%s: listed error %q; want %q", id, got[id], wantErr)
				}
			}
			if len(got) != len(ids) {
				t.Fatalf("issues = %d; want %d", len(got), len(ids))
			}
		})
	}
}

func BenchmarkListLaunchListing(b *testing.B) {
	store, _ := launchListingFixture(b, 300)
	for _, tc := range []struct {
		name    string
		minimum int
	}{{"per-attempt", 1 << 30}, {"listed", 0}} {
		b.Run(tc.name, func(b *testing.B) {
			withLaunchListingMinimum(b, tc.minimum)
			for b.Loop() {
				if _, err := store.List(); err == nil {
					b.Fatal("fixture issues disappeared")
				}
			}
		})
	}
}
