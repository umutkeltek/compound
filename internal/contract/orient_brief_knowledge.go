package contract

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"compound/internal/finding"
)

const (
	orientBriefKnowledgeMaxBytes  = 1500
	orientBriefKnowledgeLimit     = 6
	promptRecallKnowledgeLimit    = 3
	knowledgeRelatedLimit         = 5
	knowledgeOperatorShare        = 2
	knowledgeCommitmentShare      = 2
	knowledgeEvidenceFloor        = 2
	knowledgeMethodShare          = 2
	knowledgeTestsStep            = 0.1
	knowledgeTestsMin             = 0.7
	knowledgeTestsMax             = 1.3
	knowledgeLineMax              = 240
	knowledgeQuoteMin             = 40
	knowledgeMethodRuleRoom       = 120
	knowledgeSourceMax            = 60
	knowledgeRelatedTextMax       = 120
	knowledgeMaxWhy               = 6
	knowledgeMaxFlags             = 4
	knowledgeWhyMax               = 80
	knowledgeServedMaxBytes       = 16 << 10
	knowledgeProblemsMax          = 5
	knowledgeProblemMaxBytes      = 200
	knowledgeServedFacetsMax      = 64
	knowledgeHopSeeds             = 3
	knowledgeHopShare             = 0.5
	knowledgeTimeBonus            = 0.5
	knowledgeHalfLifeDays         = 90.0
	knowledgeKindBoost            = 1.3
	knowledgeStalePenalty         = 0.6
	knowledgeWordWeight           = 1.0
	knowledgeRarityFloor          = 0.3
	orientBriefKnowledgeDeadline  = 300 * time.Millisecond
	promptRecallKnowledgeDeadline = 150 * time.Millisecond
	briefKnowledgeMeaningGate     = 3.0
	meaningKeyKnowledge           = "knowledge:"
	orientBriefKnowledgeHeader    = "What Compound knows for this work (evidence with its source; check before you rely on it):"
	knowledgeDateUnknown          = "date not known"
	knowledgeGroupOperator        = "operator"
	knowledgeGroupCommitment      = "commitment"
	knowledgeGroupEvidence        = "evidence"
	knowledgeGroupMethod          = "method"
	knowledgeWhyWords             = "words"
	knowledgeWhySource            = "source"
	knowledgeWhyMeaning           = "meaning"
	knowledgeRelatedThroughPrefix = "related through "
)

var knowledgeRecallSlots = make(chan struct{}, 4)

type KnowledgeQuery struct {
	Task     string
	Cwd      string
	Facets   []string
	Now      time.Time
	Limit    int
	Mix      bool
	Floors   bool
	NoHop    bool
	Exclude  map[string]bool
	Deadline time.Duration
	start    time.Time
	ctx      context.Context
}

func (q *KnowledgeQuery) begin() context.CancelFunc {
	if q.start.IsZero() {
		q.start = time.Now()
	}
	q.ctx = context.Background()
	if q.Deadline <= 0 {
		return func() {}
	}
	var cancel context.CancelFunc
	q.ctx, cancel = context.WithDeadline(q.ctx, q.start.Add(q.Deadline))
	return cancel
}

func (q KnowledgeQuery) stopped() bool {
	return (q.Deadline > 0 && !q.start.IsZero() && time.Since(q.start) >= q.Deadline) ||
		(q.ctx != nil && q.ctx.Err() != nil)
}

type KnowledgeScoreParts struct {
	Facet   float64 `json:"facet"`
	Word    float64 `json:"word"`
	Meaning float64 `json:"meaning"`
	Hop     float64 `json:"hop"`
	Time    float64 `json:"time"`
	Kind    float64 `json:"kind"`
	Stale   float64 `json:"stale"`
	Tests   float64 `json:"tests"`
}

type KnowledgeHit struct {
	ID      string                 `json:"id"`
	Kind    string                 `json:"kind"`
	Line    string                 `json:"line"`
	Score   float64                `json:"score"`
	Parts   KnowledgeScoreParts    `json:"parts"`
	Why     []string               `json:"why"`
	Flags   []string               `json:"flags,omitempty"`
	Entry   finding.KnowledgeEntry `json:"-"`
	group   string
	floor   bool
	areaTag bool
}

type KnowledgeRecall struct {
	Hits       []KnowledgeHit `json:"hits"`
	Candidates int            `json:"candidates"`
	TaskFacets []string       `json:"task_facets"`
	Problems   []string       `json:"problems,omitempty"`
	MeaningOff string         `json:"meaning_off,omitempty"`
	Millis     float64        `json:"ms"`
	TimedOut   bool           `json:"timed_out,omitempty"`
}

func RecallKnowledge(homePath string, q KnowledgeQuery) KnowledgeRecall {
	return recallKnowledge(homePath, q, briefSemantic{})
}

func recallKnowledge(homePath string, q KnowledgeQuery, sem briefSemantic) KnowledgeRecall {
	cancel := q.begin()
	defer cancel()
	out := recallKnowledgeWithinDeadline(q, func() KnowledgeRecall {
		return loadAndRankKnowledge(homePath, q, sem)
	})
	out.MeaningOff = sem.Off
	out.Millis = math.Round(float64(time.Since(q.start).Microseconds())/10) / 100
	return out
}

func knowledgeCutoff(q KnowledgeQuery, out KnowledgeRecall) KnowledgeRecall {
	out.Hits, out.TimedOut = []KnowledgeHit{}, true
	if out.TaskFacets == nil {
		out.TaskFacets = []string{}
	}
	out.Problems = append([]string{fmt.Sprintf("knowledge recall stopped at its %d ms deadline; no notes shown", q.Deadline.Milliseconds())}, out.Problems...)
	return out
}

