package contract

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"compound/internal/mem"
	"compound/internal/tooltopology"
	"compound/internal/work"
)

const (
	PromptRecallMaxBytes  = 1600
	promptRecallMinTokens = 3
	promptRecallWords     = 2
	promptRecallWork      = 3
	promptRecallNotes     = 2
	promptRecallLineMax   = 190
	wordsPageMaxBytes     = 256 << 10
)

type WordsHit struct {
	Page      string `json:"page"`
	Section   string `json:"section"`
	Statement string `json:"statement"`
	Day       string `json:"day"`
	Quote     string `json:"quote"`
}

type WorkHit struct {
	ID        string `json:"id"`
	State     string `json:"state"`
	Created   string `json:"created"`
	Predicate string `json:"predicate"`
}

type PromptRecall struct {
	Recent    string          `json:"recent_operator_words,omitempty"`
	Words     []WordsHit      `json:"words"`
	Work      []WorkHit       `json:"work"`
	Notes     []MemoryTreeHit `json:"notes"`
	Knowledge []KnowledgeHit  `json:"knowledge,omitempty"`

	KnowledgeTimedOut bool `json:"knowledge_timed_out,omitempty"`
}

var wordsQuoteLine = regexp.MustCompile(`^\s+- his words, ([0-9]{4}-[0-9]{2}-[0-9]{2}): (.*)$`)

var promptRecallOpenStates = map[string]bool{
	"proposed": true, "ready": true, "claimed": true, "running": true, "verifying": true, "held": true, "blocked": true,
}

var promptRecallSkippedSections = map[string]bool{
	"Changed or replaced":                            true,
	"Replaced by a newer rule (do not act on these)": true,
}

type PromptRecallOptions struct {
	Words    bool
	Now      time.Time
	Deadline time.Duration
}

func (o PromptRecallOptions) deadline() time.Duration {
	if o.Deadline > 0 {
		return o.Deadline
	}
	return promptRecallKnowledgeDeadline
}

func PromptRecallFor(homePath, prompt string) PromptRecall {
	return PromptRecallWith(homePath, prompt, PromptRecallOptions{Words: true})
}

func PromptRecallWith(homePath, prompt string, opt PromptRecallOptions) PromptRecall {
	var out PromptRecall
	recent := matchingOperatorWords(homePath, prompt, opt.Now)
	out.Recent = renderOperatorWords(recent, RecentOperatorWordsBudget)
	query := briefTokens(promptRecallText(prompt))
	if len(query) < promptRecallMinTokens {
		return out
	}
	cfg, err := LoadMemoryNotesConfig(homePath)
	if err == nil && opt.Words {
		seen := map[string]bool{}
		for _, row := range recent {
			seen[operatorWordsKey(row.Words)] = true
		}
		for _, hit := range FindHisWords(cfg.WordsDirs, query, promptRecallWords+len(recent)) {
			if !seen[operatorWordsKey(hit.Quote)] && !seen[operatorWordsKey(hit.Statement)] {
				out.Words = append(out.Words, hit)
			}
			if len(out.Words) == promptRecallWords {
				break
			}
		}
	}
	out.Work = findOpenWork(homePath, query, promptRecallWork)
	if hits, _, err := FindMemoryTree(homePath, promptRecallText(prompt), promptRecallNotes); err == nil {
		out.Notes = hits
	}
	knowledge := RecallKnowledge(homePath, KnowledgeQuery{Task: promptRecallText(prompt), Now: opt.Now, Limit: promptRecallKnowledgeLimit, Mix: true, Deadline: opt.deadline()})
	if len(knowledge.Hits) > 0 {
		out.Knowledge = knowledge.Hits
	}
	out.KnowledgeTimedOut = knowledge.TimedOut
	return out
}

func promptRecallText(prompt string) string {
	text := prompt
	for _, tag := range []string{"system-reminder", "task-notification", "pasted_content"} {
		for {
			open := strings.Index(text, "<"+tag)
			if open < 0 {
				break
			}
			end := strings.Index(text[open:], "</"+tag+">")
			if end < 0 {
				text = text[:open]
				break
			}
			text = text[:open] + text[open+end+len("</"+tag+">"):]
		}
	}
	return strings.TrimSpace(text)
}

func FindHisWords(dirs []string, query map[string]bool, limit int) []WordsHit {
	var docs []briefDoc
	hits := map[string]WordsHit{}
	for _, dir := range dirs {
		dir = filepath.Clean(strings.TrimSpace(dir))
		if !filepath.IsAbs(dir) {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || !strings.HasSuffix(name, ".md") {
				continue
			}
			for i, h := range readWordsPage(filepath.Join(dir, name)) {
				key := fmt.Sprintf("%s#%d", name, i)
				hits[key] = h
				docs = append(docs, briefDoc{key: key, title: h.Statement, text: h.Quote, body: h.Page, seq: wordsDaySeq(h.Day), weight: 1})
			}
		}
	}
	var out []WordsHit
	for _, d := range rankBriefDocs(docs, query, briefRank{minShared: 3, relative: 0.5, normalize: true}) {
		if len(out) >= limit {
			break
		}
		out = append(out, hits[d.key])
	}
	return out
}

