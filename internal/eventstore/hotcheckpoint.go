package eventstore

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

const (
	hotCheckpointFileName           = "hot.checkpoint"
	hotCheckpointMagic              = "ESHC0002"
	hotCheckpointMinDelta     int64 = 256 << 10
	hotCheckpointRulesVersion       = 1
)

type hotCheckpointRules struct {
	frame uint64
	rules uint64
}

func currentHotCheckpointRules() hotCheckpointRules {
	return hotCheckpointRules{frame: frameVersion, rules: hotCheckpointRulesVersion}
}

type hotIDView struct {
	path      string
	size      int64
	mtime     time.Time
	hashes    map[string]string
	divergent map[string]struct{}
}

type hotIDCache struct {
	mu      sync.Mutex
	entries map[string]hotIDView
}

var sharedHotIDs hotIDCache

type hotCheckpoint struct {
	segment   string
	size      int64
	frames    int
	hashes    map[string]string
	divergent map[string]struct{}
}

func (e *engine) hotCheckpointPath(family string) string {
	return filepath.Join(e.indexRoot, family, hotCheckpointFileName)
}

func (e *engine) hotIDsFor(path string) (hotIDView, error) {
	return e.hotIDsForRead(path, nil, nil)
}

func (e *engine) hotIDsForRead(path string, read []byte, readInfo os.FileInfo) (hotIDView, error) {
	st, err := os.Stat(path)
	if err != nil {
		return hotIDView{}, err
	}
	key := filepath.Dir(path)
	sharedHotIDs.mu.Lock()
	defer sharedHotIDs.mu.Unlock()
	if view, ok := sharedHotIDs.entries[key]; ok && view.path == path && view.size == st.Size() && view.mtime.Equal(st.ModTime()) {
		return view, nil
	}
	view, ok := hotIDsFromFrameMemo(key, path, st)
	if !ok {
		view, err = e.buildHotIDView(path, st, sameReadBytes(read, readInfo, st))
		if err != nil {
			return hotIDView{}, err
		}
	}
	if view.path == "" {
		delete(sharedHotIDs.entries, key)
		return view, nil
	}
	if sharedHotIDs.entries == nil {
		sharedHotIDs.entries = map[string]hotIDView{}
	}
	sharedHotIDs.entries[key] = view
	return view, nil
}

func hotIDsFromFrameMemo(key, path string, st os.FileInfo) (hotIDView, bool) {
	sharedHotCache.mu.Lock()
	defer sharedHotCache.mu.Unlock()
	entry, ok := sharedHotCache.entries[key]
	if !ok || entry.path != path || entry.size != st.Size() || !entry.mtime.Equal(st.ModTime()) {
		return hotIDView{}, false
	}
	hashes := make(map[string]string, len(entry.byID))
	for id, frame := range entry.byID {
		hashes[id] = frame.Frame.SHA256
	}
	return hotIDView{path: path, size: entry.size, mtime: entry.mtime, hashes: hashes, divergent: entry.divergent}, true
}

func seedHotFrameMemo(key, path string, st os.FileInfo, frames []parsedFrame, divergent map[string]struct{}) {
	byID := make(map[string]parsedFrame, len(frames))
	for _, frame := range frames {
		byID[frame.Frame.ID] = frame
	}
	sharedHotCache.mu.Lock()
	defer sharedHotCache.mu.Unlock()
	if sharedHotCache.entries == nil {
		sharedHotCache.entries = map[string]hotSegmentEntry{}
	}
	sharedHotCache.entries[key] = hotSegmentEntry{path: path, size: st.Size(), mtime: st.ModTime(), byID: byID, divergent: divergent}
}

func sameReadBytes(read []byte, readInfo, st os.FileInfo) []byte {
	if read == nil || readInfo == nil || int64(len(read)) != st.Size() || readInfo.Size() != st.Size() ||
		!readInfo.ModTime().Equal(st.ModTime()) || !os.SameFile(readInfo, st) {
		return nil
	}
	return read
}

