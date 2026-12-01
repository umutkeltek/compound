package hook

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"compound/internal/contract"
)

const (
	NoteOpensSchema   = "compound.note-opens.v2"
	NoteOpensSchemaV1 = "compound.note-opens.v1"
	NoteOpensRelDir   = "observed/note-opens"

	noteOpensMaxSubagentFiles = 64
	noteOpensClockEveryLines  = 256
	noteOpensClockEveryBytes  = 1 << 20

	SessionEndWorkerTimeoutEnv = "COMPOUND_SESSION_END_WORKER_TIMEOUT"
	sessionEndScanMargin       = 300 * time.Millisecond
)

var (
	hookProcessStarted     = time.Now()
	noteOpensClock         = time.Now
	errNoteOpensOutOfTime  = errors.New("note-opens scan ran out of its time budget")
	shellRedirectTarget    = regexp.MustCompile(`>>?\s*['"]?([^\s'"|;&<>()]+)`)
	sessionEndScanDeadline = liveSessionEndScanDeadline
)

func liveSessionEndScanDeadline(fx Fixture) time.Time {
	if !fx.Live {
		return time.Time{}
	}
	return hookProcessStarted.Add(sessionEndWorkerLimit(os.Getenv) - sessionEndScanMargin)
}

func sessionEndWorkerLimit(getenv func(string) string) time.Duration {
	if limit, err := time.ParseDuration(strings.TrimSpace(getenv(SessionEndWorkerTimeoutEnv))); err == nil && limit >= 10*time.Millisecond && limit <= sessionEndAdapterMaxReplayTimeout {
		return limit
	}
	return sessionEndAdapterDefaultTimeout
}

type NoteOpensRecord struct {
	Schema           string   `json:"schema"`
	At               string   `json:"at"`
	SessionID        string   `json:"session_id"`
	Harness          string   `json:"harness"`
	Cwd              string   `json:"cwd"`
	PackIDs          []string `json:"pack_ids"`
	Opened           []string `json:"opened"`
	IndexOpened      []string `json:"index_opened"`
	Listed           []string `json:"listed"`
	SubagentsSkipped int      `json:"subagents_skipped,omitempty"`
	Truncated        bool     `json:"truncated,omitempty"`
}

type noteOpenResult struct {
	PackIDs          []string
	Opened           []string
	IndexOpened      []string
	Listed           []string
	SubagentsSkipped int
	Truncated        bool
}

var briefPackIDPattern = regexp.MustCompile(`ctx_[0-9a-f]{16}`)

var noteReaderCommands = map[string]bool{"cat": true, "sed": true, "grep": true, "rg": true, "head": true, "tail": true, "awk": true, "less": true}

type noteOpenBlock struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     map[string]any  `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
}

type codexNoteOpenPayload struct {
	Type      string          `json:"type"`
	Name      string          `json:"name"`
	Arguments string          `json:"arguments"`
	Input     string          `json:"input"`
	CallID    string          `json:"call_id"`
	Output    json.RawMessage `json:"output"`
}

type pendingNoteResult struct {
	shell       bool
	listsFolder bool
}

type noteOpenScan struct {
	dirs        []string
	dirSet      map[string]bool
	home        string
	pending     map[string]pendingNoteResult
	packIDs     []string
	opened      []string
	indexOpened []string
	seen        map[string]bool
	listed      []string
	listedSeen  map[string]bool
	canon       map[string]string
	resolved    map[string]string
	resultPaths []*regexp.Regexp
}

func newNoteOpenScan(dirs []string) *noteOpenScan {
	s := &noteOpenScan{dirSet: map[string]bool{}, pending: map[string]pendingNoteResult{}, seen: map[string]bool{},
		listedSeen: map[string]bool{}, canon: map[string]string{}, resolved: map[string]string{}}
	s.home, _ = os.UserHomeDir()
	for _, d := range dirs {
		d = filepath.Clean(strings.TrimSpace(d))
		if d == "." || !filepath.IsAbs(d) || s.dirSet[d] {
			continue
		}
		s.dirSet[d] = true
		s.dirs = append(s.dirs, d)
		s.resultPaths = append(s.resultPaths, noteResultPathPattern(d))
		if real, err := filepath.EvalSymlinks(d); err == nil {
			if _, taken := s.canon[filepath.Clean(real)]; !taken {
				s.canon[filepath.Clean(real)] = d
			}
		}
	}
	return s
}

func noteResultPathPattern(dir string) *regexp.Regexp {
	return regexp.MustCompile(regexp.QuoteMeta(dir+string(filepath.Separator)) + `[^\s:'"` + "`" + `/]+\.md`)
}

