package contract

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	decisionstate "compound/internal/decisions"
	"compound/internal/finding"
	"compound/internal/mem"
	"compound/internal/tooltopology"
)

// Meaning match for the brief. Word matching misses a rule worded
// differently from the task ("prepare the next release" never shares a word
// with "submission only with a QA PASS certificate"). Every item the brief
// can serve (notes, lessons, decisions, standing rules) has a vector made
// ahead of time (`compound memory meaning-index`); the brief embeds only the
// task, started before the pack is built, and waits for it at most the
// configured budget. When the embedder is slow, stopped or not configured,
// the brief ranks by words alone and says so in one line.

const (
	briefRuleLimit = 3
	// Meaning adds, it never replaces the best word matches: of each
	// limit, the slots below go to the best items the word ranking did
	// not already place; the rest keep the word ranking's order. A fact
	// the word match served before meaning match keeps its place.
	briefNoteMeaningSlots     = 2
	briefLessonMeaningSlots   = 1
	briefDecisionMeaningSlots = 1
	briefRuleLineMax          = 420
	// ruleChunkBytes is the longest sentence group one rule item holds.
	ruleChunkBytes = 240
	// noteMeaningBodyBytes is how much of a note's body its vector covers.
	noteMeaningBodyBytes = 700
	// noteRuleWeight multiplies the score of a feedback or user note.
	noteRuleWeight = 1.3
	// Link expansion: a note linked to or from one of the top
	// noteLinkSeeds notes enters at noteLinkShare of that seed's score,
	// when its own meaning similarity is at least noteLinkMinZ deviations
	// above the mean (or meaning is off and it passed on words).
	noteLinkSeeds = 2
	noteLinkShare = 0.55
	noteLinkMinZ  = 0.5
	// An item enters on meaning alone when its similarity to the task stands
	// this many standard deviations above the mean of its own kind.
	briefNoteMeaningGate     = 3.5
	briefLessonMeaningGate   = 3.0
	briefDecisionMeaningGate = 3.0
	briefRuleMeaningGate     = 2.3
	// Similarity below briefMeaningBase deviations above the mean adds
	// nothing; at briefMeaningFull it adds as much as the best word match.
	briefMeaningBase   = 1.5
	briefMeaningFull   = 4.5
	briefMeaningWeight = 1.0
	operatorRulesMax   = 1 << 20
)

// OrientBriefMeaning is the query vector being computed for one brief.
type OrientBriefMeaning struct {
	Config  MeaningConfig
	Pending *MeaningQuery
}

// StartOrientBriefMeaning starts embedding the task when an embedder is
// configured; it returns nil when none is. It never blocks.
func StartOrientBriefMeaning(homePath string, in Input) *OrientBriefMeaning {
	cfg, err := LoadMemoryNotesConfig(homePath)
	if err != nil || !cfg.Meaning.Enabled() || strings.TrimSpace(in.Task) == "" {
		return nil
	}
	return &OrientBriefMeaning{Config: cfg.Meaning, Pending: StartMeaningQuery(cfg.Meaning, briefMeaningQueryText(in))}
}

// briefMeaningQueryText is the task alone. The checkout's name is left
// out: word match already favours the checkout's notes, and a product name
// pulls a small embedding model toward everything that names the product
// and away from general rules ("submission only with a QA PASS").
func briefMeaningQueryText(in Input) string {
	return strings.TrimSpace(in.Task)
}

// briefSemantic is the resolved meaning side of one brief: the index and
// the query vector, or a one-line reason it is off.
type briefSemantic struct {
	index *MeaningIndex
	query []float32
	// Off is the line the brief prints when meaning match was configured
	// but could not be used. Empty when it is on or not configured.
	Off string
}

func (s briefSemantic) on() bool { return s.index != nil && len(s.query) > 0 }

// scores returns the similarity of each doc that has a vector, keyed by doc
// key, under the given key prefix. Nil when meaning match is off.
func (s briefSemantic) scores(docs []briefDoc, prefix string) map[string]float64 {
	if !s.on() {
		return nil
	}
	out := make(map[string]float64, len(docs))
	for _, d := range docs {
		if sim, ok := s.index.Similarity(prefix+d.key, s.query); ok {
			out[d.key] = sim
		}
	}
	return out
}

