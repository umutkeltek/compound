package contract

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"compound/internal/mem"
)

const (
	noteJudgeNoteBytes      = 2500
	noteJudgeCandidateBytes = 500
	noteJudgeLinkCandidates = 4
	noteJudgeMissingPaths   = 5
	noteJudgeWorkers        = 2
	noteJudgeDefaultBy      = "compound:note-validity-judge"
	noteJudgeReadBytes      = 64 << 10
)

func noteJudgeInstruction() string {
	return "You check whether one memory note of a small software company is still true. You get the NOTE, the LATER NOTES " +
		"written after it, and the file PATHS NAMED IN THE NOTE THAT NO LONGER EXIST (checked by code, not guessed).\n\n" +
		"Choose one status:\n" +
		"- current: the note is still true as far as this evidence shows.\n" +
		"- replaced: a later note or a missing path shows a different value for the SAME thing, so the note and the later " +
		"evidence cannot both be true at once (a version, a price, a state, who owns a job, a rule that changed, a file or tool that is gone).\n" +
		"- partly: part of the note's main claim is replaced in that way; the rest still holds.\n" +
		"- ended: the note describes something with an end (a period, a temporary state, an absence) and that end has passed.\n\n" +
		"ONE VALUE AT A TIME:\n" +
		"- Replaced only when both texts give a value for the same one thing and both cannot be true at once.\n" +
		"- Two notes about two different things (two servers, two apps, two accounts, two jobs) are never a replacement, even when they look alike.\n" +
		"- A newer note that adds detail or agrees is not a replacement.\n" +
		"- A record of a past event (what happened on a day) stays current.\n" +
		"- When unsure, answer current.\n\n" +
		"Answer JSON only: {\"status\": \"current|replaced|partly|ended\", \"replaced_by\": [\"<file name of a later note, exactly as written>\"], " +
		"\"now_true\": \"<at most 160 characters: what is true now; empty when current>\", \"since\": \"<YYYY-MM-DD it stopped being true, or empty>\", " +
		"\"confidence\": <number from 0 to 1>}"
}

type NoteValidityJudgeOptions struct {
	Home          string
	Cwd           string
	RepoRoot      string
	Config        MemoryNotesConfig
	LedgerDir     string
	Limit         int
	Note          string
	OlderThanDays int
	DryRun        bool
	By            string
	Now           time.Time
	Scan          SecretScanner
}

type NoteValidityRunReport struct {
	Ledger           string         `json:"ledger"`
	Notes            int            `json:"notes"`
	Eligible         int            `json:"eligible"`
	Personal         int            `json:"personal_skipped"`
	Unchanged        int            `json:"unchanged_skipped"`
	Pinned           int            `json:"pinned_skipped"`
	Planned          []string       `json:"planned,omitempty"`
	Judged           int            `json:"judged"`
	Counts           map[string]int `json:"counts"`
	Requests         int            `json:"requests"`
	Failures         int            `json:"failures"`
	PromptTokens     int            `json:"prompt_tokens"`
	CompletionTokens int            `json:"completion_tokens"`
	Withheld         int            `json:"withheld_notes"`
	WithheldNeighbor int            `json:"withheld_candidates"`
	Seconds          float64        `json:"seconds"`
	Problems         []string       `json:"problems,omitempty"`
}

type SecretFinding struct {
	Line int
	ID   string
}

type SecretScanner func(ctx context.Context, text string) ([]SecretFinding, error)