func readWordsPage(path string) []WordsHit {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	page := strings.TrimSuffix(filepath.Base(path), ".md")
	var out []WordsHit
	section := ""
	read := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		read += len(line) + 1
		if read > wordsPageMaxBytes {
			break
		}
		switch {
		case strings.HasPrefix(line, "## "):
			section = strings.TrimSpace(strings.TrimPrefix(line, "## "))
		case section == "" || promptRecallSkippedSections[section]:
		case strings.HasPrefix(line, "- "):
			out = append(out, WordsHit{Page: page, Section: section, Statement: oneLine(strings.TrimPrefix(line, "- "))})
		default:
			if m := wordsQuoteLine.FindStringSubmatch(line); m != nil && len(out) > 0 && out[len(out)-1].Day == "" {
				out[len(out)-1].Day = m[1]
				out[len(out)-1].Quote = strings.Trim(oneLine(m[2]), `"`)
			}
		}
	}
	return out
}

func wordsDaySeq(day string) int64 {
	at, err := time.Parse("2006-01-02", day)
	if err != nil {
		return 0
	}
	return at.Unix()
}

func findOpenWork(homePath string, query map[string]bool, limit int) []WorkHit {
	store, err := work.OpenReadOnly(homePath)
	if err != nil {
		return nil
	}
	items, err := store.List()
	if err != nil {
		return nil
	}
	var docs []briefDoc
	byID := map[string]WorkHit{}
	for _, w := range items {
		if !promptRecallOpenStates[w.State] {
			continue
		}
		created := w.CreatedAt
		if len(created) >= 10 {
			created = created[:10]
		}
		byID[w.ID] = WorkHit{ID: w.ID, State: w.State, Created: created, Predicate: oneLine(w.SuccessPredicate)}
		docs = append(docs, briefDoc{key: w.ID, title: clip(oneLine(w.DesiredOutcome), 160), text: clip(oneLine(w.SuccessPredicate), 300), body: w.ID, seq: wordsDaySeq(created), weight: 1})
	}
	ranked := rankBriefDocs(docs, query, briefRank{minShared: 3, relative: 0.5, normalize: true})
	need := 3
	var out []WorkHit
	for _, d := range ranked {
		if len(out) >= limit {
			break
		}
		if sharedTokens(query, d.title+" "+d.text) < need {
			continue
		}
		out = append(out, byID[d.key])
	}
	return out
}

func (r PromptRecall) Empty() bool {
	return r.Recent == "" && len(r.Words) == 0 && len(r.Work) == 0 && len(r.Notes) == 0 && len(r.Knowledge) == 0
}

func (r PromptRecall) Render() string {
	if r.Empty() {
		return ""
	}
	lines := []string{"Before acting on this message, check what already exists:"}
	if r.Recent != "" {
		lines = append(lines, r.Recent)
	}
	for _, w := range r.Words {
		line := "- The user said this before"
		if w.Day != "" {
			line += " (" + w.Day + ")"
		}
		line += ": " + clip(w.Statement, promptRecallLineMax) + " [" + w.Page + "]"
		lines = append(lines, line)
	}
	for _, w := range r.Work {
		lines = append(lines, fmt.Sprintf("- Open work %s (%s, since %s): %s", w.ID, w.State, w.Created, clip(w.Predicate, promptRecallLineMax)))
	}
	for _, n := range r.Notes {
		lines = append(lines, fmt.Sprintf("- Note: %s › %s › %s (%s)", n.Branch, n.Topic, n.Title, n.Path))
	}
	lines = append(lines, "If one of these covers it, continue that one instead of starting something new.")
	out := strings.Join(lines, "\n")
	reserve := 0
	if len(r.Knowledge) > 0 {
		reserve = len(orientBriefKnowledgeHeader) + len(r.Knowledge[0].Line) + 4
	}
	protected := 2 + len(r.Work) + len(r.Words)
	if r.Recent != "" {
		protected++
	}
	for len(lines) > 2 && (len(out) > PromptRecallMaxBytes || (len(lines) > protected && len(out)+reserve > PromptRecallMaxBytes)) {
		lines = append(lines[:len(lines)-2], lines[len(lines)-1])
		out = strings.Join(lines, "\n")
	}
	if len(r.Knowledge) > 0 {
		final := lines[len(lines)-1]
		head := append([]string(nil), lines[:len(lines)-1]...)
		var section []string
		for _, h := range r.Knowledge {
			trial := append(append(append(append([]string(nil), head...), orientBriefKnowledgeHeader), section...), "- "+h.Line, final)
			if len(strings.Join(trial, "\n")) > PromptRecallMaxBytes {
				break
			}
			section = append(section, "- "+h.Line)
		}
		if len(section) > 0 {
			out = strings.Join(append(append(append(head, orientBriefKnowledgeHeader), section...), final), "\n")
		}
	}
	return clip(out, PromptRecallMaxBytes)
}

