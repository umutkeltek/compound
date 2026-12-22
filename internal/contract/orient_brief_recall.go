package contract

import (
	"context"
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
	memoryNotesHeadBytes       = 12288
	memoryNotesBodyBytes       = 900
	memoryNotesConfigMaxBytes  = 64 << 10
)

// MemoryNotesConfig is the parsed config/memory-notes.yaml.
type MemoryNotesConfig struct {
	Validity *ValidityConfig `yaml:"validity"`

	// Dirs are note folders read for every task.
	Dirs []string `yaml:"dirs"`
	// CheckoutDirsRoot holds one note folder per checkout, named after the
	// checkout's absolute path with every character other than a letter or
	// digit replaced by "-" (the per-project folder naming some harnesses
	// use). The folder of the checkout, or of its nearest parent that has
	// one, is read too.
	CheckoutDirsRoot string   `yaml:"checkout_dirs_root"`
	WordsDirs        []string `yaml:"words_dirs"`
	// Meaning names the embedder for meaning match (orient_brief_meaning.go).
	// Absent means word match only.
	Meaning MeaningConfig `yaml:"meaning"`
	// Picker names the chat model that picks notes from the meaning
	// ranking's candidates (orient_brief_picker.go). Absent means no picker.
	Picker PickerConfig `yaml:"picker"`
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
	// Rules are his standing rules from the operator model that match the
	// task, by words or by meaning.
	Rules   []BriefMemoryItem
	Lessons []BriefMemoryItem
	Notes   []BriefNote
	// Problems are read failures the brief prints as one line each, so a
	// broken store or note folder never looks like "nothing matched".
	Problems []string
	// More counts matching items left out by the limits.
	More int
	// MeaningOff is one line saying meaning match was configured but not
	// used for this brief (slow or stopped embedder, no index). Empty when
	// meaning match was used or is not configured.
	MeaningOff string
	// NotesBeforePicker is the list words and meaning chose when the note
	// picker changed it; nil when the picker did not run or changed nothing.
	// The brief fits its other lines to this list at the size cap, so the
	// picked notes never push out a memory line.
	NotesBeforePicker []BriefNote
	NotesNamed        []BriefNote
	// PickerOff is one line saying the note picker was asked but some or all
	// of its parts gave no usable answer.
	PickerOff           string
	NoteCorrections     string
	Knowledge           []KnowledgeHit
	KnowledgeMS         float64
	KnowledgeCandidates int
	KnowledgeProblems   []string
	KnowledgeTimedOut   bool
	KnowledgeTaskFacets []string
}

// BriefMemoryItem is one decision or lesson line.
type BriefMemoryItem struct {
	Ref     string
	Text    string
	Heading string
	// AgentJudged marks a lesson agents promoted under the two-judge rule,
	// so it is never mistaken for the operator's own words.
	AgentJudged bool
	Part        bool
}

// BriefNote is one matching note: its file, its one-line description, and
// the folder it lives in.
type BriefNote struct {
	Dir    string
	File   string
	Title  string
	Line   string
	Marker string
	// DirOrder is the folder's place in the configured order; the brief
	// prints one header per folder in that order.
	DirOrder int
}

// LoadOrientBriefRecall reads the current memory view and the note folders
// and picks what the brief serves for this task and checkout.
func LoadOrientBriefRecall(homePath string, in Input, pack envelope.ContextPack, now time.Time) OrientBriefRecall {
	return LoadOrientBriefRecallWith(homePath, in, pack, now, nil, nil)
}

// LoadOrientBriefRecallWith is LoadOrientBriefRecall reusing the memory view
// the pack was built from (nil reads the ledger) and, when meaning is set,
// ranking by meaning as well as by words.
func LoadOrientBriefRecallWith(homePath string, in Input, pack envelope.ContextPack, now time.Time, view *mem.CurrentView, meaning *OrientBriefMeaning) OrientBriefRecall {
	return loadOrientBriefRecall(homePath, in, pack, now, view, meaning, nil, nil)
}

// loadOrientBriefRecall is LoadOrientBriefRecallWith with the note picker
// request started for this brief (nil: no picker).
func loadOrientBriefRecall(homePath string, in Input, pack envelope.ContextPack, now time.Time, view *mem.CurrentView, meaning *OrientBriefMeaning, picker *OrientBriefPicker, facets []string) OrientBriefRecall {
	prepared := prepareBriefRecall(homePath, in, now, meaning, picker, facets)
	return prepared.withMemory(homePath, pack, view)
}