func resolveBriefSemantic(homePath string, m *OrientBriefMeaning) briefSemantic {
	if m == nil || !m.Config.Enabled() {
		return briefSemantic{}
	}
	index, err := LoadMeaningIndex(homePath)
	if err != nil {
		return briefSemantic{Off: "Meaning match off (index unreadable: " + err.Error() + "); word match only."}
	}
	if index == nil || index.Len() == 0 {
		return briefSemantic{Off: "Meaning match off (no meaning index yet; `compound memory meaning-index` builds it); word match only."}
	}
	if index.Identity != m.Config.Identity() {
		return briefSemantic{Off: "Meaning match off (index made with another embedder; `compound memory meaning-index` rebuilds it); word match only."}
	}
	budget := m.Config.Budget()
	query, err := m.Pending.Wait(budget)
	if errors.Is(err, ErrMeaningSlow) {
		return briefSemantic{Off: fmt.Sprintf("Meaning match off (embedder did not answer within %d ms); word match only.", budget.Milliseconds())}
	}
	if err != nil {
		return briefSemantic{Off: "Meaning match off (embedder unavailable); word match only."}
	}
	if len(query) != index.Dims {
		return briefSemantic{Off: "Meaning match off (query and index sizes differ; `compound memory meaning-index` rebuilds it); word match only."}
	}
	return briefSemantic{index: index, query: query}
}

// Index keys: one prefix per kind, so a lesson and a decision never share a
// key.
const (
	meaningKeyNote     = "note:"
	meaningKeyLesson   = "lesson:"
	meaningKeyDecision = "decision:"
	meaningKeyRule     = "rule:"
)

// BriefMeaningItems lists every item the brief can serve with the text whose
// meaning is embedded: notes in the configured folders and in every
// per-checkout folder, current lessons, active decisions and the standing
// rules. `compound memory meaning-index` refreshes the vectors from it.
func BriefMeaningItems(homePath string, claims []mem.Claim) ([]MeaningItem, []string) {
	var items []MeaningItem
	var problems []string
	cfg, err := LoadMemoryNotesConfig(homePath)
	if err != nil {
		problems = append(problems, err.Error())
	}
	dirs := append([]string(nil), cfg.Dirs...)
	if root := strings.TrimSpace(cfg.CheckoutDirsRoot); root != "" && filepath.IsAbs(root) {
		entries, err := os.ReadDir(root)
		if err != nil {
			problems = append(problems, "checkout notes root unreadable: "+err.Error())
		}
		for _, e := range entries {
			if e.IsDir() {
				dirs = append(dirs, filepath.Join(root, e.Name()))
			}
		}
	}
	docs, _, dirProblems := readNoteDocs(dirs, time.Time{})
	problems = append(problems, dirProblems...)
	for _, d := range docs {
		items = append(items, MeaningItem{Key: meaningKeyNote + d.key, Text: noteMeaningText(d)})
	}
	for _, d := range lessonDocs(claims) {
		items = append(items, MeaningItem{Key: meaningKeyLesson + d.key, Text: d.text})
	}
	for ref, claim := range decisionstate.ActiveByRef(claims) {
		if strings.TrimSpace(claim.Object) != "" {
			items = append(items, MeaningItem{Key: meaningKeyDecision + ref, Text: claim.Object})
		}
	}
	rules, err := operatorRuleDocs(homePath)
	if err != nil {
		problems = append(problems, err.Error())
	}
	for _, d := range rules {
		items = append(items, MeaningItem{Key: meaningKeyRule + d.key, Text: strings.TrimSpace(d.title + ": " + d.text)})
	}
	if !meaningLoopback(cfg.Meaning) {
		if cfg.Meaning.Enabled() {
			problems = append(problems, "knowledge notes left out of the meaning index: the embedder is not on this machine")
		}
		return items, problems
	}
	cat, err := finding.LoadFacetCatalog(homePath)
	if err != nil {
		problems = append(problems, err.Error())
	}
	knowledge, knowledgeProblems := finding.LoadKnowledge(homePath, cat)
	problems = append(problems, knowledgeProblems...)
	for _, e := range knowledge {
		if e.Edge {
			continue
		}
		d := knowledgeDoc(e)
		items = append(items, MeaningItem{Key: meaningKeyKnowledge + e.ID, Text: strings.TrimSpace(d.title + ". " + d.text)})
	}
	return items, problems
}

func loopbackOnlyClient(timeout time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: timeout, Control: func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
			return errors.New("note text may only be sent to an embedder on this machine")
		}
		return nil
	}}
	return &http.Client{
		Timeout:   timeout,
		Transport: &http.Transport{DialContext: dialer.DialContext},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("the embedder redirected a batch with note text; refused")
		},
	}
}

