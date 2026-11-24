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

// The note picker. Meaning match ranks each note by one vector, so the note
// an agent must read is often among the embedder's first thirty but not
// among the six the brief shows. When a picker is configured (`picker:` in
// config/memory-notes.yaml: a chat model behind an OpenAI-compatible
// address), the brief sends it the task and, for each candidate note, its
// file name and one-line description, and up to pickerPlaces of its picks
// are added after the notes words and meaning chose. The picker adds, it
// never removes: a first version let the picks take the places meaning had
// chosen, and on the tuning tasks it dropped a meaning-chosen note that held
// a must-read fact.
//
// Only the task, file names and descriptions leave the machine: never a note
// body, and never a personal note (front matter `type: user`). The picker
// runs only when meaning match answered for this brief, because its
// candidates are the embedder's ranking. Any failure (no answer within the
// budget, a refused connection, an error status, an unreadable or invalid
// answer) leaves the notes exactly as words and meaning chose them and adds
// one line saying so; it never fails the brief.

const (
	pickerDefaultBudget     = 2500 * time.Millisecond
	pickerMaxBudget         = 8 * time.Second
	pickerDefaultCandidates = 30
	pickerMaxCandidates     = 40
	// pickerDescriptionBytes clips a long description in the request.
	pickerDescriptionBytes = 260
	pickerMaxTaskBytes     = 2000
	pickerMaxAnswerBytes   = 1 << 20
	pickerMaxKeyFileBytes  = 4096
	// pickerPlaces is how many notes the picker may add: as many as meaning
	// adds to the word matches.
	pickerPlaces = briefNoteMeaningSlots
)

// pickerSystemPrompt is the prompt the picker was measured with offline;
// %d is the number of candidates listed.
const pickerSystemPrompt = "An agent is about to start a task for the owner of a small software company. Below are %d notes from the\n" +
	"company memory (number, file name, one-line summary). Pick the 6 notes the agent must read BEFORE acting: the ones\n" +
	"whose rule, trap or decision would change what the agent does on this task. Prefer a note that prevents a costly\n" +
	"mistake over a note that is merely about the same topic. Return JSON: {\"pick\": [six numbers, most important first]}"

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
	// BudgetMS is the one deadline for connecting and answering. Default
	// 2500; capped at 8000.
	BudgetMS int `yaml:"budget_ms"`
	// Candidates is how many notes, by meaning score, are offered besides the
	// ones the brief would show anyway. Default 30; capped at 40.
	Candidates int `yaml:"candidates"`
	// Effort, when set, is sent as reasoning_effort.
	Effort string `yaml:"effort"`
}

// Enabled reports whether a picker is configured.
func (c PickerConfig) Enabled() bool {
	return strings.TrimSpace(c.BaseURL) != "" && strings.TrimSpace(c.Model) != ""
}

// Budget is the deadline for one picker request.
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

// CandidateCount is how many notes by meaning score the picker is offered.
func (c PickerConfig) CandidateCount() int {
	switch {
	case c.Candidates <= 0:
		return pickerDefaultCandidates
	case c.Candidates > pickerMaxCandidates:
		return pickerMaxCandidates
	}
	return c.Candidates
}

// pickerOffLine is the one line the brief prints when the picker was asked
// but gave no usable answer.
func pickerOffLine(reason string) string {
	return "Note picker off (" + reason + "); notes chosen by words and meaning."
}

// pickBriefNotes asks the picker for this task and adds its picks to
// ranked, the list words and meaning chose. It returns the list to show
// and, when the picker gave no usable answer, the reason (the list is then
// ranked unchanged). No candidate means no request and no reason.
func pickBriefNotes(cfg PickerConfig, task string, ranked, docs []briefDoc, notes map[string]BriefNote, semScores map[string]float64) ([]briefDoc, string) {
	candidates := pickerCandidates(ranked, docs, semScores, cfg.CandidateCount())
	if len(candidates) == 0 {
		return ranked, ""
	}
	numbers, reason := askNotePicker(cfg, task, candidates, notes)
	if reason != "" {
		return ranked, reason
	}
	picks := make([]briefDoc, 0, len(numbers))
	for _, n := range numbers {
		picks = append(picks, candidates[n-1])
	}
	return addNotePicks(ranked, picks, pickerPlaces), ""
}