type preparedBriefRecall struct {
	recall OrientBriefRecall
	query  map[string]bool
	sem    briefSemantic
}

func prepareBriefRecall(homePath string, in Input, now time.Time, meaning *OrientBriefMeaning, picker *OrientBriefPicker, facets []string) preparedBriefRecall {
	var out OrientBriefRecall
	query := briefQueryTokens(in)
	sem := resolveBriefSemantic(homePath, meaning)
	out.MeaningOff = sem.Off
	rules, more, problems := briefRules(homePath, query, sem)
	out.Rules, out.More = rules, out.More+more
	out.Problems = append(out.Problems, problems...)
	notes, corrections := rankedBriefNotes(homePath, in, query, now, sem, picker)
	out.NoteCorrections = corrections
	out.Notes, out.More = notes.notes, out.More+notes.more
	out.NotesBeforePicker, out.NotesNamed, out.PickerOff = notes.before, notes.named, notes.pickerOff
	out.Problems = append(out.Problems, notes.problems...)
	knowledge := recallKnowledge(homePath, KnowledgeQuery{Task: in.Task, Cwd: in.Cwd, Facets: facets, Now: now, Limit: orientBriefKnowledgeLimit, Mix: true, Floors: true, Deadline: orientBriefKnowledgeDeadline}, sem)
	out.Knowledge, out.KnowledgeMS, out.KnowledgeCandidates = knowledge.Hits, knowledge.Millis, knowledge.Candidates
	out.KnowledgeProblems, out.KnowledgeTimedOut = boundProblems(knowledge.Problems), knowledge.TimedOut
	out.KnowledgeTaskFacets = servedTaskFacets(knowledge.TaskFacets)
	return preparedBriefRecall{out, query, sem}
}

func rankedBriefNotes(homePath string, in Input, query map[string]bool, now time.Time, sem briefSemantic, picker *OrientBriefPicker) (briefNoteSet, string) {
	notes := briefNotes(homePath, in, query, now, sem, picker)
	corrections := applyBriefNoteValidity(homePath, in, query, sem, now, &notes)
	return notes, corrections
}

func PrintQueryNotes(w io.Writer, homePath, task string, now time.Time) {
	if mem.IsGitSnapshotQuery(task) {
		return
	}
	cwd, _ := os.Getwd()
	in := Input{Cwd: cwd, Task: task}
	sem := resolveBriefSemantic(homePath, StartOrientBriefMeaning(homePath, in))
	notes, corrections := rankedBriefNotes(homePath, in, briefTokens(task), now, sem, nil)
	if len(notes.notes) == 0 && len(notes.problems) == 0 && corrections == "" {
		return
	}
	fmt.Fprintln(w, "# Matching memory notes")
	for _, line := range orientBriefNotes(notes.notes) {
		fmt.Fprintln(w, line)
	}
	for _, problem := range notes.problems {
		fmt.Fprintln(w, briefLine(problem))
	}
	if corrections != "" {
		fmt.Fprintln(w, corrections)
	}
	fmt.Fprintln(w)
}

