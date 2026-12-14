package contract

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The note picker. Meaning match ranks each note by one vector, and the
// note an agent must read is often ranked too low to be shown, or to be
// among any shortlist taken from that ranking. When a picker is configured
// (`picker:` in config/memory-notes.yaml: a chat model behind an
// OpenAI-compatible address), the brief sends it the whole note index in
// parts sent at once, one line per note (file name and one-line description),
// with the task, and up to pickerPlaces of the best-scored notes it names
// are added after the notes words and meaning chose. The picker adds, it
// never removes: a version that let the picks take the places meaning had
// chosen dropped a meaning-chosen note that held a must-read fact.
//
// The requests are started before the rest of the brief is built
// (StartOrientBriefPicker) and waited on at the end, under one deadline
// counted from the start, so their time overlaps the brief's own work. It
// does not need meaning match. The index lists the notes in a fixed order
// (folder order, then file name), so its long text is the same from one
// brief to the next and the server can reuse it.
//
// Only the task, file names and descriptions leave the machine: never a note
// body, and never a personal note (front matter `type: user`). A failure
// (no answer by the deadline, a refused connection, an error status, an
// unreadable answer, no usable name in it, an index over the size limits)
// adds one line saying so, keeps the picks of the parts that answered, and
// never fails the brief.

const (
	pickerDefaultBudget = 4000 * time.Millisecond
	pickerMaxBudget     = 8 * time.Second
	// pickerMaxNotes bounds the index and pickerMaxRequestBytes one part's
	// request. Over either, no request is sent.
	pickerMaxNotes        = 2000
	pickerMaxRequestBytes = 400 << 10
	pickerPartBytes       = 72000
	pickerMinPartBytes    = 8000
	pickerMaxParts        = 8
	pickerMinScore        = 3
	pickerMaxScore        = 10
	pickerFirstScore      = 8
	// pickerDescriptionRunes clips a long description in the index.
	pickerDescriptionRunes = 220
	pickerMaxTaskRunes     = 2000
	pickerMaxAnswerBytes   = 1 << 20
	pickerMaxKeyFileBytes  = 4096
	// pickerPlaces is how many picked notes may be added to the list words
	// and meaning chose.
	pickerPlaces = 3
)

func pickerInstruction(parts int) string {
	index, scope := "ONE PART of the index", "this part"
	if parts == 1 {
		index, scope = "the index", "the index"
	}
	return "An agent is about to start a task for the owner of a small software company. Below is " + index + " of the company " +
		"memory: one line per note (file name: one-line summary). Pick at most 4 notes from " + scope + " that the agent must " +
		"read BEFORE acting: the ones whose rule, trap or decision would change what the agent does on this task. Prefer a " +
		"note that prevents a costly mistake over a note that is merely about the same topic. A summary that starts with a " +
		"flag in brackets such as [OUT OF DATE], [PARTLY OUT OF DATE], [MAY BE OUT OF DATE] or [ENDED <date>] was judged no " +
		"longer fully true: prefer a current note on the same subject over it. Give each pick a score from 0 " +
		"to 10: 9-10 = ignoring it would likely cause a costly mistake on this task; 6-8 = it changes how the task should be " +
		"done; 3-5 = useful background; below 3 = only the same topic. If nothing in " + scope + " matters for the task, " +
		"return an empty list. Return JSON: {\"pick\": [{\"file\": \"<file name exactly as written>\", \"score\": <number>}]}" +
		"\n\nNOTE INDEX\n"
}

// PickerConfig is the `picker:` section of config/memory-notes.yaml. Absent
// means no picker: the notes are the word and meaning ranking's.
type PickerConfig struct {
	// BaseURL is the chat server's OpenAI-compatible base address (the
	// request goes to BaseURL + "/chat/completions").
	BaseURL string `yaml:"base_url"`
	Model   string `yaml:"model"`
	// APIKeyFile, when set, is the file holding the bearer key. Absolute, or
	// relative to the home directory with a leading "~/".
	APIKeyFile string `yaml:"api_key_file"`
	// BudgetMS is the one deadline, counted from the start of the brief, for
	// reading the index, connecting and answering. Default 4000; capped at 8000.
	BudgetMS int `yaml:"budget_ms"`
	// Candidates is the most notes the index may carry. Default (0) and
	// the hard cap are 2000. An index with more notes is not sent at all.
	Candidates int `yaml:"candidates"`
	// Effort, when set, is sent as reasoning_effort.
	Effort    string `yaml:"effort"`
	PartBytes int    `yaml:"part_bytes"`
}

