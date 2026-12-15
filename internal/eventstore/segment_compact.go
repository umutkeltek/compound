package eventstore

// Sealed segment compaction: <stem>.jsonl -> <stem>.jsonl.gz in place.
//
// Seal rule (the store's own): a family's newest segment (index 0 in
// familySegments order) is the only one the write path appends to or repairs.
// Every other segment is sealed. Compaction touches only sealed segments whose
// ingestion day is strictly before the cutoff day, never today's.
//
// Crash safety, step by step:
//  1. Read the plain bytes, SHA-256 them, gzip them into a dot-prefixed temp
//     file (a name no reader parses as a segment), copy the plain mtime onto
//     it, fsync it.
//  2. Verify: inflate the temp file and require the same length and SHA-256.
//  3. Under the family append lock, re-list the family, re-check that the
//     segment is still sealed, unchanged (same file, size, mtime) and has no
//     compressed sibling; journal the intent; rename the temp into
//     <stem>.jsonl.gz; fsync the directory; remove <stem>.jsonl; fsync the
//     directory; journal the commit.
//
// A crash before the rename leaves only a stale temp file: the next run
// removes it (one compaction runs at a time, held by .compact.lock, so a temp
// seen at start is always stale). A crash between rename and remove leaves a
// plain+compressed pair: readers fail closed on it, and the next run's
// recovery pass re-verifies the pair under the family lock and finishes
// (removes the plain file) when the compressed content is identical, or rolls
// back (removes the compressed file) when it is not.

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	// MinSegmentCompactionAge is the floor the engine enforces regardless of
	// caller policy: today's segment can never become eligible.
	MinSegmentCompactionAge = 48 * time.Hour

	// SegmentCompactionCodec names the on-disk codec for receipts.
	SegmentCompactionCodec = "gzip"

	segmentCompactionLockName = ".compact.lock"
	segmentCompactionTempMark = ".compact-tmp-"
)

// Compaction actions and phases, as recorded in steps and receipts.
const (
	SegmentCompactionActionCompress = "compress"
	SegmentCompactionActionFinish   = "finish_interrupted"
	SegmentCompactionActionRollback = "rollback_interrupted"
	SegmentCompactionActionTemp     = "remove_stale_temp"

	SegmentCompactionPhasePlanned   = "planned"
	SegmentCompactionPhaseIntent    = "intent"
	SegmentCompactionPhaseCommitted = "committed"
	SegmentCompactionPhaseSkipped   = "skipped"
	SegmentCompactionPhaseFailed    = "failed"
)

// SegmentCompactionOptions configures one compaction run.
type SegmentCompactionOptions struct {
	// OlderThan: a segment is eligible when its ingestion day is strictly
	// before the UTC day of Now-OlderThan. Must be >= MinSegmentCompactionAge.
	OlderThan time.Duration
	Now       time.Time
	// DryRun changes no byte under the home. It still compresses each
	// candidate into a byte counter so BytesAfter is exact, not estimated.
	DryRun bool
	// Workers bounds concurrent compressions (default: min(4, NumCPU/2)).
	Workers int
	// Journal, when set, must make each step durable before returning. A
	// mutating step is journaled at intent BEFORE its first mutation and at
	// committed after it; a journal error stops the run before the mutation.
	Journal func(SegmentCompactionStep) error
}

// SegmentCompactionStep is one planned or applied action on one segment.
type SegmentCompactionStep struct {
	Family          string `json:"family"`
	Segment         string `json:"segment"`
	Action          string `json:"action"`
	Phase           string `json:"phase"`
	PlainBytes      int64  `json:"plain_bytes,omitempty"`
	CompressedBytes int64  `json:"compressed_bytes,omitempty"`
	SHA256          string `json:"sha256,omitempty"`
	Reason          string `json:"reason,omitempty"`
}