func meaningLoopback(cfg MeaningConfig) bool {
	u, err := url.Parse(strings.TrimSpace(cfg.BaseURL))
	if err != nil || !cfg.Enabled() {
		return false
	}
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// noteMeaningText is what a note's vector stands for: its name, its
// one-line description and the start of its body (the why and the how often
// name the task the description leaves out).
func noteMeaningText(d briefDoc) string {
	text := strings.TrimSpace(d.title + ". " + d.text)
	if body := strings.TrimSpace(d.body); body != "" {
		text += " " + clipString(body, noteMeaningBodyBytes)
	}
	return text
}

func clipString(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// operatorRuleDocs reads the operator model's bullet lines: his standing
// rules and words. A long bullet often holds several rules ("read limits
// before dispatch ... MiniMax: canceled"), so it is split into sentence
// groups of at most ruleChunkBytes, each one rankable item. The section
// heading goes into the matched text (title), not the shown line. A
// missing file is no rules.
func operatorRuleDocs(homePath string) ([]briefDoc, error) {
	if strings.TrimSpace(homePath) == "" {
		return nil, nil
	}
	f, err := os.Open(filepath.Join(homePath, filepath.FromSlash(tooltopology.OperatorModelPath)))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("standing rules unreadable: %w", err)
	}
	defer f.Close()
	var docs []briefDoc
	scanner := bufio.NewScanner(io.LimitReader(f, operatorRulesMax))
	scanner.Buffer(make([]byte, 0, 64<<10), 1<<20)
	seq := int64(0)
	heading := ""
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "#") {
			heading = strings.TrimSpace(strings.TrimLeft(line, "#"))
			continue
		}
		if !strings.HasPrefix(line, "- ") {
			continue
		}
		text := strings.TrimSpace(strings.TrimPrefix(line, "- "))
		chunks := ruleChunks(text)
		for _, chunk := range chunks {
			seq++
			sum := sha256.Sum256([]byte(heading + "\x00" + chunk))
			docs = append(docs, briefDoc{key: hex.EncodeToString(sum[:])[:16], title: heading, text: chunk, label: "rule", seq: -seq, part: len(chunks) > 1})
		}
	}
	if err := scanner.Err(); err != nil {
		return docs, fmt.Errorf("standing rules unreadable: %w", err)
	}
	return docs, nil
}

// ruleChunks splits a rule line into sentence groups of at most
// ruleChunkBytes (a sentence longer than that stays whole). A sentence ends
// at ". " before an upper-case letter or a quote.
func ruleChunks(text string) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if len(text) <= ruleChunkBytes {
		return []string{text}
	}
	var sentences []string
	start := 0
	for i := 0; i+2 < len(text); i++ {
		if text[i] == '.' && text[i+1] == ' ' {
			next := text[i+2]
			if (next >= 'A' && next <= 'Z') || next == '"' || next == '(' {
				sentences = append(sentences, strings.TrimSpace(text[start:i+1]))
				start = i + 2
			}
		}
	}
	sentences = append(sentences, strings.TrimSpace(text[start:]))
	var out []string
	cur := ""
	for _, sentence := range sentences {
		if sentence == "" {
			continue
		}
		if cur != "" && len(cur)+1+len(sentence) > ruleChunkBytes {
			out = append(out, cur)
			cur = ""
		}
		if cur == "" {
			cur = sentence
		} else {
			cur += " " + sentence
		}
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}

func briefRules(homePath string, query map[string]bool, sem briefSemantic) ([]BriefMemoryItem, int, []string) {
	docs, err := operatorRuleDocs(homePath)
	var problems []string
	if err != nil {
		problems = append(problems, err.Error())
	}
	// Rules are few, so almost any shared word is "rare" among them; a rule
	// enters on two shared words or on meaning, never on one word.
	ranked := rankBriefDocs(docs, query, briefRank{minShared: 2, relative: 0.5, normalize: true, noRare: true,
		sem: sem.scores(docs, meaningKeyRule), semGate: briefRuleMeaningGate})
	var out []BriefMemoryItem
	for i, d := range ranked {
		if i == briefRuleLimit {
			return out, len(ranked) - i, problems
		}
		out = append(out, BriefMemoryItem{Ref: "rule", Text: d.text, Heading: d.title, Part: d.part})
	}
	return out, 0, problems
}