// Enabled reports whether a picker is configured.
func (c PickerConfig) Enabled() bool {
	return strings.TrimSpace(c.BaseURL) != "" && strings.TrimSpace(c.Model) != ""
}

// Budget is the deadline for all picker requests, counted from their start.
func (c PickerConfig) Budget() time.Duration {
	if c.BudgetMS <= 0 {
		return pickerDefaultBudget
	}
	d := time.Duration(c.BudgetMS) * time.Millisecond
	if d > pickerMaxBudget {
		return pickerMaxBudget
	}
	return d
}

// NoteLimit is the most notes the index may carry.
func (c PickerConfig) NoteLimit() int {
	if c.Candidates <= 0 || c.Candidates > pickerMaxNotes {
		return pickerMaxNotes
	}
	return c.Candidates
}

func (c PickerConfig) PartLimit() int {
	switch {
	case c.PartBytes <= 0:
		return pickerPartBytes
	case c.PartBytes > pickerMaxRequestBytes/2:
		return pickerMaxRequestBytes / 2
	case c.PartBytes < pickerMinPartBytes:
		return pickerMinPartBytes
	}
	return c.PartBytes
}

// pickerOffLine is the one line the brief prints when the picker was asked
// but gave no usable answer.
func pickerOffLine(reason string) string {
	return "Note picker off (" + reason + "); notes chosen by words and meaning."
}

func pickerPartlyOffLine(failed, parts int, reason string) string {
	return fmt.Sprintf("Note picker partly off (%d of %d parts: %s); the other notes were chosen by words and meaning.", failed, parts, reason)
}

// OrientBriefPicker is the note picker requests in flight for a brief.
type OrientBriefPicker struct {
	budget   time.Duration
	deadline time.Time
	done     chan struct{}
	mu       sync.Mutex
	reason   string
	answers  []pickerPartAnswer
	cached   []string
}

type pickerPartAnswer struct {
	picks  []pickerPick
	reason string
}

type pickerPick struct {
	key   string
	score float64
}

// StartOrientBriefPicker reads the note index for this task's checkout and
// sends it to the picker in the background; it returns nil, and sends
// nothing, when no picker is configured or the task text is empty. It never
// blocks: the brief waits for the answer when it chooses its notes.
func StartOrientBriefPicker(homePath string, in Input) *OrientBriefPicker {
	cfg, err := LoadMemoryNotesConfig(homePath)
	if err != nil || !cfg.Picker.Enabled() || strings.TrimSpace(in.Task) == "" {
		return nil
	}
	p := &OrientBriefPicker{budget: cfg.Picker.Budget(), done: make(chan struct{})}
	p.deadline = time.Now().Add(p.budget)
	p.reason = pickerSlowReason(p.budget)
	dirs := briefNoteDirs(cfg, in.Cwd)
	go func() {
		defer close(p.done)
		p.run(homePath, cfg, in.Task, dirs)
	}()
	return p
}

func (p *OrientBriefPicker) wait() ([]string, string) {
	if p == nil {
		return nil, ""
	}
	timer := time.NewTimer(time.Until(p.deadline))
	defer timer.Stop()
	select {
	case <-p.done:
	case <-timer.C:
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.cached) > 0 {
		return p.cached, ""
	}
	return pickerOutcome(p.reason, p.answers)
}

func (p *OrientBriefPicker) settle(reason string, answers []pickerPartAnswer) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.reason, p.answers = reason, answers
}