func RedactSecretScanner(command string) SecretScanner {
	command = strings.TrimSpace(command)
	if command == "" {
		command = "redact"
	}
	return func(ctx context.Context, text string) ([]SecretFinding, error) {
		path, err := exec.LookPath(command)
		if err != nil {
			return nil, fmt.Errorf("secret scan %q not found: %w", command, err)
		}
		cmd := exec.CommandContext(ctx, path, "--json", "--max-bytes", "4194304")
		cmd.Stdin = strings.NewReader(text)
		var out bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = io.Discard
		err = cmd.Run()
		var exitErr *exec.ExitError
		if err != nil && !(errors.As(err, &exitErr) && (exitErr.ExitCode() == 2 || exitErr.ExitCode() == 3)) {
			return nil, fmt.Errorf("secret scan failed: %w", err)
		}
		var report struct {
			Findings []struct {
				ID       string `json:"id"`
				Tier     string `json:"tier"`
				Category string `json:"category"`
				Line     int    `json:"line"`
			} `json:"findings"`
			Oversize bool `json:"oversize"`
		}
		if err := json.Unmarshal(out.Bytes(), &report); err != nil {
			return nil, fmt.Errorf("secret scan answer unreadable: %w", err)
		}
		if report.Oversize {
			return []SecretFinding{{Line: 0, ID: "oversize"}}, nil
		}
		var findings []SecretFinding
		for _, f := range report.Findings {
			if strings.EqualFold(f.Category, "secret") || strings.EqualFold(f.Tier, "HIGH") {
				findings = append(findings, SecretFinding{Line: f.Line, ID: f.ID})
			}
		}
		return findings, nil
	}
}

func validateNoteJudges(home string, v *ValidityConfig) error {
	if v == nil {
		return errors.New("no validity: section in " + MemoryNotesRelPath)
	}
	if len(v.Judges) != 2 {
		return fmt.Errorf("validity: needs exactly two judges, found %d", len(v.Judges))
	}
	var companies []string
	for i, j := range v.Judges {
		if strings.TrimSpace(j.BaseURL) == "" || strings.TrimSpace(j.Model) == "" || strings.TrimSpace(j.Company) == "" {
			return fmt.Errorf("validity judge %d needs base_url, model and company", i+1)
		}
		company, err := mem.CanonicalJudgeProvider(home, j.Company, j.Model)
		if err != nil {
			return err
		}
		companies = append(companies, company)
	}
	if companies[0] == companies[1] {
		return fmt.Errorf("validity judges are both from one company (%s); two companies are required", companies[0])
	}
	return nil
}

type judgeNote struct {
	path, file, description string
	date                    time.Time
	personal                bool
	slug, name              string
	links                   []string
}

type judgeJob struct {
	note       judgeNote
	hash       string
	candidates []judgeNote
	missing    []string
	candHash   string
}

func noteDocDate(d briefDoc) time.Time {
	if d.seq > 0 {
		return time.Unix(d.seq, 0).UTC()
	}
	if info, err := os.Stat(d.key); err == nil {
		return info.ModTime().UTC()
	}
	return time.Time{}
}

