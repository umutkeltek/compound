package eventstore

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const checkpointSchema = "compound.transition.v0.1"

func checkpointSeed(tb testing.TB, prefix string, from, n, valueSize int, now time.Time) []byte {
	tb.Helper()
	var buf bytes.Buffer
	pad := strings.Repeat("x", valueSize)
	for i := from; i < from+n; i++ {
		id := fmt.Sprintf("tr_%s_%06d", prefix, i)
		body, err := json.Marshal(eventRecord(id, checkpointSchema, now, fmt.Sprintf("v%d-%s", i, pad)))
		if err != nil {
			tb.Fatal(err)
		}
		frame, _, err := buildFrame(id, body)
		if err != nil {
			tb.Fatal(err)
		}
		line, err := encodeFrame(frame)
		if err != nil {
			tb.Fatal(err)
		}
		buf.Write(line)
	}
	return buf.Bytes()
}

func forgetHotMemos(path string) {
	key := filepath.Dir(path)
	sharedHotCache.mu.Lock()
	delete(sharedHotCache.entries, key)
	sharedHotCache.mu.Unlock()
	sharedHotIDs.mu.Lock()
	delete(sharedHotIDs.entries, key)
	sharedHotIDs.mu.Unlock()
}

func checkpointValue(i, valueSize int) string {
	return fmt.Sprintf("v%d-%s", i, strings.Repeat("x", valueSize))
}

type checkpointFixture struct {
	store      *Store
	now        time.Time
	segment    string
	checkpoint string
}

func newCheckpointFixture(t *testing.T, frames int) checkpointFixture {
	t.Helper()
	now := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	store := openConfiguredStore(t, engineConfig{clock: func() time.Time { return now }})
	segment := hotSegmentPath(store, "transition", ingestionDay(now))
	appendFile(t, segment, checkpointSeed(t, "seed", 0, frames, 600, now))
	fx := checkpointFixture{store: store, now: now, segment: segment, checkpoint: store.engine.hotCheckpointPath("transition")}
	putRecord(t, store, "tr_warm_000001", checkpointSchema, now, "warm")
	if _, err := os.Stat(fx.checkpoint); err != nil {
		t.Fatalf("checkpoint not written after cold put: %v", err)
	}
	forgetHotMemos(segment)
	return fx
}

func TestHotCheckpointSkipsFullParseInFreshProcess(t *testing.T) {
	fx := newCheckpointFixture(t, 1000)
	count, restore := installParseCounter(t)
	defer restore()

	for i := 0; i < 5; i++ {
		id := fmt.Sprintf("tr_after_%06d", i)
		if result := putRecord(t, fx.store, id, checkpointSchema, fx.now, "after"); !result.Created {
			t.Fatalf("put %s not created", id)
		}
		forgetHotMemos(fx.segment)
	}
	if got := count(fx.segment); got != 0 {
		t.Fatalf("full parses with a valid checkpoint = %d, want 0", got)
	}

	result, err := fx.store.PutJSON("tr_seed_000010", eventRecord("tr_seed_000010", checkpointSchema, fx.now, checkpointValue(10, 600)), "  ")
	if err != nil || result.Created {
		t.Fatalf("same-content put of a checkpointed id: created=%v err=%v, want not created", result.Created, err)
	}
	forgetHotMemos(fx.segment)
	if _, err := fx.store.PutJSON("tr_seed_000010", eventRecord("tr_seed_000010", checkpointSchema, fx.now, "different"), "  "); !errors.Is(err, ErrIDConflict) {
		t.Fatalf("different-content put of a checkpointed id: err=%v, want ErrIDConflict", err)
	}
	forgetHotMemos(fx.segment)
	result, err = fx.store.PutJSON("tr_after_000002", eventRecord("tr_after_000002", checkpointSchema, fx.now, "after"), "  ")
	if err != nil || result.Created {
		t.Fatalf("same-content put of a delta id: created=%v err=%v, want not created", result.Created, err)
	}
	forgetHotMemos(fx.segment)
	if _, err := fx.store.PutJSON("tr_after_000002", eventRecord("tr_after_000002", checkpointSchema, fx.now, "other"), "  "); !errors.Is(err, ErrIDConflict) {
		t.Fatalf("different-content put of a delta id: err=%v, want ErrIDConflict", err)
	}
	if got := count(fx.segment); got != 0 {
		t.Fatalf("full parses after duplicate checks = %d, want 0", got)
	}
	frames := strictSegmentFrames(t, fx.store.engine.segRoot)
	if len(frames) != 1000+1+5 {
		t.Fatalf("segment frames = %d, want %d", len(frames), 1006)
	}
}