func (p *OrientBriefPicker) run(homePath string, notesCfg MemoryNotesConfig, task string, dirs []string) {
	cfg := notesCfg.Picker
	now := time.Now()
	docs, notes, _ := readNoteDocs(dirs, now)
	index := withPickerValidityFlags(pickerIndex(dirs, docs, notes), pickerValidityFlags(homePath, notesCfg.Validity, now))
	if len(index) == 0 {
		p.settle("", nil)
		return
	}
	bodies, reason := planPickerRequests(cfg, task, index)
	if reason != "" {
		p.settle(reason, nil)
		return
	}
	key, err := readPickerKey(cfg.APIKeyFile)
	if err != nil {
		p.settle("api key file unreadable", nil)
		return
	}
	cache := newPickerCache(homePath, cfg.BaseURL, key, bodies, index)
	if keys := cache.load(); len(keys) > 0 {
		p.mu.Lock()
		p.cached = keys
		p.mu.Unlock()
		return
	}
	answers := make([]pickerPartAnswer, len(bodies))
	for i := range answers {
		answers[i].reason = pickerSlowReason(p.budget)
	}
	p.settle("", answers)
	byName := make(map[string]string, len(index))
	for _, e := range index {
		byName[e.name] = e.key
	}
	ctx, cancel := context.WithDeadline(context.Background(), p.deadline)
	defer cancel()
	var wg sync.WaitGroup
	for i, body := range bodies {
		wg.Add(1)
		go func() {
			defer wg.Done()
			picks, reason := askPicker(ctx, cfg, key, body, byName, p.budget)
			p.mu.Lock()
			defer p.mu.Unlock()
			p.answers[i] = pickerPartAnswer{picks: picks, reason: reason}
		}()
	}
	wg.Wait()
	if keys, notice := pickerOutcome("", answers); notice == "" && len(keys) > 0 && ctx.Err() == nil {
		cache.save(keys)
	}
}

func pickerSlowReason(budget time.Duration) string {
	return fmt.Sprintf("no answer within %d ms", budget.Milliseconds())
}

// pickerEntry is one line of the index: the name the picker sees and the
// note it stands for.
type pickerEntry struct {
	name, key, line, flag string
}

func (e pickerEntry) text() string {
	if e.flag != "" {
		return e.name + ": " + e.flag + " " + e.line
	}
	return e.name + ": " + e.line
}

// pickerIndex is the index the picker reads: every note of docs that is not
// personal, in folder order and then file name order, whatever the task. A
// file name found in more than one folder is listed once, for the note in
// the first folder (the configured folders, then the checkout's own); the
// others of that name cannot be picked.
func pickerIndex(dirs []string, docs []briefDoc, notes map[string]BriefNote) []pickerEntry {
	order := map[string]int{}
	for i, d := range dirs {
		d = filepath.Clean(strings.TrimSpace(d))
		if _, ok := order[d]; !ok {
			order[d] = i
		}
	}
	var entries []pickerEntry
	for _, d := range docs {
		if d.personal {
			continue
		}
		note := notes[d.key]
		line := clipMeaningRunes(sanitizeBriefText(note.Line), pickerDescriptionRunes)
		entries = append(entries, pickerEntry{name: sanitizeBriefText(note.File), key: d.key, line: line})
	}
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := order[filepath.Dir(entries[i].key)], order[filepath.Dir(entries[j].key)]
		if a != b {
			return a < b
		}
		return entries[i].name < entries[j].name
	})
	seen := map[string]bool{}
	out := entries[:0]
	for _, e := range entries {
		if e.name == "" || seen[e.name] {
			continue
		}
		seen[e.name] = true
		out = append(out, e)
	}
	return out
}

func splitPickerIndex(index []pickerEntry, partBytes int) [][]pickerEntry {
	total := 0
	for _, e := range index {
		total += len(e.text()) + 1
	}
	count := (total + partBytes - 1) / partBytes
	if count <= 1 {
		return [][]pickerEntry{index}
	}
	parts := make([][]pickerEntry, 0, count)
	start, before := 0, 0
	for i, e := range index {
		size := len(e.text()) + 1
		if i > start && len(parts) < count-1 && (2*before+size)*count > 2*total*(len(parts)+1) {
			parts = append(parts, index[start:i])
			start = i
		}
		before += size
	}
	return append(parts, index[start:])
}

