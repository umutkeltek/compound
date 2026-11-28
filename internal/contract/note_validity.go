package contract

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	NoteValiditySchema = "compound.note-validity.v1"
	NoteValidityRelDir = "observed/note-validity"

	NoteStatusCurrent  = "current"
	NoteStatusReplaced = "replaced"
	NoteStatusPartly   = "partly"
	NoteStatusEnded    = "ended"
	NoteStatusUnknown  = "unknown"
	NoteStatusCheck    = "check"

	NoteBasisJudged  = "judged"
	NoteBasisChecked = "checked"

	noteValidityNowTrueMax     = 160
	noteValidityLineMaxBytes   = 1 << 20
	noteValidityLedgerMaxBytes = 256 << 20
	noteValidityNoteMaxBytes   = 4 << 20
	noteValidityMaxHops        = 3
	noteValidityDateLayout     = "2006-01-02"
)

type ValidityConfig struct {
	Judges        []ValidityJudge `yaml:"judges"`
	MinConfidence float64         `yaml:"min_confidence"`
	Candidates    int             `yaml:"candidates"`
	CallBudgetMS  int             `yaml:"call_budget_ms"`
	LedgerDir     string          `yaml:"ledger_dir"`
	RedactCommand string          `yaml:"redact_command"`
}

type ValidityJudge struct {
	BaseURL    string `yaml:"base_url"`
	Model      string `yaml:"model"`
	APIKeyFile string `yaml:"api_key_file"`
	Company    string `yaml:"company"`
	Effort     string `yaml:"effort"`
}

func (c ValidityConfig) minConfidence() float64 {
	if c.MinConfidence <= 0 || c.MinConfidence > 1 {
		return 0.8
	}
	return c.MinConfidence
}

func (c ValidityConfig) candidateLimit() int {
	if c.Candidates <= 0 || c.Candidates > 8 {
		return 8
	}
	return c.Candidates
}

func (c ValidityConfig) callBudget() time.Duration {
	switch {
	case c.CallBudgetMS <= 0:
		return 90 * time.Second
	case c.CallBudgetMS > 300000:
		return 300 * time.Second
	}
	return time.Duration(c.CallBudgetMS) * time.Millisecond
}

func NoteValidityLedgerDir(homePath string, cfg *ValidityConfig, override string) (string, error) {
	dir := strings.TrimSpace(override)
	if dir == "" && cfg != nil {
		dir = strings.TrimSpace(cfg.LedgerDir)
	}
	if dir == "" {
		if strings.TrimSpace(homePath) == "" {
			return "", errors.New("no COMPOUND_HOME for the note verdict ledger")
		}
		return filepath.Join(homePath, filepath.FromSlash(NoteValidityRelDir)), nil
	}
	if strings.HasPrefix(dir, "~/") {
		osHome, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(osHome, dir[2:])
	}
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("note verdict ledger folder must be an absolute path: %s", dir)
	}
	return filepath.Clean(dir), nil
}

type NoteValidityVote struct {
	Route      string   `json:"route"`
	Company    string   `json:"company"`
	Status     string   `json:"status"`
	Confidence float64  `json:"confidence"`
	ReplacedBy []string `json:"replaced_by,omitempty"`
	NowTrue    string   `json:"now_true,omitempty"`
	Since      string   `json:"since,omitempty"`
	Error      string   `json:"error,omitempty"`
}

type NoteValidityEvidence struct {
	Candidates   []string `json:"candidates"`
	MissingPaths []string `json:"missing_paths"`
	Withheld     []string `json:"withheld,omitempty"`
	Skipped      string   `json:"skipped,omitempty"`
}

