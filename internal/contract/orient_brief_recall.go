package contract

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	decisionstate "compound/internal/decisions"
	"compound/internal/envelope"
	"compound/internal/mem"
)

// The brief's memory lines are the operator's recorded decisions and words,
// then lessons that match the task and the checkout, then matching notes
// from the configured note folders. System-status rows (folded positions
// about Compound's own state, counts, doctor output) never appear: on
// 2026-11-23 a brief served "missing_lifecycle_fields=54" and "265 JSON
// candidates" as memory and the agent acted on them against his recorded
// wish. Positions stay in the full pack.
//
// The decisions come from the pack's own selection (pack.ActiveDecisions);
// the brief only looks up their text and re-ranks them by rare-word overlap
// with the task, newest first on a tie. Lessons and notes are ranked the same
// way: a word that many items share counts little, a rare one counts much.

// MemoryNotesRelPath is the optional list of markdown note folders the brief
// reads. Each note is one markdown file with `name:` and `description:` in
// its front matter (the shape agent note folders use). Compound only reads
// the folders; it never writes to them.
const MemoryNotesRelPath = "config/memory-notes.yaml"

const (
	orientBriefDecisionLimit   = 3
	orientBriefLessonLimit     = 3
	orientBriefNegativeLimit   = 2
	orientBriefNoteLimit       = 6
	orientBriefDecisionLineMax = 420
	orientBriefNoteLineMax     = 190
	memoryNotesMaxFiles        = 4000
	memoryNotesHeadBytes       = 6144
	memoryNotesBodyBytes       = 900
	memoryNotesConfigMaxBytes  = 64 << 10
)

// MemoryNotesConfig is the parsed config/memory-notes.yaml.
type MemoryNotesConfig struct {
	// Dirs are note folders read for every task.
	Dirs []string `yaml:"dirs"`
	// CheckoutDirsRoot holds one note folder per checkout, named after the
	// checkout's absolute path with every character other than a letter or
	// digit replaced by "-" (the per-project folder naming some harnesses
	// use). The folder of the checkout, or of its nearest parent that has
	// one, is read too.
	CheckoutDirsRoot string `yaml:"checkout_dirs_root"`
}

// checkoutNotesDir returns the per-checkout note folder for cwd under root:
// the cwd's own folder, else its nearest parent's. Empty when none exists.
func checkoutNotesDir(root, cwd string) string {
	root, cwd = strings.TrimSpace(root), strings.TrimSpace(cwd)
	if root == "" || cwd == "" || !filepath.IsAbs(root) || !filepath.IsAbs(cwd) {
		return ""
	}
	for dir := filepath.Clean(cwd); ; dir = filepath.Dir(dir) {
		name := strings.Map(func(r rune) rune {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
				return r
			}
			return '-'
		}, dir)
		candidate := filepath.Join(root, name)
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			return candidate
		}
		if parent := filepath.Dir(dir); parent == dir {
			return ""
		}
	}
}

// OrientBriefRecall is what the brief serves as memory, loaded once per brief.
type OrientBriefRecall struct {
	Decisions []BriefMemoryItem
	Lessons   []BriefMemoryItem
	Notes     []BriefNote
	// Problems are read failures the brief prints as one line each, so a
	// broken store or note folder never looks like "nothing matched".
	Problems []string
	// More counts matching items left out by the limits.
	More int
}

// BriefMemoryItem is one decision or lesson line.
type BriefMemoryItem struct {
	Ref  string
	Text string
}

// BriefNote is one matching note: its file, its one-line description, and
// the folder it lives in.
type BriefNote struct {
	Dir   string
	File  string
	Title string
	Line  string
}

// LoadOrientBriefRecall reads the current memory view and the note folders
// and picks what the brief serves for this task and checkout.
func LoadOrientBriefRecall(homePath string, in Input, pack envelope.ContextPack, now time.Time) OrientBriefRecall {
	var out OrientBriefRecall
	query := briefQueryTokens(in)
	var claims []mem.Claim
	if strings.TrimSpace(homePath) != "" {
		store, err := mem.OpenScan(homePath)
		if err == nil {
			claims, err = store.AllCurrent()
		}
		if err != nil {
			out.Problems = append(out.Problems, "Memory store unreadable: "+err.Error())
		}
	}
	out.Decisions, out.More = briefDecisions(pack.ActiveDecisions, claims, query)
	lessons, more := briefLessons(claims, query)
	out.Lessons, out.More = lessons, out.More+more
	notes, more, problems := briefNotes(homePath, in.Cwd, query, now)
	out.Notes, out.More = notes, out.More+more
	out.Problems = append(out.Problems, problems...)
	return out
}

