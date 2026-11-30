package contract

import (
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"compound/internal/finding"
)

const (
	orientBriefKnowledgeMaxBytes  = 1500
	orientBriefKnowledgeLimit     = 6
	promptRecallKnowledgeLimit    = 3
	knowledgeRelatedLimit         = 5
	knowledgeOperatorShare        = 2
	knowledgeCommitmentShare      = 2
	knowledgeLineMax              = 300
	knowledgeSourceMax            = 80
	knowledgeRelatedTextMax       = 120
	knowledgeHopSeeds             = 3
	knowledgeHopShare             = 0.5
	knowledgeTimeBonus            = 0.5
	knowledgeHalfLifeDays         = 90.0
	knowledgeKindBoost            = 1.3
	knowledgeStalePenalty         = 0.6
	knowledgeWordWeight           = 1.0
	knowledgeRarityFloor          = 0.3
	briefKnowledgeMeaningGate     = 3.0
	meaningKeyKnowledge           = "knowledge:"
	orientBriefKnowledgeHeader    = "What Compound knows for this work (evidence with its source; check before you rely on it):"
	knowledgeDateUnknown          = "date not known"
	knowledgeGroupOperator        = "operator"
	knowledgeGroupCommitment      = "commitment"
	knowledgeGroupEvidence        = "evidence"
	knowledgeWhyWords             = "words"
	knowledgeWhyMeaning           = "meaning"
	knowledgeRelatedThroughPrefix = "related through "
)

type KnowledgeQuery struct {
	Task    string
	Cwd     string
	Facets  []string
	Now     time.Time
	Limit   int
	Mix     bool
	NoHop   bool
	Exclude map[string]bool
}

type KnowledgeScoreParts struct {
	Facet   float64 `json:"facet"`
	Word    float64 `json:"word"`
	Meaning float64 `json:"meaning"`
	Hop     float64 `json:"hop"`
	Time    float64 `json:"time"`
	Kind    float64 `json:"kind"`
	Stale   float64 `json:"stale"`
}

type KnowledgeHit struct {
	ID    string                 `json:"id"`
	Kind  string                 `json:"kind"`
	Line  string                 `json:"line"`
	Score float64                `json:"score"`
	Parts KnowledgeScoreParts    `json:"parts"`
	Why   []string               `json:"why"`
	Flags []string               `json:"flags,omitempty"`
	Entry finding.KnowledgeEntry `json:"-"`
	group string
}

type KnowledgeRecall struct {
	Hits       []KnowledgeHit `json:"hits"`
	Candidates int            `json:"candidates"`
	TaskFacets []string       `json:"task_facets"`
	Problems   []string       `json:"problems,omitempty"`
	MeaningOff string         `json:"meaning_off,omitempty"`
	Millis     float64        `json:"ms"`
}

func RecallKnowledge(homePath string, q KnowledgeQuery) KnowledgeRecall {
	return recallKnowledge(homePath, q, briefSemantic{})
}

func recallKnowledge(homePath string, q KnowledgeQuery, sem briefSemantic) KnowledgeRecall {
	started := time.Now()
	entries, problems := finding.LoadKnowledge(homePath)
	cat, err := finding.LoadFacetCatalog(homePath)
	if err != nil {
		problems = append(problems, err.Error())
	}
	out := recallKnowledgeEntries(entries, cat, q, sem)
	out.Problems = append(problems, out.Problems...)
	out.MeaningOff = sem.Off
	out.Millis = math.Round(float64(time.Since(started).Microseconds())/10) / 100
	return out
}

type knowledgeFacet struct {
	dim, value string
}