func (e *engine) buildHotIDView(path string, st os.FileInfo, data []byte) (hotIDView, error) {
	if data == nil {
		read, err := readSegmentBytes(path)
		if err != nil {
			return hotIDView{}, err
		}
		data = read
	}
	family := filepath.Base(filepath.Dir(path))
	name := logicalSegmentName(path)
	checkpointable := !isCompressedSegmentPath(path)
	hashes := map[string]string{}
	var divergent map[string]struct{}
	start, line := 0, 1
	if checkpointable {
		if checkpoint, ok := e.loadHotCheckpoint(family, name, data); ok {
			hashes = checkpoint.hashes
			divergent = checkpoint.divergent
			start = int(checkpoint.size)
			line = checkpoint.frames + 1
		}
	}
	if start == 0 {
		notifyHotParse(path)
	}
	frames, err := parseSegmentBytesFrom(path, data, start, line, true)
	if err != nil {
		return hotIDView{}, err
	}
	for _, frame := range frames {
		if prev, ok := hashes[frame.Frame.ID]; ok && prev != frame.Frame.SHA256 {
			if divergent == nil {
				divergent = make(map[string]struct{})
			}
			divergent[frame.Frame.ID] = struct{}{}
		}
		hashes[frame.Frame.ID] = frame.Frame.SHA256
	}
	if checkpointable && len(frames) > 0 {
		last := frames[len(frames)-1]
		if last.End-int64(start) >= hotCheckpointMinDelta {
			e.writeHotCheckpoint(family, hotCheckpoint{
				segment:   name,
				size:      last.End,
				frames:    last.Line,
				hashes:    hashes,
				divergent: divergent,
			}, data[:last.End])
		}
	}
	view := hotIDView{hashes: hashes, divergent: divergent}
	if int64(len(data)) != st.Size() {
		return view, nil
	}
	view.path, view.size, view.mtime = path, st.Size(), st.ModTime()
	if start == 0 {
		seedHotFrameMemo(filepath.Dir(path), path, st, frames, divergent)
	}
	return view, nil
}

func hotIDsAppend(path string, size int64, mtime time.Time, frame parsedFrame) {
	key := filepath.Dir(path)
	sharedHotIDs.mu.Lock()
	defer sharedHotIDs.mu.Unlock()
	view, ok := sharedHotIDs.entries[key]
	if !ok || view.path != path || view.size != frame.Offset || frame.End != size || frame.End <= frame.Offset {
		return
	}
	hashes := make(map[string]string, len(view.hashes)+1)
	for id, hash := range view.hashes {
		hashes[id] = hash
	}
	if prev, seen := hashes[frame.Frame.ID]; seen && prev != frame.Frame.SHA256 {
		divergent := make(map[string]struct{}, len(view.divergent)+1)
		for id := range view.divergent {
			divergent[id] = struct{}{}
		}
		divergent[frame.Frame.ID] = struct{}{}
		view.divergent = divergent
	}
	hashes[frame.Frame.ID] = frame.Frame.SHA256
	view.hashes = hashes
	view.size = size
	view.mtime = mtime
	sharedHotIDs.entries[key] = view
}

func invalidateHotIDs(path string) {
	key := filepath.Dir(path)
	sharedHotIDs.mu.Lock()
	defer sharedHotIDs.mu.Unlock()
	if view, ok := sharedHotIDs.entries[key]; ok && view.path == path {
		delete(sharedHotIDs.entries, key)
	}
}

func encodeHotCheckpoint(checkpoint hotCheckpoint, prefix []byte) ([]byte, bool) {
	return encodeHotCheckpointWithRules(checkpoint, prefix, currentHotCheckpointRules())
}

func encodeHotCheckpointWithRules(checkpoint hotCheckpoint, prefix []byte, rules hotCheckpointRules) ([]byte, bool) {
	ids := make([]string, 0, len(checkpoint.hashes))
	for id := range checkpoint.hashes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	prefixSum := sha256.Sum256(prefix)
	buf := make([]byte, 0, 64+len(checkpoint.segment)+len(ids)*(sha256.Size+24))
	buf = append(buf, hotCheckpointMagic...)
	buf = binary.AppendUvarint(buf, rules.frame)
	buf = binary.AppendUvarint(buf, rules.rules)
	buf = binary.AppendUvarint(buf, uint64(len(checkpoint.segment)))
	buf = append(buf, checkpoint.segment...)
	buf = binary.AppendUvarint(buf, uint64(checkpoint.size))
	buf = append(buf, prefixSum[:]...)
	buf = binary.AppendUvarint(buf, uint64(checkpoint.frames))
	buf = binary.AppendUvarint(buf, uint64(len(ids)))
	for _, id := range ids {
		sum, err := hex.DecodeString(checkpoint.hashes[id])
		if err != nil || len(sum) != sha256.Size || hex.EncodeToString(sum) != checkpoint.hashes[id] {
			return nil, false
		}
		buf = binary.AppendUvarint(buf, uint64(len(id)))
		buf = append(buf, id...)
		buf = append(buf, sum...)
		flag := byte(0)
		if _, ok := checkpoint.divergent[id]; ok {
			flag = 1
		}
		buf = append(buf, flag)
	}
	bodySum := sha256.Sum256(buf)
	return append(buf, bodySum[:]...), true
}

