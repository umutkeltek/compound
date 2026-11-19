package eventstore

// Compressed sealed segments.
//
// A sealed segment may live on disk as <stem>.jsonl (plain) or as
// <stem>.jsonl.gz (one gzip member whose decompressed bytes are exactly the
// plain file). Compaction (segment_compact.go) is the only writer of the
// compressed form. Everything that identifies a segment — index provenance
// names, membership filter names, scan-cursor keys, migration/repair manifest
// coordinates — uses the LOGICAL path (<stem>.jsonl), and every offset is an
// offset into the logical (decompressed) bytes. So a compacted segment keeps
// its index, its .verified memo, its cursor high-water and its recorded
// repair coordinates, and no reader can tell the two forms apart.
//
// Both forms present for one segment is never merged: familySegments fails
// with *SegmentConflictError (after a short bounded re-list that rides out
// compaction's own rename-then-unlink window), and compaction's recovery pass
// is the only thing that resolves it.

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"compound/internal/home"
)

const (
	plainSegmentSuffix      = ".jsonl"
	compressedSegmentSuffix = ".jsonl.gz"

	// maxLogicalSegmentBytes bounds what a reader will inflate from one
	// compressed segment. The append path rolls segments at 8 MiB and the
	// historical limit was 64 MiB; a trailer claiming more is corruption, not
	// a segment, and must not drive an allocation.
	maxLogicalSegmentBytes int64 = 1 << 30

	// compressedSegmentMemoMax bounds the one decompressed segment a process
	// keeps for repeated point reads into the same sealed segment.
	compressedSegmentMemoMax int64 = 128 << 20
)

// SegmentConflictError reports one logical segment present in both plain and
// compressed form. It is corruption (or an interrupted compaction) and is
// never resolved by a reader.
type SegmentConflictError struct {
	Plain      string
	Compressed string
}

func (e *SegmentConflictError) Error() string {
	return fmt.Sprintf("%s: event segment present as both %s and %s; an interrupted compaction must be finished or rolled back by `compound retention compress --class events-segments --yes`",
		ErrCanonicalCorruption, e.Plain, e.Compressed)
}

func (e *SegmentConflictError) Unwrap() error { return ErrCanonicalCorruption }

func isCompressedSegmentPath(path string) bool {
	return strings.HasSuffix(path, compressedSegmentSuffix)
}

// logicalSegmentPath maps a physical segment path to the plain path it stands
// for. Plain paths map to themselves.
func logicalSegmentPath(path string) string {
	if isCompressedSegmentPath(path) {
		return strings.TrimSuffix(path, ".gz")
	}
	return path
}

func logicalSegmentName(path string) string { return filepath.Base(logicalSegmentPath(path)) }

// logicalSegmentRel is the events-dir-relative logical path of a segment, the
// coordinate cursors and manifests record.
func (e *engine) logicalSegmentRel(path string) string {
	logical := logicalSegmentPath(path)
	rel, err := filepath.Rel(e.eventsDir, logical)
	if err != nil {
		return logical
	}
	return rel
}

// resolveSegmentPath returns the physical file that holds path's logical
// segment right now. A lockless reader that listed the directory before a
// compaction swap finds the sibling: <stem>.jsonl.gz holds byte-identical
// logical content (compaction verified it before the rename), and a rolled
// back compaction leaves the plain file.
func resolveSegmentPath(path string) (string, os.FileInfo, error) {
	info, err := os.Stat(path)
	if err == nil {
		return path, info, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", nil, err
	}
	var sibling string
	switch {
	case isCompressedSegmentPath(path):
		sibling = logicalSegmentPath(path)
	case strings.HasSuffix(path, plainSegmentSuffix):
		sibling = path + ".gz"
	default:
		return "", nil, err
	}
	siblingInfo, siblingErr := os.Stat(sibling)
	if siblingErr != nil {
		return "", nil, err
	}
	return sibling, siblingInfo, nil
}

// logicalSegmentInfo is a physical FileInfo whose Size is the logical
// (decompressed) size. ModTime stays physical; compaction preserves it.
type logicalSegmentInfo struct {
	os.FileInfo
	size int64
}

func (i logicalSegmentInfo) Size() int64 { return i.size }

// statSegment is os.Stat for a segment: Size is the logical size. For a
// compressed segment the size comes from the gzip trailer (ISIZE). Every full
// decode re-checks it (gzip verifies ISIZE and CRC-32 itself), so a forged
// trailer surfaces as corruption on first read, never as silently short data.
func statSegment(path string) (os.FileInfo, error) {
	resolved, info, err := resolveSegmentPath(path)
	if err != nil {
		return nil, err
	}
	if !isCompressedSegmentPath(resolved) {
		return info, nil
	}
	size, err := gzipTrailerSize(resolved, info)
	if err != nil {
		return nil, err
	}
	return logicalSegmentInfo{FileInfo: info, size: size}, nil
}