func recallKnowledgeEntries(entries []finding.KnowledgeEntry, cat finding.FacetCatalog, q KnowledgeQuery, sem briefSemantic) KnowledgeRecall {
	out := KnowledgeRecall{Hits: []KnowledgeHit{}, Candidates: len(entries), TaskFacets: []string{}}
	if len(entries) == 0 {
		return out
	}
	now := q.Now
	if now.IsZero() {
		now = time.Now()
	}
	states := finding.KnowledgeStates(entries, cat, now)
	task, problems := knowledgeTaskFacets(entries, cat, q)
	out.Problems = problems
	for _, f := range task {
		out.TaskFacets = append(out.TaskFacets, f.dim+"="+f.value)
	}
	var live []finding.KnowledgeEntry
	for _, e := range entries {
		if q.Exclude[e.ID] || !states[e.ID].Current() {
			continue
		}
		if dim, value := finding.ScopeParts(e.Knowledge.Scope); value != "" && !taskHasScope(task, dim, value) {
			continue
		}
		live = append(live, e)
	}
	if len(live) == 0 {
		return out
	}
	df := map[string]int{}
	for _, e := range live {
		for dim, values := range e.Knowledge.Facets {
			for _, v := range values {
				df[dim+"="+v]++
			}
		}
	}
	rarity := func(dim, value string) float64 {
		n := float64(len(live))
		if n <= 1 {
			return 1
		}
		count := float64(df[dim+"="+value])
		if count < 1 {
			count = 1
		}
		return knowledgeRarityFloor + (1-knowledgeRarityFloor)*math.Log(1+n/count)/math.Log(1+n)
	}
	words := knowledgeWordScores(live, q)
	meaning, meaningZ := knowledgeMeaningScores(live, sem)
	taskProducts := []string{}
	for _, f := range task {
		if f.dim == "product" {
			taskProducts = append(taskProducts, f.value)
		}
	}
	type scored struct {
		hit      KnowledgeHit
		admitted bool
		dims     map[string]bool
	}
	all := make([]scored, 0, len(live))
	for _, e := range live {
		s := scored{hit: KnowledgeHit{ID: e.ID, Kind: e.Knowledge.Kind, Entry: e, group: knowledgeGroup(e)}, dims: map[string]bool{}}
		for dim, values := range e.Knowledge.Facets {
			best, bestValue := 0.0, ""
			for _, v := range values {
				for _, t := range task {
					if t.dim != dim {
						continue
					}
					if m := finding.FacetMatch(v, t.value); m > best {
						best, bestValue = m, v
					}
				}
			}
			if best > 0 {
				s.hit.Parts.Facet += cat.Weight(dim) * rarity(dim, bestValue) * best
				s.dims[dim] = true
			}
		}
		s.hit.Parts.Word = words[e.ID]
		s.hit.Parts.Meaning = meaning[e.ID]
		nonProduct := false
		for dim := range s.dims {
			if dim != "product" {
				nonProduct = true
			}
		}
		product := s.dims["product"]
		operator := finding.IsOperatorKind(e.Knowledge)
		openCommitment := e.Knowledge.Kind == finding.KindCommitment && e.Open
		_, wordPass := words[e.ID]
		meaningPass := meaningZ[e.ID] >= briefKnowledgeMeaningGate
		s.admitted = nonProduct || wordPass || meaningPass || (operator && product) || (openCommitment && product)
		s.hit.Why = sortedDims(s.dims)
		if wordPass {
			s.hit.Why = append(s.hit.Why, knowledgeWhyWords)
		}
		if meaningPass {
			s.hit.Why = append(s.hit.Why, knowledgeWhyMeaning)
		}
		all = append(all, s)
	}
	finish := func(s *scored) {
		e := s.hit.Entry
		base := s.hit.Parts.Facet + s.hit.Parts.Word + s.hit.Parts.Meaning + s.hit.Parts.Hop
		s.hit.Parts.Time = 1 + knowledgeTimeBonus*knowledgeFreshness(e, now)
		s.hit.Parts.Kind = 1
		if finding.IsOperatorKind(e.Knowledge) || e.Knowledge.Outcome == finding.OutcomeFailed {
			s.hit.Parts.Kind = knowledgeKindBoost
		}
		s.hit.Parts.Stale = 1
		st := states[e.ID]
		if st.ReviewDue != "" {
			s.hit.Parts.Stale = knowledgeStalePenalty
		}
		s.hit.Score = math.Round(base*s.hit.Parts.Time*s.hit.Parts.Kind*s.hit.Parts.Stale*1000) / 1000
		s.hit.Flags = knowledgeFlags(e, st, taskProducts)
	}
	for i := range all {
		finish(&all[i])
	}
	if !q.NoHop {
		var direct []scored
		for _, s := range all {
			if s.admitted {
				direct = append(direct, s)
			}
		}
		sortScored := func(list []scored) {
			sort.SliceStable(list, func(i, j int) bool { return knowledgeLess(list[i].hit, list[j].hit) })
		}
		sortScored(direct)
		var seeds []knowledgeFacet
		for i, s := range direct {
			if i == knowledgeHopSeeds {
				break
			}
			for dim, values := range s.hit.Entry.Knowledge.Facets {
				if dim == "product" {
					continue
				}
				for _, v := range values {
					seeds = append(seeds, knowledgeFacet{dim, v})
				}
			}
		}
		sort.Slice(seeds, func(i, j int) bool {
			if seeds[i].dim != seeds[j].dim {
				return seeds[i].dim < seeds[j].dim
			}
			return seeds[i].value < seeds[j].value
		})
		for i := range all {
			if all[i].admitted {
				continue
			}
			best, via := 0.0, knowledgeFacet{}
			for _, seed := range seeds {
				for _, v := range all[i].hit.Entry.Knowledge.Facets[seed.dim] {
					if m := finding.FacetMatch(v, seed.value); m > 0 {
						if score := knowledgeHopShare * cat.Weight(seed.dim) * rarity(seed.dim, v) * m; score > best {
							best, via = score, knowledgeFacet{seed.dim, seed.value}
						}
					}
				}
			}
			if best > 0 {
				all[i].admitted = true
				all[i].hit.Parts.Hop = best
				all[i].hit.Why = append(all[i].hit.Why, knowledgeRelatedThroughPrefix+via.dim+"="+via.value)
				finish(&all[i])
			}
		}
	}
	var ranked []KnowledgeHit
	for _, s := range all {
		if s.admitted {
			ranked = append(ranked, s.hit)
		}
	}
	sort.SliceStable(ranked, func(i, j int) bool { return knowledgeLess(ranked[i], ranked[j]) })
	limit := q.Limit
	if limit <= 0 {
		limit = orientBriefKnowledgeLimit
	}
	taken := map[string]int{}
	for _, h := range ranked {
		if len(out.Hits) == limit {
			break
		}
		if q.Mix {
			if (h.group == knowledgeGroupOperator && taken[h.group] >= knowledgeOperatorShare) || (h.group == knowledgeGroupCommitment && taken[h.group] >= knowledgeCommitmentShare) {
				continue
			}
		}
		taken[h.group]++
		h.Line = knowledgeLine(h)
		out.Hits = append(out.Hits, h)
	}
	return out
}