func recallKnowledgeWithinDeadline(q KnowledgeQuery, recall func() KnowledgeRecall) KnowledgeRecall {
	if q.Deadline <= 0 {
		return recall()
	}
	if q.stopped() {
		return knowledgeCutoff(q, KnowledgeRecall{})
	}
	select {
	case knowledgeRecallSlots <- struct{}{}:
	case <-q.ctx.Done():
		return knowledgeCutoff(q, KnowledgeRecall{})
	}
	if q.stopped() {
		<-knowledgeRecallSlots
		return knowledgeCutoff(q, KnowledgeRecall{})
	}
	result := make(chan KnowledgeRecall, 1)
	go func() {
		defer func() { <-knowledgeRecallSlots }()
		result <- recall()
	}()
	select {
	case out := <-result:
		if !out.TimedOut && q.stopped() {
			return knowledgeCutoff(q, out)
		}
		return out
	case <-q.ctx.Done():
		return knowledgeCutoff(q, KnowledgeRecall{})
	}
}

func loadAndRankKnowledge(homePath string, q KnowledgeQuery, sem briefSemantic) KnowledgeRecall {
	var problems []string
	cat, err := finding.LoadFacetCatalogContext(q.ctx, homePath)
	if err != nil && !q.stopped() {
		problems = append(problems, err.Error())
	}
	problems = append(problems, cat.Problems()...)
	var entries []finding.KnowledgeEntry
	var loadProblems []string
	if q.Deadline > 0 {
		entries, loadProblems = finding.LoadKnowledgeContext(q.ctx, homePath, cat)
	} else {
		entries, loadProblems = finding.LoadKnowledge(homePath, cat)
	}
	problems = append(problems, loadProblems...)
	out := recallKnowledgeEntries(entries, cat, q, sem)
	if out.TimedOut {
		out.Problems = append(out.Problems, problems...)
	} else {
		out.Problems = append(problems, out.Problems...)
	}
	return out
}

type knowledgeFacet struct {
	dim, value string
	explicit   bool
}

func knowledgeFacetLess(a, b knowledgeFacet) bool {
	if a.dim != b.dim {
		return a.dim < b.dim
	}
	return a.value < b.value
}

func finite(x float64) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return 0
	}
	return x
}

