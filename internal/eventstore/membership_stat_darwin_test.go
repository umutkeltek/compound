//go:build darwin

package eventstore

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

func sealedBulkRecord(name string, errCode, objType, flags uint32, modSec, modNsec, size int64) []byte {
	common := uint32(sealedBulkCommon)
	if errCode == 0 {
		common &^= unix.ATTR_CMN_ERROR
	}
	rec := make([]byte, 24)
	binary.LittleEndian.PutUint32(rec[4:], common)
	binary.LittleEndian.PutUint32(rec[16:], unix.ATTR_FILE_DATALENGTH)
	u32 := func(v uint32) { rec = binary.LittleEndian.AppendUint32(rec, v) }
	u64 := func(v int64) { rec = binary.LittleEndian.AppendUint64(rec, uint64(v)) }
	if errCode != 0 {
		u32(errCode)
	}
	refAt := len(rec)
	u32(0)
	u32(uint32(len(name) + 1))
	u32(objType)
	u64(modSec)
	u64(modNsec)
	u32(flags)
	u64(size)
	binary.LittleEndian.PutUint32(rec[refAt:], uint32(len(rec)-refAt))
	rec = append(rec, name...)
	rec = append(rec, 0)
	for len(rec)%4 != 0 {
		rec = append(rec, 0)
	}
	binary.LittleEndian.PutUint32(rec[0:], uint32(len(rec)))
	return rec
}

func TestDecodeSealedBulkKeepsOnlyPlainRegularFiles(t *testing.T) {
	var buf []byte
	buf = append(buf, sealedBulkRecord("good.jsonl", 0, sealedBulkVREG, 0, 100, 5, 42)...)
	buf = append(buf, sealedBulkRecord("compressed.jsonl", 0, sealedBulkVREG, unix.UF_COMPRESSED, 100, 5, 42)...)
	buf = append(buf, sealedBulkRecord("link.jsonl", 0, 5, 0, 100, 5, 42)...)
	buf = append(buf, sealedBulkRecord("failed.jsonl", uint32(syscall.EACCES), sealedBulkVREG, 0, 100, 5, 42)...)
	out := map[string]sealedStat{}
	if !decodeSealedBulk(buf, 4, out) {
		t.Fatal("well-formed records rejected")
	}
	if len(out) != 1 || out["good.jsonl"] != (sealedStat{size: 42, modNano: 100*1e9 + 5}) {
		t.Fatalf("decoded = %+v, want only good.jsonl", out)
	}
	if decodeSealedBulk(buf, 5, map[string]sealedStat{}) {
		t.Fatal("count past the buffer accepted")
	}
	torn := append([]byte(nil), buf...)
	binary.LittleEndian.PutUint32(torn[0:], uint32(len(torn)+4))
	if decodeSealedBulk(torn, 1, map[string]sealedStat{}) {
		t.Fatal("record longer than the buffer accepted")
	}
}

func TestBulkSegmentStatsFailureFallsBackToPerFileStat(t *testing.T) {
	dir := t.TempDir()
	var cold []segmentFile
	for seq := 1; seq <= 5; seq++ {
		path := segmentPath(filepath.Dir(dir), filepath.Base(dir), "2026-01-01", seq)
		if err := os.WriteFile(path, []byte("abc"), 0o644); err != nil {
			t.Fatal(err)
		}
		cold = append(cold, segmentFile{path: path, day: "2026-01-01", seq: seq})
	}
	want, ok := sealedSegmentFingerprints(cold)
	if !ok {
		t.Fatal("fingerprints failed")
	}
	if got := bulkSegmentStats(dir); len(got) != len(cold) {
		t.Fatalf("bulk stats = %d entries, want %d", len(got), len(cold))
	}
	prev := sealedReadBulk
	defer func() { sealedReadBulk = prev }()
	for name, broken := range map[string]func(*os.File, []byte) (int, error){
		"unsupported": func(*os.File, []byte) (int, error) { return 0, syscall.ENOTSUP },
		"garbage":     func(_ *os.File, buf []byte) (int, error) { clear(buf); return 3, nil },
	} {
		sealedReadBulk = broken
		if got := bulkSegmentStats(dir); got != nil {
			t.Fatalf("%s: bulk stats = %+v, want nil", name, got)
		}
		got, ok := sealedSegmentFingerprints(cold)
		if !ok {
			t.Fatalf("%s: fingerprints failed", name)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%s: fallback fingerprint %+v, want %+v", name, got[i], want[i])
			}
		}
	}
}