func knowledgeLess(a, b KnowledgeHit) bool {
	if a.Score != b.Score {
		return a.Score > b.Score
	}
	da, db := finding.EventDay(a.Entry), finding.EventDay(b.Entry)
	if da != db {
		return da > db
	}
	if a.Entry.CreatedAt != b.Entry.CreatedAt {
		return a.Entry.CreatedAt > b.Entry.CreatedAt
	}
	return a.ID < b.ID
}

func knowledgeGroup(e finding.KnowledgeEntry) string {
	switch {
	case finding.IsOperatorKind(e.Knowledge):
		return knowledgeGroupOperator
	case e.Knowledge.Kind == finding.KindCommitment:
		return knowledgeGroupCommitment
	}
	return knowledgeGroupEvidence
}

func sortedDims(dims map[string]bool) []string {
	out := make([]string, 0, len(dims))
	for d := range dims {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i] == "product") != (out[j] == "product") {
			return out[j] == "product"
		}
		return out[i] < out[j]
	})
	return out
}

func taskHasScope(task []knowledgeFacet, dim, value string) bool {
	for _, t := range task {
		if t.dim == dim && (t.value == value || strings.HasPrefix(t.value, value+":") || strings.HasPrefix(value, t.value+":")) {
			return true
		}
	}
	return false
}

func knowledgeFreshness(e finding.KnowledgeEntry, now time.Time) float64 {
	if finding.IsOperatorKind(e.Knowledge) || e.Knowledge.Outcome == finding.OutcomeFailed {
		return 1
	}
	day := finding.EventDay(e)
	if day == "" && len(e.CreatedAt) >= 10 {
		day = e.CreatedAt[:10]
	}
	at, err := time.Parse("2006-01-02", day)
	if err != nil {
		return 0
	}
	age := now.Sub(at).Hours() / 24
	if age < 0 {
		age = 0
	}
	return math.Pow(0.5, age/knowledgeHalfLifeDays)
}

