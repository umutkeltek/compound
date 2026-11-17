package ask

import (
	"math"
	"sort"
	"strings"
	"unicode"
)

// DefaultThreshold is the score a best entry must reach to count as an
// answer. Tuned on the catalog's own examples, on paraphrased questions and
// on off-topic questions (match_test.go): every example and paraphrase clears
// it, no off-topic question does.
const DefaultThreshold = 0.5

// Scoring. The score of an entry is
//
//	0.6 * best phrase score + 0.4 * entry coverage
//
// A phrase is one example question or alias. Its score is the harmonic mean
// (F1) of "how much of the question the phrase explains" and "how much of the
// phrase the question contains", plus a small order bonus when the question
// and the phrase put a name on the same side of the same word ("what depends
// on X" is not "what does X depend on"). Coverage is how much of the question
// the entry's whole vocabulary explains. Every term is weighted by how rare it
// is across entries (IDF), so a word many entries use counts little, and a
// word no entry uses counts against the match.
const (
	phraseWeight   = 0.6
	coverageWeight = 0.4
	orderBonus     = 0.1
)

func isLetterOrDigit(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// normalize lower-cases, turns every non-letter, non-digit rune into a space
// and keeps slot markers ("<product>" -> "@product").
func normalize(s string) string {
	s = strings.ToLower(s)
	for _, k := range []string{KindProduct, KindMachine} {
		s = strings.ReplaceAll(s, "<"+k+">", " @"+k+" ")
	}
	var b strings.Builder
	for _, r := range s {
		if r == '@' || isLetterOrDigit(r) {
			b.WriteRune(r)
		} else {
			b.WriteRune(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// stopwords carry no meaning for matching.
var stopwords = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`a an the is are was were be been being am do does did done
		i me my mine we us our ours you your it its this that these those there here
		of to in on at for from by with into onto about as and or but if so than then
		can could should would will shall may might must have has had get got
		please tell give let know want need just also any some
		compound command run`) {
		stopwords[w] = true
	}
}

// stem folds common English endings so "scheduled", "schedules" and
// "schedule" meet. It is deliberately crude and applied identically to the
// catalog and the question.
func stem(w string) string {
	if strings.HasPrefix(w, "@") || len(w) <= 3 {
		return w
	}
	switch {
	case strings.HasSuffix(w, "ies") && len(w) > 4:
		w = w[:len(w)-3] + "y"
	case strings.HasSuffix(w, "sses"):
		w = w[:len(w)-2]
	case strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") && !strings.HasSuffix(w, "us") && !strings.HasSuffix(w, "is"):
		w = w[:len(w)-1]
	}
	switch {
	case strings.HasSuffix(w, "ing") && len(w) > 5:
		w = w[:len(w)-3]
	case strings.HasSuffix(w, "ed") && len(w) > 4:
		w = w[:len(w)-2]
	}
	if strings.HasSuffix(w, "e") && len(w) > 3 {
		w = w[:len(w)-1]
	}
	return w
}

// terms turns text into its matching terms (normalized, stopwords out,
// stemmed), in order, without duplicates.
func terms(text string) []string {
	return termsOf(strings.Fields(normalize(text)))
}

func termsOf(words []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, w := range words {
		if stopwords[w] {
			continue
		}
		t := stem(w)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}

// slotPairs are the ordered neighbour pairs that involve a name slot
// ("depend>@machine" vs "@machine>depend").
func slotPairs(ts []string) map[string]bool {
	pairs := map[string]bool{}
	for i := 0; i+1 < len(ts); i++ {
		if strings.HasPrefix(ts[i], "@") || strings.HasPrefix(ts[i+1], "@") {
			pairs[ts[i]+">"+ts[i+1]] = true
		}
	}
	return pairs
}

// Matcher scores questions against a catalog.
type Matcher struct {
	catalog   Catalog
	threshold float64
	phrases   [][][]string // per entry: term lists of every example and alias
	raw       [][]string   // per entry: the phrase text, parallel to phrases
	vocab     []map[string]bool
	idf       map[string]float64
	maxIDF    float64
	names     *NameIndex
}

// NewMatcher indexes the catalog. extra adds private phrases to entries
// (from the private names file); unknown entry ids are ignored.
func NewMatcher(c Catalog, names *NameIndex, extra []PrivateAlias) *Matcher {
	m := &Matcher{catalog: c, threshold: DefaultThreshold, names: names, idf: map[string]float64{}}
	extraByEntry := map[string][]string{}
	for _, a := range extra {
		extraByEntry[a.Entry] = append(extraByEntry[a.Entry], a.Phrases...)
	}
	df := map[string]int{}
	for _, e := range c.Entries {
		var phrases [][]string
		var raw []string
		vocab := map[string]bool{}
		texts := append(append(append([]string{}, e.Questions...), e.Aliases...), extraByEntry[e.ID]...)
		for _, text := range expandThing(texts) {
			ts := terms(text)
			if len(ts) == 0 {
				continue
			}
			phrases = append(phrases, ts)
			raw = append(raw, text)
			for _, t := range ts {
				vocab[t] = true
			}
		}
		for t := range vocab {
			df[t]++
		}
		m.phrases = append(m.phrases, phrases)
		m.raw = append(m.raw, raw)
		m.vocab = append(m.vocab, vocab)
	}
	n := float64(len(c.Entries))
	m.maxIDF = math.Log(1 + n)
	for t, d := range df {
		m.idf[t] = math.Log(1 + n/float64(d))
	}
	return m
}

// expandThing turns an example with <thing> into one with <product> and one
// with <machine>, since a thing is either.
func expandThing(texts []string) []string {
	var out []string
	for _, t := range texts {
		if strings.Contains(t, "<thing>") {
			out = append(out, strings.ReplaceAll(t, "<thing>", "<product>"), strings.ReplaceAll(t, "<thing>", "<machine>"))
			continue
		}
		out = append(out, t)
	}
	return out
}

// weight is a term's IDF; a term no entry uses weighs as much as the rarest.
func (m *Matcher) weight(t string) float64 {
	if w, ok := m.idf[t]; ok {
		return w
	}
	return m.maxIDF
}

// Scored is one entry's score and why.
type Scored struct {
	ID         string   `json:"id"`
	Score      float64  `json:"score"`
	BestPhrase string   `json:"best_phrase,omitempty"`
	PhraseF1   float64  `json:"phrase_score"`
	Coverage   float64  `json:"coverage"`
	Matched    []string `json:"matched_terms,omitempty"`
	entryIndex int
}

// Match is the matcher's verdict for one question.
type Match struct {
	Question  string      `json:"question"`
	Terms     []string    `json:"terms"`
	Names     []FoundName `json:"names,omitempty"`
	Threshold float64     `json:"threshold"`
	Best      *Scored     `json:"best,omitempty"`
	Top       []Scored    `json:"top"`
}

// Hit reports whether the best entry cleared the threshold.
func (r Match) Hit() bool { return r.Best != nil && r.Best.Score >= r.Threshold }

// questionTerms turns the question into terms. A product or machine name
// becomes a slot term (@product, @machine) where it stands, and its own words
// leave the question. A door name keeps its words: doors are named after
// topics ("browser", "worker").
func (m *Matcher) questionTerms(question string) ([]string, []FoundName) {
	words := strings.Fields(normalize(question))
	found, kindAt, coveredBy := m.names.find(words)
	var kept []string
	for i, w := range words {
		if k := kindAt[i]; k == KindProduct || k == KindMachine {
			kept = append(kept, "@"+k)
		}
		if k := coveredBy[i]; k == KindProduct || k == KindMachine {
			continue
		}
		kept = append(kept, w)
	}
	return termsOf(kept), found
}

// Match scores the question against every entry.
func (m *Matcher) Match(question string) Match {
	q, found := m.questionTerms(question)
	result := Match{Question: question, Terms: q, Names: found, Threshold: m.threshold}
	if len(q) == 0 {
		return result
	}
	qWeight := 0.0
	qSet := map[string]bool{}
	for _, t := range q {
		qWeight += m.weight(t)
		qSet[t] = true
	}
	qPairs := slotPairs(q)
	var scored []Scored
	for i, e := range m.catalog.Entries {
		s := Scored{ID: e.ID, entryIndex: i}
		covered := 0.0
		for _, t := range q {
			if m.vocab[i][t] {
				covered += m.weight(t)
				s.Matched = append(s.Matched, t)
			}
		}
		s.Coverage = covered / qWeight
		for j, p := range m.phrases[i] {
			pWeight, both := 0.0, 0.0
			for _, t := range p {
				w := m.weight(t)
				pWeight += w
				if qSet[t] {
					both += w
				}
			}
			if both == 0 || pWeight == 0 {
				continue
			}
			covQ, covP := both/qWeight, both/pWeight
			score := 2 * covQ * covP / (covQ + covP)
			if len(qPairs) > 0 {
				shared := 0
				for pair := range slotPairs(p) {
					if qPairs[pair] {
						shared++
					}
				}
				score += orderBonus * float64(shared) / float64(len(qPairs))
			}
			if score > s.PhraseF1 {
				s.PhraseF1, s.BestPhrase = score, m.raw[i][j]
			}
		}
		s.Score = round3(phraseWeight*s.PhraseF1 + coverageWeight*s.Coverage)
		s.PhraseF1, s.Coverage = round3(s.PhraseF1), round3(s.Coverage)
		scored = append(scored, s)
	}
	sort.SliceStable(scored, func(a, b int) bool { return scored[a].Score > scored[b].Score })
	if len(scored) > 3 {
		result.Top = scored[:3]
	} else {
		result.Top = scored
	}
	if scored[0].Score > 0 {
		best := scored[0]
		result.Best = &best
	}
	return result
}

func round3(f float64) float64 { return math.Round(f*1000) / 1000 }