func (s *noteOpenScan) noteDir(dir string) (string, bool) {
	if s.dirSet[dir] {
		return dir, true
	}
	if dir == "" {
		return "", false
	}
	if c, cached := s.resolved[dir]; cached {
		return c, c != ""
	}
	c := ""
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		c = s.canon[filepath.Clean(real)]
	}
	s.resolved[dir] = c
	if c != "" {
		s.resultPaths = append(s.resultPaths, noteResultPathPattern(dir))
	}
	return c, c != ""
}

func (s *noteOpenScan) searchesNoteFolder(p string) bool {
	if p == "" {
		return false
	}
	if _, ok := s.noteDir(p); ok {
		return true
	}
	if !strings.ContainsAny(filepath.Base(p), "*?") {
		return false
	}
	_, ok := s.noteDir(filepath.Dir(p))
	return ok
}

func scanNoteOpens(path string, dirs []string) (noteOpenResult, error) {
	return scanNoteOpensUntil(path, dirs, time.Time{})
}

func scanNoteOpensUntil(path string, dirs []string, deadline time.Time) (noteOpenResult, error) {
	s := newNoteOpenScan(dirs)
	subs, skipped := subagentTranscripts(path)
	truncated := false
	if err := s.scanFile(path, deadline); errors.Is(err, errNoteOpensOutOfTime) {
		truncated = true
		skipped += len(subs)
		subs = nil
	} else if err != nil {
		return noteOpenResult{}, err
	}
	for i, sub := range subs {
		err := s.scanFile(sub, deadline)
		if errors.Is(err, errNoteOpensOutOfTime) {
			skipped += len(subs) - i
			break
		}
		if err != nil {
			skipped++
		}
	}
	res := s.result()
	res.SubagentsSkipped = skipped
	res.Truncated = truncated
	return res, nil
}

func subagentTranscripts(path string) ([]string, int) {
	if !strings.HasSuffix(path, ".jsonl") {
		return nil, 0
	}
	files, err := filepath.Glob(filepath.Join(strings.TrimSuffix(path, ".jsonl"), "subagents", "*.jsonl"))
	if err != nil {
		return nil, 0
	}
	sizes := map[string]int64{}
	kept := files[:0]
	for _, f := range files {
		if info, err := os.Stat(f); err == nil {
			sizes[f] = info.Size()
			kept = append(kept, f)
		}
	}
	files = kept
	sort.Slice(files, func(i, j int) bool {
		if sizes[files[i]] != sizes[files[j]] {
			return sizes[files[i]] < sizes[files[j]]
		}
		return files[i] < files[j]
	})
	skipped := 0
	if len(files) > noteOpensMaxSubagentFiles {
		skipped = len(files) - noteOpensMaxSubagentFiles
		files = files[:noteOpensMaxSubagentFiles]
	}
	return files, skipped
}

