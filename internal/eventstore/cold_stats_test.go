package eventstore

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func forgetProcessCaches(store *Store, family string) {
	forgetHotMemos(filepath.Join(store.engine.segRoot, family, "x"))
	sharedIndexCache.mu.Lock()
	sharedIndexCache.entries = nil
	sharedIndexCache.mu.Unlock()
}

func warmReceiptFilter(t *testing.T, store *Store) {
	t.Helper()
	for _, id := range []string{"rec_warm", "rec_warm_2"} {
		if _, err := putReceipt(store, id, "w"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(store.engine.membershipPath("receipt")); err != nil {
		t.Fatalf("filter not persisted: %v", err)
	}
}

func TestColdStatsSealedDuplicateStillRefused(t *testing.T) {
	store := membershipStore(t)
	seedSealed(t, store, 1, "rec_a", "rec_b")
	seedSealed(t, store, 2, "rec_c")
	warmReceiptFilter(t, store)
	for _, fresh := range []bool{false, true} {
		if fresh {
			forgetProcessCaches(store, "receipt")
		}
		if _, err := putReceipt(store, "rec_b", "DIFFERENT"); !errors.Is(err, ErrIDConflict) {
			t.Fatalf("fresh=%v sealed conflict err = %v, want ErrIDConflict", fresh, err)
		}
		res, err := putReceipt(store, "rec_c", "v-rec_c")
		if err != nil {
			t.Fatal(err)
		}
		if res.Created {
			t.Fatalf("fresh=%v sealed duplicate appended again", fresh)
		}
		if _, err := store.PutJSONExclusive("rec_a", eventRecord("rec_a", membershipTestSchema, membershipTestNow, "v-rec_a"), "  "); !errors.Is(err, os.ErrExist) {
			t.Fatalf("fresh=%v exclusive put over sealed id err = %v, want ErrExist", fresh, err)
		}
	}
}

func TestColdStatsSealedSegmentAddedOutsideIsNoticed(t *testing.T) {
	store := membershipStore(t)
	seedSealed(t, store, 1, "rec_a")
	seedSealed(t, store, 2, "rec_b")
	warmReceiptFilter(t, store)
	full, extend, restore := countMembership(t)
	defer restore()
	seedSealed(t, store, 3, "rec_added")
	before := full() + extend()
	if _, err := putReceipt(store, "rec_added", "DIFFERENT"); !errors.Is(err, ErrIDConflict) {
		t.Fatalf("added sealed segment not noticed: err = %v", err)
	}
	if full()+extend() <= before {
		t.Fatalf("added sealed segment did not update the filter: %d -> %d", before, full()+extend())
	}
}

func TestColdStatsSealedSegmentChangedOutsideIsNoticed(t *testing.T) {
	t.Run("append in place", func(t *testing.T) {
		store := membershipStore(t)
		seg := seedSealed(t, store, 1, "rec_a")
		seedSealed(t, store, 2, "rec_b")
		warmReceiptFilter(t, store)
		full, _, restore := countMembership(t)
		defer restore()
		appendFile(t, seg, frameLine(t, "rec_grown", membershipTestSchema, membershipTestNow, "v-rec_grown"))
		before := full()
		if _, err := putReceipt(store, "rec_grown", "DIFFERENT"); !errors.Is(err, ErrIDConflict) {
			t.Fatalf("grown sealed segment not noticed: err = %v", err)
		}
		if full() <= before {
			t.Fatalf("grown sealed segment did not force a rebuild: full %d -> %d", before, full())
		}
	})
	t.Run("same size rewrite with new mtime", func(t *testing.T) {
		store := membershipStore(t)
		seg := seedSealed(t, store, 1, "rec_a", "rec_b")
		seedSealed(t, store, 2, "rec_c")
		warmReceiptFilter(t, store)
		full, _, restore := countMembership(t)
		defer restore()
		oldInfo, err := os.Stat(seg)
		if err != nil {
			t.Fatal(err)
		}
		var rewritten []byte
		rewritten = append(rewritten, frameLine(t, "rec_x", membershipTestSchema, membershipTestNow, "v-rec_x")...)
		rewritten = append(rewritten, frameLine(t, "rec_b", membershipTestSchema, membershipTestNow, "v-rec_b")...)
		if int64(len(rewritten)) != oldInfo.Size() {
			t.Fatalf("rewrite size %d, want same size %d", len(rewritten), oldInfo.Size())
		}
		if err := os.WriteFile(seg, rewritten, 0o644); err != nil {
			t.Fatal(err)
		}
		bumped := oldInfo.ModTime().Add(3 * time.Second)
		if err := os.Chtimes(seg, bumped, bumped); err != nil {
			t.Fatal(err)
		}
		before := full()
		if _, err := putReceipt(store, "rec_x", "DIFFERENT"); !errors.Is(err, ErrIDConflict) {
			t.Fatalf("rewritten sealed segment not noticed: err = %v", err)
		}
		if full() <= before {
			t.Fatalf("same-size rewrite did not force a rebuild: full %d -> %d", before, full())
		}
	})
}

func TestColdStatsSealedSegmentRemovedOutsideIsNoticed(t *testing.T) {
	store := membershipStore(t)
	seedSealed(t, store, 1, "rec_a")
	gone := seedSealed(t, store, 2, "rec_gone")
	warmReceiptFilter(t, store)
	full, _, restore := countMembership(t)
	defer restore()
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	before := full()
	res, err := putReceipt(store, "rec_gone", "DIFFERENT")
	if err != nil {
		t.Fatalf("put after removal: %v", err)
	}
	if !res.Created {
		t.Fatal("id from a removed sealed segment still treated as present")
	}
	if full() <= before {
		t.Fatalf("removed sealed segment did not force a rebuild: full %d -> %d", before, full())
	}
	if _, err := putReceipt(store, "rec_a", "DIFFERENT"); !errors.Is(err, ErrIDConflict) {
		t.Fatalf("surviving sealed id lost after removal: err = %v", err)
	}
}

func TestColdStatsSymlinkedSealedSegmentOutsideFamilyIsNoticed(t *testing.T) {
	store := membershipStore(t)
	seedSealed(t, store, 1, "rec_a")
	outside := filepath.Join(t.TempDir(), "linked.jsonl")
	appendFile(t, outside, frameLine(t, "rec_linked", membershipTestSchema, membershipTestNow, "v-rec_linked"))
	link := segmentPath(store.engine.segRoot, "receipt", "2026-01-01", 2)
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	warmReceiptFilter(t, store)
	if _, err := putReceipt(store, "rec_linked", "DIFFERENT"); !errors.Is(err, ErrIDConflict) {
		t.Fatalf("symlinked sealed id not refused: err = %v", err)
	}
	full, _, restore := countMembership(t)
	defer restore()
	appendFile(t, outside, frameLine(t, "rec_linked_2", membershipTestSchema, membershipTestNow, "v-rec_linked_2"))
	before := full()
	if _, err := putReceipt(store, "rec_linked_2", "DIFFERENT"); !errors.Is(err, ErrIDConflict) {
		t.Fatalf("change behind symlink not noticed: err = %v", err)
	}
	if full() <= before {
		t.Fatalf("change behind symlink did not force a rebuild: full %d -> %d", before, full())
	}
}

func TestColdStatsTornTailRepairedTheSameWay(t *testing.T) {
	for _, tc := range []struct {
		name    string
		warm    bool
		corrupt bool
	}{
		{name: "torn fresh process"},
		{name: "torn warm memo", warm: true},
		{name: "invalid final frame fresh process", corrupt: true},
		{name: "invalid final frame warm memo", warm: true, corrupt: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC)
			var repairs []string
			store := openConfiguredStore(t, engineConfig{
				clock: func() time.Time { return now },
				logf:  func(format string, args ...any) { repairs = append(repairs, fmt.Sprintf(format, args...)) },
			})
			path := segmentPath(store.engine.segRoot, "receipt", ingestionDay(now), 0)
			if tc.warm {
				putRecord(t, store, "rec_prior_0", membershipTestSchema, now, "prior-0")
			} else {
				appendFile(t, path, encodedRecordFrame(t, "rec_prior_0", membershipTestSchema, now, "prior-0"))
			}
			appendFile(t, path, encodedRecordFrame(t, "rec_prior_1", membershipTestSchema, now, "prior-1"))
			good, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			torn := encodedRecordFrame(t, "rec_torn", membershipTestSchema, now, "torn")
			if tc.corrupt {
				torn = bytes.Replace(torn, []byte(`"value":"torn"`), []byte(`"value":"xorn"`), 1)
			} else {
				torn = torn[:len(torn)/2]
			}
			appendFile(t, path, torn)
			if !tc.warm {
				forgetHotMemos(path)
			}
			putRecord(t, store, "rec_after", membershipTestSchema, now, "after")
			if len(repairs) != 1 || !strings.Contains(repairs[0], fmt.Sprintf("at offset %d", len(good))) {
				t.Fatalf("repair log = %q, want one repair at offset %d", repairs, len(good))
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(after[:len(good)], good) {
				t.Fatal("repair changed bytes before the torn frame")
			}
			parsed, err := parseSegment(path, false)
			if err != nil {
				t.Fatal(err)
			}
			if len(parsed) != 3 || parsed[2].Frame.ID != "rec_after" || parsed[2].Offset != int64(len(good)) {
				t.Fatalf("frames after repair = %+v, want 2 prior + rec_after at %d", parsed, len(good))
			}
		})
	}
}

func TestColdStatsReusedTailStillCatchesHotConflict(t *testing.T) {
	now := time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC)
	store := openConfiguredStore(t, engineConfig{clock: func() time.Time { return now }})
	path := segmentPath(store.engine.segRoot, "receipt", ingestionDay(now), 0)
	appendFile(t, path, encodedRecordFrame(t, "rec_hot", membershipTestSchema, now, "hot"))
	appendFile(t, path, encodedRecordFrame(t, "rec_hot_2", membershipTestSchema, now, "hot-2"))
	forgetHotMemos(path)
	if _, err := store.PutJSON("rec_hot", eventRecord("rec_hot", membershipTestSchema, now, "DIFFERENT"), "  "); !errors.Is(err, ErrIDConflict) {
		t.Fatalf("hot conflict err = %v, want ErrIDConflict", err)
	}
	forgetHotMemos(path)
	res, err := store.PutJSON("rec_hot_2", eventRecord("rec_hot_2", membershipTestSchema, now, "hot-2"), "  ")
	if err != nil {
		t.Fatal(err)
	}
	if res.Created {
		t.Fatal("hot duplicate appended again")
	}
}

