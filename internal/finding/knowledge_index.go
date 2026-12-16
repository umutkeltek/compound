package finding

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

const (
	KnowledgeIndexRelPath      = "indexes/finding-knowledge.jsonl"
	KnowledgeFeedRelPath       = "state/knowledge-projection.jsonl"
	knowledgeLockRelPath       = "indexes/finding-knowledge.lock"
	knowledgeBodyClip          = 600
	KnowledgeFeedMaxBytes      = 4 << 20
	KnowledgeIndexMaxBytes     = 4 << 20
	knowledgeLineMaxBytes      = 1 << 20
	KnowledgeIndexMissing      = "knowledge index missing; `compound finding reindex` builds it (the meaning-index job also does)"
	knowledgePendingRelDir     = "indexes/finding-knowledge.pending"
	KnowledgePendingMaxAge     = 2 * time.Minute
	knowledgeWriterLockWait    = 200 * time.Millisecond
	knowledgeWriterLockPoll    = 10 * time.Millisecond
	knowledgeBootstrapMaxFiles = 16
	knowledgeAppendTailBytes   = 128 << 10
)

type KnowledgeEntry struct {
	ID           string    `json:"id"`
	Topic        string    `json:"topic"`
	Body         string    `json:"body"`
	CreatedAt    string    `json:"created_at"`
	WorkID       string    `json:"work_id,omitempty"`
	ProducedBy   string    `json:"produced_by,omitempty"`
	Supersedes   string    `json:"supersedes,omitempty"`
	EvidenceRefs []string  `json:"evidence_refs,omitempty"`
	Knowledge    Knowledge `json:"knowledge"`
	Open         bool      `json:"open,omitempty"`
	Due          string    `json:"due,omitempty"`
	Edge         bool      `json:"edge,omitempty"`
	Feed         bool      `json:"-"`
}

func KnowledgeEntryOf(f Finding) KnowledgeEntry {
	e := KnowledgeEntry{
		ID: f.ID, Topic: f.Topic, Body: clipUTF8(f.Body, knowledgeBodyClip), CreatedAt: f.CreatedAt,
		WorkID: f.WorkID, ProducedBy: f.ProducedBy, Supersedes: f.Supersedes,
		EvidenceRefs: append([]string(nil), f.EvidenceRefs...),
	}
	if f.Knowledge != nil {
		e.Knowledge = *f.Knowledge
	}
	return e
}

func clipUTF8(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func knowledgeIndexPath(homePath string) string {
	return filepath.Join(homePath, filepath.FromSlash(KnowledgeIndexRelPath))
}

type knowledgeReader struct {
	ctx context.Context
	io.Reader
}

func (r knowledgeReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p[:min(len(p), 64<<10)])
}

func readRegularCapped(path, label string, limit int64, tail bool) ([]byte, bool, error) {
	return readRegularCappedContext(context.Background(), path, label, limit, tail)
}

func readRegularCappedContext(ctx context.Context, path, label string, limit int64, tail bool) ([]byte, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, true, err
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, true, fmt.Errorf("%s: %w", label, err)
	}
	if !info.Mode().IsRegular() {
		return nil, true, fmt.Errorf("%s is not a regular file", label)
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, true, fmt.Errorf("%s: %w", label, err)
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return nil, true, fmt.Errorf("%s: %w", label, err)
	}
	if !opened.Mode().IsRegular() {
		return nil, true, fmt.Errorf("%s is not a regular file", label)
	}
	if tail && opened.Size() > limit {
		if _, err := file.Seek(opened.Size()-limit, io.SeekStart); err != nil {
			return nil, true, fmt.Errorf("%s: %w", label, err)
		}
		data, err := io.ReadAll(io.LimitReader(knowledgeReader{ctx: ctx, Reader: file}, limit))
		if err != nil {
			return nil, true, fmt.Errorf("%s: %w", label, err)
		}
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			data = data[i+1:]
		}
		return data, true, &capError{label: label, size: opened.Size(), limit: limit, part: "newest"}
	}
	data, err := io.ReadAll(io.LimitReader(knowledgeReader{ctx: ctx, Reader: file}, limit+1))
	if err != nil {
		return nil, true, fmt.Errorf("%s: %w", label, err)
	}
	if int64(len(data)) > limit {
		data = data[:limit]
		return data, true, &capError{label: label, size: opened.Size(), limit: limit, part: "first"}
	}
	return data, true, nil
}