func (s *noteOpenScan) scanFile(path string, deadline time.Time) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	s.pending = map[string]pendingNoteResult{}
	reader := bufio.NewReaderSize(f, 64*1024)
	sinceCheck := 0
	for lines := 0; ; lines++ {
		if !deadline.IsZero() && (lines%noteOpensClockEveryLines == 0 || sinceCheck >= noteOpensClockEveryBytes) {
			if !noteOpensClock().Before(deadline) {
				return errNoteOpensOutOfTime
			}
			sinceCheck = 0
		}
		line, readErr := reader.ReadBytes('\n')
		sinceCheck += len(line)
		if trimmed := strings.TrimSpace(string(line)); trimmed != "" {
			s.applyLine([]byte(trimmed))
		}
		if readErr == io.EOF {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}

func (s *noteOpenScan) result() noteOpenResult {
	var listed []string
	for _, p := range s.listed {
		if !s.seen[p] {
			listed = append(listed, p)
		}
	}
	return noteOpenResult{PackIDs: nonNil(s.packIDs), Opened: nonNil(s.opened), IndexOpened: nonNil(s.indexOpened), Listed: nonNil(listed)}
}

func nonNil(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

func (s *noteOpenScan) applyLine(line []byte) {
	entry, err := parseTranscriptEntry(line)
	if err != nil {
		return
	}
	if entry.Type == "response_item" {
		var probe struct {
			Payload codexNoteOpenPayload `json:"payload"`
		}
		if json.Unmarshal(line, &probe) == nil {
			s.applyCodex(probe.Payload)
		}
		return
	}
	_, content := transcriptRoleContent(entry)
	var blocks []noteOpenBlock
	if len(content) == 0 || json.Unmarshal(content, &blocks) != nil {
		return
	}
	for _, b := range blocks {
		switch b.Type {
		case "tool_use":
			s.applyToolUse(b.ID, strings.ToLower(b.Name), b.Input)
		case "tool_result":
			s.applyResult(b.ToolUseID, noteResultText(b.Content))
		}
	}
}

func (s *noteOpenScan) applyToolUse(id, name string, input map[string]any) {
	switch name {
	case "read", "view":
		s.open(toolInputPath(input))
	case "grep", "glob":
		target := s.clean(toolInputPath(input))
		if s.searchesNoteFolder(target) {
			s.pending[id] = pendingNoteResult{listsFolder: true}
			return
		}
		s.open(target)
	case "bash", "shell", "exec_command":
		command, _ := input["command"].(string)
		s.pending[id] = pendingNoteResult{shell: true, listsFolder: s.applyCommand(command)}
	}
}

func (s *noteOpenScan) applyCodex(pl codexNoteOpenPayload) {
	switch pl.Type {
	case "function_call", "custom_tool_call":
		raw := pl.Arguments
		if pl.Type == "custom_tool_call" {
			raw = pl.Input
		}
		s.pending[pl.CallID] = pendingNoteResult{shell: true, listsFolder: s.applyCommand(raw)}
	case "function_call_output", "custom_tool_call_output":
		s.applyResult(pl.CallID, noteResultText(pl.Output))
	}
}

func (s *noteOpenScan) applyCommand(command string) bool {
	tokens := strings.FieldsFunc(command, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || strings.ContainsRune("|;&<>()'\"`=,[]{}\\", r)
	})
	reader, searchesFolder := false, false
	written := map[string]bool{}
	for _, m := range shellRedirectTarget.FindAllStringSubmatch(command, -1) {
		written[s.clean(m[1])] = true
	}
	for _, t := range tokens {
		if noteReaderCommands[filepath.Base(t)] {
			reader = true
		}
	}
	if !reader {
		return false
	}
	for _, t := range tokens {
		p := s.clean(t)
		if p != "" && written[p] {
			continue
		}
		if s.searchesNoteFolder(p) {
			searchesFolder = true
			continue
		}
		s.open(p)
	}
	return searchesFolder
}

func (s *noteOpenScan) applyResult(id, text string) {
	p, ok := s.pending[id]
	if !ok {
		return
	}
	delete(s.pending, id)
	if p.shell {
		for _, packID := range briefPackIDPattern.FindAllString(text, -1) {
			if !s.seen["pack\x00"+packID] {
				s.seen["pack\x00"+packID] = true
				s.packIDs = append(s.packIDs, packID)
			}
		}
	}
	if p.listsFolder {
		for _, re := range s.resultPaths {
			for _, m := range re.FindAllString(text, -1) {
				s.list(m)
			}
		}
	}
}

func (s *noteOpenScan) clean(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if strings.HasPrefix(p, "~/") && s.home != "" {
		p = filepath.Join(s.home, p[2:])
	}
	if !filepath.IsAbs(p) {
		return ""
	}
	return filepath.Clean(p)
}

func (s *noteOpenScan) notePath(raw string) string {
	p := s.clean(raw)
	if p == "" || !strings.HasSuffix(p, ".md") || strings.ContainsAny(filepath.Base(p), "*?") {
		return ""
	}
	dir, ok := s.noteDir(filepath.Dir(p))
	if !ok {
		return ""
	}
	return filepath.Join(dir, filepath.Base(p))
}

func isNoteIndexName(name string) bool {
	return strings.EqualFold(name, "MEMORY.md") || strings.HasPrefix(name, "index-")
}

func (s *noteOpenScan) list(raw string) {
	p := s.notePath(raw)
	if p == "" || isNoteIndexName(filepath.Base(p)) || s.listedSeen[p] {
		return
	}
	s.listedSeen[p] = true
	s.listed = append(s.listed, p)
}

func (s *noteOpenScan) open(raw string) {
	p := s.notePath(raw)
	if p == "" || s.seen[p] {
		return
	}
	s.seen[p] = true
	if isNoteIndexName(filepath.Base(p)) {
		s.indexOpened = append(s.indexOpened, p)
		return
	}
	s.opened = append(s.opened, p)
}

func noteResultText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var blocks []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) == nil {
		parts := make([]string, 0, len(blocks))
		for _, b := range blocks {
			parts = append(parts, b.Text)
		}
		return strings.Join(parts, "\n")
	}
	var obj struct {
		Output string `json:"output"`
	}
	if json.Unmarshal(raw, &obj) == nil && obj.Output != "" {
		return obj.Output
	}
	return string(raw)
}