type NoteValidityRecord struct {
	Schema         string               `json:"schema"`
	ID             string               `json:"id"`
	At             string               `json:"at"`
	Note           string               `json:"note"`
	NoteHash       string               `json:"note_hash"`
	Status         string               `json:"status"`
	ReplacedBy     []string             `json:"replaced_by"`
	NowTrue        string               `json:"now_true"`
	Since          string               `json:"since"`
	EndedOn        string               `json:"ended_on"`
	Judges         []NoteValidityVote   `json:"judges"`
	CandidatesHash string               `json:"candidates_hash"`
	Evidence       NoteValidityEvidence `json:"evidence"`
	By             string               `json:"by"`
	UndoOf         string               `json:"undo_of"`
	Basis          string               `json:"basis,omitempty"`
	Reason         string               `json:"reason,omitempty"`
}

func (r NoteValidityRecord) atTime() time.Time {
	at, _ := time.Parse(time.RFC3339Nano, r.At)
	return at
}

func validNoteStatus(status string) bool {
	switch status {
	case NoteStatusCurrent, NoteStatusReplaced, NoteStatusPartly, NoteStatusEnded, NoteStatusUnknown, NoteStatusCheck:
		return true
	}
	return false
}

func noteStatusCorrects(status string) bool {
	return status == NoteStatusReplaced || status == NoteStatusPartly || status == NoteStatusEnded
}

func validNoteDate(value string) string {
	value = strings.TrimSpace(value)
	if len(value) < 10 {
		return ""
	}
	if _, err := time.Parse(noteValidityDateLayout, value[:10]); err != nil {
		return ""
	}
	return value[:10]
}

func AppendNoteValidityRecord(dir string, rec NoteValidityRecord, now time.Time) (NoteValidityRecord, error) {
	if strings.TrimSpace(dir) == "" || !filepath.IsAbs(dir) {
		return rec, fmt.Errorf("note verdict ledger folder must be an absolute path: %q", dir)
	}
	rec.Schema = NoteValiditySchema
	if !validNoteStatus(rec.Status) {
		return rec, fmt.Errorf("note verdict status %q is not one of current, replaced, partly, ended, check, unknown", rec.Status)
	}
	if !filepath.IsAbs(rec.Note) || strings.TrimSpace(rec.NoteHash) == "" {
		return rec, fmt.Errorf("note verdict needs an absolute note path and its hash")
	}
	if strings.TrimSpace(rec.By) == "" {
		return rec, fmt.Errorf("note verdict needs a recorder (by)")
	}
	if rec.ReplacedBy == nil {
		rec.ReplacedBy = []string{}
	}
	if rec.Judges == nil {
		rec.Judges = []NoteValidityVote{}
	}
	if rec.Evidence.Candidates == nil {
		rec.Evidence.Candidates = []string{}
	}
	if rec.Evidence.MissingPaths == nil {
		rec.Evidence.MissingPaths = []string{}
	}
	rec.NowTrue = clipBytes(sanitizeBriefText(rec.NowTrue), noteValidityNowTrueMax)
	rec.Since = validNoteDate(rec.Since)
	rec.EndedOn = validNoteDate(rec.EndedOn)
	if now.IsZero() {
		now = time.Now()
	}
	rec.At = now.UTC().Format(time.RFC3339Nano)
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return rec, err
	}
	rec.ID = "nv_" + hex.EncodeToString(raw[:])
	line, err := json.Marshal(rec)
	if err != nil {
		return rec, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return rec, err
	}
	path := filepath.Join(dir, now.UTC().Format("2006-01")+".ndjson")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return rec, err
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		f.Close()
		return rec, err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return rec, err
	}
	return rec, f.Close()
}

type NoteValidityLedger struct {
	Dir      string
	Records  []NoteValidityRecord
	Problems []string
	byNote   map[string][]int
	undone   map[string]bool
}