type capError struct {
	label       string
	size, limit int64
	part        string
}

func (e *capError) Error() string {
	return fmt.Sprintf("%s is %d bytes; only the %s %d were read", e.label, e.size, e.part, e.limit)
}

func readProblem(err error) (string, bool) {
	var capped *capError
	if err == nil {
		return "", false
	}
	return err.Error(), errors.As(err, &capped)
}

var errKnowledgeIndexDeferred = errors.New("knowledge index update deferred")

func lockKnowledge(homePath string, wait time.Duration) (func(), error) {
	dir := filepath.Join(homePath, "indexes")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(homePath, filepath.FromSlash(knowledgeLockRelPath)), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	fd := int(lock.Fd())
	if err := acquireKnowledgeLock(fd, wait); err != nil {
		lock.Close()
		return nil, err
	}
	return func() {
		_ = syscall.Flock(fd, syscall.LOCK_UN)
		_ = lock.Close()
	}, nil
}

func acquireKnowledgeLock(fd int, wait time.Duration) error {
	if wait == 0 {
		return syscall.Flock(fd, syscall.LOCK_EX)
	}
	deadline := time.Now().Add(wait)
	for {
		err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil || (!errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR)) {
			return err
		}
		left := time.Until(deadline)
		if left <= 0 {
			return errKnowledgeIndexDeferred
		}
		time.Sleep(min(left, knowledgeWriterLockPoll))
	}
}

func withKnowledgeLock(homePath string, fn func() error) error {
	unlock, err := lockKnowledge(homePath, 0)
	if err != nil {
		return err
	}
	defer unlock()
	return fn()
}

func updateKnowledgeRowLocked(homePath string, row KnowledgeEntry, retry bool) error {
	err := appendKnowledgeRowLocked(homePath, row, retry)
	if err == nil {
		return projectKnowledgeCorrection(homePath, row)
	}
	if errors.Is(err, errKnowledgeIndexDeferred) {
		return err
	}
	if rmErr := os.Remove(knowledgeIndexPath(homePath)); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
		return fmt.Errorf("knowledge index: %w (and the stale index could not be removed: %v)", err, rmErr)
	}
	if err := projectKnowledgeCorrection(homePath, row); err != nil {
		return err
	}
	return errKnowledgeIndexDeferred
}