func TestHotCheckpointIgnoredWhenSegmentPrefixChanges(t *testing.T) {
	fx := newCheckpointFixture(t, 1000)
	data, err := os.ReadFile(fx.segment)
	if err != nil {
		t.Fatal(err)
	}
	cut := bytes.Index(data, []byte("tr_seed_000500"))
	cut = bytes.LastIndexByte(data[:cut], '\n') + 1
	replacement := append(append([]byte{}, data[:cut]...), checkpointSeed(t, "seed", 500, 600, 700, fx.now)...)
	if err := os.WriteFile(fx.segment, replacement, 0o644); err != nil {
		t.Fatal(err)
	}
	count, restore := installParseCounter(t)
	defer restore()

	if _, err := fx.store.PutJSON("tr_seed_000700", eventRecord("tr_seed_000700", checkpointSchema, fx.now, checkpointValue(700, 600)), "  "); !errors.Is(err, ErrIDConflict) {
		t.Fatalf("put against rewritten prefix: err=%v, want ErrIDConflict from the new bytes", err)
	}
	if got := count(fx.segment); got != 1 {
		t.Fatalf("full parses after a prefix rewrite = %d, want 1", got)
	}
	forgetHotMemos(fx.segment)
	result, err := fx.store.PutJSON("tr_seed_000700", eventRecord("tr_seed_000700", checkpointSchema, fx.now, checkpointValue(700, 700)), "  ")
	if err != nil || result.Created {
		t.Fatalf("same-content put after rewrite: created=%v err=%v", result.Created, err)
	}
	if got := count(fx.segment); got != 1 {
		t.Fatalf("checkpoint rebuilt after rewrite was not reused: full parses = %d, want 1", got)
	}
}

func TestHotCheckpointIgnoredWhenSegmentTruncated(t *testing.T) {
	fx := newCheckpointFixture(t, 1000)
	data, err := os.ReadFile(fx.segment)
	if err != nil {
		t.Fatal(err)
	}
	cut := bytes.Index(data, []byte("tr_seed_000400"))
	cut = bytes.LastIndexByte(data[:cut], '\n') + 1
	if err := os.WriteFile(fx.segment, data[:cut], 0o644); err != nil {
		t.Fatal(err)
	}
	count, restore := installParseCounter(t)
	defer restore()

	result := putRecord(t, fx.store, "tr_seed_000900", checkpointSchema, fx.now, "fresh")
	if !result.Created {
		t.Fatal("id removed by truncation was reported present from a stale checkpoint")
	}
	if got := count(fx.segment); got != 1 {
		t.Fatalf("full parses after truncation = %d, want 1", got)
	}
}