// SegmentCompactionReport summarizes one run. BytesBefore/BytesAfter cover
// the segments this run compresses (or would compress, on a dry run).
type SegmentCompactionReport struct {
	Home                   string                  `json:"home"`
	DryRun                 bool                    `json:"dry_run"`
	Codec                  string                  `json:"codec"`
	OlderThan              string                  `json:"older_than"`
	CutoffDay              string                  `json:"cutoff_day"`
	Families               int                     `json:"families"`
	Eligible               int                     `json:"eligible"`
	Compressed             int                     `json:"compressed"`
	BytesBefore            int64                   `json:"bytes_before"`
	BytesAfter             int64                   `json:"bytes_after"`
	AlreadyCompressed      int                     `json:"already_compressed"`
	AlreadyCompressedBytes int64                   `json:"already_compressed_bytes"`
	SkippedOpen            int                     `json:"skipped_open"`
	SkippedRecent          int                     `json:"skipped_recent"`
	Recovered              int                     `json:"recovered"`
	Steps                  []SegmentCompactionStep `json:"steps"`
}

// CompactSegments compresses sealed segments older than opts.OlderThan in
// place. See the file comment for the seal rule and crash-safety protocol.
func (s *Store) CompactSegments(opts SegmentCompactionOptions) (SegmentCompactionReport, error) {
	return s.engine.compactSegments(opts)
}

type compactionCandidate struct {
	family string
	dir    string
	seg    segmentFile
}

func (e *engine) compactSegments(opts SegmentCompactionOptions) (SegmentCompactionReport, error) {
	if opts.OlderThan < MinSegmentCompactionAge {
		return SegmentCompactionReport{}, fmt.Errorf("segment compaction: older-than %s is below the %s floor", opts.OlderThan, MinSegmentCompactionAge)
	}
	if opts.Now.IsZero() {
		return SegmentCompactionReport{}, fmt.Errorf("segment compaction: Now is required")
	}
	if !e.localFS {
		return SegmentCompactionReport{}, fmt.Errorf("segment compaction: refusing non-local filesystem %s", e.fsType)
	}
	cutoff := ingestionDay(opts.Now.Add(-opts.OlderThan))
	today := ingestionDay(opts.Now)
	report := SegmentCompactionReport{
		Home: e.home, DryRun: opts.DryRun, Codec: SegmentCompactionCodec,
		OlderThan: opts.OlderThan.String(), CutoffDay: cutoff, Steps: []SegmentCompactionStep{},
	}
	if _, err := os.Stat(e.segRoot); errors.Is(err, os.ErrNotExist) {
		return report, nil
	} else if err != nil {
		return report, err
	}
	release, err := acquireCompactionLock(e.segRoot, opts.DryRun)
	if err != nil {
		return report, err
	}
	defer release()

	families, err := e.segmentFamilies()
	if err != nil {
		return report, err
	}
	sort.Strings(families)
	report.Families = len(families)
	var journalMu sync.Mutex
	journal := func(step SegmentCompactionStep) error {
		if opts.Journal == nil {
			return nil
		}
		journalMu.Lock() // workers journal concurrently; the sink need not be safe
		defer journalMu.Unlock()
		return opts.Journal(step)
	}

	var candidates []compactionCandidate
	for _, family := range families {
		dir := filepath.Join(e.segRoot, family)
		recovery, err := e.recoverFamilyCompaction(family, dir, opts.DryRun, journal)
		report.Steps = append(report.Steps, recovery...)
		for _, step := range recovery {
			if step.Phase == SegmentCompactionPhaseCommitted {
				report.Recovered++
			}
		}
		if err != nil {
			return report, err
		}
		segments, conflicts, err := listFamilySegments(dir)
		if err != nil {
			return report, err
		}
		pending := make(map[string]bool, len(conflicts))
		for _, conflict := range conflicts { // only on a dry run: apply resolved them above
			pending[logicalSegmentPath(conflict.Plain)] = true
		}
		for index, seg := range segments {
			if seg.compressed {
				report.AlreadyCompressed++
				if info, err := os.Stat(seg.path); err == nil {
					report.AlreadyCompressedBytes += info.Size()
				}
				continue
			}
			if seg.day >= cutoff || seg.day == today {
				report.SkippedRecent++
				continue
			}
			if index == 0 {
				report.SkippedOpen++ // the family's append/repair target
				continue
			}
			if pending[seg.path] {
				continue
			}
			candidates = append(candidates, compactionCandidate{family: family, dir: dir, seg: seg})
		}
	}
	report.Eligible = len(candidates)

	workers := opts.Workers
	if workers <= 0 {
		workers = runtime.NumCPU() / 2
		if workers > 4 {
			workers = 4
		}
	}
	if workers < 1 {
		workers = 1
	}
	steps := make([]SegmentCompactionStep, len(candidates))
	errs := make([]error, len(candidates))
	jobs := make(chan int)
	var stop sync.Once
	stopped := make(chan struct{})
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				steps[i], errs[i] = e.compactOne(candidates[i], opts.DryRun, journal)
				if errs[i] != nil {
					stop.Do(func() { close(stopped) })
				}
			}
		}()
	}