func appendKnowledgeRowLocked(homePath string, row KnowledgeEntry, retry bool) error {
	path := knowledgeIndexPath(homePath)
	existing, present, err := readRegularCapped(path, KnowledgeIndexRelPath, knowledgeAppendTailBytes, true)
	if !present {
		return bootstrapKnowledgeIndexLocked(homePath)
	}
	_, capped := readProblem(err)
	if err != nil && !capped {
		return err
	}
	if indexHolds(existing, row) {
		return nil
	}
	if retry && capped {
		return errKnowledgeIndexDeferred
	}
	line, err := json.Marshal(row)
	if err != nil {
		return err
	}
	out := append(line, '\n')
	if len(existing) > 0 && existing[len(existing)-1] != '\n' {
		out = append([]byte{'\n'}, out...)
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := file.Write(out); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

func indexAfterPublishLocked(homePath string, f Finding, retry bool) error {
	if f.Knowledge != nil {
		return updateKnowledgeRowLocked(homePath, KnowledgeEntryOf(f), retry)
	}
	prior := strings.TrimSpace(f.Supersedes)
	if prior == "" || validID(prior) != nil {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(homePath, Subdir, prior+".json"))
	if err != nil {
		return nil
	}
	var target struct {
		Knowledge *Knowledge `json:"knowledge"`
	}
	if json.Unmarshal(data, &target) != nil || target.Knowledge == nil {
		return nil
	}
	return updateKnowledgeRowLocked(homePath, KnowledgeEntry{ID: f.ID, CreatedAt: f.CreatedAt, Supersedes: prior, Edge: true}, retry)
}

func bootstrapKnowledgeIndexLocked(homePath string) error {
	dir, err := os.Open(filepath.Join(homePath, Subdir))
	if err != nil {
		return err
	}
	defer dir.Close()
	names, err := dir.ReadDir(knowledgeBootstrapMaxFiles + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if len(names) > knowledgeBootstrapMaxFiles {
		return errKnowledgeIndexDeferred
	}
	_, _, seen, err := rebuildKnowledgeIndexEntriesLocked(homePath, names)
	if err == nil {
		clearCoveredMarkers(homePath, seen)
	}
	return err
}

func finishKnowledgeWriteLocked(homePath string, f Finding, retry bool) error {
	err := indexAfterPublishLocked(homePath, f, retry)
	if errors.Is(err, errKnowledgeIndexDeferred) {
		if retry {
			return createKnowledgeMarker(homePath, f.ID, "")
		}
		return publishPendingKnowledge(homePath, f)
	}
	if err == nil {
		clearKnowledgeMarker(homePath, f.ID)
	}
	return err
}

func retryKnowledgeWrite(homePath string, f Finding) error {
	if f.Knowledge == nil && strings.TrimSpace(f.Supersedes) == "" {
		return nil
	}
	unlock, err := lockKnowledge(homePath, knowledgeWriterLockWait)
	if errors.Is(err, errKnowledgeIndexDeferred) {
		return createKnowledgeMarker(homePath, f.ID, "")
	}
	if err != nil {
		return err
	}
	defer unlock()
	return finishKnowledgeWriteLocked(homePath, f, true)
}

func RebuildKnowledgeIndex(homePath string) (int, []string, error) {
	var n int
	var problems []string
	err := withKnowledgeLock(homePath, func() error {
		var err error
		var seen map[string]bool
		n, problems, seen, err = rebuildKnowledgeIndexLocked(homePath)
		if err == nil {
			clearCoveredMarkers(homePath, seen)
		}
		return err
	})
	return n, problems, err
}

func indexHolds(data []byte, row KnowledgeEntry) bool {
	for _, raw := range bytes.Split(data, []byte("\n"))[:bytes.Count(data, []byte("\n"))] {
		var e struct {
			ID   string `json:"id"`
			Edge bool   `json:"edge"`
		}
		if json.Unmarshal(bytes.TrimSpace(raw), &e) == nil && e.ID == row.ID && e.Edge == row.Edge {
			return true
		}
	}
	return false
}

func knowledgeMarkerPath(homePath, id string) string {
	return filepath.Join(knowledgePendingDir(homePath), id)
}

func knowledgePendingDir(homePath string) string {
	return filepath.Join(homePath, filepath.FromSlash(knowledgePendingRelDir))
}

func writeKnowledgeMarker(homePath, id string) error {
	return createKnowledgeMarker(homePath, id, id+"\n")
}

func createKnowledgeMarker(homePath, id, contents string) error {
	if err := os.MkdirAll(knowledgePendingDir(homePath), 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(knowledgeMarkerPath(homePath, id), os.O_WRONLY|os.O_APPEND|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_, writeErr := file.WriteString(contents)
	return errors.Join(writeErr, file.Close())
}

func clearKnowledgeMarker(homePath, id string) {
	_ = os.Remove(knowledgeMarkerPath(homePath, id))
}

func KnowledgeMarkersOlderThan(homePath string, age time.Duration, now time.Time) []string {
	entries, err := os.ReadDir(knowledgePendingDir(homePath))
	if err != nil {
		return nil
	}
	var out []string
	for _, de := range entries {
		if !isKnowledgeMarker(de) {
			continue
		}
		if info, err := de.Info(); err == nil && now.Sub(info.ModTime()) >= age {
			out = append(out, de.Name())
		}
	}
	sort.Strings(out)
	return out
}

func clearCoveredMarkers(homePath string, seen map[string]bool) {
	markers, err := os.ReadDir(knowledgePendingDir(homePath))
	if err != nil {
		return
	}
	for _, marker := range markers {
		if isKnowledgeMarker(marker) && seen[marker.Name()] {
			clearKnowledgeMarker(homePath, marker.Name())
		}
	}
}

func rebuildKnowledgeIndexLocked(homePath string) (int, []string, map[string]bool, error) {
	dir := filepath.Join(homePath, Subdir)
	names, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return 0, nil, nil, err
	}
	return rebuildKnowledgeIndexEntriesLocked(homePath, names)
}

func rebuildKnowledgeIndexEntriesLocked(homePath string, names []os.DirEntry) (int, []string, map[string]bool, error) {
	dir := filepath.Join(homePath, Subdir)
	var rows, edges []KnowledgeEntry
	var problems []string
	typed, seen := map[string]bool{}, map[string]bool{}
	unreadable := map[string]bool{}
	for _, de := range names {
		if !strings.HasSuffix(de.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(de.Name(), ".json")
		data, err := os.ReadFile(filepath.Join(dir, de.Name()))
		if err != nil {
			unreadable[id] = true
			problems = append(problems, de.Name()+": "+err.Error())
			continue
		}
		var f Finding
		if err := json.Unmarshal(data, &f); err != nil {
			unreadable[id] = true
			problems = append(problems, de.Name()+" is not valid JSON")
			continue
		}
		if f.ID != id {
			unreadable[id] = true
			problems = append(problems, de.Name()+" has a mismatched finding id")
			continue
		}
		seen[f.ID] = true
		switch {
		case f.Knowledge != nil:
			rows = append(rows, KnowledgeEntryOf(f))
			typed[f.ID] = true
		case strings.TrimSpace(f.Supersedes) != "":
			edges = append(edges, KnowledgeEntry{ID: f.ID, CreatedAt: f.CreatedAt, Supersedes: strings.TrimSpace(f.Supersedes), Edge: true})
		}
	}
	if len(unreadable) > 0 {
		cat, _ := LoadFacetCatalog(homePath)
		previous, _ := LoadKnowledge(homePath, cat)
		for _, e := range previous {
			if e.Supersedes != "" && (unreadable[e.ID] || unreadable[e.Supersedes]) {
				return len(typed), problems, seen, fmt.Errorf("cannot rebuild the knowledge index: a record for the correction %s of %s is unreadable", e.ID, e.Supersedes)
			}
		}
	}
	for _, e := range edges {
		if typed[e.Supersedes] {
			rows = append(rows, e)
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].CreatedAt != rows[j].CreatedAt {
			return rows[i].CreatedAt < rows[j].CreatedAt
		}
		return rows[i].ID < rows[j].ID
	})
	var buf bytes.Buffer
	corrections := knowledgeCorrections{}
	cat, _ := LoadFacetCatalog(homePath)
	for _, e := range rows {
		if e.Supersedes != "" && indexEntryProblem(&e, cat) == "" {
			corrections.add(e)
		}
		line, err := json.Marshal(e)
		if err != nil {
			return len(typed), problems, seen, err
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}
	if err := checkRebuiltKnowledgeCorrections(homePath, cat, corrections, seen); err != nil {
		return len(typed), problems, seen, err
	}
	path := knowledgeIndexPath(homePath)
	if err := publishKnowledgeFile(path, buf.Bytes()); err != nil {
		return len(typed), problems, seen, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return len(typed), problems, seen, err
	}
	projection := knowledgeCorrectionProjection{Coverage: coverageOf(info), Corrections: corrections}
	return len(typed), problems, seen, writeKnowledgeCorrections(homePath, projection)
}

func publishKnowledgeFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".finding-knowledge-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	return syncDir(dir)
}

func KnowledgeIndexStale(homePath string) (bool, error) {
	entries, err := os.ReadDir(filepath.Join(homePath, Subdir))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	index, err := os.Lstat(knowledgeIndexPath(homePath))
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	projection, exists, err := readKnowledgeCorrections(homePath)
	current := coverageOf(index)
	if !exists || err != nil || !projection.Coverage.prefixOf(current) ||
		current.Bytes-projection.Coverage.Bytes >= KnowledgeIndexMaxBytes {
		return true, nil
	}
	if dir, err := os.Stat(filepath.Join(homePath, Subdir)); err == nil && dir.ModTime().After(index.ModTime()) {
		return true, nil
	}
	markers, err := os.ReadDir(knowledgePendingDir(homePath))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	for _, marker := range markers {
		if !isKnowledgeMarker(marker) {
			continue
		}
		_, err := os.Stat(filepath.Join(homePath, Subdir, marker.Name()+".json"))
		switch {
		case err == nil:
			return true, nil
		case !errors.Is(err, os.ErrNotExist):
			return false, err
		}
	}
	for _, de := range entries {
		if de.IsDir() || !strings.HasSuffix(de.Name(), ".json") {
			continue
		}
		info, err := de.Info()
		if err == nil && info.ModTime().After(index.ModTime()) {
			return true, nil
		}
	}
	return false, nil
}

func RefreshKnowledgeIndex(homePath string) (string, []string, error) {
	stale, err := KnowledgeIndexStale(homePath)
	if err != nil || !stale {
		return "current", nil, err
	}
	n, problems, err := RebuildKnowledgeIndex(homePath)
	return fmt.Sprintf("rebuilt: %d notes", n), problems, err
}

func knowledgeLines(data []byte) func() ([]byte, error) {
	return func() ([]byte, error) {
		raw, rest, complete := bytes.Cut(data, []byte("\n"))
		data = rest
		if !complete {
			return raw, io.EOF
		}
		return raw, nil
	}
}

func parseKnowledgeLines(ctx context.Context, next func() ([]byte, error), feed bool, cat FacetCatalog) ([]KnowledgeEntry, []string) {
	var out []KnowledgeEntry
	var problems []string
	seen := map[string]bool{}
	for i := 1; ; i++ {
		if ctx.Err() != nil {
			return nil, nil
		}
		raw, err := next()
		if err == io.EOF {
			if len(bytes.TrimSpace(raw)) > 0 {
				problems = append(problems, fmt.Sprintf("line %d is torn (no newline at the end); skipped", i))
			}
			break
		}
		if err != nil && err != bufio.ErrBufferFull {
			problems = append(problems, fmt.Sprintf("read line %d: %v", i, err))
			break
		}
		raw = bytes.TrimSpace(raw)
		if err == bufio.ErrBufferFull || len(raw) > knowledgeLineMaxBytes {
			problems = append(problems, fmt.Sprintf("line %d is longer than %d bytes; skipped", i, knowledgeLineMaxBytes))
			continue
		}
		if len(raw) == 0 {
			continue
		}
		var e KnowledgeEntry
		if err := json.Unmarshal(raw, &e); err != nil {
			problems = append(problems, fmt.Sprintf("line %d is not valid JSON", i))
			continue
		}
		problem := indexEntryProblem(&e, cat)
		if feed {
			problem = feedEntryProblem(&e, cat)
		}
		if problem != "" {
			problems = append(problems, fmt.Sprintf("line %d: %s", i, problem))
			continue
		}
		key := e.ID
		if e.Edge {
			key = "edge:" + e.ID
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, e)
	}
	return out, problems
}

func indexEntryProblem(e *KnowledgeEntry, cat FacetCatalog) string {
	if !findingIDForm.MatchString(e.ID) {
		return "id is not a finding id"
	}
	if e.Edge {
		if !findingIDForm.MatchString(e.Supersedes) {
			return "edge row without a finding to supersede"
		}
		return ""
	}
	k, err := checkKnowledge(e.Knowledge, cat, knowledgeCheck{producedBy: e.ProducedBy, evidence: len(e.EvidenceRefs), supersedes: e.Supersedes})
	if err != nil {
		return e.ID + ": " + knowledgeReason(err)
	}
	e.Knowledge = k
	return ""
}

func knowledgeReason(err error) string {
	var refusal *KnowledgeRefusal
	if errors.As(err, &refusal) {
		return refusal.Reason
	}
	return err.Error()
}

func ValidFeedID(id string) bool {
	return len(id) <= maxRefBytes && id == DisplayText(id) && !strings.HasPrefix(id, "find_") && feedRefForm.MatchString(id)
}

func feedEntryProblem(e *KnowledgeEntry, cat FacetCatalog) string {
	if len(e.ID) > maxRefBytes {
		return fmt.Sprintf("id is longer than %d bytes", maxRefBytes)
	}
	e.ID = DisplayText(e.ID)
	switch {
	case e.ID == "":
		return "no id"
	case strings.HasPrefix(e.ID, "find_"):
		return fmt.Sprintf("id %s starts with find_, which only Compound's own findings may use", e.ID)
	case !feedRefForm.MatchString(e.ID):
		return fmt.Sprintf("id %s must read prefix:id", e.ID)
	}
	for _, field := range []*string{&e.Topic, &e.Body, &e.CreatedAt, &e.WorkID, &e.ProducedBy, &e.Due,
		&e.Knowledge.Kind, &e.Knowledge.By, &e.Knowledge.Certainty, &e.Knowledge.Scope, &e.Knowledge.OccurredFrom,
		&e.Knowledge.OccurredUntil, &e.Knowledge.ReviewBy, &e.Knowledge.Outcome, &e.Knowledge.Quote,
		&e.Knowledge.Source, &e.Knowledge.Correction, &e.Knowledge.WrongIf} {
		*field = DisplayText(*field)
	}
	for _, list := range [][]string{e.EvidenceRefs, e.Knowledge.Contradicts, e.Knowledge.Supports} {
		for i := range list {
			list[i] = DisplayText(list[i])
		}
	}
	e.Supersedes, e.Edge, e.Knowledge.Correction = "", false, ""
	if err := parseDay("due", e.Due); err != nil {
		return e.ID + ": " + knowledgeReason(err)
	}
	producer := e.ProducedBy
	if producer == "" {
		producer = "feed"
	}
	k, err := checkKnowledge(e.Knowledge, cat, knowledgeCheck{producedBy: producer, evidence: len(dedupe(e.EvidenceRefs)), feed: true})
	if err != nil {
		return e.ID + ": " + knowledgeReason(err)
	}
	e.Knowledge = k
	e.Body = clipUTF8(e.Body, knowledgeBodyClip)
	e.Feed = true
	return ""
}

func missingKnowledgeIndex(homePath string) []string {
	if _, err := os.Stat(filepath.Join(homePath, Subdir)); err == nil {
		return []string{KnowledgeIndexMissing}
	}
	return nil
}

func readKnowledgeLine(r *bufio.Reader) ([]byte, error) {
	line, err := r.ReadSlice('\n')
	if err != bufio.ErrBufferFull {
		return line, err
	}
	for err == bufio.ErrBufferFull {
		_, err = r.ReadSlice('\n')
	}
	if err != nil && err != io.EOF {
		return nil, err
	}
	return nil, bufio.ErrBufferFull
}

func LoadCompleteKnowledgeIndex(homePath string, cat FacetCatalog) ([]KnowledgeEntry, []string) {
	if strings.TrimSpace(homePath) == "" {
		return nil, nil
	}
	file, err := os.OpenFile(knowledgeIndexPath(homePath), os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, missingKnowledgeIndex(homePath)
	}
	if err != nil {
		return nil, []string{fmt.Sprintf("%s: %v", KnowledgeIndexRelPath, err)}
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, []string{fmt.Sprintf("%s: %v", KnowledgeIndexRelPath, err)}
	}
	if !info.Mode().IsRegular() {
		return nil, []string{KnowledgeIndexRelPath + " is not a regular file"}
	}
	r := bufio.NewReaderSize(io.LimitReader(file, info.Size()), knowledgeLineMaxBytes+1)
	entries, problems := parseKnowledgeLines(context.Background(), func() ([]byte, error) {
		return readKnowledgeLine(r)
	}, false, cat)
	for i := range problems {
		problems[i] = KnowledgeIndexRelPath + " " + problems[i]
	}
	return entries, problems
}

func LoadKnowledgeIndex(homePath string, cat FacetCatalog) ([]KnowledgeEntry, []string) {
	return loadKnowledgeIndex(context.Background(), homePath, cat)
}

func loadKnowledgeIndex(ctx context.Context, homePath string, cat FacetCatalog) ([]KnowledgeEntry, []string) {
	if strings.TrimSpace(homePath) == "" {
		return nil, nil
	}
	data, present, err := readRegularCappedContext(ctx, knowledgeIndexPath(homePath), KnowledgeIndexRelPath, KnowledgeIndexMaxBytes, true)
	if ctx.Err() != nil {
		return nil, nil
	}
	if !present {
		return nil, missingKnowledgeIndex(homePath)
	}
	var problems []string
	if text, capped := readProblem(err); text != "" {
		problems = append(problems, text)
		if !capped {
			return nil, problems
		}
	}
	entries, lineProblems := parseKnowledgeLines(ctx, knowledgeLines(data), false, cat)
	for _, p := range lineProblems {
		problems = append(problems, KnowledgeIndexRelPath+" "+p)
	}
	return entries, problems
}

func LoadKnowledgeFeed(homePath string, cat FacetCatalog) ([]KnowledgeEntry, []string) {
	return loadKnowledgeFeed(context.Background(), homePath, cat)
}

func loadKnowledgeFeed(ctx context.Context, homePath string, cat FacetCatalog) ([]KnowledgeEntry, []string) {
	if strings.TrimSpace(homePath) == "" {
		return nil, nil
	}
	data, present, err := readRegularCappedContext(ctx, filepath.Join(homePath, filepath.FromSlash(KnowledgeFeedRelPath)), KnowledgeFeedRelPath, KnowledgeFeedMaxBytes, false)
	if ctx.Err() != nil {
		return nil, nil
	}
	if !present {
		return nil, nil
	}
	var problems []string
	if text, capped := readProblem(err); text != "" {
		problems = append(problems, text)
		if !capped {
			return nil, problems
		}
	}
	entries, lineProblems := parseKnowledgeLines(ctx, knowledgeLines(data), true, cat)
	for _, p := range lineProblems {
		problems = append(problems, KnowledgeFeedRelPath+" "+p)
	}
	return entries, problems
}

func LoadKnowledge(homePath string, cat FacetCatalog) ([]KnowledgeEntry, []string) {
	return loadKnowledge(context.Background(), homePath, cat, true)
}

func LoadKnowledgeContext(ctx context.Context, homePath string, cat FacetCatalog) ([]KnowledgeEntry, []string) {
	return loadKnowledge(ctx, homePath, cat, false)
}

func loadKnowledge(ctx context.Context, homePath string, cat FacetCatalog, complete bool) ([]KnowledgeEntry, []string) {
	if ctx.Err() != nil || strings.TrimSpace(homePath) == "" {
		return nil, nil
	}
	pending, markerErr := loadPendingKnowledge(ctx, homePath, cat, nil)
	var entries []KnowledgeEntry
	var problems []string
	if complete {
		entries, problems = LoadCompleteKnowledgeIndex(homePath, cat)
	} else {
		entries, problems = loadKnowledgeIndex(ctx, homePath, cat)
	}
	seen := map[string]bool{}
	for _, e := range entries {
		if ctx.Err() != nil {
			return nil, problems
		}
		seen[e.ID] = true
	}
	for _, row := range pending {
		if ctx.Err() != nil {
			return nil, problems
		}
		if !seen[row.ID] {
			entries = append(entries, row)
			seen[row.ID] = true
		}
	}
	late, lateErr := loadPendingKnowledge(ctx, homePath, cat, seen)
	entries = append(entries, late...)
	if err := errors.Join(markerErr, lateErr); err != nil {
		problems = append(problems, fmt.Sprintf("read pending knowledge markers: %v", err))
	}
	corrections, correctionProblems := recallKnowledgeCorrections(ctx, homePath, cat)
	problems = append(problems, correctionProblems...)
	for target, correction := range corrections {
		if ctx.Err() != nil {
			return nil, problems
		}
		entries = append(entries, KnowledgeEntry{ID: correction, Supersedes: target, Edge: true})
	}
	feed, feedProblems := loadKnowledgeFeed(ctx, homePath, cat)
	problems = append(problems, feedProblems...)
	for _, e := range feed {
		if ctx.Err() != nil {
			return nil, problems
		}
		if !seen[e.ID] {
			entries = append(entries, e)
		}
	}
	return entries, problems
}

func loadPublishedKnowledge(ctx context.Context, homePath, id string, cat FacetCatalog) (KnowledgeEntry, bool) {
	if !findingIDForm.MatchString(id) {
		return KnowledgeEntry{}, false
	}
	path := filepath.Join(homePath, Subdir, id+".json")
	data, _, err := readRegularCappedContext(ctx, path, id, 1<<62, false)
	var f Finding
	if err != nil || len(data) == 0 || json.Unmarshal(data, &f) != nil || f.ID != id {
		return KnowledgeEntry{}, false
	}
	row := KnowledgeEntryOf(f)
	row.Edge = f.Knowledge == nil
	row.Supersedes = strings.TrimSpace(row.Supersedes)
	if indexEntryProblem(&row, cat) != "" {
		return KnowledgeEntry{}, false
	}
	return row, true
}

func KnowledgeIndexIDs(homePath string) (map[string]bool, bool, error) {
	data, present, err := readRegularCapped(knowledgeIndexPath(homePath), KnowledgeIndexRelPath, 1<<30, false)
	if !present || err != nil {
		return nil, present, err
	}
	ids := map[string]bool{}
	for _, raw := range bytes.Split(data, []byte("\n")) {
		if len(bytes.TrimSpace(raw)) == 0 {
			continue
		}
		var e struct {
			ID   string `json:"id"`
			Edge bool   `json:"edge"`
		}
		if json.Unmarshal(raw, &e) == nil && !e.Edge {
			ids[e.ID] = true
		}
	}
	return ids, true, nil
}