// briefQueryTokens is the task's words plus the checkout's folder name, so a
// note about the app the agent stands in counts even when the task omits it.
func briefQueryTokens(in Input) map[string]bool {
	query := briefTokens(in.Task)
	if repo := filepath.Base(filepath.Clean(strings.TrimSpace(in.Cwd))); repo != "" && repo != "." && repo != string(filepath.Separator) {
		for token := range briefTokens(repo) {
			query[token] = true
		}
	}
	return query
}

func briefDecisions(refs []string, claims []mem.Claim, query map[string]bool) ([]BriefMemoryItem, int) {
	if len(refs) == 0 || len(claims) == 0 {
		return nil, 0
	}
	byRef := decisionstate.ActiveByRef(claims)
	var docs, corpus []briefDoc
	for ref, claim := range byRef {
		corpus = append(corpus, briefDoc{key: ref, text: claim.Object})
	}
	for _, ref := range refs {
		claim, ok := byRef[ref]
		if !ok || strings.TrimSpace(claim.Object) == "" {
			continue
		}
		docs = append(docs, briefDoc{key: ref, text: claim.Object, seq: claim.Seq, label: strings.TrimPrefix(ref, decisionstate.RefPrefix)})
	}
	ranked := rankBriefDocs(docs, query, briefRank{minShared: 2, relative: 0.5, corpus: corpus})
	var out []BriefMemoryItem
	for i, d := range ranked {
		if i == orientBriefDecisionLimit {
			return out, len(ranked) - i
		}
		out = append(out, BriefMemoryItem{Ref: d.label, Text: d.text})
	}
	return out, 0
}

func briefLessons(claims []mem.Claim, query map[string]bool) ([]BriefMemoryItem, int) {
	var docs []briefDoc
	for _, claim := range claims {
		if claim.ClaimType != mem.ClaimTypeLesson || strings.TrimSpace(claim.Object) == "" {
			continue
		}
		text := claim.Object
		if why := strings.TrimSpace(claim.Qualifiers["why"]); why != "" {
			text += " (why: " + why + ")"
		}
		docs = append(docs, briefDoc{key: claim.ID, text: text, seq: claim.Seq, label: claim.ID})
	}
	ranked := rankBriefDocs(docs, query, briefRank{minShared: 2, relative: 0.6, normalize: true})
	var out []BriefMemoryItem
	for i, d := range ranked {
		if i == orientBriefLessonLimit {
			return out, len(ranked) - i
		}
		out = append(out, BriefMemoryItem{Ref: d.label, Text: d.text})
	}
	return out, 0
}

// LoadMemoryNotesConfig reads config/memory-notes.yaml. A missing file means
// no note folders and is not an error.
func LoadMemoryNotesConfig(homePath string) (MemoryNotesConfig, error) {
	var cfg MemoryNotesConfig
	if strings.TrimSpace(homePath) == "" {
		return cfg, nil
	}
	path := filepath.Join(homePath, filepath.FromSlash(MemoryNotesRelPath))
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, fmt.Errorf("%s: %w", MemoryNotesRelPath, err)
	}
	if info.Size() > memoryNotesConfigMaxBytes {
		return cfg, fmt.Errorf("%s is %d bytes, above the %d-byte read limit", MemoryNotesRelPath, info.Size(), memoryNotesConfigMaxBytes)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, fmt.Errorf("%s: %w", MemoryNotesRelPath, err)
	}
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("%s is not valid YAML: %w", MemoryNotesRelPath, err)
	}
	return cfg, nil
}

func briefNotes(homePath, cwd string, query map[string]bool, now time.Time) ([]BriefNote, int, []string) {
	cfg, err := LoadMemoryNotesConfig(homePath)
	if err != nil {
		return nil, 0, []string{"Notes unreadable: " + err.Error()}
	}
	var problems []string
	var docs []briefDoc
	notes := map[string]BriefNote{}
	dirs := append([]string(nil), cfg.Dirs...)
	if dir := checkoutNotesDir(cfg.CheckoutDirsRoot, cwd); dir != "" {
		dirs = append(dirs, dir)
	}
	seenDir := map[string]bool{}
	for _, dir := range dirs {
		dir = filepath.Clean(strings.TrimSpace(dir))
		if seenDir[dir] {
			continue
		}
		seenDir[dir] = true
		if dir == "." || !filepath.IsAbs(dir) {
			problems = append(problems, "Notes folder must be an absolute path: "+dir)
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			problems = append(problems, "Notes folder unreadable: "+err.Error())
			continue
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || !strings.HasSuffix(name, ".md") || strings.EqualFold(name, "MEMORY.md") {
				continue
			}
			if len(docs) >= memoryNotesMaxFiles {
				break
			}
			title, line, body, modified := readNoteHead(filepath.Join(dir, name))
			if modified.IsZero() {
				modified = dateInName(name)
			}
			if line == "" {
				continue
			}
			if title == "" {
				title = strings.TrimSuffix(name, ".md")
			}
			key := filepath.Join(dir, name)
			notes[key] = BriefNote{Dir: dir, File: name, Title: title, Line: line}
			// The name says what the note is about; it counts twice.
			docs = append(docs, briefDoc{key: key, text: line, title: title + " " + strings.TrimSuffix(name, ".md"), body: body, seq: modified.Unix(), weight: noteRecencyWeight(modified, now)})
		}
	}
	ranked := rankBriefDocs(docs, query, briefRank{minShared: 2, relative: 0.45, normalize: true})
	more := 0
	if len(ranked) > orientBriefNoteLimit {
		ranked, more = ranked[:orientBriefNoteLimit], len(ranked)-orientBriefNoteLimit
	}
	out := make([]BriefNote, 0, len(ranked))
	for _, d := range ranked {
		out = append(out, notes[d.key])
	}
	// One header per folder: group by folder, best note first inside each.
	order := map[string]int{}
	for i, d := range dirs {
		if _, ok := order[filepath.Clean(strings.TrimSpace(d))]; !ok {
			order[filepath.Clean(strings.TrimSpace(d))] = i
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return order[out[i].Dir] < order[out[j].Dir] })
	return out, more, problems
}