func sharedTokens(query map[string]bool, text string) int {
	n := 0
	for token := range briefTokens(text) {
		if query[token] {
			n++
		}
	}
	return n
}

const (
	questionRecallRules   = 2
	questionRecallNotes   = 3
	questionRecallWords   = 2
	questionRuleMinShared = 4
)

type QuestionRule struct {
	Address string `json:"address,omitempty"`
	Heading string `json:"heading"`
	Text    string `json:"text"`
	Part    bool   `json:"part,omitempty"`
}

type QuestionRecall struct {
	Products  []mem.ProductReference `json:"products,omitempty"`
	Knowledge []KnowledgeHit         `json:"knowledge,omitempty"`
	Rules     []QuestionRule         `json:"rules,omitempty"`
	Notes     []MemoryTreeHit        `json:"notes,omitempty"`
	Words     []WordsHit             `json:"words,omitempty"`
	Problems  []string               `json:"problems,omitempty"`
}

func (r QuestionRecall) Empty() bool {
	return len(r.Products) == 0 && len(r.Knowledge) == 0 && len(r.Rules) == 0 && len(r.Notes) == 0 && len(r.Words) == 0
}

func RecallQuestion(homePath, question string, now time.Time) QuestionRecall {
	var out QuestionRecall
	if strings.TrimSpace(homePath) == "" || strings.TrimSpace(question) == "" {
		return out
	}
	query := briefTokens(question)
	if store, err := mem.OpenReadOnly(homePath); err == nil {
		out.Products, err = store.ProductReferences(question)
		if err != nil {
			out.Problems = append(out.Problems, err.Error())
		}
	}
	if len(out.Products) > 0 {
		return out
	}
	knowledge := RecallKnowledge(homePath, KnowledgeQuery{Task: question, Now: now, Limit: promptRecallKnowledgeLimit, Mix: true, Deadline: orientBriefKnowledgeDeadline})
	for _, hit := range knowledge.Hits {
		if hit.Parts.Word > 0 && sharedTokens(query, hit.Entry.Topic) >= 2 {
			out.Knowledge = append(out.Knowledge, hit)
		}
	}
	docs, err := operatorRuleDocs(homePath)
	if err != nil {
		out.Problems = append(out.Problems, err.Error())
	}
	headings := make(map[string]string, len(docs))
	for i := range docs {
		headings[docs[i].key] = docs[i].title
		docs[i].title = ""
	}
	ranked := rankBriefDocs(docs, query, briefRank{minShared: questionRuleMinShared, relative: 0.5, normalize: true, noRare: true})
	var numbered []tooltopology.OperatorRule
	if len(ranked) > 0 {
		if data, err := os.ReadFile(filepath.Join(homePath, filepath.FromSlash(tooltopology.OperatorModelPath))); err == nil {
			numbered = tooltopology.OperatorRules(string(data))
		}
	}
	seen := map[string]bool{}
	for _, d := range ranked {
		if len(out.Rules) == questionRecallRules {
			break
		}
		address := ruleAddress(numbered, headings[d.key], d.text)
		if address != "" && seen[address] {
			continue
		}
		seen[address] = true
		out.Rules = append(out.Rules, QuestionRule{Address: address, Heading: headings[d.key], Text: d.text, Part: d.part})
	}
	hits, treeProblems, err := FindMemoryTree(homePath, question, questionRecallNotes)
	switch {
	case err != nil:
		out.Problems = append(out.Problems, "notes unreadable: "+err.Error())
	case len(hits) > 0:
		out.Notes = hits
	default:
		if _, on, _ := LoadMemoryTreeConfig(homePath); !on {
			notes := briefNotes(homePath, Input{Task: question}, query, now, briefSemantic{}, nil)
			out.Problems = append(out.Problems, notes.problems...)
			for i, n := range notes.notes {
				if i == questionRecallNotes {
					break
				}
				out.Notes = append(out.Notes, MemoryTreeHit{Title: n.Title, Line: n.Line, Path: filepath.Join(n.Dir, n.File)})
			}
		} else if len(treeProblems) > 0 {
			out.Problems = append(out.Problems, treeProblems...)
		}
	}
	if cfg, err := LoadMemoryNotesConfig(homePath); err == nil {
		out.Words = FindHisWords(cfg.WordsDirs, query, questionRecallWords)
	}
	return out
}

func ruleAddress(rules []tooltopology.OperatorRule, heading, part string) string {
	part = strings.Join(strings.Fields(part), " ")
	if part == "" {
		return ""
	}
	heading = strings.TrimSpace(heading)
	for _, match := range []func(tooltopology.OperatorRule) bool{
		func(r tooltopology.OperatorRule) bool { return r.Heading == heading && r.Body() == part },
		func(r tooltopology.OperatorRule) bool {
			return r.Heading == heading && strings.Contains(r.Body(), part)
		},
		func(r tooltopology.OperatorRule) bool { return strings.Contains(r.Body(), part) },
	} {
		for _, rule := range rules {
			if match(rule) {
				return rule.Address()
			}
		}
	}
	return ""
}