dispatch:
	for i := range candidates {
		select {
		case <-stopped:
			break dispatch
		case jobs <- i:
		}
	}
	close(jobs)
	wg.Wait()

	var firstErr error
	for i := range candidates {
		step := steps[i]
		if step.Action == "" {
			continue // never dispatched after a failure
		}
		report.Steps = append(report.Steps, step)
		if errs[i] != nil && firstErr == nil {
			firstErr = errs[i]
		}
		switch step.Phase {
		case SegmentCompactionPhaseCommitted, SegmentCompactionPhasePlanned:
			report.BytesBefore += step.PlainBytes
			report.BytesAfter += step.CompressedBytes
			if step.Phase == SegmentCompactionPhaseCommitted {
				report.Compressed++
			}
		}
	}
	return report, firstErr
}

// acquireCompactionLock makes compaction single-run per home: a second run
// refuses instead of racing (and instead of mistaking the first run's
// in-flight temp files for stale ones).
//
// A dry run writes nothing, not even the lock file: it locks an existing one
// (refusing while an apply runs) and proceeds unlocked when none exists yet.
func acquireCompactionLock(segRoot string, dryRun bool) (func(), error) {
	flags := os.O_CREATE | os.O_RDWR
	if dryRun {
		flags = os.O_RDONLY
	}
	file, err := os.OpenFile(filepath.Join(segRoot, segmentCompactionLockName), flags, 0o644)
	if dryRun && errors.Is(err, os.ErrNotExist) {
		return func() {}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("open segment compaction lock: %w", err)
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("segment compaction: another compaction run holds %s", file.Name())
		}
		return nil, fmt.Errorf("lock segment compaction: %w", err)
	}
	return func() {
		_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
		_ = file.Close()
	}, nil
}

// recoverFamilyCompaction removes stale temp files and resolves every
// plain+compressed pair a crashed run left behind, under the family lock.
func (e *engine) recoverFamilyCompaction(family, dir string, dryRun bool, journal func(SegmentCompactionStep) error) ([]SegmentCompactionStep, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var temps []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasPrefix(entry.Name(), ".") && strings.Contains(entry.Name(), segmentCompactionTempMark) {
			temps = append(temps, filepath.Join(dir, entry.Name()))
		}
	}
	_, conflicts, err := listFamilySegments(dir)
	if err != nil {
		return nil, err
	}
	if len(temps) == 0 && len(conflicts) == 0 {
		return nil, nil
	}
	var steps []SegmentCompactionStep
	if dryRun {
		for _, temp := range temps {
			steps = append(steps, SegmentCompactionStep{Family: family, Segment: e.relUnderEvents(temp), Action: SegmentCompactionActionTemp, Phase: SegmentCompactionPhasePlanned})
		}
		for _, conflict := range conflicts {
			steps = append(steps, SegmentCompactionStep{Family: family, Segment: e.logicalSegmentRel(conflict.Plain), Action: SegmentCompactionActionFinish, Phase: SegmentCompactionPhasePlanned, Reason: "plain and compressed both present; apply re-verifies and finishes or rolls back"})
		}
		return steps, nil
	}

	lock, err := e.appendShards.acquire(family)
	if err != nil {
		return nil, err
	}
	defer func() { _ = e.appendShards.release(family, lock) }()

	for _, temp := range temps {
		step := SegmentCompactionStep{Family: family, Segment: e.relUnderEvents(temp), Action: SegmentCompactionActionTemp, Phase: SegmentCompactionPhaseIntent}
		if err := journal(step); err != nil {
			return steps, err
		}
		if err := os.Remove(temp); err != nil && !errors.Is(err, os.ErrNotExist) {
			return steps, err
		}
		step.Phase = SegmentCompactionPhaseCommitted
		if err := journal(step); err != nil {
			return steps, err
		}
		steps = append(steps, step)
	}
	if len(temps) > 0 {
		if err := syncDirectory(dir); err != nil {
			return steps, err
		}
	}
	// Re-list under the lock: the pair set is what it is now, not what the
	// lockless pre-scan saw.
	_, conflicts, err = listFamilySegments(dir)
	if err != nil {
		return steps, err
	}
	for _, conflict := range conflicts {
		step, err := e.resolveCompactionConflict(family, dir, conflict, journal)
		steps = append(steps, step)
		if err != nil {
			return steps, err
		}
	}
	return steps, nil
}

