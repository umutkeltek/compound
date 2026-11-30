package finding

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"unicode/utf8"
)

const (
	KnowledgeIndexRelPath = "indexes/finding-knowledge.jsonl"
	KnowledgeFeedRelPath  = "state/knowledge-projection.jsonl"
	knowledgeLockRelPath  = "indexes/finding-knowledge.lock"
	knowledgeBodyClip     = 600
	KnowledgeFeedMaxBytes = 4 << 20
	knowledgeLineMaxBytes = 1 << 20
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

func withKnowledgeLock(homePath string, fn func() error) error {
	dir := filepath.Join(homePath, "indexes")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(homePath, filepath.FromSlash(knowledgeLockRelPath)), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	return fn()
}

func appendKnowledgeIndex(homePath string, f Finding) error {
	return withKnowledgeLock(homePath, func() error {
		path := knowledgeIndexPath(homePath)
		existing, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			_, err := rebuildKnowledgeIndexLocked(homePath)
			return err
		}
		if err != nil {
			return err
		}
		if bytes.Contains(existing, []byte(`{"id":"`+f.ID+`",`)) {
			return nil
		}
		line, err := json.Marshal(KnowledgeEntryOf(f))
		if err != nil {
			return err
		}
		file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		if _, err := file.Write(append(line, '\n')); err != nil {
			file.Close()
			return err
		}
		if err := file.Sync(); err != nil {
			file.Close()
			return err
		}
		return file.Close()
	})
}

func indexKnowledgeAfterPublish(homePath string, f Finding) error {
	if err := appendKnowledgeIndex(homePath, f); err != nil {
		if rmErr := os.Remove(knowledgeIndexPath(homePath)); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			return fmt.Errorf("knowledge index: %w (and the stale index could not be removed: %v)", err, rmErr)
		}
	}
	return nil
}

func RebuildKnowledgeIndex(homePath string) (int, error) {
	var n int
	err := withKnowledgeLock(homePath, func() error {
		entries, err := rebuildKnowledgeIndexLocked(homePath)
		n = len(entries)
		return err
	})
	return n, err
}