// wordsFirstThenMeaning picks up to limit items: the word ranking's best
// (limit - slots of them), up to slots items from the word plus meaning
// ranking that the word ranking alone would not serve, then the remaining
// word and meaning items in order. With meaning off it is the word ranking alone.
// expand, when set, may add items to the meaning ranking (note links).
// more counts the matching items left out.
func wordsFirstThenMeaning(docs []briefDoc, query map[string]bool, opt briefRank, sem map[string]float64, gate float64, limit, slots int, expand func([]briefDoc) []briefDoc) ([]briefDoc, int) {
	choice := chooseWordsThenMeaning(docs, query, opt, sem, gate, limit, slots, expand)
	return choice.interleaved(), choice.leftOut()
}

func notesBestFirst(docs []briefDoc, query map[string]bool, opt briefRank, sem map[string]float64, gate float64, limit, slots int, expand func([]briefDoc) []briefDoc) ([]briefDoc, int) {
	choice := chooseWordsThenMeaning(docs, query, opt, sem, gate, limit, slots, expand)
	return choice.bestFirstByRanking(), choice.leftOut()
}

type briefChoice struct {
	wordPart, meaningPart, rest []briefDoc
	words, hybrid               []briefDoc
}

func chooseWordsThenMeaning(docs []briefDoc, query map[string]bool, opt briefRank, sem map[string]float64, gate float64, limit, slots int, expand func([]briefDoc) []briefDoc) briefChoice {
	words := rankBriefDocs(docs, query, opt)
	var hybrid []briefDoc
	if len(sem) > 0 {
		withMeaning := opt
		withMeaning.sem, withMeaning.semGate = sem, gate
		hybrid = rankBriefDocs(docs, query, withMeaning)
		if expand != nil {
			hybrid = expand(hybrid)
		}
	}
	if len(hybrid) == 0 {
		kept := words
		if len(kept) > limit {
			kept = words[:limit]
		}
		return briefChoice{wordPart: kept, words: words}
	}
	in := map[string]bool{}
	var wordPart, meaningPart, rest []briefDoc
	count := func() int { return len(wordPart) + len(meaningPart) + len(rest) }
	take := func(list *[]briefDoc, d briefDoc) bool {
		if in[d.key] || count() >= limit {
			return false
		}
		in[d.key] = true
		*list = append(*list, d)
		return true
	}
	keep := limit - slots
	if keep < 0 {
		keep = 0
	}
	for _, d := range words {
		if len(wordPart) >= keep {
			break
		}
		take(&wordPart, d)
	}
	// The meaning slots go to items the word ranking would not serve at
	// all (outside its first limit): meaning adds what words miss.
	wordServed := map[string]bool{}
	for i, d := range words {
		if i == limit {
			break
		}
		wordServed[d.key] = true
	}
	for _, d := range hybrid {
		if len(meaningPart) == slots {
			break
		}
		if !wordServed[d.key] {
			take(&meaningPart, d)
		}
	}
	for _, d := range words {
		take(&rest, d)
	}
	for _, d := range hybrid {
		take(&rest, d)
	}
	return briefChoice{wordPart: wordPart, meaningPart: meaningPart, rest: rest, words: words, hybrid: hybrid}
}

func (c briefChoice) interleaved() []briefDoc {
	out := make([]briefDoc, 0, len(c.wordPart)+len(c.meaningPart)+len(c.rest))
	for i := 0; i < len(c.wordPart) || i < len(c.meaningPart); i++ {
		if i < len(c.wordPart) {
			out = append(out, c.wordPart[i])
		}
		if i < len(c.meaningPart) {
			out = append(out, c.meaningPart[i])
		}
	}
	return append(out, c.rest...)
}

func (c briefChoice) bestFirstByRanking() []briefDoc {
	chosen := map[string]bool{}
	for _, list := range [][]briefDoc{c.wordPart, c.meaningPart, c.rest} {
		for _, d := range list {
			chosen[d.key] = true
		}
	}
	out := make([]briefDoc, 0, len(chosen))
	for _, list := range [][]briefDoc{c.hybrid, c.words} {
		for _, d := range list {
			if chosen[d.key] {
				out = append(out, d)
				delete(chosen, d.key)
			}
		}
	}
	return out
}

func (c briefChoice) leftOut() int {
	union := map[string]bool{}
	for _, list := range [][]briefDoc{c.words, c.hybrid} {
		for _, d := range list {
			union[d.key] = true
		}
	}
	return len(union) - len(c.wordPart) - len(c.meaningPart) - len(c.rest)
}