func (e *engine) resolveCompactionConflict(family, dir string, conflict *SegmentConflictError, journal func(SegmentCompactionStep) error) (SegmentCompactionStep, error) {
	step := SegmentCompactionStep{Family: family, Segment: e.logicalSegmentRel(conflict.Plain)}
	plain, err := os.ReadFile(conflict.Plain)
	if err != nil {
		step.Action, step.Phase, step.Reason = SegmentCompactionActionFinish, SegmentCompactionPhaseFailed, err.Error()
		return step, err
	}
	step.PlainBytes = int64(len(plain))
	step.SHA256 = contentHash(plain)
	victim := conflict.Compressed
	step.Action = SegmentCompactionActionRollback
	raw, readErr := os.ReadFile(conflict.Compressed)
	if readErr == nil {
		step.CompressedBytes = int64(len(raw))
		if logical, decodeErr := decodeSegmentBytes(conflict.Compressed, raw); decodeErr != nil {
			step.Reason = "compressed copy does not decode: " + decodeErr.Error()
		} else if len(logical) != len(plain) || contentHash(logical) != step.SHA256 {
			step.Reason = "compressed copy differs from the plain segment"
		} else {
			victim = conflict.Plain
			step.Action = SegmentCompactionActionFinish
			step.Reason = "compressed copy verified identical"
		}
	} else if !errors.Is(readErr, os.ErrNotExist) {
		step.Phase, step.Reason = SegmentCompactionPhaseFailed, readErr.Error()
		return step, readErr
	}
	step.Phase = SegmentCompactionPhaseIntent
	if err := journal(step); err != nil {
		return step, err
	}
	if err := os.Remove(victim); err != nil && !errors.Is(err, os.ErrNotExist) {
		step.Phase, step.Reason = SegmentCompactionPhaseFailed, err.Error()
		_ = journal(step)
		return step, err
	}
	if err := syncDirectory(dir); err != nil {
		step.Phase, step.Reason = SegmentCompactionPhaseFailed, err.Error()
		_ = journal(step)
		return step, err
	}
	step.Phase = SegmentCompactionPhaseCommitted
	return step, journal(step)
}

func (e *engine) relUnderEvents(path string) string {
	rel, err := filepath.Rel(e.eventsDir, path)
	if err != nil {
		return path
	}
	return rel
}