func BuildNoteOpensRecord(homePath string, fx Fixture, transcriptPath string, now time.Time) (NoteOpensRecord, error) {
	dirs, err := contract.BriefNoteDirs(homePath, fx.Cwd)
	if err != nil {
		return NoteOpensRecord{}, err
	}
	scan, err := scanNoteOpensUntil(transcriptPath, dirs, sessionEndScanDeadline(fx))
	if err != nil {
		return NoteOpensRecord{}, err
	}
	return NoteOpensRecord{
		Schema:      NoteOpensSchema,
		At:          now.UTC().Format(time.RFC3339),
		SessionID:   fx.SessionID,
		Harness:     fx.Harness,
		Cwd:         fx.Cwd,
		PackIDs:     scan.PackIDs,
		Opened:      scan.Opened,
		IndexOpened: scan.IndexOpened,
		Listed:      scan.Listed,

		SubagentsSkipped: scan.SubagentsSkipped,
		Truncated:        scan.Truncated,
	}, nil
}

func AppendNoteOpens(homePath string, rec NoteOpensRecord) error {
	at, err := time.Parse(time.RFC3339, rec.At)
	if err != nil {
		return err
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	dir := filepath.Join(homePath, filepath.FromSlash(NoteOpensRelDir))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, at.UTC().Format("2006-01-02")+".ndjson"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(data, '\n')); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func recordSessionNoteOpens(homePath string, fx Fixture, now time.Time) error {
	if strings.TrimSpace(homePath) == "" {
		return nil
	}
	path := strings.TrimSpace(fx.TranscriptPath)
	if path == "" && fx.Harness == "codex" {
		path = ResolveCodexRolloutPath(fx.SessionID)
	}
	if path == "" {
		return nil
	}
	rec, err := BuildNoteOpensRecord(homePath, fx, path, now)
	if err != nil {
		return fmt.Errorf("note-opens scan: %w", err)
	}
	return AppendNoteOpens(homePath, rec)
}

func finishSessionEnd(homePath string, fx Fixture, now time.Time) {
	ForgetLessonSession(homePath, fx.SessionID, LessonSessionEnded)
	_ = recordSessionNoteOpens(homePath, fx, now)
}
