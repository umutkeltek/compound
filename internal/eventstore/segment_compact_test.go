package eventstore

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"compound/internal/home"
)

// compactionNow puts every multiDayStore day (2026-09-01..05) past a 30-day
// cutoff except none: cutoff day = 2026-10-03.
var compactionNow = time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC)

const compactionAge = 30 * 24 * time.Hour

func snapshotTree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		out[rel] = fmt.Sprintf("%d:%d:%x", info.Size(), info.ModTime().UnixNano(), data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func segmentNames(t *testing.T, store *Store, family string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(store.engine.segRoot, family))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	return names
}

func TestCompactionDryRunChangesNothingAndReportsExactBytes(t *testing.T) {
	store, _, _ := multiDayStore(t)
	before := snapshotTree(t, store.engine.eventsDir)
	report, err := store.CompactSegments(SegmentCompactionOptions{OlderThan: compactionAge, Now: compactionNow, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	// Three families x five days; each family's newest day is its open segment.
	if report.Eligible != 12 || report.SkippedOpen != 3 || report.Compressed != 0 {
		t.Fatalf("dry-run report = %+v", report)
	}
	if report.BytesBefore <= 0 || report.BytesAfter <= 0 || report.BytesAfter >= report.BytesBefore {
		t.Fatalf("dry-run bytes before=%d after=%d", report.BytesBefore, report.BytesAfter)
	}
	if after := snapshotTree(t, store.engine.eventsDir); !reflect.DeepEqual(before, after) {
		t.Fatal("dry run changed bytes under events/")
	}

	applied, err := store.CompactSegments(SegmentCompactionOptions{OlderThan: compactionAge, Now: compactionNow})
	if err != nil {
		t.Fatal(err)
	}
	if applied.Compressed != 12 || applied.BytesBefore != report.BytesBefore || applied.BytesAfter != report.BytesAfter {
		t.Fatalf("apply %+v does not match dry run %+v", applied, report)
	}
}

func TestMixedCompressedHistoryReplaysIdenticallyToPlain(t *testing.T) {
	store, _, ids := multiDayStore(t)
	closeCompletionGate(t, store) // segment-authoritative: cursors are real
	plainView := viewStore(t, store, ids)
	cursorPage, err := store.ScanFrom(ScanOptions{})
	if err != nil {
		t.Fatal(err)
	}

	var rebuilt atomic.Int32
	store.engine.logf = func(format string, args ...any) {
		if strings.Contains(format, "rebuilt index") {
			rebuilt.Add(1)
		}
	}
	report, err := store.CompactSegments(SegmentCompactionOptions{OlderThan: compactionAge, Now: compactionNow})
	if err != nil {
		t.Fatal(err)
	}
	if report.Compressed != 12 {
		t.Fatalf("compressed %d segments, want 12: %+v", report.Compressed, report)
	}
	names := segmentNames(t, store, "receipt")
	want := []string{"2026-09-01.jsonl.gz", "2026-09-02.jsonl.gz", "2026-09-03.jsonl.gz", "2026-09-04.jsonl.gz", "2026-09-05.jsonl"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("receipt segments = %v, want %v", names, want)
	}

	mixedView := viewStore(t, store, ids)
	if !reflect.DeepEqual(plainView, mixedView) {
		t.Fatalf("mixed history replays differently:\nplain=%+v\nmixed=%+v", plainView, mixedView)
	}
	// Index provenance is logical (name, size, hash, preserved mtime): a
	// compacted segment keeps its index instead of forcing a rebuild.
	if n := rebuilt.Load(); n != 0 {
		t.Fatalf("compaction forced %d index rebuilds", n)
	}

	// A cursor taken before compaction resumes with nothing new: logical
	// cursor keys mean a compacted segment is not re-served.
	page, err := store.ScanFrom(ScanOptions{Cursor: cursorPage.Cursor})
	if err != nil {
		t.Fatal(err)
	}
	if !page.Resumed || len(page.Entries) != 0 {
		t.Fatalf("post-compaction resume: resumed=%v entries=%d, want resumed with 0", page.Resumed, len(page.Entries))
	}

	// Writes keep working on top of compressed history, and id conflicts are
	// still detected against compressed days.
	if _, err := store.PutJSON("rec_d1_1", eventRecord("rec_d1_1", "compound.test.v0.1", compactionNow, "different"), ""); !errors.Is(err, ErrIDConflict) {
		t.Fatalf("conflict against compressed day: err=%v, want ErrIDConflict", err)
	}
	if _, err := store.PutJSON("rec_after", eventRecord("rec_after", "compound.test.v0.1", compactionNow, "new"), ""); err != nil {
		t.Fatalf("put after compaction: %v", err)
	}
}

func TestCompactionRefusesOpenAndRecentSegments(t *testing.T) {
	store, clock, _ := multiDayStore(t)
	// A recent day in the receipt family; its newest segment is now recent.
	*clock = compactionNow.Add(-24 * time.Hour)
	putRecord(t, store, "rec_recent", "compound.test.v0.1", *clock, "recent")
	*clock = compactionNow

	if _, err := store.CompactSegments(SegmentCompactionOptions{OlderThan: 24 * time.Hour, Now: compactionNow}); err == nil {
		t.Fatal("older-than below the engine floor was accepted")
	}
	report, err := store.CompactSegments(SegmentCompactionOptions{OlderThan: compactionAge, Now: compactionNow})
	if err != nil {
		t.Fatal(err)
	}
	// receipt: 5 old days now sealed + 1 recent open; hook, tr: 4 sealed + open.
	if report.Compressed != 13 || report.SkippedRecent != 1 || report.SkippedOpen != 2 {
		t.Fatalf("report = %+v", report)
	}
	if got := segmentNames(t, store, "hook"); got[len(got)-1] != "2026-09-05.jsonl" {
		t.Fatalf("open hook segment was compressed: %v", got)
	}
	if got := segmentNames(t, store, "receipt"); got[len(got)-1] != ingestionDay(compactionNow.Add(-24*time.Hour))+".jsonl" {
		t.Fatalf("recent receipt segment was compressed: %v", got)
	}
}

func TestInterruptedCompactionIsRecovered(t *testing.T) {
	store, _, ids := multiDayStore(t)
	want := viewStore(t, store, ids)
	dir := filepath.Join(store.engine.segRoot, "receipt")

	// Crash after rename, before unlink: identical pair.
	finished := filepath.Join(dir, "2026-09-01.jsonl")
	keep, err := os.ReadFile(finished)
	if err != nil {
		t.Fatal(err)
	}
	compressInPlaceForTest(t, finished)
	if err := os.WriteFile(finished, keep, 0o644); err != nil {
		t.Fatal(err)
	}
	// A compressed copy that does not match its plain segment: roll back.
	rolled := filepath.Join(dir, "2026-09-02.jsonl")
	if err := os.WriteFile(rolled+".gz", []byte("not a gzip member"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Crash before rename: a stale temp file that must never count.
	stale := filepath.Join(dir, ".2026-09-03.jsonl.gz"+segmentCompactionTempMark+"123")
	if err := os.WriteFile(stale, []byte("partial"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Read("rec_d0_0"); !errors.Is(err, ErrCanonicalCorruption) {
		t.Fatalf("half state readable before recovery: %v", err)
	}

	var journal []SegmentCompactionStep
	report, err := store.CompactSegments(SegmentCompactionOptions{
		OlderThan: compactionAge, Now: compactionNow,
		Journal: func(step SegmentCompactionStep) error { journal = append(journal, step); return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if report.Recovered != 3 {
		t.Fatalf("recovered %d half states, want 3: %+v", report.Recovered, report.Steps)
	}
	actions := map[string]string{}
	for _, step := range report.Steps {
		if step.Action != SegmentCompactionActionCompress {
			actions[filepath.Base(step.Segment)] = step.Action
		}
	}
	wantActions := map[string]string{
		"2026-09-01.jsonl":   SegmentCompactionActionFinish,
		"2026-09-02.jsonl":   SegmentCompactionActionRollback,
		filepath.Base(stale): SegmentCompactionActionTemp,
	}
	if !reflect.DeepEqual(actions, wantActions) {
		t.Fatalf("recovery actions = %v, want %v", actions, wantActions)
	}
	// Every mutation was journaled intent-then-committed.
	phases := map[string][]string{}
	for _, step := range journal {
		key := step.Action + ":" + step.Segment
		phases[key] = append(phases[key], step.Phase)
	}
	for key, got := range phases {
		if !reflect.DeepEqual(got, []string{SegmentCompactionPhaseIntent, SegmentCompactionPhaseCommitted}) {
			t.Fatalf("journal for %s = %v", key, got)
		}
	}
	if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale temp survived recovery: %v", err)
	}
	if got := viewStore(t, store, ids); !reflect.DeepEqual(got, want) {
		t.Fatal("recovered store reads differently from the original")
	}
	if got := segmentNames(t, store, "receipt"); !reflect.DeepEqual(got, []string{
		"2026-09-01.jsonl.gz", "2026-09-02.jsonl.gz", "2026-09-03.jsonl.gz", "2026-09-04.jsonl.gz", "2026-09-05.jsonl",
	}) {
		t.Fatalf("receipt segments after recovery = %v", got)
	}
}

func TestCompactionIsSingleRun(t *testing.T) {
	store, _, _ := multiDayStore(t)
	release, err := acquireCompactionLock(store.engine.segRoot, false)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if _, err := store.CompactSegments(SegmentCompactionOptions{OlderThan: compactionAge, Now: compactionNow}); err == nil || !strings.Contains(err.Error(), "another compaction") {
		t.Fatalf("second concurrent run err=%v", err)
	}
}

func TestReaderWaitsForSegmentPublication(t *testing.T) {
	store, _, _ := multiDayStore(t)
	want, err := store.Read("rec_d0_0")
	if err != nil {
		t.Fatal(err)
	}
	published := make(chan struct{})
	resume := make(chan struct{})
	var first sync.Once
	var contended sync.Once
	store.engine.onPublication = func(dir string, exclusive bool) {
		if filepath.Base(dir) != "receipt" {
			return
		}
		if exclusive {
			first.Do(func() {
				close(published)
				<-resume
			})
			return
		}
		contended.Do(func() { close(resume) })
	}
	done := make(chan error, 1)
	go func() {
		_, err := store.CompactSegments(SegmentCompactionOptions{OlderThan: compactionAge, Now: compactionNow, Workers: 1})
		done <- err
	}()
	select {
	case <-published:
	case err := <-done:
		t.Fatalf("compaction never published a receipt: %v", err)
	}
	got, err := store.Read("rec_d0_0")
	contended.Do(func() {
		close(resume)
		t.Error("reader did not wait for the in-progress publication")
	})
	if err != nil {
		t.Error(err)
	} else if !bytes.Equal(got.Bytes, want.Bytes) {
		t.Error("receipt bytes changed during publication")
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// Lockless readers racing a live compaction never see a failure: the
// rename-then-unlink window is ridden out by re-listing, and a stale listing
// resolves to the sibling file.
func TestReadersSurviveConcurrentCompaction(t *testing.T) {
	store, _, ids := multiDayStore(t)
	want := viewStore(t, store, ids)
	stop := make(chan struct{})
	var failures atomic.Int32
	var firstFailure atomic.Value
	var wg sync.WaitGroup
	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func(r int) {
			defer wg.Done()
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				default:
				}
				id := ids[(i*7+r)%len(ids)]
				record, err := store.Read(id)
				if err == nil && string(record.Bytes) != want.reads[id] {
					err = fmt.Errorf("bytes differ for %s", id)
				}
				if err == nil && i%5 == 0 {
					_, err = store.Scan(ScanOptions{Prefixes: []string{"rec_", "hook_"}})
				}
				if err != nil {
					failures.Add(1)
					firstFailure.CompareAndSwap(nil, err.Error())
				}
			}
		}(r)
	}
	_, err := store.CompactSegments(SegmentCompactionOptions{OlderThan: compactionAge, Now: compactionNow, Workers: 1})
	close(stop)
	wg.Wait()
	if err != nil {
		t.Fatal(err)
	}
	if n := failures.Load(); n != 0 {
		t.Fatalf("%d reader failures during compaction; first: %v", n, firstFailure.Load())
	}
}

func TestCompactedHomeBackupVerifyRestoreRoundTrip(t *testing.T) {
	homePath := filepath.Join(t.TempDir(), ".compound")
	if err := home.Init(homePath, "local", compactionNow); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)
	store, err := openWithConfig(homePath, engineConfig{clock: func() time.Time { return now }, logf: func(string, ...any) {}})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for day := 0; day < 4; day++ {
		now = time.Date(2026, 9, 1+day, 12, 0, 0, 0, time.UTC)
		for i := 0; i < 3; i++ {
			id := fmt.Sprintf("rec_bk%d_%d", day, i)
			putRecord(t, store, id, "compound.test.v0.1", now, id)
			ids = append(ids, id)
		}
	}
	want := viewStore(t, store, ids)
	if _, err := store.CompactSegments(SegmentCompactionOptions{OlderThan: compactionAge, Now: compactionNow}); err != nil {
		t.Fatal(err)
	}
	if got := segmentNames(t, store, "receipt"); got[0] != "2026-09-01.jsonl.gz" || got[len(got)-1] != "2026-09-04.jsonl" {
		t.Fatalf("expected mixed segments before backup, got %v", got)
	}

	archive := filepath.Join(t.TempDir(), "compound-home.tar.gz")
	if _, err := home.Backup(homePath, archive, compactionNow.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	verify, err := home.VerifyArchive(archive)
	if err != nil || !verify.OK {
		t.Fatalf("verify = %+v, %v", verify, err)
	}
	restored := filepath.Join(t.TempDir(), ".compound-restored")
	if _, err := home.RestoreArchive(archive, restored, compactionNow.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	restoredStore, err := Open(restored)
	if err != nil {
		t.Fatal(err)
	}
	if got := segmentNames(t, restoredStore, "receipt"); got[0] != "2026-09-01.jsonl.gz" {
		t.Fatalf("restore did not carry compressed segments: %v", got)
	}
	if got := viewStore(t, restoredStore, ids); !reflect.DeepEqual(got, want) {
		t.Fatalf("restored compacted home reads differently:\nwant=%+v\ngot=%+v", want, got)
	}
	gz, err := os.ReadFile(filepath.Join(restored, "events", "segments", "receipt", "2026-09-01.jsonl.gz"))
	if err != nil {
		t.Fatal(err)
	}
	orig, err := os.ReadFile(filepath.Join(homePath, "events", "segments", "receipt", "2026-09-01.jsonl.gz"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gz, orig) {
		t.Fatal("restored compressed segment bytes differ from the source")
	}
}
