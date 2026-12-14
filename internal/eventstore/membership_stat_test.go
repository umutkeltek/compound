package eventstore

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestColdStatsSegmentSealedBetweenPutsIsSeen(t *testing.T) {
	store := rolloverStore(t, membershipTestNow)
	reopened, err := openWithConfig(filepath.Dir(store.engine.eventsDir), engineConfig{
		clock:           func() time.Time { return membershipTestNow },
		logf:            func(string, ...any) {},
		segmentMaxBytes: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, err := putReceipt(store, fmt.Sprintf("rec_first_%d", i), "v"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := putReceipt(reopened, "rec_from_other", "v"); err != nil {
		t.Fatal(err)
	}
	if _, err := putReceipt(reopened, "rec_pushes_seal", "v"); err != nil {
		t.Fatal(err)
	}
	segments, err := store.engine.familySegments("receipt")
	if err != nil {
		t.Fatal(err)
	}
	if len(segments) < 5 {
		t.Fatalf("rollover produced %d segments, want every put sealed", len(segments))
	}
	if _, err := putReceipt(store, "rec_from_other", "DIFFERENT"); !errors.Is(err, ErrIDConflict) {
		t.Fatalf("id sealed by another writer between puts not seen: err = %v", err)
	}
	res, err := putReceipt(store, "rec_first_1", "v")
	if err != nil {
		t.Fatal(err)
	}
	if res.Created {
		t.Fatal("sealed duplicate appended again")
	}
	res, err = putReceipt(store, "rec_brand_new", "v")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Created {
		t.Fatal("brand-new id refused")
	}
}

func TestColdStatsSegmentCompactedBetweenPutsIsSeen(t *testing.T) {
	store := membershipStore(t)
	seg := seedSealed(t, store, 1, "rec_a", "rec_b")
	seedSealed(t, store, 2, "rec_c")
	warmReceiptFilter(t, store)
	if _, err := putReceipt(store, "rec_before_compaction", "v"); err != nil {
		t.Fatal(err)
	}
	full, _, restore := countMembership(t)
	defer restore()
	info, err := os.Stat(seg)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := os.ReadFile(seg)
	if err != nil {
		t.Fatal(err)
	}
	var packed bytes.Buffer
	if err := gzipInto(&packed, plain); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(seg+".gz", packed.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(seg+".gz", info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(seg); err != nil {
		t.Fatal(err)
	}
	before := full()
	if _, err := putReceipt(store, "rec_b", "DIFFERENT"); !errors.Is(err, ErrIDConflict) {
		t.Fatalf("id in a segment compacted between puts not seen: err = %v", err)
	}
	if full() <= before {
		t.Fatalf("compaction between puts did not force a rebuild: full %d -> %d", before, full())
	}
	res, err := putReceipt(store, "rec_a", "v-rec_a")
	if err != nil {
		t.Fatal(err)
	}
	if res.Created {
		t.Fatal("duplicate of a compacted sealed id appended again")
	}
	res, err = putReceipt(store, "rec_after_compaction", "v")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Created {
		t.Fatal("brand-new id refused after compaction")
	}
}

func TestSealedSegmentFingerprintsMatchPerFileStat(t *testing.T) {
	dir := t.TempDir()
	var cold []segmentFile
	base := time.Date(2026, 3, 4, 5, 6, 7, 123456789, time.UTC)
	for seq := 1; seq <= 2500; seq++ {
		path := segmentPath(filepath.Dir(dir), filepath.Base(dir), "2026-01-01", seq)
		if seq%3 == 0 {
			path += ".gz"
		}
		if err := os.WriteFile(path, bytes.Repeat([]byte("x"), seq%17), 0o644); err != nil {
			t.Fatal(err)
		}
		stamp := base.Add(time.Duration(seq) * time.Nanosecond * 7919)
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		day, parsedSeq, compressed, ok := parseSegmentFileName(filepath.Base(path))
		if !ok {
			t.Fatalf("unparsable segment name %s", path)
		}
		cold = append(cold, segmentFile{path: path, day: day, seq: parsedSeq, compressed: compressed})
	}
	target := filepath.Join(t.TempDir(), "outside.jsonl")
	if err := os.WriteFile(target, []byte("linked bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := segmentPath(filepath.Dir(dir), filepath.Base(dir), "2026-01-02", 0)
	if err := os.Symlink(target, link); err == nil {
		cold = append(cold, segmentFile{path: link, day: "2026-01-02"})
	}
	moved := segmentPath(filepath.Dir(dir), filepath.Base(dir), "2026-01-03", 0)
	if err := os.WriteFile(moved+".gz", []byte("packed"), 0o644); err != nil {
		t.Fatal(err)
	}
	cold = append(cold, segmentFile{path: moved, day: "2026-01-03"})
	if runtime.GOOS == "darwin" && len(bulkSegmentStats(dir)) < 2500 {
		t.Fatalf("bulk read covered %d entries, want at least 2500", len(bulkSegmentStats(dir)))
	}

	got, ok := sealedSegmentFingerprints(cold)
	if !ok {
		t.Fatal("fingerprints failed")
	}
	if len(got) != len(cold) {
		t.Fatalf("fingerprints = %d entries, want %d", len(got), len(cold))
	}
	for i, segment := range cold {
		_, info, err := resolveSegmentPath(segment.path)
		if err != nil {
			t.Fatal(err)
		}
		want := membershipSegment{Name: logicalSegmentName(segment.path), Size: info.Size(), ModifiedUnixNano: info.ModTime().UnixNano()}
		if got[i] != want {
			t.Fatalf("segment %s fingerprint = %+v, want %+v", segment.path, got[i], want)
		}
	}
	if err := os.Remove(cold[10].path); err != nil {
		t.Fatal(err)
	}
	if _, ok := sealedSegmentFingerprints(cold); ok {
		t.Fatal("a vanished sealed segment still produced fingerprints")
	}
}

func BenchmarkSealedSegmentFingerprints(b *testing.B) {
	dir := b.TempDir()
	var cold []segmentFile
	for seq := 1; seq <= 3000; seq++ {
		path := segmentPath(filepath.Dir(dir), filepath.Base(dir), "2026-01-01", seq)
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			b.Fatal(err)
		}
		cold = append(cold, segmentFile{path: path, day: "2026-01-01", seq: seq})
	}
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, ok := sealedSegmentFingerprints(cold); !ok {
			b.Fatal("fingerprints failed")
		}
	}
}