func knowledgeFindings(homePath string) ([]KnowledgeEntry, error) {
	all, err := List(homePath, "")
	if err != nil {
		return nil, err
	}
	var out []KnowledgeEntry
	for _, f := range all {
		if f.Knowledge != nil {
			out = append(out, KnowledgeEntryOf(f))
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt < out[j].CreatedAt
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func rebuildKnowledgeIndexLocked(homePath string) ([]KnowledgeEntry, error) {
	entries, err := knowledgeFindings(homePath)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	for _, e := range entries {
		line, err := json.Marshal(e)
		if err != nil {
			return nil, err
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}
	dir := filepath.Join(homePath, "indexes")
	tmp, err := os.CreateTemp(dir, ".finding-knowledge-*.tmp")
	if err != nil {
		return entries, err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.Write(buf.Bytes()); err != nil {
		tmp.Close()
		return entries, err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return entries, err
	}
	if err := tmp.Close(); err != nil {
		return entries, err
	}
	return entries, os.Rename(tmpPath, knowledgeIndexPath(homePath))
}

func LoadKnowledgeIndex(homePath string) ([]KnowledgeEntry, error) {
	if strings.TrimSpace(homePath) == "" {
		return nil, nil
	}
	file, err := os.Open(knowledgeIndexPath(homePath))
	if errors.Is(err, os.ErrNotExist) {
		if _, statErr := os.Stat(filepath.Join(homePath, Subdir)); statErr != nil {
			return nil, nil
		}
		var entries []KnowledgeEntry
		lockErr := withKnowledgeLock(homePath, func() error {
			var err error
			if _, statErr := os.Stat(knowledgeIndexPath(homePath)); statErr == nil {
				return nil
			}
			entries, err = rebuildKnowledgeIndexLocked(homePath)
			return err
		})
		if entries != nil || lockErr != nil {
			return entries, lockErr
		}
		file, err = os.Open(knowledgeIndexPath(homePath))
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	entries, problems := readKnowledgeLines(file, false)
	if len(problems) > 0 {
		return entries, fmt.Errorf("%s: %s", KnowledgeIndexRelPath, strings.Join(problems, "; "))
	}
	return entries, nil
}

func readKnowledgeLines(r io.Reader, feed bool) ([]KnowledgeEntry, []string) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), knowledgeLineMaxBytes)
	var out []KnowledgeEntry
	var problems []string
	seen := map[string]bool{}
	line := 0
	for sc.Scan() {
		line++
		raw := bytes.TrimSpace(sc.Bytes())
		if len(raw) == 0 {
			continue
		}
		var e KnowledgeEntry
		if err := json.Unmarshal(raw, &e); err != nil {
			problems = append(problems, fmt.Sprintf("line %d is not valid JSON", line))
			continue
		}
		if feed {
			if problem := feedEntryProblem(&e); problem != "" {
				problems = append(problems, fmt.Sprintf("line %d: %s", line, problem))
				continue
			}
			e.Feed = true
		}
		if seen[e.ID] {
			continue
		}
		seen[e.ID] = true
		out = append(out, e)
	}
	if err := sc.Err(); err != nil {
		problems = append(problems, "read stopped: "+err.Error())
	}
	return out, problems
}

func feedEntryProblem(e *KnowledgeEntry) string {
	e.ID = strings.TrimSpace(e.ID)
	switch {
	case e.ID == "":
		return "no id"
	case strings.HasPrefix(e.ID, "find_"):
		return fmt.Sprintf("id %s starts with find_, which only Compound's own findings may use", e.ID)
	}
	e.Knowledge.Kind = strings.ToLower(strings.TrimSpace(e.Knowledge.Kind))
	if !KnownKind(e.Knowledge.Kind) {
		return fmt.Sprintf("%s has unknown kind %q", e.ID, e.Knowledge.Kind)
	}
	facets := map[string][]string{}
	for dim, values := range e.Knowledge.Facets {
		for _, v := range values {
			if norm, err := NormalizeFacetValue(v); err == nil {
				facets[strings.ToLower(strings.TrimSpace(dim))] = appendUnique(facets[strings.ToLower(strings.TrimSpace(dim))], norm)
			}
		}
	}
	e.Knowledge.Facets = facets
	if dim, value := ScopeParts(e.Knowledge.Scope); value != "" {
		e.Knowledge.Facets[dim] = appendUnique(e.Knowledge.Facets[dim], value)
	}
	e.Body = clipUTF8(e.Body, knowledgeBodyClip)
	return ""
}

func LoadKnowledgeFeed(homePath string) ([]KnowledgeEntry, []string) {
	if strings.TrimSpace(homePath) == "" {
		return nil, nil
	}
	path := filepath.Join(homePath, filepath.FromSlash(KnowledgeFeedRelPath))
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, []string{KnowledgeFeedRelPath + ": " + err.Error()}
	}
	defer file.Close()
	var problems []string
	if info, err := file.Stat(); err == nil && info.Size() > KnowledgeFeedMaxBytes {
		problems = append(problems, fmt.Sprintf("%s is %d bytes; only the first %d were read", KnowledgeFeedRelPath, info.Size(), KnowledgeFeedMaxBytes))
	}
	entries, lineProblems := readKnowledgeLines(io.LimitReader(file, KnowledgeFeedMaxBytes), true)
	for _, p := range lineProblems {
		problems = append(problems, KnowledgeFeedRelPath+" "+p)
	}
	return entries, problems
}

func LoadKnowledge(homePath string) ([]KnowledgeEntry, []string) {
	entries, err := LoadKnowledgeIndex(homePath)
	var problems []string
	if err != nil {
		problems = append(problems, "knowledge index unreadable ("+err.Error()+"); `compound finding reindex` rebuilds it")
	}
	feed, feedProblems := LoadKnowledgeFeed(homePath)
	problems = append(problems, feedProblems...)
	seen := map[string]bool{}
	for _, e := range entries {
		seen[e.ID] = true
	}
	for _, e := range feed {
		if !seen[e.ID] {
			entries = append(entries, e)
		}
	}
	return entries, problems
}

func KnowledgeIndexLines(homePath string) (int, bool, error) {
	data, err := os.ReadFile(knowledgeIndexPath(homePath))
	if errors.Is(err, os.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return 0, true, err
	}
	ids := map[string]bool{}
	for _, raw := range bytes.Split(data, []byte("\n")) {
		if len(bytes.TrimSpace(raw)) == 0 {
			continue
		}
		var e struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(raw, &e) == nil {
			ids[e.ID] = true
		}
	}
	return len(ids), true, nil
}
