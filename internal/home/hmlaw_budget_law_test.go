package home

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLaw_ArchiveBudget_AcceptsExactlyTheBoundedPrefix(t *testing.T) {
	rng, trials := hmlawTrials(t, 72)
	for i := range trials {
		limit := int64(2 + rng.IntN(60))
		cases := []struct {
			name  string
			depth int
		}{{"a", 1}, {"a/b", 2}, {"a/b/c", 3}, {"four", 1}, {"a/", 1}, {"a/b/", 2}, {"a/b/c/", 3}, {ArchiveManifestName, 1}}
		limits := archiveReadLimits{
			MaxEntries: 3 + rng.IntN(4), MaxExpandedBytes: limit + rng.Int64N(2*limit+1),
			MaxPathBytes: len(ArchiveManifestName), MaxPathDepth: 2,
			MaxEntryBytes: limit, MaxManifestBytes: limit / 2,
		}
		if i%2 == 1 {
			limits.MaxPathBytes = 3
		}
		var used int64
		var accepted int
		budget := archiveEntryBudget{limits: limits}
		for step := range 20 {
			item := cases[(step+i)%len(cases)]
			sizes := []int64{-1, 0, 1, limit - 1, limit, limit + 1, limit / 2, limit/2 + 1,
				limits.MaxExpandedBytes - used, limits.MaxExpandedBytes - used + 1}
			size := sizes[rng.IntN(len(sizes))]
			if strings.HasSuffix(item.name, "/") {
				size = 0
			}
			want := accepted+1 <= limits.MaxEntries && used+size <= limits.MaxExpandedBytes &&
				size >= 0 && size <= limit && len(item.name) <= limits.MaxPathBytes &&
				item.depth <= limits.MaxPathDepth && (item.name != ArchiveManifestName || size <= limits.MaxManifestBytes)
			err := budget.observe(&tar.Header{Name: item.name, Size: size})
			if want {
				accepted++
				used += size
			}
			if (err == nil) != want || budget.entries != accepted || budget.expandedBytes != used {
				hmlawFail(t, i, "step=%d path=%q size=%d err=%v count=%d bytes=%d, want admissible=%t count=%d bytes=%d", step, item.name, size, err, budget.entries, budget.expandedBytes, want, accepted, used)
			}
		}
		var output bytes.Buffer
		writer := boundedArchiveOutput{writer: &output, remaining: limit, limit: limit, kind: "fixture"}
		var expected bytes.Buffer
		for step, size := range []int{int(limit) - 1, 2, 1, 0, 1} {
			data := bytes.Repeat([]byte{byte(step)}, size)
			want := int64(expected.Len()+size) <= limit
			n, err := writer.Write(data)
			if want {
				expected.Write(data)
			}
			if (err == nil) != want || (want && n != size) || (!want && n != 0) || !bytes.Equal(output.Bytes(), expected.Bytes()) {
				hmlawFail(t, i, "stream write step=%d size=%d admitted=%t n=%d stored=%d, want admitted=%t stored=%d", step, size, err == nil, n, output.Len(), want, expected.Len())
			}
		}
		for _, delta := range []int64{-1, 0, 1} {
			input := bytes.Repeat([]byte{byte(i)}, int(limit+delta))
			reader := boundedArchiveSource{reader: bytes.NewReader(input), limit: limit}
			body, err := io.ReadAll(&reader)
			want := input[:min(int(limit), len(input))]
			if (delta == 1 && !errors.Is(err, errArchiveSourceReadLimit)) || (delta < 1 && err != nil) || !bytes.Equal(body, want) {
				hmlawFail(t, i, "stream read length=%d cap=%d returned %d bytes and %v, want %d bytes", len(input), limit, len(body), err, len(want))
			}
		}
	}
}

func TestLaw_RestoreSpace_ChargesExpandedBodiesAndPerFileAllowance(t *testing.T) {
	rng, trials := hmlawTrials(t, 36)
	path := filepath.Join(hmlawTemp(t), "volume")
	hmlawOK(t, os.Mkdir(path, 0o700))
	dir, err := os.Open(path)
	hmlawOK(t, err)
	defer dir.Close()
	old := restoreFreeBytes
	t.Cleanup(func() { restoreFreeBytes = old })
	probeError := errors.New("fixture volume error")
	for i := range trials {
		report := VerifyReport{Bytes: rng.Int64N(8192), BlobBytes: rng.Int64N(8192), Files: rng.IntN(7), Blobs: rng.IntN(7)}
		if i < 4 {
			report = []VerifyReport{{}, {Files: 1}, {Blobs: 1}, {Files: 1, Bytes: 1, Blobs: 1, BlobBytes: 1}}[i]
		}
		want := report.Bytes + report.BlobBytes + int64(report.Files+report.Blobs)*4096
		for _, available := range []int64{max(0, want-1), want, want + 1} {
			for _, known := range []bool{true, false} {
				restoreFreeBytes = func(got *os.File) (int64, bool, error) {
					if got != dir {
						hmlawFail(t, i, "space probe used the wrong volume handle")
					}
					return available, known, nil
				}
				if err := requireRestoreRoom(dir, path, report); (err == nil) != (!known || available >= want) {
					hmlawFail(t, i, "free=%d known=%t need=%d: %v", available, known, want, err)
				}
			}
		}
		for _, known := range []bool{true, false} {
			for _, available := range []int64{0, want + 1} {
				restoreFreeBytes = func(*os.File) (int64, bool, error) { return available, known, probeError }
				if err := requireRestoreRoom(dir, path, report); !errors.Is(err, probeError) {
					hmlawFail(t, i, "space probe failure was lost: free=%d known=%t: %v", available, known, err)
				}
			}
		}
	}
}