func TestHotCheckpointDamagedFileFallsBackToFullParse(t *testing.T) {
	cases := map[string]func([]byte) []byte{
		"garbage":   func([]byte) []byte { return []byte("not a checkpoint") },
		"empty":     func([]byte) []byte { return nil },
		"truncated": func(raw []byte) []byte { return raw[:len(raw)/2] },
		"bit flip": func(raw []byte) []byte {
			out := append([]byte{}, raw...)
			out[len(out)/2] ^= 0x01
			return out
		},
	}
	for name, damage := range cases {
		t.Run(name, func(t *testing.T) {
			fx := newCheckpointFixture(t, 1000)
			raw, err := os.ReadFile(fx.checkpoint)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(fx.checkpoint, damage(raw), 0o644); err != nil {
				t.Fatal(err)
			}
			count, restore := installParseCounter(t)
			defer restore()
			if _, err := fx.store.PutJSON("tr_seed_000003", eventRecord("tr_seed_000003", checkpointSchema, fx.now, "different"), "  "); !errors.Is(err, ErrIDConflict) {
				t.Fatalf("conflict with damaged checkpoint: err=%v, want ErrIDConflict", err)
			}
			if got := count(fx.segment); got != 1 {
				t.Fatalf("full parses with damaged checkpoint = %d, want 1", got)
			}
			forgetHotMemos(fx.segment)
			putRecord(t, fx.store, "tr_new_000001", checkpointSchema, fx.now, "new")
			if got := count(fx.segment); got != 1 {
				t.Fatalf("rebuilt checkpoint was not reused: full parses = %d, want 1", got)
			}
		})
	}
}

func TestHotCheckpointForOtherSegmentIsIgnored(t *testing.T) {
	fx := newCheckpointFixture(t, 1000)
	data, err := os.ReadFile(fx.segment)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := fx.store.engine.loadHotCheckpoint("transition", logicalSegmentName(fx.segment), data); !ok {
		t.Fatal("checkpoint for the current segment was rejected")
	}
	if _, ok := fx.store.engine.loadHotCheckpoint("transition", "2026-12-15.jsonl", data); ok {
		t.Fatal("checkpoint was accepted for a different segment name")
	}
}

func TestHotCheckpointFromOtherFrameRulesFallsBackToFullParse(t *testing.T) {
	current := currentHotCheckpointRules()
	cases := map[string]hotCheckpointRules{
		"rules version": {frame: current.frame, rules: current.rules + 1},
		"frame version": {frame: current.frame + 1, rules: current.rules},
	}
	for name, rules := range cases {
		t.Run(name, func(t *testing.T) {
			fx := newCheckpointFixture(t, 1000)
			raw, err := os.ReadFile(fx.checkpoint)
			if err != nil {
				t.Fatal(err)
			}
			decoded, _, ok := decodeHotCheckpoint(raw)
			if !ok {
				t.Fatal("current checkpoint did not decode")
			}
			data, err := os.ReadFile(fx.segment)
			if err != nil {
				t.Fatal(err)
			}
			foreign, ok := encodeHotCheckpointWithRules(decoded, data[:decoded.size], rules)
			if !ok {
				t.Fatal("encode refused the checkpoint")
			}
			if _, _, ok := decodeHotCheckpoint(foreign); ok {
				t.Fatal("decode accepted a checkpoint from other frame rules")
			}
			if err := os.WriteFile(fx.checkpoint, foreign, 0o644); err != nil {
				t.Fatal(err)
			}
			count, restore := installParseCounter(t)
			defer restore()
			if _, err := fx.store.PutJSON("tr_seed_000003", eventRecord("tr_seed_000003", checkpointSchema, fx.now, "different"), "  "); !errors.Is(err, ErrIDConflict) {
				t.Fatalf("conflict with foreign-rules checkpoint: err=%v, want ErrIDConflict", err)
			}
			if got := count(fx.segment); got != 1 {
				t.Fatalf("full parses with a checkpoint from other frame rules = %d, want 1", got)
			}
			rebuilt, err := os.ReadFile(fx.checkpoint)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, ok := decodeHotCheckpoint(rebuilt); !ok {
				t.Fatal("checkpoint was not rebuilt under the current frame rules")
			}
		})
	}
}