// pickerCandidates is the notes the brief would show plus the first n notes
// by meaning score, without duplicates and without personal notes, listed in
// meaning order (the order the picker was measured with).
func pickerCandidates(ranked, docs []briefDoc, semScores map[string]float64, n int) []briefDoc {
	in := map[string]bool{}
	var out []briefDoc
	for _, d := range ranked {
		if !d.personal && !in[d.key] {
			in[d.key] = true
			out = append(out, d)
		}
	}
	byMeaning := make([]briefDoc, 0, len(docs))
	for _, d := range docs {
		if _, ok := semScores[d.key]; ok && !d.personal {
			byMeaning = append(byMeaning, d)
		}
	}
	sort.SliceStable(byMeaning, func(i, j int) bool {
		a, b := semScores[byMeaning[i].key], semScores[byMeaning[j].key]
		if a != b {
			return a > b
		}
		return byMeaning[i].key < byMeaning[j].key
	})
	for i, d := range byMeaning {
		if i == n {
			break
		}
		if !in[d.key] {
			in[d.key] = true
			out = append(out, d)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, aok := semScores[out[i].key]
		b, bok := semScores[out[j].key]
		if aok != bok {
			return aok
		}
		return a > b
	})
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

// pickerUserMessage is the task and one numbered line per candidate: its file
// name and its description, the text the note's line in the brief shows.
func pickerUserMessage(task string, candidates []briefDoc, notes map[string]BriefNote) string {
	var b strings.Builder
	b.WriteString("TASK: " + clipString(sanitizeBriefText(task), pickerMaxTaskBytes) + "\n\nNOTES")
	for i, d := range candidates {
		note := notes[d.key]
		fmt.Fprintf(&b, "\n%d. %s: %s", i+1, sanitizeBriefText(note.File), clipString(sanitizeBriefText(note.Line), pickerDescriptionBytes))
	}
	return b.String()
}

// askNotePicker sends one request (no retry) under one deadline and returns
// the picked candidate numbers (1-based, picker order), or the reason there
// are none.
func askNotePicker(cfg PickerConfig, task string, candidates []briefDoc, notes map[string]BriefNote) ([]int, string) {
	key, err := readPickerKey(cfg.APIKeyFile)
	if err != nil {
		return nil, "api key file unreadable"
	}
	body, err := json.Marshal(pickerRequest{
		Model: strings.TrimSpace(cfg.Model),
		Messages: []pickerMessage{
			{Role: "system", Content: fmt.Sprintf(pickerSystemPrompt, len(candidates))},
			{Role: "user", Content: pickerUserMessage(task, candidates, notes)},
		},
		ResponseFormat:  map[string]string{"type": "json_object"},
		ReasoningEffort: strings.TrimSpace(cfg.Effort),
	})
	if err != nil {
		return nil, "request not built"
	}
	budget := cfg.Budget()
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	slow := fmt.Sprintf("no answer within %d ms", budget.Milliseconds())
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
			return nil, slow
		}
		return nil, "picker unavailable"
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, pickerMaxAnswerBytes))
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, slow
		}
		return nil, "picker unavailable"
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Sprintf("picker answered HTTP %d", resp.StatusCode)
	}
	return parsePickerAnswer(raw, len(candidates))
}

// parsePickerAnswer reads {"pick": [numbers]} from the chat answer. Every
// number must name a listed candidate, once.
func parsePickerAnswer(raw []byte, count int) ([]int, string) {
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
		Pick []int `json:"pick"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(reply.Choices[0].Message.Content)), &answer); err != nil {
		return nil, "unreadable answer"
	}
	if len(answer.Pick) == 0 {
		return nil, "empty answer"
	}
	seen := map[int]bool{}
	for _, n := range answer.Pick {
		if n < 1 || n > count {
			return nil, "answer named a note it was not given"
		}
		if seen[n] {
			return nil, "answer named a note twice"
		}
		seen[n] = true
	}
	return answer.Pick, ""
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
// stays; the other notes enter in rank order while they fit.
func fitPickedNotes(picked, shown []BriefNote, fits func([]BriefNote) bool) []BriefNote {
	key := func(n BriefNote) string { return n.Dir + "\x00" + n.File }
	inPicked := map[string]bool{}
	for _, n := range picked {
		inPicked[key(n)] = true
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