func planPickerRequests(cfg PickerConfig, task string, index []pickerEntry) ([][]byte, string) {
	if limit := cfg.NoteLimit(); len(index) > limit {
		return nil, fmt.Sprintf("note index too large: %d notes, limit %d", len(index), limit)
	}
	parts := splitPickerIndex(index, cfg.PartLimit())
	if len(parts) > pickerMaxParts {
		return nil, fmt.Sprintf("note index too large: %d parts, limit %d", len(parts), pickerMaxParts)
	}
	instruction := pickerInstruction(len(parts))
	bodies := make([][]byte, 0, len(parts))
	for _, part := range parts {
		body, reason := buildPickerRequest(cfg, task, instruction, part)
		if reason != "" {
			return nil, reason
		}
		bodies = append(bodies, body)
	}
	return bodies, ""
}

type pickerMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type pickerRequest struct {
	Model           string            `json:"model"`
	Messages        []pickerMessage   `json:"messages"`
	ResponseFormat  map[string]string `json:"response_format"`
	ReasoningEffort string            `json:"reasoning_effort,omitempty"`
}

type pickerRequestAtTemperatureZero struct {
	pickerRequest
	Temperature float64 `json:"temperature"`
}

func buildPickerRequest(cfg PickerConfig, task, instruction string, part []pickerEntry) ([]byte, string) {
	var system strings.Builder
	system.WriteString(instruction)
	for i, e := range part {
		if i > 0 {
			system.WriteByte('\n')
		}
		system.WriteString(e.text())
	}
	req := pickerRequest{
		Model: strings.TrimSpace(cfg.Model),
		Messages: []pickerMessage{
			{Role: "system", Content: system.String()},
			{Role: "user", Content: "TASK: " + clipMeaningRunes(sanitizeBriefText(task), pickerMaxTaskRunes)},
		},
		ResponseFormat:  map[string]string{"type": "json_object"},
		ReasoningEffort: strings.TrimSpace(cfg.Effort),
	}
	body, err := json.Marshal(pickerRequestAtTemperatureZero{pickerRequest: req, Temperature: 0})
	if err != nil {
		return nil, "request not built"
	}
	if len(body) > pickerMaxRequestBytes {
		return nil, fmt.Sprintf("note index too large: %d bytes, limit %d", len(body), pickerMaxRequestBytes)
	}
	return body, ""
}

func askPicker(ctx context.Context, cfg PickerConfig, key string, body []byte, byName map[string]string, budget time.Duration) ([]pickerPick, string) {
	raw, reason := postChatCompletion(ctx, cfg.BaseURL, key, body, budget, "picker")
	if reason != "" {
		return nil, reason
	}
	return parsePickerAnswer(raw, byName)
}

func postChatCompletion(ctx context.Context, baseURL, key string, body []byte, budget time.Duration, who string) ([]byte, string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(strings.TrimSpace(baseURL), "/")+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, who + " address unusable"
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, pickerSlowReason(budget)
		}
		return nil, who + " unavailable"
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, pickerMaxAnswerBytes))
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, pickerSlowReason(budget)
		}
		return nil, who + " unavailable"
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Sprintf("%s answered HTTP %d", who, resp.StatusCode)
	}
	return raw, ""
}