func (p preparedBriefRecall) withMemory(homePath string, pack envelope.ContextPack, view *mem.CurrentView) OrientBriefRecall {
	out := p.recall
	var claims []mem.Claim
	if view != nil {
		claims = view.Claims()
	} else if strings.TrimSpace(homePath) != "" {
		store, err := mem.OpenScan(homePath)
		if err == nil {
			claims, err = store.AllCurrent()
		}
		if err != nil {
			out.Problems = append([]string{"Memory store unreadable: " + err.Error()}, out.Problems...)
		}
	}
	decisions, more := briefDecisions(pack.ActiveDecisions, claims, p.query, p.sem)
	out.Decisions, out.More = decisions, out.More+more
	lessons, more := briefLessons(claims, p.query, p.sem)
	out.Lessons, out.More = lessons, out.More+more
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

func briefDecisions(refs []string, claims []mem.Claim, query map[string]bool, sem briefSemantic) ([]BriefMemoryItem, int) {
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
	opt := briefRank{minShared: 2, relative: 0.5, corpus: corpus}
	ranked, more := wordsFirstThenMeaning(docs, query, opt, sem.scores(docs, meaningKeyDecision), briefDecisionMeaningGate, orientBriefDecisionLimit, briefDecisionMeaningSlots, nil)
	var out []BriefMemoryItem
	for _, d := range ranked {
		out = append(out, BriefMemoryItem{Ref: d.label, Text: d.text})
	}
	return out, more
}

// lessonDocs is one rankable item per current lesson: its text and why.
func lessonDocs(claims []mem.Claim) []briefDoc {
	var docs []briefDoc
	for _, claim := range claims {
		if claim.ClaimType != mem.ClaimTypeLesson || strings.TrimSpace(claim.Object) == "" {
			continue
		}
		text := claim.Object
		if why := strings.TrimSpace(claim.Qualifiers["why"]); why != "" {
			text += " (why: " + why + ")"
		}
		docs = append(docs, briefDoc{key: claim.ID, text: text, seq: claim.Seq, label: claim.ID, agentJudged: claim.PromotionBasis == mem.BasisAgentTwoJudge})
	}
	return docs
}

func briefLessons(claims []mem.Claim, query map[string]bool, sem briefSemantic) ([]BriefMemoryItem, int) {
	docs := lessonDocs(claims)
	opt := briefRank{minShared: 2, relative: 0.6, normalize: true}
	ranked, more := wordsFirstThenMeaning(docs, query, opt, sem.scores(docs, meaningKeyLesson), briefLessonMeaningGate, orientBriefLessonLimit, briefLessonMeaningSlots, nil)
	var out []BriefMemoryItem
	for _, d := range ranked {
		out = append(out, BriefMemoryItem{Ref: d.label, Text: d.text, AgentJudged: d.agentJudged})
	}
	return out, more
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

// briefNoteSet is the brief's notes for one task: the list to show, the
// list words and meaning chose when the note picker changed it, the count
// left out, read problems and the picker's notice.
type briefNoteSet struct {
	notes, before, named []BriefNote
	more                 int
	problems             []string
	pickerOff            string
}

// briefNoteDirs is the note folders read for a checkout: the configured
// ones, then the checkout's own.
func briefNoteDirs(cfg MemoryNotesConfig, cwd string) []string {
	dirs := append([]string(nil), cfg.Dirs...)
	if dir := checkoutNotesDir(cfg.CheckoutDirsRoot, cwd); dir != "" {
		dirs = append(dirs, dir)
	}
	return dirs
}

func briefNotes(homePath string, in Input, query map[string]bool, now time.Time, sem briefSemantic, picker *OrientBriefPicker) briefNoteSet {
	cfg, err := LoadMemoryNotesConfig(homePath)
	if err != nil {
		return briefNoteSet{problems: []string{"Notes unreadable: " + err.Error()}}
	}
	dirs := briefNoteDirs(cfg, in.Cwd)
	docs, notes, problems := readNoteDocs(dirs, now)
	semScores := sem.scores(docs, meaningKeyNote)
	opt := briefRank{minShared: 2, relative: 0.45, normalize: true}
	// Best first; the brief groups them by folder when it prints them, so a
	// brief cut at the size cap drops the lowest-ranked note first.
	ranked, more := notesBestFirst(docs, query, opt, semScores, briefNoteMeaningGate, orientBriefNoteLimit, briefNoteMeaningSlots,
		func(hybrid []briefDoc) []briefDoc { return expandNoteLinks(hybrid, docs, semScores) })
	order := map[string]int{}
	for i, d := range dirs {
		if _, ok := order[filepath.Clean(strings.TrimSpace(d))]; !ok {
			order[filepath.Clean(strings.TrimSpace(d))] = i
		}
	}
	toNotes := func(list []briefDoc) []BriefNote {
		out := make([]BriefNote, 0, len(list))
		for _, d := range list {
			note := notes[d.key]
			note.DirOrder = order[note.Dir]
			out = append(out, note)
		}
		return out
	}
	set := briefNoteSet{notes: toNotes(ranked), more: more, problems: problems}
	// The picker was started with the brief and read the same folders; its
	// picks are added after the notes words and meaning chose.
	if picker != nil && strings.TrimSpace(in.Task) != "" {
		keys, notice := picker.wait()
		picks := pickedDocs(keys, docs)
		picked := addNotePicks(ranked, picks, pickerPlaces)
		set.pickerOff = notice
		if !sameDocKeys(picked, ranked) {
			set.before, set.notes = set.notes, toNotes(picked)
			set.named = toNotes(addNotePicks(picked, picks, len(picks))[len(picked):])
		}
	}
	return set
}

func sameDocKeys(a, b []briefDoc) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].key != b[i].key {
			return false
		}
	}
	return true
}