func TestSameReadBytesOnlyTrustsAnUnchangedFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.jsonl")
	data := []byte("abcdef\n")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	read, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := sameReadBytes(data, read, read); !bytes.Equal(got, data) {
		t.Fatalf("unchanged file: got %q", got)
	}
	if got := sameReadBytes(nil, read, read); got != nil {
		t.Fatal("nil bytes trusted")
	}
	if got := sameReadBytes(data, nil, read); got != nil {
		t.Fatal("missing read stat trusted")
	}
	if got := sameReadBytes(data[:3], read, read); got != nil {
		t.Fatal("short read trusted")
	}
	if err := os.WriteFile(path, []byte("abcdefgh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	grown, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := sameReadBytes(data, read, grown); got != nil {
		t.Fatal("grown file trusted")
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	later := read.ModTime().Add(2 * time.Second)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	touched, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := sameReadBytes(data, read, touched); got != nil {
		t.Fatal("file with a new mtime trusted")
	}
	other := filepath.Join(dir, "b.jsonl")
	if err := os.WriteFile(other, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(other, read.ModTime(), read.ModTime()); err != nil {
		t.Fatal(err)
	}
	replaced, err := os.Stat(other)
	if err != nil {
		t.Fatal(err)
	}
	if got := sameReadBytes(data, read, replaced); got != nil {
		t.Fatal("a different file with the same size and mtime trusted")
	}
}

func BenchmarkPutManySealedSegments(b *testing.B) {
	for _, sealed := range []int{100, 1000} {
		b.Run(fmt.Sprintf("sealed=%d", sealed), func(b *testing.B) {
			now := membershipTestNow
			store, err := openWithConfig(b.TempDir(), engineConfig{clock: func() time.Time { return now }, logf: func(string, ...any) {}})
			if err != nil {
				b.Fatal(err)
			}
			dir := filepath.Join(store.engine.segRoot, "receipt")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				b.Fatal(err)
			}
			for seq := 1; seq <= sealed; seq++ {
				id := fmt.Sprintf("rec_sealed_%05d", seq)
				body := fmt.Sprintf(`{"created_at":%q,"id":%q,"schema_version":%q,"value":"v"}`, now.Format(time.RFC3339), id, membershipTestSchema)
				frame, _, err := buildFrame(id, []byte(body))
				if err != nil {
					b.Fatal(err)
				}
				line, err := encodeFrame(frame)
				if err != nil {
					b.Fatal(err)
				}
				if err := os.WriteFile(segmentPath(store.engine.segRoot, "receipt", "2026-01-01", seq), line, 0o644); err != nil {
					b.Fatal(err)
				}
			}
			for _, id := range []string{"rec_bench_warm", "rec_bench_warm_2"} {
				if _, err := putReceipt(store, id, "w"); err != nil {
					b.Fatal(err)
				}
			}
			hot := filepath.Join(dir, "x")
			b.ResetTimer()
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				forgetHotMemos(hot)
				id := fmt.Sprintf("rec_bench_%07d", i)
				if _, err := putReceipt(store, id, "v"); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func rolloverStore(t *testing.T, now time.Time) *Store {
	t.Helper()
	return openConfiguredStore(t, engineConfig{
		clock:           func() time.Time { return now },
		logf:            func(string, ...any) {},
		segmentMaxBytes: 1,
	})
}

func findFrameForTest(t *testing.T, dir, id string) (string, parsedFrame, int) {
	t.Helper()
	var foundPath string
	var found parsedFrame
	count := 0
	for _, path := range segmentPathsForTest(t, dir) {
		frames, err := parseSegment(path, false)
		if err != nil {
			t.Fatal(err)
		}
		for _, frame := range frames {
			if frame.Frame.ID == id {
				foundPath, found = path, frame
				count++
			}
		}
	}
	return foundPath, found, count
}

func atomicCallbackOptions(kind string, fill func() error) AtomicOptions {
	if kind == "write" {
		return AtomicOptions{Write: func(file *os.File, line []byte) error {
			if _, err := file.Write(line); err != nil {
				return err
			}
			return fill()
		}}
	}
	return AtomicOptions{BeforePublish: fill}
}

func TestAtomicPutRelistsFamilyAfterCallbacks(t *testing.T) {
	now := time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC)
	day := ingestionDay(now)
	for _, kind := range []string{"before publish", "write"} {
		t.Run(kind+" rolls over", func(t *testing.T) {
			store := rolloverStore(t, now)
			dir := filepath.Join(store.engine.segRoot, "receipt")
			putRecord(t, store, "rec_seed", membershipTestSchema, now, "seed")
			fill := func() error {
				for _, id := range []string{"rec_fill_1", "rec_fill_2"} {
					if _, err := store.PutJSON(id, eventRecord(id, membershipTestSchema, now, "fill"), "  "); err != nil {
						return err
					}
				}
				return nil
			}
			res, err := store.PutJSONAtomic("rec_outer", eventRecord("rec_outer", membershipTestSchema, now, "outer"), "  ", atomicCallbackOptions(kind, fill))
			if err != nil {
				t.Fatal(err)
			}
			if !res.Created {
				t.Fatal("outer put not created")
			}
			path, frame, count := findFrameForTest(t, dir, "rec_outer")
			if count != 1 {
				t.Fatalf("rec_outer frames = %d, want 1", count)
			}
			if want := segmentPath(store.engine.segRoot, "receipt", day, 3); path != want {
				t.Fatalf("rec_outer landed in %s, want %s", filepath.Base(path), filepath.Base(want))
			}
			if frame.Offset >= store.engine.segmentMaxBytes {
				t.Fatalf("rec_outer appended at offset %d, past segmentMaxBytes %d", frame.Offset, store.engine.segmentMaxBytes)
			}
		})
		t.Run(kind+" sees same id", func(t *testing.T) {
			for _, tc := range []struct {
				value    string
				conflict bool
			}{{value: "other", conflict: true}, {value: "outer"}} {
				store := rolloverStore(t, now)
				dir := filepath.Join(store.engine.segRoot, "receipt")
				putRecord(t, store, "rec_seed", membershipTestSchema, now, "seed")
				fill := func() error {
					_, err := store.PutJSON("rec_outer", eventRecord("rec_outer", membershipTestSchema, now, tc.value), "  ")
					return err
				}
				res, err := store.PutJSONAtomic("rec_outer", eventRecord("rec_outer", membershipTestSchema, now, "outer"), "  ", atomicCallbackOptions(kind, fill))
				if tc.conflict {
					if !errors.Is(err, ErrIDConflict) {
						t.Fatalf("callback wrote a different rec_outer; err = %v, want ErrIDConflict", err)
					}
				} else {
					if err != nil {
						t.Fatal(err)
					}
					if res.Created {
						t.Fatal("callback wrote the same rec_outer; outer put appended it again")
					}
				}
				path, _, count := findFrameForTest(t, dir, "rec_outer")
				if count != 1 {
					t.Fatalf("rec_outer frames = %d, want 1", count)
				}
				if want := segmentPath(store.engine.segRoot, "receipt", day, 1); path != want {
					t.Fatalf("callback rec_outer in %s, want %s", filepath.Base(path), filepath.Base(want))
				}
			}
		})
	}
}