func knowledgeFlags(e finding.KnowledgeEntry, st finding.KnowledgeState, taskProducts []string) []string {
	var flags []string
	if st.ReviewDue != "" {
		flags = append(flags, "may be out of date (review was due "+st.ReviewDue+")")
	}
	for _, id := range st.DisputedBy {
		flags = append(flags, "disputed by "+id)
	}
	for _, id := range st.ConflictsWith {
		flags = append(flags, "conflicts with "+id)
	}
	if products := e.Knowledge.Facets["product"]; len(products) > 0 && len(taskProducts) > 0 {
		same := false
		for _, p := range products {
			for _, t := range taskProducts {
				if finding.FacetMatch(p, t) >= 0.75 {
					same = true
				}
			}
		}
		if !same {
			flags = append(flags, "from another product ("+strings.Join(products, ", ")+")")
		}
	}
	return flags
}

func knowledgeTaskFacets(entries []finding.KnowledgeEntry, cat finding.FacetCatalog, q KnowledgeQuery) ([]knowledgeFacet, []string) {
	var out []knowledgeFacet
	var problems []string
	seen := map[string]bool{}
	add := func(dim, value string) {
		if key := dim + "=" + value; !seen[key] {
			seen[key] = true
			out = append(out, knowledgeFacet{dim, value})
		}
	}
	for _, raw := range q.Facets {
		dim, value, err := finding.ParseFacet(raw)
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		add(dim, value)
	}
	text := " " + strings.Join(knowledgeWords(q.Task), " ") + " "
	words := map[string]bool{}
	for _, w := range knowledgeWords(q.Task) {
		words[w] = true
	}
	if repo := filepath.Base(filepath.Clean(strings.TrimSpace(q.Cwd))); repo != "" && repo != "." && repo != string(filepath.Separator) {
		for _, w := range knowledgeWords(repo) {
			words[w] = true
		}
	}
	if len(words) > 0 {
		known := map[knowledgeFacet]bool{}
		for _, e := range entries {
			for dim, values := range e.Knowledge.Facets {
				for _, v := range values {
					known[knowledgeFacet{dim, v}] = true
				}
			}
		}
		var keys []knowledgeFacet
		for f := range known {
			keys = append(keys, f)
		}
		sort.Slice(keys, func(i, j int) bool {
			if keys[i].dim != keys[j].dim {
				return keys[i].dim < keys[j].dim
			}
			return keys[i].value < keys[j].value
		})
		for _, f := range keys {
			last := f.value
			if i := strings.LastIndex(last, ":"); i >= 0 {
				last = last[i+1:]
			}
			segment := knowledgeWords(last)
			if len(segment) == 0 {
				continue
			}
			all := true
			for _, w := range segment {
				if !words[w] {
					all = false
					break
				}
			}
			if all {
				add(f.dim, f.value)
			}
		}
		for _, alias := range cat.Aliases() {
			phrase := " " + strings.Join(knowledgeWords(alias.Phrase), " ") + " "
			if strings.TrimSpace(phrase) != "" && strings.Contains(text, phrase) {
				add(alias.Dim, alias.Value)
			}
		}
	}
	return out, problems
}

func knowledgeWords(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'))
	})
}

func knowledgeDoc(e finding.KnowledgeEntry) briefDoc {
	text := e.Body
	if q := strings.TrimSpace(e.Knowledge.Quote); q != "" {
		text = q + " " + text
	}
	return briefDoc{key: e.ID, title: e.Topic, text: text, seq: knowledgeSeq(e)}
}

func knowledgeSeq(e finding.KnowledgeEntry) int64 {
	if at, err := time.Parse(time.RFC3339, e.CreatedAt); err == nil {
		return at.Unix()
	}
	return 0
}

