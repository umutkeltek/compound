package finding

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

const (
	StatusCurrent    = "current"
	StatusSuperseded = "superseded"
	StatusDisputed   = "disputed"
	StatusStale      = "stale"
	StatusClosed     = "closed"
)

type KnowledgeState struct {
	Status        string   `json:"status"`
	SupersededBy  string   `json:"superseded_by,omitempty"`
	DisputedBy    []string `json:"disputed_by,omitempty"`
	ConflictsWith []string `json:"conflicts_with,omitempty"`
	ReviewDue     string   `json:"review_due,omitempty"`
}

func (s KnowledgeState) Current() bool {
	return s.Status != StatusSuperseded && s.Status != StatusClosed
}

func EventDay(e KnowledgeEntry) string {
	if e.Knowledge.OccurredUntil != "" {
		return e.Knowledge.OccurredUntil
	}
	return e.Knowledge.OccurredFrom
}

func reviewDue(e KnowledgeEntry, cat FacetCatalog) string {
	if e.Knowledge.ReviewBy != "" {
		return e.Knowledge.ReviewBy
	}
	days := cat.StaleAfterDays(e.Knowledge.Kind)
	if days <= 0 {
		return ""
	}
	base := EventDay(e)
	if base == "" && len(e.CreatedAt) >= 10 {
		base = e.CreatedAt[:10]
	}
	at, err := time.Parse(knowledgeDayLayout, base)
	if err != nil {
		return ""
	}
	return at.AddDate(0, 0, days).Format(knowledgeDayLayout)
}

func KnowledgeStates(entries []KnowledgeEntry, cat FacetCatalog, now time.Time) map[string]KnowledgeState {
	states := make(map[string]KnowledgeState, len(entries))
	supersededBy := map[string]string{}
	for _, e := range entries {
		if s := strings.TrimSpace(e.Supersedes); s != "" {
			if prior, ok := supersededBy[s]; !ok || prior < e.ID {
				supersededBy[s] = e.ID
			}
		}
	}
	today := now.UTC().Format(knowledgeDayLayout)
	for _, e := range entries {
		st := KnowledgeState{Status: StatusCurrent}
		switch {
		case supersededBy[e.ID] != "":
			st.Status, st.SupersededBy = StatusSuperseded, supersededBy[e.ID]
		case e.Knowledge.Kind == KindCommitment && !e.Open:
			st.Status = StatusClosed
		}
		if due := reviewDue(e, cat); due != "" && due < today && st.Current() {
			st.ReviewDue = due
		}
		states[e.ID] = st
	}
	for _, e := range entries {
		if !states[e.ID].Current() {
			continue
		}
		for _, other := range e.Knowledge.Contradicts {
			if o, ok := states[other]; ok && o.Current() {
				o.DisputedBy = appendUnique(o.DisputedBy, e.ID)
				states[other] = o
				self := states[e.ID]
				self.DisputedBy = appendUnique(self.DisputedBy, other)
				states[e.ID] = self
			}
		}
	}
	groups := map[string][]KnowledgeEntry{}
	for _, e := range entries {
		if e.Knowledge.Kind != KindResult || !states[e.ID].Current() || e.Knowledge.Outcome == "" {
			continue
		}
		f := e.Knowledge.Facets
		if len(f["product"])+len(f["channel"])+len(f["audience"]) == 0 {
			continue
		}
		key := strings.Join(f["product"], ",") + "|" + strings.Join(f["channel"], ",") + "|" + strings.Join(f["audience"], ",")
		groups[key] = append(groups[key], e)
	}
	for _, group := range groups {
		for _, a := range group {
			for _, b := range group {
				if a.ID != b.ID && a.Knowledge.Outcome != b.Knowledge.Outcome {
					st := states[a.ID]
					st.ConflictsWith = appendUnique(st.ConflictsWith, b.ID)
					states[a.ID] = st
				}
			}
		}
	}
	for id, st := range states {
		sort.Strings(st.DisputedBy)
		sort.Strings(st.ConflictsWith)
		if st.Current() {
			switch {
			case len(st.DisputedBy) > 0 || len(st.ConflictsWith) > 0:
				st.Status = StatusDisputed
			case st.ReviewDue != "":
				st.Status = StatusStale
			}
		}
		states[id] = st
	}
	return states
}

func KnowledgeHistory(entries []KnowledgeEntry, id string) ([]KnowledgeEntry, error) {
	byID := map[string]KnowledgeEntry{}
	next := map[string]string{}
	for _, e := range entries {
		byID[e.ID] = e
		if s := strings.TrimSpace(e.Supersedes); s != "" {
			if prior, ok := next[s]; !ok || prior < e.ID {
				next[s] = e.ID
			}
		}
	}
	start, ok := byID[id]
	if !ok {
		return nil, fmt.Errorf("%s is not a knowledge note in the index", id)
	}
	seen := map[string]bool{start.ID: true}
	for {
		prior, ok := byID[strings.TrimSpace(start.Supersedes)]
		if !ok || seen[prior.ID] {
			break
		}
		seen[prior.ID] = true
		start = prior
	}
	chain := []KnowledgeEntry{start}
	visited := map[string]bool{start.ID: true}
	for cur := start.ID; ; {
		nid, ok := next[cur]
		if !ok || visited[nid] {
			break
		}
		visited[nid] = true
		chain = append(chain, byID[nid])
		cur = nid
	}
	return chain, nil
}

type KnowledgeListItem struct {
	Entry KnowledgeEntry `json:"note"`
	State KnowledgeState `json:"state"`
}

type KnowledgeFilter struct {
	Facets []string
	Kind   string
	All    bool
}

