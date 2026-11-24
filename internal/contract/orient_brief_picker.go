package contract

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// The note picker. Meaning match ranks each note by one vector, and the
// note an agent must read is often ranked too low to be shown, or to be
// among any shortlist taken from that ranking. When a picker is configured
// (`picker:` in config/memory-notes.yaml: a chat model behind an
// OpenAI-compatible address), the brief sends it the whole note index, one
// line per note (file name and one-line description), with the task, and
// up to pickerPlaces of the notes it names are added after the notes words
// and meaning chose. The picker adds, it never removes: a version that let
// the picks take the places meaning had chosen dropped a meaning-chosen
// note that held a must-read fact.
//
// The request is started before the rest of the brief is built
// (StartOrientBriefPicker) and waited on at the end, under one deadline
// counted from the start, so its time overlaps the brief's own work. It
// does not need meaning match. The index lists the notes in a fixed order
// (folder order, then file name), so its long text is the same from one
// brief to the next and the server can reuse it.
//
// Only the task, file names and descriptions leave the machine: never a note
// body, and never a personal note (front matter `type: user`). Any failure
// (no answer by the deadline, a refused connection, an error status, an
// unreadable answer, no usable name in it, an index over the size limits)
// leaves the notes exactly as words and meaning chose them and adds one line
// saying so; it never fails the brief.

const (
	pickerDefaultBudget = 4000 * time.Millisecond
	pickerMaxBudget     = 8 * time.Second
	// pickerMaxNotes and pickerMaxRequestBytes bound what one request may
	// carry. Over either, no request is sent: the index is never cut.
	pickerMaxNotes        = 2000
	pickerMaxRequestBytes = 400 << 10
	// pickerDescriptionRunes clips a long description in the index.
	pickerDescriptionRunes = 220
	pickerMaxTaskRunes     = 2000
	pickerMaxAnswerBytes   = 1 << 20
	pickerMaxKeyFileBytes  = 4096
	// pickerPlaces is how many picked notes may be added to the list words
	// and meaning chose.
	pickerPlaces = 3
)

// pickerInstruction is the instruction the whole-index picker was measured
// with offline; the index follows it in the same system message.
const pickerInstruction = "An agent is about to start a task for the owner of a small software company. Below is the index of the company " +
	"memory: one line per note (file name: one-line summary). Pick the 6 notes the agent must read BEFORE acting: the ones " +
	"whose rule, trap or decision would change what the agent does on this task. Prefer a note that prevents a costly " +
	"mistake over a note that is merely about the same topic. " +
	"Return JSON: {\"pick\": [six file names exactly as written, most important first]}\n\nNOTE INDEX\n"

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
	// Candidates is the most notes one request may carry. Default (0) and
	// the hard cap are 2000. An index with more notes is not sent at all.
	Candidates int `yaml:"candidates"`
	// Effort, when set, is sent as reasoning_effort.
	Effort string `yaml:"effort"`
}

// Enabled reports whether a picker is configured.
func (c PickerConfig) Enabled() bool {
	return strings.TrimSpace(c.BaseURL) != "" && strings.TrimSpace(c.Model) != ""
}

// Budget is the deadline for one picker request, counted from its start.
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

// NoteLimit is the most notes one request may carry.
func (c PickerConfig) NoteLimit() int {
	if c.Candidates <= 0 || c.Candidates > pickerMaxNotes {
		return pickerMaxNotes
	}
	return c.Candidates
}

// pickerOffLine is the one line the brief prints when the picker was asked
// but gave no usable answer.
func pickerOffLine(reason string) string {
	return "Note picker off (" + reason + "); notes chosen by words and meaning."
}

// OrientBriefPicker is one note picker request in flight for a brief.
type OrientBriefPicker struct {
	budget   time.Duration
	deadline time.Time
	done     chan struct{}
	// keys are the picked notes (folder + file name), in the picker's
	// order; reason says why there are none. Both are set before done closes.
	keys   []string
	reason string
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
	dirs := briefNoteDirs(cfg, in.Cwd)
	go func() {
		defer close(p.done)
		p.keys, p.reason = runNotePicker(cfg.Picker, in.Task, dirs, p.deadline, p.budget)
	}()
	return p
}