func RunNoteValidityJudge(ctx context.Context, opts NoteValidityJudgeOptions) (NoteValidityRunReport, error) {
	start := time.Now()
	report := NoteValidityRunReport{Counts: map[string]int{}}
	v := opts.Config.Validity
	if err := validateNoteJudges(opts.Home, v); err != nil {
		return report, err
	}
	if opts.Now.IsZero() {
		opts.Now = time.Now()
	}
	if strings.TrimSpace(opts.By) == "" {
		opts.By = noteJudgeDefaultBy
	}
	dir := opts.LedgerDir
	if dir == "" {
		var err error
		if dir, err = NoteValidityLedgerDir(opts.Home, v, ""); err != nil {
			return report, err
		}
	}
	report.Ledger = dir
	ledger, err := LoadNoteValidityLedger(dir)
	if err != nil {
		return report, err
	}
	report.Problems = append(report.Problems, ledger.Problems...)
	dirs := briefNoteDirs(opts.Config, opts.Cwd)
	docs, briefNotesByKey, problems := readNoteDocs(dirs, opts.Now)
	report.Problems = append(report.Problems, problems...)
	report.Notes = len(docs)
	all := make([]judgeNote, 0, len(docs))
	for _, d := range docs {
		all = append(all, judgeNote{path: d.key, file: filepath.Base(d.key), description: briefNotesByKey[d.key].Line, date: noteDocDate(d), personal: d.personal, slug: d.slug, name: d.name, links: d.links})
	}
	index, err := LoadMeaningIndex(opts.Home)
	if err != nil {
		report.Problems = append(report.Problems, "meaning index unreadable: "+err.Error())
		index = nil
	}
	if index == nil {
		report.Problems = append(report.Problems, "no meaning index: candidates are later notes that link to the note")
	}
	selected, err := selectJudgeNotes(all, opts)
	if err != nil {
		return report, err
	}
	var jobs []judgeJob
	for _, n := range selected {
		if n.personal {
			report.Personal++
			continue
		}
		report.Eligible++
		hash, err := NoteFileHash(n.path)
		if err != nil {
			report.Problems = append(report.Problems, n.file+": "+err.Error())
			continue
		}
		job := judgeJob{note: n, hash: hash, candidates: judgeCandidates(n, all, index, v.candidateLimit()), missing: missingNotePaths(n.path, opts.RepoRoot)}
		job.candHash = candidatesHash(job.candidates, job.missing)
		if prev, ok := ledger.NewestForHash(n.path, hash); ok {
			if prev.UndoOf != "" || prev.Basis == NoteBasisChecked {
				report.Pinned++
				continue
			}
			if prev.CandidatesHash == job.candHash && !recordHasJudgeError(prev) {
				report.Unchanged++
				continue
			}
		}
		if opts.Limit > 0 && len(jobs) >= opts.Limit {
			break
		}
		jobs = append(jobs, job)
	}
	if opts.DryRun {
		for _, job := range jobs {
			report.Planned = append(report.Planned, job.note.path)
		}
		report.Seconds = time.Since(start).Seconds()
		return report, nil
	}
	scan := opts.Scan
	if scan == nil {
		scan = RedactSecretScanner(v.RedactCommand)
	}
	if len(jobs) > 0 {
		if _, err := scan(ctx, "preflight"); err != nil {
			return report, err
		}
	}
	keys := make([]string, len(v.Judges))
	for i, j := range v.Judges {
		key, err := readPickerKey(j.APIKeyFile)
		if err != nil {
			return report, fmt.Errorf("validity judge %d api key file unreadable", i+1)
		}
		keys[i] = key
	}
	var mu sync.Mutex
	var firstErr error
	work := make(chan judgeJob)
	var wg sync.WaitGroup
	for w := 0; w < noteJudgeWorkers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range work {
				out := judgeOne(ctx, *v, keys, job, opts, scan)
				mu.Lock()
				report.Requests += out.requests
				report.PromptTokens += out.promptTokens
				report.CompletionTokens += out.completionTokens
				report.WithheldNeighbor += out.withheldCandidates
				if out.withheld {
					report.Withheld++
				}
				if out.failed {
					report.Failures++
				}
				if out.problem != "" {
					report.Problems = append(report.Problems, job.note.file+": "+out.problem)
				}
				if out.record != nil {
					if _, err := AppendNoteValidityRecord(dir, *out.record, time.Now()); err != nil && firstErr == nil {
						firstErr = err
					} else if err == nil {
						report.Judged++
						report.Counts[out.record.Status]++
					}
				}
				mu.Unlock()
			}
		}()
	}
	for _, job := range jobs {
		if ctx.Err() != nil {
			break
		}
		work <- job
	}
	close(work)
	wg.Wait()
	report.Seconds = time.Since(start).Seconds()
	if firstErr != nil {
		return report, firstErr
	}
	if report.Failures > 0 {
		return report, fmt.Errorf("%d notes had a judge that gave no usable answer; their verdict is unknown", report.Failures)
	}
	return report, nil
}

func recordHasJudgeError(rec NoteValidityRecord) bool {
	for _, j := range rec.Judges {
		if j.Error != "" {
			return true
		}
	}
	return false
}