func LoadNoteValidityLedger(dir string) (*NoteValidityLedger, error) {
	l := &NoteValidityLedger{Dir: dir, byNote: map[string][]int{}, undone: map[string]bool{}}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return l, nil
	}
	if err != nil {
		return l, err
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".ndjson") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	total := int64(0)
	for _, name := range names {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			return l, err
		}
		total += info.Size()
		if total > noteValidityLedgerMaxBytes {
			return l, fmt.Errorf("note verdict ledger is over %d bytes", noteValidityLedgerMaxBytes)
		}
		if err := l.readFile(filepath.Join(dir, name)); err != nil {
			return l, err
		}
	}
	return l, nil
}

func (l *NoteValidityLedger) readFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 64<<10)
	lineNo := 0
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			lineNo++
			l.addLine(filepath.Base(path), lineNo, bytes.TrimSpace(line))
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func (l *NoteValidityLedger) addLine(file string, lineNo int, line []byte) {
	if len(line) == 0 {
		return
	}
	if len(line) > noteValidityLineMaxBytes {
		l.Problems = append(l.Problems, fmt.Sprintf("%s line %d: over %d bytes", file, lineNo, noteValidityLineMaxBytes))
		return
	}
	var rec NoteValidityRecord
	if err := json.Unmarshal(line, &rec); err != nil || rec.Schema != NoteValiditySchema || !validNoteStatus(rec.Status) || rec.Note == "" {
		l.Problems = append(l.Problems, fmt.Sprintf("%s line %d: not a note verdict record", file, lineNo))
		return
	}
	rec.Note = filepath.Clean(rec.Note)
	l.Records = append(l.Records, rec)
	l.byNote[rec.Note] = append(l.byNote[rec.Note], len(l.Records)-1)
	if rec.UndoOf != "" {
		l.undone[rec.UndoOf] = true
	}
}

func (l *NoteValidityLedger) newest(note string, match func(NoteValidityRecord) bool) (NoteValidityRecord, bool) {
	if l == nil {
		return NoteValidityRecord{}, false
	}
	best, found := -1, false
	var bestAt time.Time
	for _, i := range l.byNote[filepath.Clean(note)] {
		rec := l.Records[i]
		if match != nil && !match(rec) {
			continue
		}
		at := rec.atTime()
		if !found || !at.Before(bestAt) {
			best, bestAt, found = i, at, true
		}
	}
	if !found {
		return NoteValidityRecord{}, false
	}
	return l.Records[best], true
}

func (l *NoteValidityLedger) NewestForHash(note, hash string) (NoteValidityRecord, bool) {
	return l.newest(note, func(r NoteValidityRecord) bool { return r.NoteHash == hash })
}

func (l *NoteValidityLedger) Newest(note string) (NoteValidityRecord, bool) {
	return l.newest(note, nil)
}

func (l *NoteValidityLedger) Undone(id string) bool {
	return l != nil && l.undone[id]
}

func (l *NoteValidityLedger) Notes() []string {
	if l == nil {
		return nil
	}
	out := make([]string, 0, len(l.byNote))
	for note := range l.byNote {
		out = append(out, note)
	}
	sort.Strings(out)
	return out
}