// compactOne prepares (compress + verify) without any lock, then commits
// under the family lock after re-checking the seal and the source identity.
func (e *engine) compactOne(c compactionCandidate, dryRun bool, journal func(SegmentCompactionStep) error) (SegmentCompactionStep, error) {
	step := SegmentCompactionStep{Family: c.family, Segment: e.logicalSegmentRel(c.seg.path), Action: SegmentCompactionActionCompress}
	fail := func(err error) (SegmentCompactionStep, error) {
		step.Phase, step.Reason = SegmentCompactionPhaseFailed, err.Error()
		return step, fmt.Errorf("compact %s: %w", step.Segment, err)
	}
	before, err := os.Stat(c.seg.path)
	if err != nil {
		return fail(err)
	}
	plain, err := os.ReadFile(c.seg.path)
	if err != nil {
		return fail(err)
	}
	if int64(len(plain)) != before.Size() {
		return fail(fmt.Errorf("segment changed while reading"))
	}
	// A sealed segment that does not parse is corruption to surface, not
	// something to freeze inside a compressed file.
	if _, err := parseSegmentBytes(c.seg.path, plain, false); err != nil {
		return fail(err)
	}
	step.PlainBytes = int64(len(plain))
	step.SHA256 = contentHash(plain)

	if dryRun {
		counter := &countingWriter{}
		if err := gzipInto(counter, plain); err != nil {
			return fail(err)
		}
		step.CompressedBytes = counter.n
		step.Phase = SegmentCompactionPhasePlanned
		return step, nil
	}

	target := c.seg.path + ".gz"
	tmp, err := os.CreateTemp(c.dir, "."+filepath.Base(target)+segmentCompactionTempMark+"*")
	if err != nil {
		return fail(err)
	}
	tmpPath := tmp.Name()
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(before.Mode().Perm()); err != nil {
		_ = tmp.Close()
		return fail(err)
	}
	if err := gzipInto(tmp, plain); err != nil {
		_ = tmp.Close()
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		return fail(err)
	}
	// Carry the plain mtime: index provenance, .verified memos and age-based
	// retention keep describing the same sealed segment.
	if err := os.Chtimes(tmpPath, before.ModTime(), before.ModTime()); err != nil {
		return fail(err)
	}
	if err := syncFile(tmpPath); err != nil {
		return fail(err)
	}
	raw, err := os.ReadFile(tmpPath)
	if err != nil {
		return fail(err)
	}
	logical, err := decodeSegmentBytes(target, raw)
	if err != nil {
		return fail(fmt.Errorf("verify compressed copy: %w", err))
	}
	if len(logical) != len(plain) || contentHash(logical) != step.SHA256 {
		return fail(fmt.Errorf("verify compressed copy: content differs from the plain segment"))
	}
	step.CompressedBytes = int64(len(raw))

	lock, err := e.appendShards.acquire(c.family)
	if err != nil {
		return fail(err)
	}
	defer func() { _ = e.appendShards.release(c.family, lock) }()

	if reason, err := e.stillCompactable(c, before); err != nil {
		return fail(err)
	} else if reason != "" {
		step.Phase, step.Reason = SegmentCompactionPhaseSkipped, reason
		return step, nil
	}
	step.Phase = SegmentCompactionPhaseIntent
	if err := journal(step); err != nil {
		return fail(fmt.Errorf("durable intent receipt: %w", err))
	}
	publication, err := e.lockSegmentPublication(c.dir, syscall.LOCK_EX)
	if err != nil {
		return fail(err)
	}
	defer publication.Close()
	if err := os.Rename(tmpPath, target); err != nil {
		return fail(err)
	}
	committed = true
	if e.onPublication != nil {
		e.onPublication(c.dir, true)
	}
	if err := syncDirectory(c.dir); err != nil {
		return fail(err)
	}
	if err := os.Remove(c.seg.path); err != nil {
		return fail(err)
	}
	if err := syncDirectory(c.dir); err != nil {
		return fail(err)
	}
	step.Phase = SegmentCompactionPhaseCommitted
	if err := journal(step); err != nil {
		return step, fmt.Errorf("compact %s: committed but receipt write failed: %w", step.Segment, err)
	}
	return step, nil
}

// stillCompactable re-checks, under the family lock, everything the lockless
// prepare phase assumed. A non-empty reason skips the segment safely.
func (e *engine) stillCompactable(c compactionCandidate, before os.FileInfo) (string, error) {
	segments, conflicts, err := listFamilySegments(c.dir)
	if err != nil {
		return "", err
	}
	for _, conflict := range conflicts {
		if conflict.Plain == c.seg.path {
			return "compressed sibling appeared", nil
		}
	}
	position := -1
	for i, seg := range segments {
		if seg.path == c.seg.path {
			position = i
			break
		}
	}
	switch {
	case position < 0:
		return "segment no longer present as plain", nil
	case position == 0:
		return "segment became the family's open (newest) segment", nil
	}
	now, err := os.Stat(c.seg.path)
	if err != nil {
		return "", err
	}
	if !os.SameFile(before, now) || now.Size() != before.Size() || !now.ModTime().Equal(before.ModTime()) {
		return "segment changed after it was read", nil
	}
	if _, err := os.Lstat(c.seg.path + ".gz"); err == nil {
		return "compressed sibling appeared", nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return "", nil
}

func gzipInto(w io.Writer, data []byte) error {
	zw, err := gzip.NewWriterLevel(w, gzip.DefaultCompression)
	if err != nil {
		return err
	}
	if _, err := io.Copy(zw, bytes.NewReader(data)); err != nil {
		_ = zw.Close()
		return err
	}
	return zw.Close()
}

func syncFile(path string) error {
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}

type countingWriter struct{ n int64 }

func (c *countingWriter) Write(p []byte) (int, error) {
	c.n += int64(len(p))
	return len(p), nil
}