func selectJudgeNotes(all []judgeNote, opts NoteValidityJudgeOptions) ([]judgeNote, error) {
	var out []judgeNote
	target := ""
	if strings.TrimSpace(opts.Note) != "" {
		abs, err := filepath.Abs(strings.TrimSpace(opts.Note))
		if err != nil {
			return nil, err
		}
		target = filepath.Clean(abs)
	}
	cutoff := time.Time{}
	if opts.OlderThanDays > 0 {
		cutoff = opts.Now.Add(-time.Duration(opts.OlderThanDays) * 24 * time.Hour)
	}
	for _, n := range all {
		if target != "" && filepath.Clean(n.path) != target {
			continue
		}
		if !cutoff.IsZero() && (n.date.IsZero() || !n.date.Before(cutoff)) {
			continue
		}
		out = append(out, n)
	}
	if target != "" && len(out) == 0 {
		return nil, fmt.Errorf("%s is not a note in the configured note folders (or not older than %d days)", opts.Note, opts.OlderThanDays)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].date.Equal(out[j].date) {
			return out[i].date.Before(out[j].date)
		}
		return out[i].path < out[j].path
	})
	return out, nil
}

func judgeCandidates(n judgeNote, all []judgeNote, index *MeaningIndex, limit int) []judgeNote {
	type scored struct {
		note judgeNote
		sim  float64
	}
	later := func(c judgeNote) bool {
		return c.path != n.path && !c.personal && !c.date.IsZero() && !n.date.IsZero() && c.date.After(n.date)
	}
	var near []scored
	if vec := index.Vector(meaningKeyNote + n.path); vec != nil {
		for _, c := range all {
			if !later(c) {
				continue
			}
			if sim, ok := index.Similarity(meaningKeyNote+c.path, vec); ok {
				near = append(near, scored{note: c, sim: sim})
			}
		}
	}
	sort.SliceStable(near, func(i, j int) bool {
		if near[i].sim != near[j].sim {
			return near[i].sim > near[j].sim
		}
		return near[i].note.path < near[j].note.path
	})
	var out []judgeNote
	in := map[string]bool{}
	for _, s := range near {
		if len(out) == limit {
			break
		}
		in[s.note.path] = true
		out = append(out, s.note)
	}
	names := map[string]bool{strings.ToLower(n.slug): true}
	if n.name != "" {
		names[strings.ToLower(n.name)] = true
	}
	linked := 0
	for _, c := range all {
		if linked == noteJudgeLinkCandidates {
			break
		}
		if !later(c) || in[c.path] {
			continue
		}
		for _, link := range c.links {
			if names[strings.ToLower(strings.TrimSpace(link))] {
				in[c.path] = true
				out = append(out, c)
				linked++
				break
			}
		}
	}
	return out
}

func candidatesHash(candidates []judgeNote, missing []string) string {
	var parts []string
	for _, c := range candidates {
		parts = append(parts, "c:"+c.path)
	}
	for _, m := range missing {
		parts = append(parts, "m:"+m)
	}
	sort.Strings(parts)
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return "sha256:" + hex.EncodeToString(sum[:])
}

var (
	notePathPattern = regexp.MustCompile(`(?:~/|/)?(?:[A-Za-z0-9_.@+\-]+/)+[A-Za-z0-9_@+\-][A-Za-z0-9_.@+\-]*\.[A-Za-z0-9]{1,8}`)
	noteURLPattern  = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.\-]*://\S+`)
)