// expandNoteLinks adds the notes linked to or from the best notes. Agents
// link a note to the ones that hold its how and its traps ("Related:
// [[...]]"), so the note the task matches pulls in the pitfall it names
// even when the pitfall shares no words with the task. A linked note enters
// just below its seed, at most one per seed and direction, and only when it
// is not unrelated in meaning to the task.
func expandNoteLinks(ranked, all []briefDoc, semScores map[string]float64) []briefDoc {
	if len(ranked) == 0 {
		return ranked
	}
	bySlug := map[string]int{}
	for i, d := range all {
		if d.slug != "" {
			bySlug[strings.ToLower(d.slug)] = i
		}
		if d.name != "" {
			if _, ok := bySlug[strings.ToLower(d.name)]; !ok {
				bySlug[strings.ToLower(d.name)] = i
			}
		}
	}
	in := map[string]bool{}
	for _, d := range ranked {
		in[d.key] = true
	}
	var mean, sd float64
	if len(semScores) > 0 {
		values := make([]float64, 0, len(semScores))
		for _, v := range semScores {
			values = append(values, v)
		}
		mean, sd = meaningStats(values)
	}
	related := func(d briefDoc) bool {
		if sd <= 0 {
			return false
		}
		v, ok := semScores[d.key]
		return ok && (v-mean)/sd >= noteLinkMinZ
	}
	seeds := ranked
	if len(seeds) > noteLinkSeeds {
		seeds = seeds[:noteLinkSeeds]
	}
	var added []briefDoc
	for _, seed := range seeds {
		var candidates []briefDoc
		// Links out of the seed.
		for _, link := range seed.links {
			if i, ok := bySlug[strings.ToLower(link)]; ok {
				candidates = append(candidates, all[i])
			}
		}
		// Links into the seed.
		for _, d := range all {
			for _, link := range d.links {
				l := strings.ToLower(link)
				if l == strings.ToLower(seed.slug) || (seed.name != "" && l == strings.ToLower(seed.name)) {
					candidates = append(candidates, d)
					break
				}
			}
		}
		best := -1.0
		var pick briefDoc
		for _, c := range candidates {
			if in[c.key] || !related(c) {
				continue
			}
			if z := semScores[c.key]; z > best {
				best, pick = z, c
			}
		}
		if best < 0 {
			continue
		}
		pick.score = seed.score * noteLinkShare
		in[pick.key] = true
		added = append(added, pick)
	}
	if len(added) == 0 {
		return ranked
	}
	out := append(append([]briefDoc(nil), ranked...), added...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].score > out[j].score })
	return out
}

// MeaningIndexReport is what `compound memory meaning-index` prints.
type MeaningIndexReport struct {
	MeaningRefreshStats
	KnowledgeIndex string   `json:"knowledge_index,omitempty"`
	Index          string   `json:"index"`
	Seconds        float64  `json:"seconds"`
	Problems       []string `json:"problems,omitempty"`
	Error          string   `json:"error,omitempty"`
}

// RunMeaningIndex refreshes the brief's meaning index for a home: it lists
// every item the brief can serve (reading the ledger read-only), embeds only
// new or changed ones and rewrites the index only when something changed.
func RunMeaningIndex(ctx context.Context, homePath string) (MeaningIndexReport, error) {
	report := MeaningIndexReport{Index: MeaningIndexPath(homePath)}
	state, indexProblems, indexErr := finding.RefreshKnowledgeIndex(homePath)
	report.KnowledgeIndex = state
	report.Problems = append(report.Problems, indexProblems...)
	if indexErr != nil {
		report.Problems = append(report.Problems, "knowledge index: "+indexErr.Error())
	}
	cfg, err := LoadMemoryNotesConfig(homePath)
	if err != nil {
		return report, err
	}
	if !cfg.Meaning.Enabled() {
		return report, errors.New("no meaning embedder configured; add a meaning: section (base_url, model) to " + MemoryNotesRelPath)
	}
	store, err := mem.OpenScan(homePath)
	if err != nil {
		return report, fmt.Errorf("memory store unreadable: %w", err)
	}
	claims, err := store.AllCurrent()
	if err != nil {
		return report, fmt.Errorf("memory store unreadable: %w", err)
	}
	started := time.Now()
	items, problems := BriefMeaningItems(homePath, claims)
	report.Problems = append(report.Problems, problems...)
	report.MeaningRefreshStats, err = RefreshMeaningIndex(ctx, homePath, cfg.Meaning, items)
	report.Seconds = time.Since(started).Seconds()
	if err != nil {
		report.Error = err.Error()
	}
	return report, err
}