// readNoteHead reads the front matter's name, description and modified date
// (zero when absent) and the start of the body (memoryNotesBodyBytes).
func readNoteHead(path string) (title, description, body string, modified time.Time) {
	f, err := os.Open(path)
	if err != nil {
		return "", "", "", time.Time{}
	}
	defer f.Close()
	head := make([]byte, memoryNotesHeadBytes)
	n, _ := io.ReadFull(f, head)
	lines := strings.Split(string(head[:n]), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return "", "", "", time.Time{}
	}
	end := -1
	for i := 1; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "---" {
			end = i
			break
		}
		key, value, ok := strings.Cut(trimmed, ":")
		if !ok {
			continue
		}
		value = strings.Trim(strings.TrimSpace(value), `"'`)
		switch strings.TrimSpace(key) {
		case "name":
			title = value
		case "description":
			description = value
		case "modified":
			if len(value) >= 10 {
				if at, err := time.Parse("2006-01-02", value[:10]); err == nil {
					modified = at
				}
			}
		}
	}
	if end < 0 {
		return title, description, "", modified
	}
	body = strings.Join(lines[end+1:], " ")
	if len(body) > memoryNotesBodyBytes {
		body = body[:memoryNotesBodyBytes]
	}
	return title, description, body, modified
}

// briefDoc is one rankable item: a title (a word here counts double), the
// text (single), an optional body start (half), a display label, a recency
// stamp for ties, and a weight (1 when zero).
type briefDoc struct {
	key    string
	label  string
	title  string
	text   string
	body   string
	seq    int64
	weight float64
	score  float64
}

// briefRank tunes rankBriefDocs. corpus, when set, is the item set the word
// rarity is counted over (the decisions ledger rather than the few the pack
// picked); relative drops items scoring under that share of the best one.
type briefRank struct {
	minShared int
	relative  float64
	corpus    []briefDoc
	// normalize divides by relative length. Off for decisions: a ruling is
	// long because it holds his exact words, which is the point.
	normalize bool
}

// noteRecencyWeight favours recent notes: a note from today weighs 1.8, one
// a month old about 1.3, an undated or old one 1. Newer notes carry the
// current state and the operator's latest words.
func noteRecencyWeight(modified, now time.Time) float64 {
	if modified.IsZero() || now.IsZero() {
		return 1
	}
	age := now.Sub(modified).Hours() / 24
	if age < 0 {
		age = 0
	}
	return 1 + 0.8*math.Exp(-age/30)
}

// dateInName reads a yyyymmdd or yyyy-mm-dd date from a file name.
func dateInName(name string) time.Time {
	m := noteNameDate.FindStringSubmatch(name)
	if m == nil {
		return time.Time{}
	}
	at, err := time.Parse("20060102", m[1]+m[2]+m[3])
	if err != nil {
		return time.Time{}
	}
	return at
}

var noteNameDate = regexp.MustCompile(`(20[0-9]{2})-?([01][0-9])-?([0-3][0-9])`)