// wait returns the picked note keys, or the reason there are none, waiting
// no later than the deadline.
func (p *OrientBriefPicker) wait() ([]string, string) {
	if p == nil {
		return nil, ""
	}
	select {
	case <-p.done:
		return p.keys, p.reason
	default:
	}
	timer := time.NewTimer(time.Until(p.deadline))
	defer timer.Stop()
	select {
	case <-p.done:
		return p.keys, p.reason
	case <-timer.C:
		return nil, pickerSlowReason(p.budget)
	}
}

func pickerSlowReason(budget time.Duration) string {
	return fmt.Sprintf("no answer within %d ms", budget.Milliseconds())
}

// pickerEntry is one line of the index: the name the picker sees and the
// note it stands for.
type pickerEntry struct {
	name, key, line string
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

// buildPickerRequest is the request body: the instruction and the whole
// index in the system message, the task alone in the user message. It
// returns a reason instead when the index is over a limit.
func buildPickerRequest(cfg PickerConfig, task string, index []pickerEntry) ([]byte, string) {
	if limit := cfg.NoteLimit(); len(index) > limit {
		return nil, fmt.Sprintf("note index too large: %d notes, limit %d", len(index), limit)
	}
	var system strings.Builder
	system.WriteString(pickerInstruction)
	for i, e := range index {
		if i > 0 {
			system.WriteByte('\n')
		}
		system.WriteString(e.name + ": " + e.line)
	}
	body, err := json.Marshal(pickerRequest{
		Model: strings.TrimSpace(cfg.Model),
		Messages: []pickerMessage{
			{Role: "system", Content: system.String()},
			{Role: "user", Content: "TASK: " + clipMeaningRunes(sanitizeBriefText(task), pickerMaxTaskRunes)},
		},
		ResponseFormat:  map[string]string{"type": "json_object"},
		ReasoningEffort: strings.TrimSpace(cfg.Effort),
	})
	if err != nil {
		return nil, "request not built"
	}
	if len(body) > pickerMaxRequestBytes {
		return nil, fmt.Sprintf("note index too large: %d bytes, limit %d", len(body), pickerMaxRequestBytes)
	}
	return body, ""
}

// runNotePicker reads the index, sends one request (no retry) under the
// deadline and returns the picked note keys, or the reason there are none.
// No note to offer means no request and no reason.
func runNotePicker(cfg PickerConfig, task string, dirs []string, deadline time.Time, budget time.Duration) ([]string, string) {
	docs, notes, _ := readNoteDocs(dirs, time.Now())
	index := pickerIndex(dirs, docs, notes)
	if len(index) == 0 {
		return nil, ""
	}
	body, reason := buildPickerRequest(cfg, task, index)
	if reason != "" {
		return nil, reason
	}
	key, err := readPickerKey(cfg.APIKeyFile)
	if err != nil {
		return nil, "api key file unreadable"
	}
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, "picker address unusable"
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
		return nil, "picker unavailable"
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, pickerMaxAnswerBytes))
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, pickerSlowReason(budget)
		}
		return nil, "picker unavailable"
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Sprintf("picker answered HTTP %d", resp.StatusCode)
	}
	return parsePickerAnswer(raw, index)
}

// parsePickerAnswer reads {"pick": [file names]} from the chat answer. A name
// matches an index line exactly or is dropped; a repeated name is dropped.
// An answer with no usable name is the "empty answer" failure.
func parsePickerAnswer(raw []byte, index []pickerEntry) ([]string, string) {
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
		Pick []any `json:"pick"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(reply.Choices[0].Message.Content)), &answer); err != nil {
		return nil, "unreadable answer"
	}
	byName := make(map[string]string, len(index))
	for _, e := range index {
		byName[e.name] = e.key
	}
	seen := map[string]bool{}
	var keys []string
	for _, v := range answer.Pick {
		name, ok := v.(string)
		if !ok {
			continue
		}
		key, ok := byName[name]
		if !ok || seen[key] {
			continue
		}
		seen[key] = true
		keys = append(keys, key)
	}
	if len(keys) == 0 {
		return nil, "empty answer"
	}
	return keys, ""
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