// readNoteDocs reads every note in the folders (absolute paths, each read
// once) as rankable items keyed by file path, with the display line per key.
func readNoteDocs(dirs []string, now time.Time) ([]briefDoc, map[string]BriefNote, []string) {
	var problems []string
	var docs []briefDoc
	notes := map[string]BriefNote{}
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
			h := readNoteHead(filepath.Join(dir, name))
			modified, title, line := h.modified, h.title, h.description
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
			weight := noteRecencyWeight(modified, now)
			kindWeight := 1.0
			if h.kind == "feedback" || h.kind == "user" {
				// A note of how to work (a rule learned from a correction)
				// outweighs a status note of the same match (meaning ranking only).
				kindWeight = noteRuleWeight
			}
			// The name says what the note is about; it counts twice.
			docs = append(docs, briefDoc{key: key, text: line, title: title + " " + strings.TrimSuffix(name, ".md"), body: h.body, seq: modified.Unix(), weight: weight, kindWeight: kindWeight,
				slug: strings.TrimSuffix(name, ".md"), name: h.title, links: h.links, personal: h.personal})
		}
	}
	return docs, notes, problems
}

// noteHead is what the brief reads from a note file: front matter name,
// description, type and modified date (zero when absent), the start of the
// body (memoryNotesBodyBytes), and the [[name]] links in the part read.
// personal is set when any front matter `type:` line (top level or under
// metadata:) reads user: such a note is never sent to the note picker.
type noteHead struct {
	title, description, body, kind string
	branch, label                  string
	modified                       time.Time
	links                          []string
	personal                       bool
}

// readNoteHead reads a note's front matter, body start and links.
func readNoteHead(path string) noteHead {
	var out noteHead
	f, err := os.Open(path)
	if err != nil {
		return out
	}
	defer f.Close()
	head := make([]byte, memoryNotesHeadBytes)
	n, _ := io.ReadFull(f, head)
	lines := strings.Split(string(head[:n]), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return out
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
			out.title = value
		case "branch":
			out.branch = value
		case "title":
			out.label = value
		case "description":
			out.description = value
		case "type":
			out.kind = strings.ToLower(value)
			if out.kind == "user" {
				out.personal = true
			}
		case "modified":
			if len(value) >= 10 {
				if at, err := time.Parse("2006-01-02", value[:10]); err == nil {
					out.modified = at
				}
			}
		}
	}
	if end < 0 {
		return out
	}
	rest := strings.Join(lines[end+1:], " ")
	for _, m := range noteLink.FindAllStringSubmatch(rest, -1) {
		out.links = append(out.links, strings.TrimSpace(m[1]))
	}
	out.body = rest
	if len(out.body) > memoryNotesBodyBytes {
		out.body = out.body[:memoryNotesBodyBytes]
	}
	return out
}