func recallKnowledgeEntries(entries []finding.KnowledgeEntry, cat finding.FacetCatalog, q KnowledgeQuery, sem briefSemantic) (out KnowledgeRecall) {
	if q.ctx == nil {
		cancel := q.begin()
		defer cancel()
	}
	out = KnowledgeRecall{Hits: []KnowledgeHit{}, TaskFacets: []string{}}
	defer func() {
		if q.stopped() {
			out = knowledgeCutoff(q, out)
		}
	}()
	for _, e := range entries {
		if q.stopped() {
			return out
		}
		if !e.Edge {
			out.Candidates++
		}
	}
	task, problems := knowledgeTaskFacets(entries, cat, q)
	out.Problems = problems
	if q.stopped() {
		return out
	}
	for _, f := range task {
		out.TaskFacets = append(out.TaskFacets, f.dim+"="+f.value)
	}
	if out.Candidates == 0 {
		return out
	}
	now := q.Now
	if now.IsZero() {
		now = time.Now()
	}
	states := finding.KnowledgeBriefStatesContext(q.ctx, entries, cat, now)
	if q.stopped() {
		return out
	}
	var live []finding.KnowledgeEntry
	for _, e := range entries {
		if q.stopped() {
			return out
		}
		if e.Edge || q.Exclude[e.ID] || !states[e.ID].Current() {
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
		if q.stopped() {
			return out
		}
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
	queryWords := knowledgeWordQuery(entries, cat, q)
	words := knowledgeWordScores(q.ctx, live, queryWords)
	if q.stopped() {
		return out
	}
	meaning, meaningZ := knowledgeMeaningScores(q.ctx, live, sem)
	if q.stopped() {
		return out
	}
	signals := knowledgeTaskSignals(q.Task, queryWords)
	taskProducts := []string{}
	var namedProducts []string
	for _, f := range task {
		if f.dim == "product" {
			taskProducts = append(taskProducts, f.value)
			if f.explicit || knowledgeTaskNames(q.Task, f.value) {
				namedProducts = append(namedProducts, f.value)
			}
		}
	}
	type scored struct {
		hit      KnowledgeHit
		admitted bool
		byTag    bool
		dims     map[string]bool
	}
	finish := func(s *scored) {
		e := s.hit.Entry
		p := &s.hit.Parts
		p.Facet, p.Word, p.Meaning, p.Hop = finite(p.Facet), finite(p.Word), finite(p.Meaning), finite(p.Hop)
		p.Time = finite(1 + knowledgeTimeBonus*knowledgeFreshness(e, now))
		p.Kind = 1
		if finding.IsOperatorKind(e.Knowledge) || e.Knowledge.Outcome == finding.OutcomeFailed {
			p.Kind = knowledgeKindBoost
		}
		p.Stale = 1
		st := states[e.ID]
		if st.ReviewDue != "" {
			p.Stale = knowledgeStalePenalty
		}
		p.Tests = knowledgeTestsFactor(st.Held, st.Missed)
		s.hit.Score = finite(math.Round((p.Facet+p.Word+p.Meaning+p.Hop)*p.Time*p.Kind*p.Stale*p.Tests*1000) / 1000)
		s.hit.Flags = knowledgeFlags(e, st, taskProducts)
	}
	all := make([]scored, 0, len(live))
	for _, e := range live {
		if q.stopped() {
			return out
		}
		s := scored{hit: KnowledgeHit{ID: e.ID, Kind: e.Knowledge.Kind, Entry: e, group: knowledgeGroup(e)}, dims: map[string]bool{}}
		explicit := map[string]bool{}
		for _, dim := range knowledgeFacetDims(e.Knowledge.Facets) {
			values := e.Knowledge.Facets[dim]
			best, bestValue := 0.0, ""
			for _, v := range values {
				for _, t := range task {
					if t.dim != dim {
						continue
					}
					m := finding.FacetMatch(v, t.value)
					if m < 0.75 && dim != "channel" {
						m = 0
					}
					if m > best {
						best, bestValue = m, v
					}
					if m > 0 && t.explicit {
						explicit[dim] = true
					}
				}
			}
			if best > 0 {
				s.hit.Parts.Facet += finite(cat.Weight(dim)) * rarity(dim, bestValue) * best
				s.dims[dim] = true
				if dim == "area" && e.Knowledge.Kind != finding.KindMethod {
					for _, v := range knowledgeFurtherAreas(task, values, bestValue) {
						s.hit.Parts.Facet += finite(cat.Weight(dim)) * rarity(dim, v)
					}
				}
			}
		}
		word, sharesWord := words[e.ID]
		s.hit.Parts.Word = word.score
		s.hit.Parts.Meaning = meaning[e.ID]
		tagged := false
		for dim := range s.dims {
			if dim != "product" && (dim != "pipeline" || explicit[dim]) {
				tagged = true
			}
		}
		product := s.dims["product"]
		s.hit.areaTag = s.dims["area"]
		operator := finding.IsOperatorKind(e.Knowledge)
		openCommitment := e.Knowledge.Kind == finding.KindCommitment && e.Open
		meaningPass := meaningZ[e.ID] >= briefKnowledgeMeaningGate
		s.byTag = tagged || (operator && product) || (openCommitment && product)
		productPass := !s.byTag && product && sharesWord && meaningPass
		corroboration := ""
		if !s.byTag && !productPass && word.ranked && meaningPass {
			if len(namedProducts) > 0 && !product && len(e.Knowledge.Facets["product"]) > 0 && len(signals.files) == 0 {
				corroboration = signals.crossProductPhrase(e.Body, namedProducts)
			} else {
				corroboration = signals.corroboration(e)
			}
		}
		if !s.byTag && !productPass && corroboration == "" && word.ranked && len(signals.files) == 0 && (product || len(e.Knowledge.Facets["product"]) == 0) {
			if _, indexed := meaningZ[e.ID]; !indexed && exactKnowledgeTopic(q.Task, e.Topic, queryWords) {
				corroboration = "exact topic"
			}
		}
		s.admitted = s.byTag || productPass || corroboration != ""
		s.hit.Why = sortedDims(s.dims)
		if word.ranked || productPass {
			s.hit.Why = append(s.hit.Why, knowledgeWhyWords)
		}
		if corroboration != "" {
			s.hit.Why = append(s.hit.Why, corroboration)
		}
		if meaningPass {
			s.hit.Why = append(s.hit.Why, knowledgeWhyMeaning)
		}
		finish(&s)
		all = append(all, s)
	}
	if q.stopped() {
		return out
	}
	if !q.NoHop {
		direct := make([]KnowledgeHit, 0, knowledgeHopSeeds+1)
		for _, s := range all {
			if q.stopped() {
				return out
			}
			if !s.byTag {
				continue
			}
			at := sort.Search(len(direct), func(i int) bool { return knowledgeLess(s.hit, direct[i]) })
			if at < knowledgeHopSeeds {
				direct = append(direct, KnowledgeHit{})
				copy(direct[at+1:], direct[at:])
				direct[at] = s.hit
				direct = direct[:min(len(direct), knowledgeHopSeeds)]
			}
		}
		var seeds []knowledgeFacet
		for _, hit := range direct {
			for dim, values := range hit.Entry.Knowledge.Facets {
				if dim == "product" {
					continue
				}
				for _, v := range values {
					seeds = append(seeds, knowledgeFacet{dim: dim, value: v})
				}
			}
		}
		if !sortBriefWithinDeadline(seeds, knowledgeFacetLess, q.stopped) {
			return out
		}
		for i := range all {
			if q.stopped() {
				return out
			}
			if all[i].admitted {
				continue
			}
			best, via := 0.0, knowledgeFacet{}
			for _, seed := range seeds {
				if q.stopped() {
					return out
				}
				for _, v := range all[i].hit.Entry.Knowledge.Facets[seed.dim] {
					if v != seed.value {
						continue
					}
					if score := knowledgeHopShare * finite(cat.Weight(seed.dim)) * rarity(seed.dim, v); score > best {
						best, via = score, seed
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
		if q.stopped() {
			return out
		}
		if s.admitted {
			ranked = append(ranked, s.hit)
		}
	}
	if !sortBriefWithinDeadline(ranked, knowledgeLess, q.stopped) ||
		!orderCommitments(ranked, states, q.stopped) {
		return out
	}
	limit := q.Limit
	if limit <= 0 {
		limit = orientBriefKnowledgeLimit
	}
	for _, h := range selectKnowledge(ranked, q, limit) {
		if q.stopped() {
			return out
		}
		h.Why = boundStrings(h.Why, knowledgeMaxWhy, knowledgeWhyMax)
		h.Line = knowledgeLine(h)
		out.Hits = append(out.Hits, h)
	}
	return out
}

func orderCommitments(ranked []KnowledgeHit, states map[string]finding.KnowledgeState, stopped func() bool) bool {
	var at []int
	var list []KnowledgeHit
	for i, h := range ranked {
		if stopped() {
			return false
		}
		if h.group == knowledgeGroupCommitment {
			at = append(at, i)
			list = append(list, h)
		}
	}
	less := func(a, b KnowledgeHit) bool {
		oi, oj := states[a.ID].OverdueSince != "", states[b.ID].OverdueSince != ""
		if oi != oj {
			return oi
		}
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		di, dj := a.Entry.Due, b.Entry.Due
		if (di == "") != (dj == "") {
			return di != ""
		}
		return di < dj
	}
	if !sortBriefWithinDeadline(list, less, stopped) {
		return false
	}
	for k, i := range at {
		if stopped() {
			return false
		}
		ranked[i] = list[k]
	}
	return true
}

func selectKnowledge(ranked []KnowledgeHit, q KnowledgeQuery, limit int) []KnowledgeHit {
	picked, floor := map[int]bool{}, map[int]bool{}
	count := map[string]int{}
	capped := func(h KnowledgeHit) bool {
		if !q.Mix {
			return false
		}
		switch h.group {
		case knowledgeGroupOperator:
			return count[h.group] >= knowledgeOperatorShare
		case knowledgeGroupCommitment:
			return count[h.group] >= knowledgeCommitmentShare
		case knowledgeGroupMethod:
			return count[h.group] >= knowledgeMethodShare
		}
		return false
	}
	take := func(i int, isFloor bool) {
		if picked[i] {
			return
		}
		picked[i], floor[i] = true, isFloor
		count[ranked[i].group]++
	}
	if q.Floors && limit > 0 && len(ranked) > 0 {
		take(0, true)
		for i, h := range ranked {
			if len(picked) < limit && h.group == knowledgeGroupMethod && h.areaTag {
				take(i, true)
				break
			}
		}
		for i, h := range ranked {
			if len(picked) < limit && h.group == knowledgeGroupCommitment {
				take(i, true)
				break
			}
		}
		for i, h := range ranked {
			if len(picked) < limit && !picked[i] && h.Entry.Knowledge.Kind == finding.KindResult && h.Entry.Knowledge.Outcome == finding.OutcomeFailed {
				take(i, true)
				break
			}
		}
		for i, h := range ranked {
			if len(picked) >= limit || count[knowledgeGroupEvidence] >= knowledgeEvidenceFloor {
				break
			}
			if !picked[i] && h.group == knowledgeGroupEvidence {
				take(i, true)
			}
		}
	}
	for i, h := range ranked {
		if len(picked) >= limit {
			break
		}
		if picked[i] || capped(h) {
			continue
		}
		take(i, false)
	}
	var out []KnowledgeHit
	for i, h := range ranked {
		if picked[i] {
			h.floor = floor[i]
			out = append(out, h)
		}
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
	case e.Knowledge.Kind == finding.KindMethod:
		return knowledgeGroupMethod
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

func boundStrings(list []string, n, max int) []string {
	if len(list) > n {
		list = list[:n]
	}
	out := make([]string, 0, len(list))
	for _, s := range list {
		out = append(out, clipBytes(finding.DisplayText(s), max))
	}
	return out
}

func knowledgeFacetDims(facets map[string][]string) []string {
	dims := make([]string, 0, len(facets))
	for dim := range facets {
		dims = append(dims, dim)
	}
	sort.Strings(dims)
	return dims
}

func knowledgeFurtherAreas(task []knowledgeFacet, values []string, counted string) []string {
	seen := map[string]bool{counted: true}
	var out []string
	for _, v := range values {
		if !seen[v] && taskHasScope(task, "area", v) {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

func taskHasScope(task []knowledgeFacet, dim, value string) bool {
	for _, t := range task {
		if t.dim == dim && t.value == value {
			return true
		}
	}
	return false
}

func knowledgeFreshness(e finding.KnowledgeEntry, now time.Time) float64 {
	if finding.IsOperatorKind(e.Knowledge) || e.Knowledge.Outcome == finding.OutcomeFailed || e.Knowledge.Kind == finding.KindMethod {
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

func knowledgeTestsFactor(held, missed int32) float64 {
	return math.Max(knowledgeTestsMin, math.Min(knowledgeTestsMax, 1+knowledgeTestsStep*float64(held-missed)))
}

func idList(ids []string, more int32) string {
	text := strings.Join(ids, ", ")
	if more > 0 {
		text += fmt.Sprintf(" (+%d more)", more)
	}
	return text
}

func knowledgeFlags(e finding.KnowledgeEntry, st finding.KnowledgeState, taskProducts []string) []string {
	var flags []string
	if st.OverdueSince != "" {
		flags = append(flags, "overdue since "+st.OverdueSince)
	}
	if st.ReviewDue != "" {
		flags = append(flags, "may be out of date (review was due "+st.ReviewDue+")")
	}
	if len(st.DisputedBy) > 0 {
		flags = append(flags, "disputed by "+idList(st.DisputedBy, st.DisputedMore))
	}
	if len(st.ConflictsWith) > 0 {
		flags = append(flags, "conflicts with "+idList(st.ConflictsWith, st.ConflictsMore))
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
			shown, more := products, 0
			if len(shown) > finding.MaxFlagIDs {
				shown, more = products[:finding.MaxFlagIDs], len(products)-finding.MaxFlagIDs
			}
			flags = append(flags, "from another product ("+idList(shown, int32(more))+")")
		}
	}
	if n := st.Held + st.Missed; n > 0 {
		flags = append(flags, fmt.Sprintf("held in %d of %d own tests", st.Held, n))
	}
	if len(flags) > knowledgeMaxFlags {
		flags = flags[:knowledgeMaxFlags]
	}
	return flags
}

func knowledgeTaskFacets(entries []finding.KnowledgeEntry, cat finding.FacetCatalog, q KnowledgeQuery) ([]knowledgeFacet, []string) {
	var out []knowledgeFacet
	var problems []string
	seen := map[string]bool{}
	add := func(dim, value string, explicit bool) {
		if key := dim + "=" + value; !seen[key] {
			seen[key] = true
			out = append(out, knowledgeFacet{dim: dim, value: value, explicit: explicit})
		}
	}
	for _, raw := range q.Facets {
		if q.stopped() {
			return nil, problems
		}
		dim, value, err := finding.ParseFacet(raw)
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		add(dim, value, true)
	}
	taskWords := knowledgeWords(q.Task)
	words := map[string]bool{}
	for _, w := range taskWords {
		words[w] = true
	}
	cwdWords := knowledgeWords(filepath.Base(filepath.Clean(strings.TrimSpace(q.Cwd))))
	for _, w := range cwdWords {
		words[w] = true
	}
	if len(words) == 0 {
		return out, problems
	}
	known := map[knowledgeFacet]bool{}
	for _, e := range entries {
		if q.stopped() {
			return nil, problems
		}
		if e.Edge {
			continue
		}
		for dim, values := range e.Knowledge.Facets {
			for _, v := range values {
				known[knowledgeFacet{dim: dim, value: v}] = true
			}
		}
	}
	keys := make([]knowledgeFacet, 0, len(known))
	for f := range known {
		keys = append(keys, f)
	}
	if !sortBriefWithinDeadline(keys, knowledgeFacetLess, q.stopped) {
		return nil, problems
	}
	text := " " + strings.Join(taskWords, " ") + " "
	uncovered := []byte(text)
	for _, alias := range cat.Aliases() {
		if q.stopped() {
			return nil, problems
		}
		parts := knowledgeWords(alias.Phrase)
		phrase := " " + strings.Join(parts, " ") + " "
		at := strings.Index(text, phrase)
		if len(parts) == 0 || at < 0 {
			continue
		}
		add(alias.Dim, alias.Value, false)
		if alias.Dim == "area" && len(parts) > 1 {
			for {
				clear(uncovered[at+1 : at+len(phrase)-1])
				next := strings.Index(text[at+1:], phrase)
				if next < 0 {
					break
				}
				at += next + 1
			}
		}
	}
	areaText := string(uncovered)
	cwdText := " " + strings.Join(cwdWords, " ") + " "
	for _, f := range keys {
		if q.stopped() {
			return nil, problems
		}
		if f.dim == "campaign" || f.dim == "experiment" {
			if knowledgeTaskNames(q.Task, f.value) {
				add(f.dim, f.value, false)
			}
			continue
		}
		last := f.value
		if i := strings.LastIndex(last, ":"); i >= 0 {
			last = last[i+1:]
		}
		need, from := knowledgeWords(last), words
		if len(need) == 0 {
			continue
		}
		if f.dim == "area" {
			if len(need) == 1 && cat.Listed(f.dim, f.value) {
				continue
			}
			phrase := " " + strings.Join(need, " ") + " "
			if strings.Contains(areaText, phrase) || strings.Contains(cwdText, phrase) {
				add(f.dim, f.value, false)
			}
			continue
		}
		all := true
		for _, w := range need {
			if !from[w] {
				all = false
				break
			}
		}
		if all {
			add(f.dim, f.value, false)
		}
	}
	return out, problems
}

func knowledgeTaskNames(task, value string) bool {
	text := strings.ToLower(task)
	isWord := func(i int) bool {
		return i >= 0 && i < len(text) && ((text[i] >= 'a' && text[i] <= 'z') || (text[i] >= '0' && text[i] <= '9'))
	}
	for from := 0; from < len(text); {
		at := strings.Index(text[from:], value)
		if at < 0 {
			break
		}
		start := from + at
		if !isWord(start-1) && !isWord(start+len(value)) {
			return true
		}
		from = start + 1
	}
	need, words := knowledgeWords(value), knowledgeWords(task)
	if len(need) == 0 {
		return false
	}
	for i := 0; i+len(need) <= len(words); i++ {
		match := true
		for j, w := range need {
			if words[i+j] != w {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func exactKnowledgeTopic(task, topic string, query map[string]bool) bool {
	words := briefTokens(topic)
	if len(words) < 3 {
		return false
	}
	for w := range words {
		if !query[w] {
			return false
		}
	}
	return knowledgeTaskNames(task, strings.ToLower(topic))
}

func knowledgeWords(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'))
	})
}

var knowledgeDottedValue = regexp.MustCompile(`^[vV]?[0-9]+(\.[0-9]+)+(-[[:alnum:]-]+(\.[[:alnum:]-]+)*)?(\+[[:alnum:]-]+(\.[[:alnum:]-]+)*)?$`)
var knowledgeRevision = regexp.MustCompile(`^[[:alnum:]][[:alnum:]_./-]*([~^][0-9]*)*$`)
var knowledgeRevisionAnchor = regexp.MustCompile(`^(HEAD|main|master|[[:xdigit:]]{4,64}|(refs|origin)/[[:alnum:]_./-]+)([~^][0-9]*)*$`)

func knowledgeRevisionRange(token string) bool {
	left, right, ok := strings.Cut(token, "..")
	if !ok {
		return false
	}
	right = strings.TrimPrefix(right, ".")
	return knowledgeRevision.MatchString(left) && knowledgeRevision.MatchString(right) &&
		(knowledgeRevisionAnchor.MatchString(left) || knowledgeRevisionAnchor.MatchString(right))
}

func knowledgeTaskFiles(task string) map[string]bool {
	files := map[string]bool{}
	for _, token := range strings.FieldsFunc(task, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("._-/+~^", r)
	}) {
		token = strings.TrimRight(token, ".")
		if knowledgeDottedValue.MatchString(token) || knowledgeRevisionRange(token) {
			continue
		}
		for _, part := range strings.FieldsFunc(token, func(r rune) bool { return strings.ContainsRune("+~^", r) }) {
			name := filepath.Clean(part)
			if filepath.Ext(name) != "" && !knowledgeDottedValue.MatchString(name) {
				files[name] = true
			}
		}
	}
	return files
}

func knowledgeSourceFileMatches(source string, files map[string]bool) bool {
	if len(files) == 0 {
		return false
	}
	fields := strings.Fields(source)
	if len(fields) == 0 {
		return false
	}
	path, _, _ := strings.Cut(fields[0], ":")
	path = filepath.Clean(path)
	if files[path] || files[filepath.Base(path)] {
		return true
	}
	for name := range files {
		if !filepath.IsAbs(name) && strings.HasSuffix(path, "/"+name) ||
			!filepath.IsAbs(path) && filepath.Dir(path) != "." && strings.HasSuffix(name, "/"+path) {
			return true
		}
	}
	return false
}

type knowledgeTextSignals struct {
	files   map[string]bool
	words   map[string]bool
	first   string
	pairs   map[[2]string]bool
	phrases map[[4]string]bool
}

func knowledgeTaskSignals(task string, words map[string]bool) knowledgeTextSignals {
	s := knowledgeTextSignals{files: knowledgeTaskFiles(task), words: words, pairs: map[[2]string]bool{}, phrases: map[[4]string]bool{}}
	tokens := knowledgeWords(task)
	if len(tokens) > 0 && words[briefStem(tokens[0])] {
		s.first = tokens[0]
	}
	for i := 1; i < len(tokens); i++ {
		if words[briefStem(tokens[i-1])] && words[briefStem(tokens[i])] {
			s.pairs[[2]string{tokens[i-1], tokens[i]}] = true
		}
	}
	for i := 0; i+4 <= len(tokens); i++ {
		phrase := [4]string(tokens[i : i+4])
		if phrase[0] != phrase[3] && words[briefStem(phrase[0])] && words[briefStem(phrase[3])] {
			s.phrases[phrase] = true
		}
	}
	return s
}

func (s knowledgeTextSignals) crossProductPhrase(body string, namedProducts []string) string {
	tokens := knowledgeWords(body)
	for i := 0; i+4 <= len(tokens); i++ {
		if s.phrases[[4]string(tokens[i:i+4])] {
			for _, product := range namedProducts {
				if knowledgeTaskNames(body, product) {
					return "phrase"
				}
			}
			break
		}
	}
	return ""
}

func (s knowledgeTextSignals) corroboration(e finding.KnowledgeEntry) string {
	if len(s.files) > 0 {
		if knowledgeSourceFileMatches(e.Knowledge.Source, s.files) {
			return knowledgeWhySource
		}
		return ""
	}
	shared := func(text string) int {
		count := 0
		for token := range briefTokens(text) {
			if s.words[token] {
				count++
			}
		}
		return count
	}
	for _, token := range strings.Fields(e.Body) {
		if strings.Contains(token, "/") && shared(token) >= 2 {
			return knowledgeWhySource
		}
	}
	title := shared(e.Topic)
	if title >= 2 {
		return "topic"
	}
	if title > 0 && shared(e.Knowledge.Source) >= 2 {
		return knowledgeWhySource
	}
	body := knowledgeWords(e.Body)
	if len(body) > 0 && body[0] == s.first {
		lead := e.Body
		if end := strings.IndexAny(lead, ":.!?"); end >= 0 {
			lead = lead[:end]
		}
		if shared(lead) >= 2 {
			return "opening words"
		}
	}
	for i := 1; i < len(body); i++ {
		if s.pairs[[2]string{body[i-1], body[i]}] {
			return "phrase"
		}
	}
	return ""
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

func knowledgeWordQuery(entries []finding.KnowledgeEntry, cat finding.FacetCatalog, q KnowledgeQuery) map[string]bool {
	query := briefTokens(q.Task)
	if len(query) == 0 {
		return query
	}
	names := map[string]bool{filepath.Base(filepath.Clean(strings.TrimSpace(q.Cwd))): true}
	for _, e := range entries {
		if q.stopped() {
			return nil
		}
		for _, v := range e.Knowledge.Facets["product"] {
			names[v] = true
		}
	}
	for _, raw := range q.Facets {
		if dim, value, err := finding.ParseFacet(raw); err == nil && dim == "product" {
			names[value] = true
		}
	}
	for _, alias := range cat.Aliases() {
		if alias.Dim == "product" {
			names[alias.Phrase] = true
			names[alias.Value] = true
		}
	}
	for name := range names {
		if q.stopped() {
			return nil
		}
		for token := range briefTokens(name) {
			delete(query, token)
		}
	}
	return query
}

type knowledgeWordMatch struct {
	score  float64
	ranked bool
}

func knowledgeWordScores(ctx context.Context, entries []finding.KnowledgeEntry, query map[string]bool) map[string]knowledgeWordMatch {
	if len(query) == 0 {
		return nil
	}
	var candidates []briefDoc
	out := map[string]knowledgeWordMatch{}
	for _, e := range entries {
		if ctx.Err() != nil {
			return nil
		}
		d := knowledgeDoc(e)
		for token := range briefTokens(d.title + " " + d.text) {
			if query[token] {
				candidates = append(candidates, d)
				out[d.key] = knowledgeWordMatch{}
				break
			}
		}
	}
	ranked := rankBriefDocs(candidates, query, briefRank{minShared: 2, normalize: true, corpusN: len(entries), ctx: ctx})
	if len(ranked) == 0 {
		return out
	}
	best := ranked[0].score
	for _, d := range ranked {
		if ctx.Err() != nil {
			return nil
		}
		if best > 0 {
			out[d.key] = knowledgeWordMatch{score: finite(math.Round(knowledgeWordWeight*d.score/best*1000) / 1000), ranked: true}
		}
	}
	return out
}

func knowledgeMeaningScores(ctx context.Context, entries []finding.KnowledgeEntry, sem briefSemantic) (map[string]float64, map[string]float64) {
	if !sem.on() {
		return nil, nil
	}
	sims := make(map[string]float64, len(entries))
	for _, e := range entries {
		if ctx.Err() != nil {
			return nil, nil
		}
		if sim, ok := sem.index.Similarity(meaningKeyKnowledge+e.ID, sem.query); ok {
			sims[e.ID] = sim
		}
	}
	values := make([]float64, 0, len(sims))
	for _, v := range sims {
		if ctx.Err() != nil {
			return nil, nil
		}
		values = append(values, v)
	}
	mean, sd := meaningStats(values)
	if sd <= 0 || math.IsNaN(sd) {
		return nil, nil
	}
	scores, zs := map[string]float64{}, map[string]float64{}
	for id, v := range sims {
		if ctx.Err() != nil {
			return nil, nil
		}
		z := finite((v - mean) / sd)
		zs[id] = z
		if z > briefMeaningBase {
			part := (z - briefMeaningBase) / (briefMeaningFull - briefMeaningBase)
			if part > 1 {
				part = 1
			}
			scores[id] = finite(math.Round(briefMeaningWeight*part*1000) / 1000)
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

func knowledgeLabel(e finding.KnowledgeEntry) (string, string, bool) {
	k := e.Knowledge
	date := knowledgeDate(e)
	text := finding.DisplayText(e.Body)
	switch {
	case finding.IsOperatorKind(k):
		if quote := finding.DisplayText(k.Quote); finding.Visible(quote) {
			return "The user's words, " + date + ", " + operatorLabel(k) + ": ", quote, true
		}
		return "Recorded as the user's " + operatorLabel(k) + " without their words, " + date + ": ", text, false
	case k.Kind == finding.KindResult && k.Outcome == finding.OutcomeFailed:
		return "Tried and failed, " + date + ": ", text, false
	case k.Kind == finding.KindResult:
		return "Result, " + knowledgeCertaintyWords(k.Certainty) + ", " + date + ", " + k.Outcome + ": ", text, false
	case k.Kind == finding.KindObservation:
		return "Observation, " + knowledgeCertaintyWords(k.Certainty) + ", " + date + ": ", text, false
	case k.Kind == finding.KindSuggestion:
		return "Agent suggestion, " + knowledgeCertaintyWords(k.Certainty) + ", " + date + ": ", text, false
	case k.Kind == finding.KindAssumption:
		return "Assumption, not checked, " + date + ": ", text, false
	case k.Kind == finding.KindMethod:
		return "Method, " + knowledgeCertaintyWords(k.Certainty) + ": ", text, false
	case k.Kind == finding.KindDecision:
		return "Agent decision for " + k.Scope + ", " + date + ": ", text, false
	case k.Kind == finding.KindCommitment:
		if e.Due != "" {
			return "Open, due " + e.Due + ": ", text, false
		}
		return "Open, no due date: ", text, false
	}
	return "Note, " + date + ": ", text, false
}

func operatorLabel(k finding.Knowledge) string {
	return map[string]string{finding.KindObjective: "goal", finding.KindInstruction: "instruction", finding.KindIdea: "idea", finding.KindDecision: "decision"}[k.Kind]
}

func knowledgeSource(e finding.KnowledgeEntry) string {
	src := finding.DisplayText(e.Knowledge.Source)
	if src == "" {
		for _, ref := range e.EvidenceRefs {
			if src = finding.DisplayText(ref); src != "" {
				break
			}
		}
	}
	return displaySource(src)
}

func methodSource(e finding.KnowledgeEntry) (citation, grade string) {
	source := finding.DisplayText(e.Knowledge.Source)
	if prefix, _, ok := strings.Cut(source, ": "); ok {
		switch prefix {
		case "law", "experiment", "benchmark", "own tests", "own-tests":
			grade = prefix
		}
	}
	for _, token := range strings.Fields(source) {
		if strings.HasPrefix(token, "https://") || strings.HasPrefix(token, "http://") {
			citation = displaySource(token)
			if grade != "" {
				citation = grade + ": " + citation
			}
			return citation, grade
		}
	}
	return knowledgeSource(e), grade
}

func displaySource(s string) string {
	if s == "" {
		return ""
	}
	if scheme, rest, ok := strings.Cut(s, "://"); ok && scheme != "" && !strings.ContainsAny(scheme, " /") {
		return clipBytes(rest, knowledgeSourceMax)
	}
	if strings.Contains(s, "/") && !strings.Contains(s, " ") {
		parts := strings.Split(strings.TrimRight(s, "/"), "/")
		if len(parts) > 2 {
			s = ".../" + strings.Join(parts[len(parts)-2:], "/")
		}
		if len(s) > knowledgeSourceMax {
			cut := len(s) - (knowledgeSourceMax - 3)
			for cut < len(s) && s[cut]&0xC0 == 0x80 {
				cut++
			}
			s = "..." + s[cut:]
		}
		return s
	}
	return clipBytes(s, knowledgeSourceMax)
}

func knowledgeTail(id string, why, flags []string) string {
	tail := "[" + id + "]"
	if len(why) > 0 {
		tail += " why: " + strings.Join(why, ", ")
	}
	for _, flag := range flags {
		tail += "; " + flag
	}
	return finding.DisplayText(tail)
}

func knowledgeMethodLine(h KnowledgeHit, prefix, text string, budget int) string {
	rule, _, _ := strings.Cut(text, " Evidence:")
	need := min(len(rule), knowledgeMethodRuleRoom)
	why := h.Why
	flags := h.Flags
	tail := knowledgeTail(h.ID, why, flags)
	room := func(tail, source string) int {
		return budget - len(prefix) - len(tail) - len(source) - 1
	}
	for len(why) > 0 && room(tail, "") < need {
		why = why[:len(why)-1]
		tail = knowledgeTail(h.ID, why, h.Flags)
	}
	for _, limit := range []int{48, 32} {
		if room(tail, "") >= need {
			break
		}
		flags = make([]string, 0, len(h.Flags))
		for _, flag := range h.Flags {
			if day, ok := strings.CutPrefix(flag, "may be out of date (review was due "); ok {
				flag = "review due " + strings.TrimSuffix(day, ")")
			}
			if !strings.HasPrefix(flag, "disputed by ") {
				flag = clipBytes(flag, limit)
			}
			flags = append(flags, flag)
		}
		tail = knowledgeTail(h.ID, why, flags)
	}
	if room(tail, "") < need {
		for i, flag := range flags {
			if strings.HasPrefix(flag, "disputed by ") {
				flags[i] = "disputed"
			}
		}
		tail = knowledgeTail(h.ID, why, flags)
	}
	citation, grade := methodSource(h.Entry)
	source := ""
	if citation != "" {
		part := " (" + citation + ")"
		shorter, candidateTail := why, tail
		for {
			if room(candidateTail, part) >= need {
				source, tail = part, candidateTail
				break
			}
			if len(shorter) <= 1 {
				break
			}
			shorter = shorter[:len(shorter)-1]
			candidateTail = knowledgeTail(h.ID, shorter, flags)
		}
	}
	if source == "" && grade != "" {
		part := " (" + grade + ")"
		if room(tail, part) >= need {
			source = part
		}
	}
	available := room(tail, source)
	if len(text) > available {
		text = rule
	}
	body := ""
	if available >= 8 {
		body = clipBytes(text, available)
	}
	line := strings.TrimRight(prefix+body+source, " ") + " " + tail
	return clipBytes(finding.DisplayText(line), budget)
}

func knowledgeLine(h KnowledgeHit) string {
	prefix, text, quoted := knowledgeLabel(h.Entry)
	budget := knowledgeLineMax - len("- ")
	if h.Kind == finding.KindMethod {
		return knowledgeMethodLine(h, prefix, text, budget)
	}
	why := h.Why
	tail := knowledgeTail(h.ID, why, h.Flags)
	srcPart := ""
	if src := knowledgeSource(h.Entry); src != "" {
		srcPart = " (" + src + ")"
	}
	need := 8
	switch {
	case quoted && len(text) <= knowledgeQuoteMin:
		need = len(text) + 2
	case quoted:
		need = knowledgeQuoteMin + len("...") + 2
	}
	room := func() int { return budget - len(prefix) - len(srcPart) - len(tail) - 1 }
	if srcPart != "" && room() < max(16, need) {
		srcPart = ""
	}
	for _, level := range []struct{ why, flag int }{{2, 48}, {1, 32}} {
		if room() >= need {
			break
		}
		var compact []string
		for _, f := range h.Flags {
			compact = append(compact, clipBytes(f, level.flag))
		}
		why = why[:min(len(why), level.why)]
		tail = knowledgeTail(clipBytes(h.ID, 40), why, compact)
	}
	if quoted && room() < need {
		prefix = "Recorded as the user's " + operatorLabel(h.Entry.Knowledge) + ", quote too long for this line, " + knowledgeDate(h.Entry) + ": "
		text, quoted, need = "", false, 0
	}
	body := ""
	switch {
	case room() >= need && quoted:
		body = `"` + clipBytes(text, room()-2) + `"`
	case room() >= 8:
		body = clipBytes(text, room())
	}
	line := strings.TrimRight(prefix+body+srcPart, " ") + " " + tail
	return clipBytes(finding.DisplayText(line), budget)
}

func orientBriefKnowledge(hits []KnowledgeHit) []string {
	if len(hits) == 0 {
		return nil
	}
	kept := append([]KnowledgeHit(nil), hits...)
	size := func() int {
		n := 1 + len(orientBriefKnowledgeHeader) + 1
		for _, h := range kept {
			n += len("- "+h.Line) + 1
		}
		return n
	}
	for len(kept) > 0 && size() > orientBriefKnowledgeMaxBytes {
		drop := len(kept) - 1
		for i := len(kept) - 1; i >= 0; i-- {
			if !kept[i].floor {
				drop = i
				break
			}
		}
		kept = append(kept[:drop], kept[drop+1:]...)
	}
	if len(kept) == 0 {
		return nil
	}
	lines := []string{orientBriefKnowledgeHeader}
	for _, h := range kept {
		lines = append(lines, "- "+h.Line)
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
	recall := RecallKnowledge(homePath, KnowledgeQuery{Facets: facets, Now: now, Limit: knowledgeRelatedLimit, NoHop: true, Exclude: map[string]bool{f.ID: true}, Deadline: orientBriefKnowledgeDeadline})
	for _, h := range recall.Hits {
		text := finding.DisplayText(h.Entry.Body)
		if q := finding.DisplayText(h.Entry.Knowledge.Quote); q != "" && finding.IsOperatorKind(h.Entry.Knowledge) {
			text = q
		}
		out = append(out, KnowledgeRelated{ID: h.ID, Kind: h.Kind, Text: clipBytes(text, knowledgeRelatedTextMax)})
	}
	return out
}

func KnowledgeBriefLines(homePath string, in Input, facets []string, now time.Time) []string {
	recall := RecallKnowledge(homePath, KnowledgeQuery{Task: in.Task, Cwd: in.Cwd, Facets: facets, Now: now, Limit: orientBriefKnowledgeLimit, Mix: true, Floors: true, Deadline: orientBriefKnowledgeDeadline})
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
			out = append(out, BriefServedKnowledge{ID: h.ID, Score: h.Score, Why: boundStrings(h.Why, knowledgeMaxWhy, knowledgeWhyMax), Flags: boundStrings(h.Flags, knowledgeMaxFlags, 512)})
			bytes += len("- "+h.Line) + 1
		}
	}
	if len(out) > 0 {
		bytes += len(orientBriefKnowledgeHeader) + 2
	}
	return boundServedKnowledge(out), bytes
}

func boundServedKnowledge(list []BriefServedKnowledge) []BriefServedKnowledge {
	size := func() int {
		data, _ := json.Marshal(list)
		return len(data)
	}
	for i := len(list) - 1; i >= 0 && size() > knowledgeServedMaxBytes; i-- {
		list[i].Why, list[i].Flags = []string{}, nil
	}
	for size() > knowledgeServedMaxBytes && len(list) > 0 {
		list = list[:len(list)-1]
	}
	return list
}

func servedTaskFacets(facets []string) []string {
	ordered := make([]string, 0, len(facets))
	for _, area := range []bool{true, false} {
		for _, f := range facets {
			if strings.HasPrefix(f, "area=") == area {
				ordered = append(ordered, f)
			}
		}
	}
	return boundStrings(ordered, knowledgeServedFacetsMax, knowledgeWhyMax)
}

func boundProblems(problems []string) []string {
	return boundStrings(problems, knowledgeProblemsMax, knowledgeProblemMaxBytes)
}

func knowledgeHitsText(hits []KnowledgeHit, parts bool) string {
	var b strings.Builder
	for _, h := range hits {
		fmt.Fprintf(&b, "- %s\n", h.Line)
		if parts {
			p := h.Parts
			fmt.Fprintf(&b, "  score %.3f = (facet %.3f + word %.3f + meaning %.3f + hop %.3f) x time %.3f x kind %.2f x stale %.2f x tests %.2f\n", h.Score, p.Facet, p.Word, p.Meaning, p.Hop, p.Time, p.Kind, p.Stale, p.Tests)
		}
	}
	return b.String()
}