func missingNotePaths(path, repoRoot string) []string {
	_, body := readNoteText(path)
	body = noteURLPattern.ReplaceAllString(body, " ")
	osHome, _ := os.UserHomeDir()
	seen := map[string]bool{}
	var out []string
	for _, m := range notePathPattern.FindAllStringIndex(body, -1) {
		if len(out) == noteJudgeMissingPaths {
			break
		}
		if m[0] > 0 && noteWordByte(body[m[0]-1]) {
			continue
		}
		raw := strings.TrimRight(body[m[0]:m[1]], ".")
		resolved := ""
		switch {
		case strings.HasPrefix(raw, "~/"):
			if osHome != "" {
				resolved = filepath.Join(osHome, raw[2:])
			}
		case strings.HasPrefix(raw, "/"):
			clean := filepath.Clean(raw)
			if (osHome != "" && strings.HasPrefix(clean, osHome+string(filepath.Separator))) || (repoRoot != "" && strings.HasPrefix(clean, filepath.Clean(repoRoot)+string(filepath.Separator))) {
				resolved = clean
			}
		default:
			if repoRoot != "" {
				first := strings.SplitN(raw, "/", 2)[0]
				if info, err := os.Stat(filepath.Join(repoRoot, first)); err == nil && info.IsDir() {
					resolved = filepath.Join(repoRoot, raw)
				}
			}
		}
		if resolved == "" || seen[raw] {
			continue
		}
		seen[raw] = true
		if _, err := os.Lstat(resolved); err != nil && os.IsNotExist(err) {
			out = append(out, raw)
		}
	}
	return out
}