func TestHotCheckpointTornTailStillRepaired(t *testing.T) {
	fx := newCheckpointFixture(t, 1000)
	torn := frameLine(t, "tr_torn_000001", checkpointSchema, fx.now, "torn")
	appendFile(t, fx.segment, torn[:len(torn)/2])
	before, err := os.Stat(fx.segment)
	if err != nil {
		t.Fatal(err)
	}

	putRecord(t, fx.store, "tr_after_torn_01", checkpointSchema, fx.now, "after")

	data, err := os.ReadFile(fx.segment)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("tr_torn_000001")) {
		t.Fatal("torn final frame survived the put")
	}
	if !bytes.HasSuffix(data, []byte("\n")) || int64(len(data)) >= before.Size()+int64(len(torn)) {
		t.Fatalf("segment not repaired before append: size %d", len(data))
	}
	frames := strictSegmentFrames(t, fx.store.engine.segRoot)
	if len(frames) != 1000+2 || frames[len(frames)-1].ID != "tr_after_torn_01" {
		t.Fatalf("frames after repair = %d, last %q", len(frames), frames[len(frames)-1].ID)
	}
}

func TestHotCheckpointDeltaCorruptionReportsSameError(t *testing.T) {
	fx := newCheckpointFixture(t, 1000)
	appendFile(t, fx.segment, []byte("{\"frame_version\":\"broken\"}\n"))
	appendFile(t, fx.segment, frameLine(t, "tr_tail_000001", checkpointSchema, fx.now, "tail"))

	_, withCheckpoint := fx.store.PutJSON("tr_new_000001", eventRecord("tr_new_000001", checkpointSchema, fx.now, "new"), "  ")
	var corruption *CanonicalCorruptionError
	if !errors.As(withCheckpoint, &corruption) {
		t.Fatalf("delta corruption with checkpoint: err=%v, want CanonicalCorruptionError", withCheckpoint)
	}
	if corruption.Line != 1000+2 {
		t.Fatalf("corruption line = %d, want %d", corruption.Line, 1002)
	}

	if err := os.Remove(fx.checkpoint); err != nil {
		t.Fatal(err)
	}
	forgetHotMemos(fx.segment)
	_, withoutCheckpoint := fx.store.PutJSON("tr_new_000001", eventRecord("tr_new_000001", checkpointSchema, fx.now, "new"), "  ")
	if withoutCheckpoint == nil || withoutCheckpoint.Error() != withCheckpoint.Error() {
		t.Fatalf("errors differ:\n with checkpoint: %v\n without:         %v", withCheckpoint, withoutCheckpoint)
	}
}

func TestHotCheckpointPrefixCorruptionIsNotHidden(t *testing.T) {
	fx := newCheckpointFixture(t, 1000)
	data, err := os.ReadFile(fx.segment)
	if err != nil {
		t.Fatal(err)
	}
	at := bytes.Index(data, []byte("tr_seed_000100"))
	data[at+len("tr_seed_000100")+20] ^= 0x01
	if err := os.WriteFile(fx.segment, data, 0o644); err != nil {
		t.Fatal(err)
	}
	_, withCheckpoint := fx.store.PutJSON("tr_new_000001", eventRecord("tr_new_000001", checkpointSchema, fx.now, "new"), "  ")
	var corruption *CanonicalCorruptionError
	if !errors.As(withCheckpoint, &corruption) {
		t.Fatalf("prefix corruption with checkpoint present: err=%v, want CanonicalCorruptionError", withCheckpoint)
	}
	if err := os.Remove(fx.checkpoint); err != nil {
		t.Fatal(err)
	}
	forgetHotMemos(fx.segment)
	_, withoutCheckpoint := fx.store.PutJSON("tr_new_000001", eventRecord("tr_new_000001", checkpointSchema, fx.now, "new"), "  ")
	if withoutCheckpoint == nil || withoutCheckpoint.Error() != withCheckpoint.Error() {
		t.Fatalf("errors differ:\n with checkpoint: %v\n without:         %v", withCheckpoint, withoutCheckpoint)
	}
}