func NoteFileHash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a regular file", path)
	}
	if info.Size() > noteValidityNoteMaxBytes {
		return "", fmt.Errorf("%s is over %d bytes", path, noteValidityNoteMaxBytes)
	}
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(f, noteValidityNoteMaxBytes+1)); err != nil {
		return "", err
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

type noteValidityView struct {
	ledger *NoteValidityLedger
	hashes map[string]string
	heads  map[string]noteHead
}

func newNoteValidityView(ledger *NoteValidityLedger) *noteValidityView {
	return &noteValidityView{ledger: ledger, hashes: map[string]string{}, heads: map[string]noteHead{}}
}

func (v *noteValidityView) hash(path string) string {
	path = filepath.Clean(path)
	if h, ok := v.hashes[path]; ok {
		return h
	}
	h, err := NoteFileHash(path)
	if err != nil {
		h = ""
	}
	v.hashes[path] = h
	return h
}

func (v *noteValidityView) head(path string) noteHead {
	path = filepath.Clean(path)
	if h, ok := v.heads[path]; ok {
		return h
	}
	h := readNoteHead(path)
	v.heads[path] = h
	return h
}

func (v *noteValidityView) verdict(path string) (NoteValidityRecord, bool) {
	hash := v.hash(path)
	if hash == "" {
		return NoteValidityRecord{}, false
	}
	return v.ledger.NewestForHash(path, hash)
}

func (v *noteValidityView) readable(path string) bool {
	if !filepath.IsAbs(path) || v.hash(path) == "" {
		return false
	}
	h := v.head(path)
	return h.description != "" && !h.personal
}

func (v *noteValidityView) firstReadableTarget(rec NoteValidityRecord) string {
	for _, target := range rec.ReplacedBy {
		target = filepath.Clean(target)
		if target != filepath.Clean(rec.Note) && v.readable(target) {
			return target
		}
	}
	return ""
}

func (v *noteValidityView) usableTarget(rec NoteValidityRecord) string {
	for _, target := range rec.ReplacedBy {
		target = filepath.Clean(target)
		if target == filepath.Clean(rec.Note) || !v.readable(target) {
			continue
		}
		if next, ok := v.verdict(target); ok && next.Status == NoteStatusReplaced && v.firstReadableTarget(next) == "" {
			continue
		}
		return target
	}
	return ""
}

type noteResolution struct {
	verdict     NoteValidityRecord
	hasVerdict  bool
	replacement string
	pointer     string
	loop        bool
}

func (v *noteValidityView) resolve(path string) noteResolution {
	path = filepath.Clean(path)
	out := noteResolution{}
	out.verdict, out.hasVerdict = v.verdict(path)
	if !out.hasVerdict || out.verdict.Status != NoteStatusReplaced {
		return out
	}
	if out.verdict.Basis != NoteBasisChecked {
		out.pointer = v.usableTarget(out.verdict)
		return out
	}
	visited := map[string]bool{path: true}
	cur := path
	rec := out.verdict
	for hop := 0; hop < noteValidityMaxHops; hop++ {
		next := v.usableTarget(rec)
		if next == "" {
			break
		}
		if visited[next] {
			out.loop = true
			return out
		}
		visited[next] = true
		cur = next
		nextRec, ok := v.verdict(cur)
		if !ok || nextRec.Status != NoteStatusReplaced || nextRec.Basis != NoteBasisChecked {
			break
		}
		rec = nextRec
	}
	if cur != path {
		out.replacement = cur
	}
	return out
}

func UndoNoteVerdict(dir, note, by, reason string, now time.Time) (NoteValidityRecord, error) {
	if strings.TrimSpace(by) == "" || strings.TrimSpace(reason) == "" {
		return NoteValidityRecord{}, errors.New("undo needs --by and --reason")
	}
	abs, err := filepath.Abs(strings.TrimSpace(note))
	if err != nil {
		return NoteValidityRecord{}, err
	}
	hash, err := NoteFileHash(abs)
	if err != nil {
		return NoteValidityRecord{}, err
	}
	ledger, err := LoadNoteValidityLedger(dir)
	if err != nil {
		return NoteValidityRecord{}, err
	}
	prev, ok := ledger.NewestForHash(abs, hash)
	if !ok || prev.UndoOf != "" || prev.Status == NoteStatusCurrent {
		return NoteValidityRecord{}, fmt.Errorf("no verdict to undo for %s as it is now", abs)
	}
	return AppendNoteValidityRecord(dir, NoteValidityRecord{
		Note: abs, NoteHash: hash, Status: NoteStatusCurrent, CandidatesHash: prev.CandidatesHash,
		Evidence: NoteValidityEvidence{Candidates: prev.Evidence.Candidates, MissingPaths: prev.Evidence.MissingPaths},
		By:       strings.TrimSpace(by), UndoOf: prev.ID, Reason: clipBytes(sanitizeBriefText(reason), 500),
	}, now)
}