func knowledgeWordScores(entries []finding.KnowledgeEntry, q KnowledgeQuery) map[string]float64 {
	query := briefQueryTokens(Input{Task: q.Task, Cwd: q.Cwd})
	if strings.TrimSpace(q.Task) == "" || len(query) == 0 {
		return nil
	}
	var candidates []briefDoc
	for _, e := range entries {
		d := knowledgeDoc(e)
		shares := false
		for token := range briefTokens(d.title + " " + d.text) {
			if query[token] {
				shares = true
				break
			}
		}
		if shares {
			candidates = append(candidates, d)
		}
	}
	ranked := rankBriefDocs(candidates, query, briefRank{minShared: 2, normalize: true, corpusN: len(entries)})
	out := map[string]float64{}
	if len(ranked) == 0 {
		return out
	}
	best := ranked[0].score
	for _, d := range ranked {
		if best > 0 {
			out[d.key] = math.Round(knowledgeWordWeight*d.score/best*1000) / 1000
		}
	}
	return out
}

func knowledgeMeaningScores(entries []finding.KnowledgeEntry, sem briefSemantic) (map[string]float64, map[string]float64) {
	if !sem.on() {
		return nil, nil
	}
	docs := make([]briefDoc, 0, len(entries))
	for _, e := range entries {
		docs = append(docs, briefDoc{key: e.ID})
	}
	sims := sem.scores(docs, meaningKeyKnowledge)
	values := make([]float64, 0, len(sims))
	for _, v := range sims {
		values = append(values, v)
	}
	mean, sd := meaningStats(values)
	if sd <= 0 {
		return nil, nil
	}
	scores, zs := map[string]float64{}, map[string]float64{}
	for id, v := range sims {
		z := (v - mean) / sd
		zs[id] = z
		if z > briefMeaningBase {
			part := (z - briefMeaningBase) / (briefMeaningFull - briefMeaningBase)
			if part > 1 {
				part = 1
			}
			scores[id] = math.Round(briefMeaningWeight*part*1000) / 1000
		}
	}
	return scores, zs
}

func knowledgeDate(e finding.KnowledgeEntry) string {
	k := e.Knowledge
	switch {
	case k.OccurredFrom != "" && k.OccurredUntil != "" && k.OccurredUntil != k.OccurredFrom:
		return k.OccurredFrom + " to " + k.OccurredUntil
	case k.OccurredFrom != "":
		return k.OccurredFrom
	case k.OccurredUntil != "":
		return k.OccurredUntil
	}
	return knowledgeDateUnknown
}

func knowledgeCertaintyWords(c string) string {
	if c == "" || c == finding.CertaintyUnknown {
		return "not checked"
	}
	return c
}

func knowledgeLabel(e finding.KnowledgeEntry) (string, string) {
	k := e.Knowledge
	date := knowledgeDate(e)
	text := sanitizeBriefText(e.Body)
	switch {
	case finding.IsOperatorKind(k):
		label := map[string]string{finding.KindObjective: "goal", finding.KindInstruction: "instruction", finding.KindIdea: "idea", finding.KindDecision: "decision"}[k.Kind]
		words := sanitizeBriefText(k.Quote)
		if words == "" {
			words = text
		}
		return "His words, " + date + ", " + label + ": ", `"` + words + `"`
	case k.Kind == finding.KindResult && k.Outcome == finding.OutcomeFailed:
		return "Tried and failed, " + date + ": ", text
	case k.Kind == finding.KindResult:
		return "Result, " + knowledgeCertaintyWords(k.Certainty) + ", " + date + ", " + k.Outcome + ": ", text
	case k.Kind == finding.KindObservation:
		return "Observation, " + knowledgeCertaintyWords(k.Certainty) + ", " + date + ": ", text
	case k.Kind == finding.KindSuggestion:
		return "Agent suggestion, " + knowledgeCertaintyWords(k.Certainty) + ", " + date + ": ", text
	case k.Kind == finding.KindAssumption:
		return "Assumption, not checked, " + date + ": ", text
	case k.Kind == finding.KindDecision:
		return "Agent decision for " + k.Scope + ", " + date + ": ", text
	case k.Kind == finding.KindCommitment:
		if e.Due != "" {
			return "Open, due " + e.Due + ": ", text
		}
		return "Open, no due date: ", text
	}
	return "Note, " + date + ": ", text
}