func TestHotCheckpointKeepsDivergentIDs(t *testing.T) {
	now := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	store := openConfiguredStore(t, engineConfig{clock: func() time.Time { return now }})
	segment := hotSegmentPath(store, "transition", ingestionDay(now))
	appendFile(t, segment, frameLine(t, "tr_split_000001", checkpointSchema, now, "first"))
	appendFile(t, segment, frameLine(t, "tr_split_000001", checkpointSchema, now, "second"))
	appendFile(t, segment, checkpointSeed(t, "seed", 0, 1000, 600, now))
	putRecord(t, store, "tr_warm_000001", checkpointSchema, now, "warm")
	if _, err := os.Stat(store.engine.hotCheckpointPath("transition")); err != nil {
		t.Fatalf("checkpoint not written: %v", err)
	}
	count, restore := installParseCounter(t)
	defer restore()
	for _, value := range []string{"first", "second"} {
		forgetHotMemos(segment)
		if _, err := store.PutJSON("tr_split_000001", eventRecord("tr_split_000001", checkpointSchema, now, value), "  "); !errors.Is(err, ErrIDConflict) {
			t.Fatalf("divergent id with value %q: err=%v, want ErrIDConflict", value, err)
		}
	}
	if got := count(segment); got != 0 {
		t.Fatalf("full parses = %d, want 0 (divergent set must come from the checkpoint)", got)
	}
}

func TestHotCheckpointEncodingRejectsDamage(t *testing.T) {
	prefix := []byte("line-one\nline-two\n")
	checkpoint := hotCheckpoint{
		segment: "2026-12-14.jsonl",
		size:    int64(len(prefix)),
		frames:  3,
		hashes: map[string]string{
			"tr_a": strings.Repeat("ab", 32),
			"tr_b": strings.Repeat("cd", 32),
		},
		divergent: map[string]struct{}{"tr_b": {}},
	}
	raw, ok := encodeHotCheckpoint(checkpoint, prefix)
	if !ok {
		t.Fatal("encode refused a valid checkpoint")
	}
	got, _, ok := decodeHotCheckpoint(raw)
	if !ok || got.segment != checkpoint.segment || got.size != checkpoint.size || got.frames != checkpoint.frames || len(got.hashes) != 2 || got.hashes["tr_b"] != checkpoint.hashes["tr_b"] || len(got.divergent) != 1 {
		t.Fatalf("round trip mismatch: %+v ok=%v", got, ok)
	}
	for n := 0; n < len(raw); n++ {
		if _, _, ok := decodeHotCheckpoint(raw[:n]); ok {
			t.Fatalf("decode accepted a %d-byte truncation", n)
		}
	}
	for i := range raw {
		flipped := append([]byte{}, raw...)
		flipped[i] ^= 0x40
		if _, _, ok := decodeHotCheckpoint(flipped); ok {
			t.Fatalf("decode accepted a flipped byte at %d", i)
		}
	}
	checkpoint.hashes["tr_a"] = strings.Repeat("AB", 32)
	if _, ok := encodeHotCheckpoint(checkpoint, prefix); ok {
		t.Fatal("encode accepted a non-canonical hash")
	}
}

func BenchmarkPutFreshProcessRealisticHotSegment(b *testing.B) {
	for _, mode := range []string{"checkpoint", "no-checkpoint"} {
		b.Run(mode, func(b *testing.B) {
			now := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
			store, err := openWithConfig(b.TempDir(), engineConfig{clock: func() time.Time { return now }})
			if err != nil {
				b.Fatal(err)
			}
			segment := hotSegmentPath(store, "transition", ingestionDay(now))
			if err := os.MkdirAll(filepath.Dir(segment), 0o755); err != nil {
				b.Fatal(err)
			}
			if err := os.WriteFile(segment, checkpointSeed(b, "seed", 0, 8000, 600, now), 0o644); err != nil {
				b.Fatal(err)
			}
			checkpoint := store.engine.hotCheckpointPath("transition")
			if _, err := store.PutJSON("tr_bench_warm", eventRecord("tr_bench_warm", checkpointSchema, now, "warm"), "  "); err != nil {
				b.Fatal(err)
			}
			b.ResetTimer()
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				forgetHotMemos(segment)
				if mode == "no-checkpoint" {
					_ = os.Remove(checkpoint)
				}
				b.StartTimer()
				id := fmt.Sprintf("tr_bench_fresh_%07d", i)
				if _, err := store.PutJSON(id, eventRecord(id, checkpointSchema, now, fmt.Sprintf("v%d", i)), "  "); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