func decodeHotCheckpoint(raw []byte) (hotCheckpoint, [sha256.Size]byte, bool) {
	var prefixSum [sha256.Size]byte
	if len(raw) < len(hotCheckpointMagic)+sha256.Size {
		return hotCheckpoint{}, prefixSum, false
	}
	body := raw[:len(raw)-sha256.Size]
	if sum := sha256.Sum256(body); !bytes.Equal(sum[:], raw[len(body):]) {
		return hotCheckpoint{}, prefixSum, false
	}
	if string(body[:len(hotCheckpointMagic)]) != hotCheckpointMagic {
		return hotCheckpoint{}, prefixSum, false
	}
	r := checkpointReader{rest: body[len(hotCheckpointMagic):]}
	if (hotCheckpointRules{frame: r.uvarint(), rules: r.uvarint()}) != currentHotCheckpointRules() || r.bad {
		return hotCheckpoint{}, prefixSum, false
	}
	checkpoint := hotCheckpoint{segment: string(r.bytes(r.uvarint()))}
	checkpoint.size = int64(r.uvarint())
	copy(prefixSum[:], r.bytes(sha256.Size))
	checkpoint.frames = int(r.uvarint())
	count := r.uvarint()
	if r.bad || count > uint64(len(r.rest))/(sha256.Size+3) || checkpoint.size <= 0 || checkpoint.frames <= 0 || count > uint64(checkpoint.frames) {
		return hotCheckpoint{}, prefixSum, false
	}
	checkpoint.hashes = make(map[string]string, count)
	for i := uint64(0); i < count; i++ {
		id := string(r.bytes(r.uvarint()))
		sum := r.bytes(sha256.Size)
		flag := r.bytes(1)
		if r.bad || id == "" || flag[0] > 1 {
			return hotCheckpoint{}, prefixSum, false
		}
		if _, dup := checkpoint.hashes[id]; dup {
			return hotCheckpoint{}, prefixSum, false
		}
		checkpoint.hashes[id] = hex.EncodeToString(sum)
		if flag[0] == 1 {
			if checkpoint.divergent == nil {
				checkpoint.divergent = make(map[string]struct{})
			}
			checkpoint.divergent[id] = struct{}{}
		}
	}
	if len(r.rest) != 0 {
		return hotCheckpoint{}, prefixSum, false
	}
	return checkpoint, prefixSum, true
}

type checkpointReader struct {
	rest []byte
	bad  bool
}

func (r *checkpointReader) uvarint() uint64 {
	if r.bad {
		return 0
	}
	value, n := binary.Uvarint(r.rest)
	if n <= 0 {
		r.bad = true
		return 0
	}
	r.rest = r.rest[n:]
	return value
}

func (r *checkpointReader) bytes(n uint64) []byte {
	if r.bad || n > uint64(len(r.rest)) {
		r.bad = true
		return nil
	}
	out := r.rest[:n]
	r.rest = r.rest[n:]
	return out
}

func (e *engine) loadHotCheckpoint(family, segment string, data []byte) (hotCheckpoint, bool) {
	raw, err := os.ReadFile(e.hotCheckpointPath(family))
	if err != nil {
		return hotCheckpoint{}, false
	}
	checkpoint, prefixSum, ok := decodeHotCheckpoint(raw)
	if !ok || checkpoint.segment != segment || checkpoint.size > int64(len(data)) || data[checkpoint.size-1] != '\n' {
		return hotCheckpoint{}, false
	}
	if sha256.Sum256(data[:checkpoint.size]) != prefixSum {
		return hotCheckpoint{}, false
	}
	return checkpoint, true
}

func (e *engine) writeHotCheckpoint(family string, checkpoint hotCheckpoint, prefix []byte) {
	data, ok := encodeHotCheckpoint(checkpoint, prefix)
	if !ok {
		return
	}
	path := e.hotCheckpointPath(family)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, "."+hotCheckpointFileName+".tmp-*")
	if err != nil {
		return
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err := writeFull(tmp, data); err != nil {
		_ = tmp.Close()
		return
	}
	if err := tmp.Close(); err != nil {
		return
	}
	_ = os.Rename(tmpPath, path)
}
