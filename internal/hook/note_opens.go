package hook

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"compound/internal/contract"
)

const (
	NoteOpensSchema = "compound.note-opens.v1"
	NoteOpensRelDir = "observed/note-opens"
)

type NoteOpensRecord struct {
	Schema      string   `json:"schema"`
	At          string   `json:"at"`
	SessionID   string   `json:"session_id"`
	Harness     string   `json:"harness"`
	Cwd         string   `json:"cwd"`
	PackIDs     []string `json:"pack_ids"`
	Opened      []string `json:"opened"`
	IndexOpened []string `json:"index_opened"`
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
	resultPaths []*regexp.Regexp
}

func newNoteOpenScan(dirs []string) *noteOpenScan {
	s := &noteOpenScan{dirSet: map[string]bool{}, pending: map[string]pendingNoteResult{}, seen: map[string]bool{}}
	s.home, _ = os.UserHomeDir()
	for _, d := range dirs {
		d = filepath.Clean(strings.TrimSpace(d))
		if d == "." || !filepath.IsAbs(d) || s.dirSet[d] {
			continue
		}
		s.dirSet[d] = true
		s.dirs = append(s.dirs, d)
		s.resultPaths = append(s.resultPaths, regexp.MustCompile(regexp.QuoteMeta(d+string(filepath.Separator))+`[^\s:'"`+"`"+`/]+\.md`))
	}
	return s
}

func scanNoteOpens(path string, dirs []string) (packIDs, opened, indexOpened []string, err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, nil, err
	}
	defer f.Close()
	s := newNoteOpenScan(dirs)
	reader := bufio.NewReaderSize(f, 64*1024)
	for {
		line, readErr := reader.ReadBytes('\n')
		if trimmed := strings.TrimSpace(string(line)); trimmed != "" {
			s.applyLine([]byte(trimmed))
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return nil, nil, nil, readErr
		}
	}
	return nonNil(s.packIDs), nonNil(s.opened), nonNil(s.indexOpened), nil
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
		if s.dirSet[target] || (strings.ContainsAny(filepath.Base(target), "*?") && s.dirSet[filepath.Dir(target)]) {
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
		if s.dirSet[p] || (strings.ContainsAny(filepath.Base(p), "*?") && s.dirSet[filepath.Dir(p)]) {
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
				s.open(m)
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

func (s *noteOpenScan) open(raw string) {
	p := s.clean(raw)
	if p == "" || !strings.HasSuffix(p, ".md") || strings.ContainsAny(filepath.Base(p), "*?") || !s.dirSet[filepath.Dir(p)] || s.seen[p] {
		return
	}
	s.seen[p] = true
	name := filepath.Base(p)
	if strings.EqualFold(name, "MEMORY.md") || strings.HasPrefix(name, "index-") {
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
	packIDs, opened, indexOpened, err := scanNoteOpens(transcriptPath, dirs)
	if err != nil {
		return NoteOpensRecord{}, err
	}
	return NoteOpensRecord{
		Schema:      NoteOpensSchema,
		At:          now.UTC().Format(time.RFC3339),
		SessionID:   fx.SessionID,
		Harness:     fx.Harness,
		Cwd:         fx.Cwd,
		PackIDs:     packIDs,
		Opened:      opened,
		IndexOpened: indexOpened,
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
