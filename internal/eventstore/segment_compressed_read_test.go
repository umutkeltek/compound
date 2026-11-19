package eventstore

// Reader falsifiers for compressed sealed segments. These use only the
// store's long-standing API plus a hand-made <stem>.jsonl.gz, so they run
// unchanged against a store that predates compressed segments — where they
// fail, because such a store does not list the .gz file at all.

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"
)

// multiDayStore writes records across five ingestion days in three families
// and returns the store, its clock pointer and every id written.
func multiDayStore(t *testing.T) (*Store, *time.Time, []string) {
	t.Helper()
	now := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)
	clock := &now
	store := openConfiguredStore(t, engineConfig{clock: func() time.Time { return *clock }, logf: func(string, ...any) {}})
	var ids []string
	for day := 0; day < 5; day++ {
		*clock = time.Date(2026, 9, 1+day, 12, 0, 0, 0, time.UTC)
		for _, prefix := range []string{"rec_", "hook_", "tr_"} {
			for i := 0; i < 4; i++ {
				id := fmt.Sprintf("%sd%d_%d", prefix, day, i)
				putRecord(t, store, id, "compound.test.v0.1", *clock, fmt.Sprintf("payload-%d-%d", day, i))
				ids = append(ids, id)
			}
		}
	}
	return store, clock, ids
}

// compressInPlaceForTest replaces <stem>.jsonl with a gzip <stem>.jsonl.gz
// carrying the same mtime, as compaction does.
func compressInPlaceForTest(t *testing.T, plain string) string {
	t.Helper()
	info, err := os.Stat(plain)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(plain)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	target := plain + ".gz"
	if err := os.WriteFile(target, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(target, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(plain); err != nil {
		t.Fatal(err)
	}
	return target
}

type storeView struct {
	reads map[string]string
	scan  map[string]string
	many  map[string]string
	enum  []string
	count int
}

func viewStore(t *testing.T, store *Store, ids []string) storeView {
	t.Helper()
	view := storeView{reads: map[string]string{}, scan: map[string]string{}, many: map[string]string{}}
	for _, id := range ids {
		record, err := store.Read(id)
		if err != nil {
			t.Fatalf("Read(%s): %v", id, err)
		}
		view.reads[id] = string(record.Bytes)
	}
	entries, err := store.Scan(ScanOptions{})
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	for _, entry := range entries {
		record, err := entry.Read()
		if err != nil {
			t.Fatalf("entry.Read(%s): %v", entry.ID, err)
		}
		view.scan[entry.ID] = string(record.Bytes)
	}
	for id, result := range store.ReadMany(ids) {
		if result.Err != nil {
			t.Fatalf("ReadMany(%s): %v", id, result.Err)
		}
		view.many[id] = string(result.Record.Bytes)
	}
	for _, prefix := range []string{"rec_", "hook_", "tr_"} {
		got, err := store.EnumerateIDs(prefix, false)
		if err != nil {
			t.Fatalf("EnumerateIDs(%s): %v", prefix, err)
		}
		view.enum = append(view.enum, got...)
	}
	sort.Strings(view.enum)
	if view.count, err = store.Count(ScanOptions{}); err != nil {
		t.Fatalf("Count: %v", err)
	}
	return view
}

func TestReaderReadsCompressedSealedDay(t *testing.T) {
	store, _, ids := multiDayStore(t)
	before := viewStore(t, store, ids)

	sealed := filepath.Join(store.engine.segRoot, "receipt", "2026-09-02.jsonl")
	compressInPlaceForTest(t, sealed)
	if _, err := os.Stat(sealed); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("plain segment still present: %v", err)
	}

	after := viewStore(t, store, ids)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("compressed day changed what readers see:\nbefore=%+v\nafter=%+v", before, after)
	}
	if got := after.reads["rec_d1_2"]; got == "" {
		t.Fatal("record from the compressed day is unreadable")
	}
}

func TestReaderReadsCompressedDayRegular(t *testing.T) {
	store, _, _ := multiDayStore(t)
	want, err := store.ReadRegular("rec_d1_3", "receipt")
	if err != nil {
		t.Fatal(err)
	}
	compressInPlaceForTest(t, filepath.Join(store.engine.segRoot, "receipt", "2026-09-02.jsonl"))
	got, err := store.ReadRegular("rec_d1_3", "receipt")
	if err != nil {
		t.Fatalf("ReadRegular through compressed segment: %v", err)
	}
	if !bytes.Equal(got.Bytes, want.Bytes) {
		t.Fatalf("ReadRegular bytes differ:\n%s\n%s", got.Bytes, want.Bytes)
	}
	entries, err := store.Scan(ScanOptions{Prefixes: []string{"rec_"}, RegularOnly: true})
	if err != nil {
		t.Fatalf("regular scan through compressed segment: %v", err)
	}
	if len(entries) != 20 {
		t.Fatalf("regular scan saw %d receipt records, want 20", len(entries))
	}
}

func TestBothPlainAndCompressedSegmentFailsLoudly(t *testing.T) {
	store, _, _ := multiDayStore(t)
	plain := filepath.Join(store.engine.segRoot, "receipt", "2026-09-02.jsonl")
	data, err := os.ReadFile(plain)
	if err != nil {
		t.Fatal(err)
	}
	compressInPlaceForTest(t, plain)
	if err := os.WriteFile(plain, data, 0o644); err != nil { // both present now
		t.Fatal(err)
	}

	if _, err := store.Read("rec_d0_0"); !errors.Is(err, ErrCanonicalCorruption) {
		t.Fatalf("Read with plain+compressed pair: err=%v, want canonical corruption", err)
	}
	if _, err := store.Scan(ScanOptions{Prefixes: []string{"rec_"}}); !errors.Is(err, ErrCanonicalCorruption) {
		t.Fatalf("Scan with plain+compressed pair: err=%v, want canonical corruption", err)
	}
	if _, err := store.PutJSON("rec_new", eventRecord("rec_new", "compound.test.v0.1", time.Now(), "x"), ""); !errors.Is(err, ErrCanonicalCorruption) {
		t.Fatalf("Put with plain+compressed pair: err=%v, want canonical corruption", err)
	}
	// Other families stay readable: the failure is scoped, not global.
	if _, err := store.Read("hook_d1_0"); err != nil {
		t.Fatalf("unrelated family read failed: %v", err)
	}
}

func TestCorruptCompressedSegmentFailsClosed(t *testing.T) {
	store, _, _ := multiDayStore(t)
	gz := compressInPlaceForTest(t, filepath.Join(store.engine.segRoot, "receipt", "2026-09-02.jsonl"))
	raw, err := os.ReadFile(gz)
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)/2] ^= 0xff
	if err := os.WriteFile(gz, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Scan(ScanOptions{Prefixes: []string{"rec_"}}); err == nil {
		t.Fatal("Scan over a damaged compressed segment succeeded")
	}
}