func ListKnowledge(homePath string, filter KnowledgeFilter, now time.Time) ([]KnowledgeListItem, error) {
	entries, err := LoadKnowledgeIndex(homePath)
	if err != nil {
		return nil, err
	}
	cat, err := LoadFacetCatalog(homePath)
	if err != nil {
		return nil, err
	}
	want := map[string][]string{}
	for _, raw := range filter.Facets {
		dim, value, err := ParseFacet(raw)
		if err != nil {
			return nil, err
		}
		want[dim] = append(want[dim], value)
	}
	states := KnowledgeStates(entries, cat, now)
	var out []KnowledgeListItem
	for _, e := range entries {
		st := states[e.ID]
		if !filter.All && !st.Current() {
			continue
		}
		if filter.Kind != "" && e.Knowledge.Kind != strings.ToLower(filter.Kind) {
			continue
		}
		if !facetsCover(e.Knowledge.Facets, want) {
			continue
		}
		out = append(out, KnowledgeListItem{Entry: e, State: st})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Entry.CreatedAt != out[j].Entry.CreatedAt {
			return out[i].Entry.CreatedAt > out[j].Entry.CreatedAt
		}
		return out[i].Entry.ID < out[j].Entry.ID
	})
	return out, nil
}

func facetsCover(have, want map[string][]string) bool {
	for dim, values := range want {
		for _, w := range values {
			ok := false
			for _, h := range have[dim] {
				if FacetMatch(h, w) > 0 {
					ok = true
					break
				}
			}
			if !ok {
				return false
			}
		}
	}
	return true
}

func FacetMatch(a, b string) float64 {
	switch {
	case a == "" || b == "":
		return 0
	case a == b:
		return 1
	case strings.HasPrefix(a, b+":") || strings.HasPrefix(b, a+":"):
		return 0.75
	}
	pa, pb := facetParent(a), facetParent(b)
	if pa != "" && pa == pb && strings.Contains(pa, ":") {
		return 0.5
	}
	return 0
}

func facetParent(v string) string {
	if i := strings.LastIndex(v, ":"); i > 0 {
		return v[:i]
	}
	return ""
}

type KnowledgeDoctor struct {
	Notes        int            `json:"notes"`
	ByKind       map[string]int `json:"by_kind"`
	ByCertainty  map[string]int `json:"by_certainty"`
	Superseded   int            `json:"superseded"`
	Stale        []string       `json:"stale"`
	Disputed     []string       `json:"disputed"`
	Conflicting  []string       `json:"conflicting_results"`
	IndexLines   int            `json:"index_lines"`
	IndexPresent bool           `json:"index_present"`
	IndexParity  bool           `json:"index_parity"`
	Problems     []string       `json:"problems,omitempty"`
}

func knowledgeDoctor(homePath string, all []Finding, now time.Time) *KnowledgeDoctor {
	var entries []KnowledgeEntry
	for _, f := range all {
		if f.Knowledge != nil {
			entries = append(entries, KnowledgeEntryOf(f))
		}
	}
	lines, present, err := KnowledgeIndexLines(homePath)
	if len(entries) == 0 && lines == 0 && err == nil {
		return nil
	}
	rep := &KnowledgeDoctor{Notes: len(entries), ByKind: map[string]int{}, ByCertainty: map[string]int{}, IndexLines: lines, IndexPresent: present}
	rep.IndexParity = present && lines == len(entries)
	if err != nil {
		rep.Problems = append(rep.Problems, "knowledge index unreadable: "+err.Error())
	}
	cat, err := LoadFacetCatalog(homePath)
	if err != nil {
		rep.Problems = append(rep.Problems, err.Error())
	}
	_, feedProblems := LoadKnowledgeFeed(homePath)
	rep.Problems = append(rep.Problems, feedProblems...)
	states := KnowledgeStates(entries, cat, now)
	for _, e := range entries {
		rep.ByKind[e.Knowledge.Kind]++
		rep.ByCertainty[e.Knowledge.Certainty]++
		st := states[e.ID]
		if st.Status == StatusSuperseded {
			rep.Superseded++
			continue
		}
		if st.ReviewDue != "" {
			rep.Stale = append(rep.Stale, e.ID)
		}
		if len(st.DisputedBy) > 0 {
			rep.Disputed = append(rep.Disputed, e.ID)
		}
		if len(st.ConflictsWith) > 0 {
			rep.Conflicting = append(rep.Conflicting, e.ID)
		}
	}
	return rep
}

func (r *KnowledgeDoctor) Text() string {
	if r == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# knowledge notes: %d (%d superseded); by kind %s; by certainty %s\n", r.Notes, r.Superseded, countList(r.ByKind), countList(r.ByCertainty))
	parity := "matches"
	if !r.IndexParity {
		parity = "DOES NOT match; run `compound finding reindex`"
	}
	fmt.Fprintf(&b, "- index: %d lines for %d notes (%s)\n", r.IndexLines, r.Notes, parity)
	for _, row := range []struct {
		label string
		ids   []string
	}{{"may be out of date", r.Stale}, {"disputed", r.Disputed}, {"conflicting results", r.Conflicting}} {
		fmt.Fprintf(&b, "- %s: %d", row.label, len(row.ids))
		if len(row.ids) > 0 {
			fmt.Fprintf(&b, " (%s)", strings.Join(row.ids, ", "))
		}
		b.WriteString("\n")
	}
	for _, p := range r.Problems {
		fmt.Fprintf(&b, "- problem: %s\n", p)
	}
	return b.String()
}

func countList(counts map[string]int) string {
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", k, counts[k]))
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, " ")
}