func gzipTrailerSize(path string, info os.FileInfo) (int64, error) {
	if info.Size() < 18 { // 10-byte header + 8-byte trailer
		return 0, &CanonicalCorruptionError{Path: path, Line: 1, Offset: 0, Cause: fmt.Errorf("compressed segment is %d bytes, shorter than a gzip member", info.Size())}
	}
	file, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	var trailer [4]byte
	if _, err := file.ReadAt(trailer[:], info.Size()-4); err != nil {
		return 0, err
	}
	return int64(binary.LittleEndian.Uint32(trailer[:])), nil
}

// decodeSegmentBytes returns the logical bytes of a segment whose physical
// bytes are raw. Plain segments pass through.
func decodeSegmentBytes(path string, raw []byte) ([]byte, error) {
	if !isCompressedSegmentPath(path) {
		return raw, nil
	}
	source := bytes.NewReader(raw)
	reader, err := gzip.NewReader(source)
	if err != nil {
		return nil, &CanonicalCorruptionError{Path: path, Line: 1, Offset: 0, Cause: fmt.Errorf("compressed segment header: %w", err)}
	}
	reader.Multistream(false)
	data, err := io.ReadAll(io.LimitReader(reader, maxLogicalSegmentBytes+1))
	if err != nil {
		return nil, &CanonicalCorruptionError{Path: path, Line: 1, Offset: 0, Cause: fmt.Errorf("compressed segment body: %w", err)}
	}
	if int64(len(data)) > maxLogicalSegmentBytes {
		return nil, &CanonicalCorruptionError{Path: path, Line: 1, Offset: 0, Cause: fmt.Errorf("compressed segment inflates past %d bytes", maxLogicalSegmentBytes)}
	}
	if err := reader.Close(); err != nil {
		return nil, &CanonicalCorruptionError{Path: path, Line: 1, Offset: 0, Cause: fmt.Errorf("compressed segment trailer: %w", err)}
	}
	if source.Len() != 0 {
		return nil, &CanonicalCorruptionError{Path: path, Line: 1, Offset: 0, Cause: fmt.Errorf("compressed segment has %d trailing bytes after its gzip member", source.Len())}
	}
	return data, nil
}

// compressedSegmentMemo keeps the most recently inflated sealed segment so a
// batch of point reads into one compressed segment inflates it once. Keyed by
// physical path + size + mtime: a compressed segment is immutable once
// written, and any replacement changes at least one of the three.
var compressedSegmentMemo struct {
	mu    sync.Mutex
	path  string
	size  int64
	mtime time.Time
	data  []byte
}

func memoizedCompressedSegment(path string, info os.FileInfo) ([]byte, bool) {
	compressedSegmentMemo.mu.Lock()
	defer compressedSegmentMemo.mu.Unlock()
	if compressedSegmentMemo.path == path && compressedSegmentMemo.size == info.Size() && compressedSegmentMemo.mtime.Equal(info.ModTime()) {
		return compressedSegmentMemo.data, true
	}
	return nil, false
}

func rememberCompressedSegment(path string, info os.FileInfo, data []byte) {
	if int64(len(data)) > compressedSegmentMemoMax {
		return
	}
	compressedSegmentMemo.mu.Lock()
	defer compressedSegmentMemo.mu.Unlock()
	compressedSegmentMemo.path = path
	compressedSegmentMemo.size = info.Size()
	compressedSegmentMemo.mtime = info.ModTime()
	compressedSegmentMemo.data = data
}

// readSegmentBytes returns a segment's logical bytes. Callers must treat the
// returned slice as read-only: a compressed segment's bytes may be shared
// with the process memo.
func readSegmentBytes(path string) ([]byte, error) {
	return retryAcrossSwap(func() ([]byte, error) { return readSegmentBytesOnce(path) })
}

// retryAcrossSwap retries a read once when it lost the race between resolving
// a segment and opening it: compaction unlinks <stem>.jsonl right after the
// verified <stem>.jsonl.gz lands, so the second resolve finds the sibling.
func retryAcrossSwap(read func() ([]byte, error)) ([]byte, error) {
	data, err := read()
	if err != nil && errors.Is(err, os.ErrNotExist) {
		return read()
	}
	return data, err
}

func readSegmentBytesOnce(path string) ([]byte, error) {
	resolved, info, err := resolveSegmentPath(path)
	if err != nil {
		return nil, err
	}
	if !isCompressedSegmentPath(resolved) {
		return os.ReadFile(resolved)
	}
	if data, ok := memoizedCompressedSegment(resolved, info); ok {
		return data, nil
	}
	raw, err := os.ReadFile(resolved)
	if err != nil {
		return nil, err
	}
	data, err := decodeSegmentBytes(resolved, raw)
	if err != nil {
		return nil, err
	}
	rememberCompressedSegment(resolved, info, data)
	return data, nil
}

// readRootedSegmentBytes is readSegmentBytes through the rooted regular-file
// guard (no symlinked ancestor, regular file only).
func (e *engine) readRootedSegmentBytes(path, kind string) ([]byte, error) {
	return retryAcrossSwap(func() ([]byte, error) {
		resolved, _, err := resolveSegmentPath(path)
		if err != nil {
			return nil, err
		}
		raw, err := home.ReadRootedRegularFile(e.home, resolved, kind)
		if err != nil {
			return nil, err
		}
		return decodeSegmentBytes(resolved, raw)
	})
}