func noteWordByte(c byte) bool {
	return c == '.' || c == '_' || c == '-' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func readNoteText(path string) (description, body string) {
	f, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	raw, _ := io.ReadAll(io.LimitReader(f, noteJudgeReadBytes))
	text := string(raw)
	lines := strings.Split(text, "\n")
	if len(lines) > 0 && strings.TrimSpace(lines[0]) == "---" {
		for i := 1; i < len(lines); i++ {
			trimmed := strings.TrimSpace(lines[i])
			if trimmed == "---" {
				return readNoteHead(path).description, strings.TrimSpace(strings.Join(lines[i+1:], "\n"))
			}
		}
	}
	return "", strings.TrimSpace(text)
}

type judgeMessage struct {
	text       string
	blockOf    []int
	candidates []judgeNote
}

func buildJudgeMessage(job judgeJob, now time.Time, skip map[string]bool) judgeMessage {
	var lines []string
	var blockOf []int
	add := func(block int, text string) {
		for _, line := range strings.Split(text, "\n") {
			lines = append(lines, line)
			blockOf = append(blockOf, block)
		}
	}
	description, body := readNoteText(job.note.path)
	noteText := clipBytes("description: "+description+"\n"+body, noteJudgeNoteBytes)
	add(-1, "TODAY: "+now.UTC().Format(noteValidityDateLayout))
	add(-1, "")
	add(-1, "NOTE "+job.note.file+" (dated "+judgeDate(job.note.date)+")")
	add(-1, noteText)
	add(-2, "")
	add(-2, "PATHS NAMED IN THE NOTE THAT NO LONGER EXIST:")
	if len(job.missing) == 0 {
		add(-2, "- none")
	}
	for _, m := range job.missing {
		add(-2, "- "+m)
	}
	add(-2, "")
	add(-2, "LATER NOTES:")
	var kept []judgeNote
	for _, c := range job.candidates {
		if skip[c.path] {
			continue
		}
		kept = append(kept, c)
	}
	if len(kept) == 0 {
		add(-2, "- none")
	}
	for i, c := range kept {
		cdesc, cbody := readNoteText(c.path)
		add(i, "### "+c.file+" (dated "+judgeDate(c.date)+")")
		add(i, "description: "+cdesc)
		add(i, clipBytes(cbody, noteJudgeCandidateBytes))
		add(i, "")
	}
	return judgeMessage{text: strings.Join(lines, "\n"), blockOf: blockOf, candidates: kept}
}

func judgeDate(t time.Time) string {
	if t.IsZero() {
		return "unknown"
	}
	return t.UTC().Format(noteValidityDateLayout)
}

type judgeOutcome struct {
	record               *NoteValidityRecord
	requests             int
	promptTokens         int
	completionTokens     int
	withheld             bool
	withheldCandidates   int
	failed               bool
	problem              string
	instruction, message string
}

func judgeOne(ctx context.Context, v ValidityConfig, keys []string, job judgeJob, opts NoteValidityJudgeOptions, scan SecretScanner) judgeOutcome {
	var out judgeOutcome
	rec := NoteValidityRecord{Note: job.note.path, NoteHash: job.hash, CandidatesHash: job.candHash, By: opts.By, Status: NoteStatusUnknown}
	rec.Evidence.MissingPaths = job.missing
	skip := map[string]bool{}
	var msg judgeMessage
	for attempt := 0; ; attempt++ {
		msg = buildJudgeMessage(job, opts.Now, skip)
		findings, err := scan(ctx, msg.text)
		if err != nil {
			out.failed = true
			out.problem = err.Error()
			return out
		}
		if len(findings) == 0 {
			break
		}
		inNote := false
		var ids []string
		for _, f := range findings {
			ids = append(ids, f.ID)
			block := -1
			if f.Line >= 1 && f.Line <= len(msg.blockOf) {
				block = msg.blockOf[f.Line-1]
			}
			if block >= 0 && block < len(msg.candidates) {
				skip[msg.candidates[block].path] = true
				rec.Evidence.Withheld = append(rec.Evidence.Withheld, msg.candidates[block].file)
				out.withheldCandidates++
				continue
			}
			inNote = true
		}
		if inNote || attempt >= 1 {
			out.withheld = true
			rec.Evidence.Skipped = "secret-shaped text in the note; nothing sent (" + strings.Join(uniqueStrings(ids), ",") + ")"
			for _, c := range job.candidates {
				if !skip[c.path] {
					rec.Evidence.Candidates = append(rec.Evidence.Candidates, c.file)
				}
			}
			out.record = &rec
			return out
		}
	}
	for _, c := range msg.candidates {
		rec.Evidence.Candidates = append(rec.Evidence.Candidates, c.file)
	}
	byName := map[string]string{}
	for _, c := range msg.candidates {
		byName[c.file] = c.path
	}
	instruction := noteJudgeInstruction()
	out.instruction, out.message = instruction, msg.text
	votes := make([]NoteValidityVote, len(v.Judges))
	var wg sync.WaitGroup
	var mu sync.Mutex
	for i, j := range v.Judges {
		wg.Add(1)
		go func() {
			defer wg.Done()
			vote, prompt, completion := askNoteJudge(ctx, j, keys[i], instruction, msg.text, byName, v.callBudget())
			mu.Lock()
			defer mu.Unlock()
			votes[i] = vote
			out.requests++
			out.promptTokens += prompt
			out.completionTokens += completion
		}()
	}
	wg.Wait()
	for _, vote := range votes {
		if vote.Error != "" {
			out.failed = true
		}
	}
	rec.Judges = votes
	combineNoteVotes(&rec, votes, v.minConfidence())
	out.record = &rec
	return out
}

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func judgeRoute(j ValidityJudge) string {
	return strings.TrimSpace(j.Model)
}

func askNoteJudge(ctx context.Context, j ValidityJudge, key, instruction, message string, byName map[string]string, budget time.Duration) (NoteValidityVote, int, int) {
	vote := NoteValidityVote{Route: judgeRoute(j), Company: strings.TrimSpace(j.Company), Status: NoteStatusUnknown}
	body, err := json.Marshal(pickerRequest{
		Model:           strings.TrimSpace(j.Model),
		Messages:        []pickerMessage{{Role: "system", Content: instruction}, {Role: "user", Content: message}},
		ResponseFormat:  map[string]string{"type": "json_object"},
		ReasoningEffort: strings.TrimSpace(j.Effort),
	})
	if err != nil {
		vote.Error = "request not built"
		return vote, 0, 0
	}
	callCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	raw, reason := postChatCompletion(callCtx, j.BaseURL, key, body, budget, "judge")
	if reason != "" {
		vote.Error = reason
		return vote, 0, 0
	}
	var reply struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil || len(reply.Choices) == 0 {
		vote.Error = "unreadable answer"
		return vote, 0, 0
	}
	prompt, completion := reply.Usage.PromptTokens, reply.Usage.CompletionTokens
	content := strings.TrimSpace(reply.Choices[0].Message.Content)
	if i, k := strings.Index(content, "{"), strings.LastIndex(content, "}"); i >= 0 && k > i {
		content = content[i : k+1]
	}
	var answer struct {
		Status     string          `json:"status"`
		ReplacedBy json.RawMessage `json:"replaced_by"`
		NowTrue    string          `json:"now_true"`
		Since      string          `json:"since"`
		Confidence json.Number     `json:"confidence"`
	}
	dec := json.NewDecoder(strings.NewReader(content))
	dec.UseNumber()
	if err := dec.Decode(&answer); err != nil {
		vote.Error = "unreadable answer"
		return vote, prompt, completion
	}
	status := strings.ToLower(strings.TrimSpace(answer.Status))
	if status != NoteStatusCurrent && status != NoteStatusReplaced && status != NoteStatusPartly && status != NoteStatusEnded {
		vote.Error = "status not one of current, replaced, partly, ended"
		return vote, prompt, completion
	}
	vote.Status = status
	vote.Confidence = judgeConfidence(answer.Confidence)
	vote.NowTrue = clipBytes(sanitizeBriefText(answer.NowTrue), noteValidityNowTrueMax)
	vote.Since = validNoteDate(answer.Since)
	var names []string
	if json.Unmarshal(answer.ReplacedBy, &names) != nil {
		var one string
		if json.Unmarshal(answer.ReplacedBy, &one) == nil && one != "" {
			names = []string{one}
		}
	}
	for _, name := range names {
		name = filepath.Base(strings.TrimSpace(name))
		if path, ok := byName[name]; ok {
			vote.ReplacedBy = append(vote.ReplacedBy, path)
		}
	}
	return vote, prompt, completion
}

func judgeConfidence(n json.Number) float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(n.String()), 64)
	if err != nil || f < 0 {
		return 0
	}
	if f > 1 && f <= 100 {
		f /= 100
	}
	if f > 1 {
		return 0
	}
	return f
}