func knowledgeLine(h KnowledgeHit) string {
	prefix, text := knowledgeLabel(h.Entry)
	suffix := ""
	if source := clipBytes(sanitizeBriefText(h.Entry.Knowledge.Source), knowledgeSourceMax); source != "" {
		suffix += " (" + source + ")"
	}
	suffix += " [" + h.ID + "]"
	if len(h.Why) > 0 {
		suffix += " why: " + strings.Join(h.Why, ", ")
	}
	for _, flag := range h.Flags {
		suffix += "; " + flag
	}
	suffix = sanitizeBriefText(suffix)
	room := knowledgeLineMax - len("- ") - len(prefix) - len(suffix) - 1
	if room < 24 {
		return clipBytes(sanitizeBriefText(prefix+text+" "+suffix), knowledgeLineMax-len("- "))
	}
	return prefix + clipBytes(text, room) + " " + suffix
}

func orientBriefKnowledge(hits []KnowledgeHit) []string {
	if len(hits) == 0 {
		return nil
	}
	lines := []string{orientBriefKnowledgeHeader}
	for _, h := range hits {
		lines = append(lines, "- "+h.Line)
	}
	size := func() int {
		n := 1
		for _, l := range lines {
			n += len(l) + 1
		}
		return n
	}
	for len(lines) > 1 && size() > orientBriefKnowledgeMaxBytes {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 1 {
		return nil
	}
	return lines
}

type KnowledgeRelated struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Text string `json:"text"`
}

func RelatedKnowledge(homePath string, f finding.Finding, now time.Time) []KnowledgeRelated {
	out := []KnowledgeRelated{}
	if f.Knowledge == nil {
		return out
	}
	var facets []string
	for dim, values := range f.Knowledge.Facets {
		if dim == "product" {
			continue
		}
		for _, v := range values {
			facets = append(facets, dim+"="+v)
		}
	}
	if len(facets) == 0 {
		return out
	}
	sort.Strings(facets)
	recall := RecallKnowledge(homePath, KnowledgeQuery{Facets: facets, Now: now, Limit: knowledgeRelatedLimit, NoHop: true, Exclude: map[string]bool{f.ID: true}})
	for _, h := range recall.Hits {
		text := sanitizeBriefText(h.Entry.Body)
		if q := sanitizeBriefText(h.Entry.Knowledge.Quote); q != "" && finding.IsOperatorKind(h.Entry.Knowledge) {
			text = q
		}
		out = append(out, KnowledgeRelated{ID: h.ID, Kind: h.Kind, Text: clipBytes(text, knowledgeRelatedTextMax)})
	}
	return out
}

func KnowledgeBriefLines(homePath string, in Input, facets []string, now time.Time) []string {
	recall := RecallKnowledge(homePath, KnowledgeQuery{Task: in.Task, Cwd: in.Cwd, Facets: facets, Now: now, Limit: orientBriefKnowledgeLimit, Mix: true})
	return orientBriefKnowledge(recall.Hits)
}

func knowledgeServed(hits []KnowledgeHit, written []string) ([]BriefServedKnowledge, int) {
	lines := map[string]bool{}
	for _, l := range written {
		lines[l] = true
	}
	out := []BriefServedKnowledge{}
	bytes := 0
	for _, h := range hits {
		if lines["- "+h.Line] {
			out = append(out, BriefServedKnowledge{ID: h.ID, Score: h.Score, Why: append([]string{}, h.Why...), Flags: append([]string(nil), h.Flags...)})
			bytes += len("- "+h.Line) + 1
		}
	}
	if len(out) > 0 {
		bytes += len(orientBriefKnowledgeHeader) + 2
	}
	return out, bytes
}

func knowledgeHitsText(hits []KnowledgeHit, parts bool) string {
	var b strings.Builder
	for _, h := range hits {
		fmt.Fprintf(&b, "- %s\n", h.Line)
		if parts {
			p := h.Parts
			fmt.Fprintf(&b, "  score %.3f = (facet %.3f + word %.3f + meaning %.3f + hop %.3f) x time %.3f x kind %.2f x stale %.2f\n", h.Score, p.Facet, p.Word, p.Meaning, p.Hop, p.Time, p.Kind, p.Stale)
		}
	}
	return b.String()
}