func parsePickerAnswer(raw []byte, byName map[string]string) ([]pickerPick, string) {
	var reply struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil || len(reply.Choices) == 0 {
		return nil, "unreadable answer"
	}
	var answer struct {
		Pick []json.RawMessage `json:"pick"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(reply.Choices[0].Message.Content)), &answer); err != nil {
		return nil, "unreadable answer"
	}
	var picks []pickerPick
	for i, entry := range answer.Pick {
		name, score, ok := readPickerEntry(entry, float64(pickerFirstScore-i))
		if !ok {
			continue
		}
		key, known := byName[name]
		if !known || score < pickerMinScore {
			continue
		}
		picks = append(picks, pickerPick{key: key, score: score})
	}
	return picks, ""
}

func readPickerEntry(raw json.RawMessage, positionScore float64) (string, float64, bool) {
	var name string
	if json.Unmarshal(raw, &name) == nil {
		return name, positionScore, true
	}
	var entry struct {
		File  string       `json:"file"`
		Score *json.Number `json:"score"`
	}
	if json.Unmarshal(raw, &entry) != nil {
		return "", 0, false
	}
	if entry.Score == nil {
		return entry.File, positionScore, true
	}
	score, err := strconv.ParseFloat(entry.Score.String(), 64)
	if err != nil && !errors.Is(err, strconv.ErrRange) {
		return "", 0, false
	}
	return entry.File, math.Max(0, math.Min(pickerMaxScore, score)), true
}

func pickerOutcome(reason string, answers []pickerPartAnswer) ([]string, string) {
	if reason != "" {
		return nil, pickerOffLine(reason)
	}
	var picks []pickerPick
	failed, firstReason := 0, ""
	for _, a := range answers {
		if a.reason == "" {
			picks = append(picks, a.picks...)
			continue
		}
		if failed == 0 {
			firstReason = a.reason
		}
		failed++
	}
	switch {
	case len(answers) == 0:
		return nil, ""
	case failed == len(answers):
		return nil, pickerOffLine(firstReason)
	case failed > 0:
		return rankPickerPicks(picks), pickerPartlyOffLine(failed, len(answers), firstReason)
	}
	keys := rankPickerPicks(picks)
	if len(keys) == 0 {
		return nil, pickerOffLine("empty answer")
	}
	return keys, ""
}

func rankPickerPicks(picks []pickerPick) []string {
	sort.SliceStable(picks, func(i, j int) bool { return picks[i].score > picks[j].score })
	seen := map[string]bool{}
	var keys []string
	for _, p := range picks {
		if !seen[p.key] {
			seen[p.key] = true
			keys = append(keys, p.key)
		}
	}
	return keys
}

// pickedDocs is the picked notes this brief can show, in the picker's
// order: a key the brief did not read, or a personal note, is left out.
func pickedDocs(keys []string, docs []briefDoc) []briefDoc {
	byKey := make(map[string]briefDoc, len(docs))
	for _, d := range docs {
		byKey[d.key] = d
	}
	var out []briefDoc
	for _, k := range keys {
		if d, ok := byKey[k]; ok && !d.personal {
			out = append(out, d)
		}
	}
	return out
}

// addNotePicks keeps ranked, every note at its place, and adds after it up
// to places picks it does not hold, in the picker's order. Last in the list,
// they are the first notes to give way at the size cap.
func addNotePicks(ranked, picks []briefDoc, places int) []briefDoc {
	out := append([]briefDoc(nil), ranked...)
	in := map[string]bool{}
	for _, d := range ranked {
		in[d.key] = true
	}
	added := 0
	for _, d := range picks {
		if added == places {
			break
		}
		if !in[d.key] {
			in[d.key] = true
			out = append(out, d)
			added++
		}
	}
	return out
}

func readPickerKey(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", nil
	}
	if strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		path = filepath.Join(home, path[2:])
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, pickerMaxKeyFileBytes))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

// fitPickedNotes fits the picked list into the room the cap leaves. Every
// note the brief shows without the picker (shown) that is still in picked
// stays; a note of the list without the picker (base) that the cap left out
// stays out; the picks enter in rank order while they fit.
func fitPickedNotes(picked, base, shown []BriefNote, fits func([]BriefNote) bool) []BriefNote {
	key := func(n BriefNote) string { return n.Dir + "\x00" + n.File }
	inPicked := map[string]bool{}
	for _, n := range picked {
		inPicked[key(n)] = true
	}
	inBase := map[string]bool{}
	for _, n := range base {
		inBase[key(n)] = true
	}
	required := map[string]bool{}
	for _, n := range shown {
		if inPicked[key(n)] {
			required[key(n)] = true
		}
	}
	var kept []BriefNote
	for i, n := range picked {
		if required[key(n)] {
			kept = append(kept, n)
			continue
		}
		if inBase[key(n)] {
			continue
		}
		trial := append(append([]BriefNote(nil), kept...), n)
		for _, rest := range picked[i+1:] {
			if required[key(rest)] {
				trial = append(trial, rest)
			}
		}
		if fits(trial) {
			kept = append(kept, n)
		}
	}
	return kept
}

// withPickerNotice adds the picker's notice to the memory lines, before the
// "(+N more ...)" line when there is one.
func withPickerNotice(memory []string, notice string) []string {
	line := "- " + briefLine(notice)
	n := len(memory)
	if n > 0 && strings.HasPrefix(memory[n-1], "(+") {
		out := append([]string(nil), memory[:n-1]...)
		return append(out, line, memory[n-1])
	}
	return append(append([]string(nil), memory...), line)
}