func combineNoteVotes(rec *NoteValidityRecord, votes []NoteValidityVote, min float64) {
	rec.Status = NoteStatusUnknown
	if len(votes) != 2 || votes[0].Error != "" || votes[1].Error != "" {
		return
	}
	a, b := votes[0], votes[1]
	sure := a.Confidence >= min && b.Confidence >= min
	switch {
	case a.Status == NoteStatusCurrent && b.Status == NoteStatusCurrent:
		rec.Status = NoteStatusCurrent
		return
	case sure && a.Status == NoteStatusReplaced && b.Status == NoteStatusReplaced:
		rec.Status = NoteStatusReplaced
	case sure && a.Status == NoteStatusEnded && b.Status == NoteStatusEnded:
		rec.Status = NoteStatusEnded
	case sure && (a.Status == NoteStatusPartly || a.Status == NoteStatusReplaced) && (b.Status == NoteStatusPartly || b.Status == NoteStatusReplaced):
		rec.Status = NoteStatusPartly
	default:
		if noteStatusCorrects(a.Status) && noteStatusCorrects(b.Status) {
			rec.Status = NoteStatusCheck
			best, other := a, b
			if b.Confidence > a.Confidence {
				best, other = b, a
			}
			rec.NowTrue = best.NowTrue
			if rec.NowTrue == "" {
				rec.NowTrue = other.NowTrue
			}
		}
		return
	}
	inB := map[string]bool{}
	for _, p := range b.ReplacedBy {
		inB[p] = true
	}
	for _, p := range a.ReplacedBy {
		if inB[p] {
			rec.ReplacedBy = append(rec.ReplacedBy, p)
		}
	}
	rec.NowTrue = a.NowTrue
	if rec.NowTrue == "" {
		rec.NowTrue = b.NowTrue
	}
	rec.Since = a.Since
	if rec.Since == "" {
		rec.Since = b.Since
	}
	if rec.Status == NoteStatusEnded {
		rec.EndedOn = rec.Since
	}
}