// rankBriefDocs scores each item by the rare words it shares with the query
// (inverse document frequency; a title word counts double, a body-only word
// half) times its weight. It keeps items whose shared words add up to
// minShared on the same scale (a title word 2, a text word 1, a body word
// one half) or that share one word no more than two items carry, drops those
// under the relative share of the best score, and returns them best first,
// newest first on a tie.
func rankBriefDocs(docs []briefDoc, query map[string]bool, opt briefRank) []briefDoc {
	if len(docs) == 0 || len(query) == 0 {
		return nil
	}
	type tokened struct {
		title, text, body map[string]bool
	}
	tokenize := func(d briefDoc) tokened {
		return tokened{title: briefTokens(d.title), text: briefTokens(d.text), body: briefTokens(d.body)}
	}
	corpus := opt.corpus
	if len(corpus) == 0 {
		corpus = docs
	}
	df := map[string]int{}
	for _, d := range corpus {
		t := tokenize(d)
		for token := range query {
			if t.title[token] || t.text[token] || t.body[token] {
				df[token]++
			}
		}
	}
	n := float64(len(corpus))
	// Length normalization (as in BM25): a long text shares more words by
	// chance, so its score is divided by its length relative to the average.
	lengths := make([]float64, len(docs))
	total := 0.0
	for i, d := range docs {
		t := tokenize(d)
		lengths[i] = float64(len(t.title)+len(t.text)) + float64(len(t.body))/2
		total += lengths[i]
	}
	avg := total / float64(len(docs))
	var out []briefDoc
	for i, d := range docs {
		t := tokenize(d)
		shared, rare := 0.0, false
		score := 0.0
		for token := range query {
			field := 0.0
			switch {
			case t.title[token]:
				field = 2
			case t.text[token]:
				field = 1
			case t.body[token]:
				field = 0.5
			default:
				continue
			}
			shared += field
			count := df[token]
			if count < 1 {
				count = 1
			}
			if count <= 2 && len(token) >= 4 && field >= 1 {
				rare = true
			}
			score += field * math.Log(1+n/float64(count))
		}
		if shared >= float64(opt.minShared) || rare {
			weight := d.weight
			if weight == 0 {
				weight = 1
			}
			norm := 1.0
			if opt.normalize && avg > 0 {
				norm = 0.25 + 0.75*lengths[i]/avg
			}
			d.score = score * weight / norm
			out = append(out, d)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].score != out[j].score {
			return out[i].score > out[j].score
		}
		if out[i].seq != out[j].seq {
			return out[i].seq > out[j].seq
		}
		return out[i].key < out[j].key
	})
	if opt.relative > 0 && len(out) > 0 {
		floor := out[0].score * opt.relative
		kept := out[:0]
		for _, d := range out {
			if d.score >= floor {
				kept = append(kept, d)
			}
		}
		out = kept
	}
	return out
}

// briefTokens splits text into lowercase words of two or more letters or
// digits, drops common words, and folds simple plurals and verb endings so
// "screenshots" meets "screenshot" and "released" meets "release".
func briefTokens(text string) map[string]bool {
	out := map[string]bool{}
	for _, part := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'))
	}) {
		if len(part) < 2 || briefStopwords[part] {
			continue
		}
		out[briefStem(part)] = true
	}
	return out
}

func briefStem(word string) string {
	switch {
	case len(word) > 5 && strings.HasSuffix(word, "ies"):
		return word[:len(word)-3] + "y"
	case len(word) > 5 && strings.HasSuffix(word, "ing"):
		return word[:len(word)-3]
	case len(word) > 4 && strings.HasSuffix(word, "ed"):
		return strings.TrimSuffix(word[:len(word)-2], "e")
	case len(word) > 4 && strings.HasSuffix(word, "es") && !strings.HasSuffix(word, "ses"):
		return strings.TrimSuffix(word[:len(word)-1], "e")
	case len(word) > 3 && strings.HasSuffix(word, "s") && !strings.HasSuffix(word, "ss"):
		return strings.TrimSuffix(word[:len(word)-1], "e")
	}
	return strings.TrimSuffix(word, "e")
}

var briefStopwords = map[string]bool{
	"a": true, "an": true, "and": true, "are": true, "as": true, "at": true, "be": true, "by": true, "do": true,
	"for": true, "from": true, "go": true, "he": true, "if": true, "in": true, "into": true, "is": true, "it": true,
	"its": true, "me": true, "my": true, "no": true, "not": true, "of": true, "on": true, "or": true, "so": true,
	"that": true, "the": true, "their": true, "then": true, "there": true, "these": true, "this": true, "to": true,
	"up": true, "us": true, "was": true, "we": true, "what": true, "when": true, "where": true, "which": true,
	"while": true, "who": true, "will": true, "with": true, "you": true, "your": true, "can": true, "could": true,
	"should": true, "would": true, "has": true, "have": true, "had": true, "but": true, "all": true, "any": true,
	"new": true, "next": true, "make": true, "check": true, "run": true, "runs": true, "use": true, "using": true,
	"one": true, "two": true, "get": true, "set": true, "via": true, "per": true, "about": true, "after": true,
	"before": true, "each": true, "every": true, "everything": true, "out": true, "over": true, "than": true,
	"them": true, "they": true, "our": true, "also": true, "only": true, "how": true, "why": true, "now": true,
	"operator": true, "means": true,
}