var noteLink = regexp.MustCompile(`\[\[([^\[\]|#]{1,120})(?:[|#][^\[\]]*)?\]\]`)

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
	// agentJudged marks a lesson agents promoted (two-judge rule).
	agentJudged bool
	part        bool
	// slug, name and links are a note's file name, front-matter name and
	// the [[name]] links it holds (link expansion, notes only).
	slug, name string
	links      []string
	// kindWeight multiplies the meaning-on score only (1 when zero), so the
	// word ranking stays exactly what it was before meaning match.
	kindWeight float64
	// personal marks a note about the operator himself (`type: user`); it
	// never leaves the machine (orient_brief_picker.go).
	personal bool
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
	// sem is each doc's meaning similarity to the task (cosine), keyed by
	// doc key; nil means word match only, exactly as before meaning match.
	// semGate is how many standard deviations above the mean similarity of
	// this kind a doc must stand to enter on meaning alone.
	sem     map[string]float64
	semGate float64
	// noRare turns off the one-rare-word entry (for small item sets, where
	// most words are rare).
	noRare  bool
	corpusN int
	ctx     context.Context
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
	stopped := func() bool { return opt.ctx != nil && opt.ctx.Err() != nil }
	tokenize := func(d briefDoc) tokened {
		return tokened{title: briefTokens(d.title), text: briefTokens(d.text), body: briefTokens(d.body)}
	}
	corpus := opt.corpus
	if len(corpus) == 0 {
		corpus = docs
	}
	df := map[string]int{}
	for _, d := range corpus {
		if stopped() {
			return nil
		}
		t := tokenize(d)
		for token := range query {
			if t.title[token] || t.text[token] || t.body[token] {
				df[token]++
			}
		}
	}
	n := float64(len(corpus))
	if float64(opt.corpusN) > n {
		n = float64(opt.corpusN)
	}
	// Length normalization (as in BM25): a long text shares more words by
	// chance, so its score is divided by its length relative to the average.
	lengths := make([]float64, len(docs))
	total := 0.0
	for i, d := range docs {
		if stopped() {
			return nil
		}
		t := tokenize(d)
		lengths[i] = float64(len(t.title)+len(t.text)) + float64(len(t.body))/2
		total += lengths[i]
	}
	avg := total / float64(len(docs))
	// Meaning: each doc's similarity as standard deviations above the mean
	// similarity of its kind (z), so one gate works whatever the model's
	// similarity scale.
	semOn := len(opt.sem) > 0
	var semMean, semSD, zTop float64
	if semOn {
		values := make([]float64, 0, len(opt.sem))
		for _, d := range docs {
			if v, ok := opt.sem[d.key]; ok {
				values = append(values, v)
			}
		}
		semMean, semSD = meaningStats(values)
		semOn = semSD > 0
		for _, v := range values {
			if semOn && (v-semMean)/semSD > zTop {
				zTop = (v - semMean) / semSD
			}
		}
	}
	zOf := func(key string) (float64, bool) {
		if !semOn {
			return 0, false
		}
		v, ok := opt.sem[key]
		if !ok {
			return 0, false
		}
		return (v - semMean) / semSD, true
	}
	type hybrid struct {
		lex, z  float64
		semPass bool
	}
	parts := map[string]hybrid{}
	maxLex := 0.0
	var out []briefDoc
	for i, d := range docs {
		if stopped() {
			return nil
		}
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
		lexPass := shared >= float64(opt.minShared) || (rare && !opt.noRare)
		z, hasZ := zOf(d.key)
		semPass := hasZ && z >= opt.semGate
		if !lexPass && !semPass {
			continue
		}
		weight := d.weight
		if weight == 0 {
			weight = 1
		}
		norm := 1.0
		if opt.normalize && avg > 0 {
			norm = 0.25 + 0.75*lengths[i]/avg
		}
		lex := 0.0
		if lexPass {
			lex = score / norm
		}
		d.score = lex * weight
		if semOn {
			parts[d.key] = hybrid{lex: lex, z: z, semPass: semPass}
			if lex > maxLex {
				maxLex = lex
			}
		}
		out = append(out, d)
	}
	// With meaning on, the score is the word score as a share of the best
	// one plus the meaning score as a share of the best meaning above the
	// base, times the doc's weight.
	if semOn {
		for i := range out {
			p := parts[out[i].key]
			score := 0.0
			if maxLex > 0 {
				score = p.lex / maxLex
			}
			if p.z > briefMeaningBase {
				score += briefMeaningWeight * (p.z - briefMeaningBase) / (briefMeaningFull - briefMeaningBase)
			}
			weight := out[i].weight
			if weight == 0 {
				weight = 1
			}
			if out[i].kindWeight > 0 {
				weight *= out[i].kindWeight
			}
			out[i].score = score * weight
		}
	}
	if stopped() {
		return nil
	}
	less := func(a, b briefDoc) bool {
		if a.score != b.score {
			return a.score > b.score
		}
		if a.seq != b.seq {
			return a.seq > b.seq
		}
		return a.key < b.key
	}
	if opt.ctx == nil {
		sort.SliceStable(out, func(i, j int) bool { return less(out[i], out[j]) })
	} else if !sortBriefWithinDeadline(out, less, stopped) {
		return nil
	}
	if opt.relative > 0 && len(out) > 0 {
		floor := out[0].score * opt.relative
		kept := out[:0]
		for _, d := range out {
			// An item that passed the meaning gate is kept: the gate is its
			// admission, and its score would sit below a doc that also
			// shares words with the task.
			if d.score >= floor || parts[d.key].semPass {
				kept = append(kept, d)
			}
		}
		out = kept
	}
	return out
}

func sortBriefWithinDeadline[T any](items []T, less func(T, T) bool, stopped func() bool) bool {
	if stopped() {
		return false
	}
	scratch := make([]T, len(items))
	var sortRange func(int, int) bool
	sortRange = func(start, end int) bool {
		if end-start < 2 {
			return true
		}
		mid := start + (end-start)/2
		if !sortRange(start, mid) || !sortRange(mid, end) {
			return false
		}
		left, right := start, mid
		for i := start; i < end; i++ {
			if stopped() {
				return false
			}
			if left < mid && (right >= end || !less(items[right], items[left])) {
				scratch[i] = items[left]
				left++
			} else {
				scratch[i] = items[right]
				right++
			}
		}
		copy(items[start:end], scratch[start:end])
		return true
	}
	return sortRange(0, len(items))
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
