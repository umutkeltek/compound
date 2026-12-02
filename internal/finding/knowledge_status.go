package finding

import (
	"context"
	"fmt"
	"os"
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
	MaxFlagIDs       = 3
)

type KnowledgeState struct {
	Status        string   `json:"status"`
	SupersededBy  string   `json:"superseded_by,omitempty"`
	DisputedBy    []string `json:"disputed_by,omitempty"`
	DisputedMore  int32    `json:"disputed_more,omitempty"`
	Held          int32    `json:"held,omitempty"`
	ConflictsWith []string `json:"conflicts_with,omitempty"`
	ConflictsMore int32    `json:"conflicts_more,omitempty"`
	Missed        int32    `json:"missed,omitempty"`
	ReviewDue     string   `json:"review_due,omitempty"`
	OverdueSince  string   `json:"overdue_since,omitempty"`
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

func firstIDs(set map[string]bool) ([]string, int32) {
	ids := make([]string, 0, len(set))
	for id := range set {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	if len(ids) > MaxFlagIDs {
		return ids[:MaxFlagIDs], int32(len(ids) - MaxFlagIDs)
	}
	return ids, 0
}

func conflictKey(f map[string][]string) string {
	parts := make([]string, 0, 3)
	for _, dim := range []string{"product", "channel", "audience"} {
		if len(f[dim]) == 0 {
			return ""
		}
		values := append([]string(nil), f[dim]...)
		sort.Strings(values)
		parts = append(parts, strings.Join(values, ","))
	}
	return strings.Join(parts, "|")
}

func KnowledgeStates(entries []KnowledgeEntry, cat FacetCatalog, now time.Time) map[string]KnowledgeState {
	return knowledgeStates(context.Background(), entries, cat, now, false)
}

func KnowledgeBriefStatesContext(ctx context.Context, entries []KnowledgeEntry, cat FacetCatalog, now time.Time) map[string]KnowledgeState {
	return knowledgeStates(ctx, entries, cat, now, true)
}

func knowledgeStates(ctx context.Context, entries []KnowledgeEntry, cat FacetCatalog, now time.Time, compactMethods bool) map[string]KnowledgeState {
	var methodMisses map[string]map[string]bool
	if compactMethods {
		methodMisses = map[string]map[string]bool{}
	}
	states := make(map[string]KnowledgeState, len(entries))
	supersededBy := map[string]string{}
	for _, e := range entries {
		if ctx.Err() != nil {
			return nil
		}
		if s := strings.TrimSpace(e.Supersedes); s != "" {
			if prior, ok := supersededBy[s]; !ok || prior < e.ID {
				supersededBy[s] = e.ID
			}
		}
	}
	today := now.UTC().Format(knowledgeDayLayout)
	for _, e := range entries {
		if ctx.Err() != nil {
			return nil
		}
		if e.Edge {
			continue
		}
		st := KnowledgeState{Status: StatusCurrent}
		switch {
		case supersededBy[e.ID] != "":
			st.Status, st.SupersededBy = StatusSuperseded, supersededBy[e.ID]
		case e.Knowledge.Kind == KindCommitment && !e.Open:
			st.Status = StatusClosed
		}
		if st.Current() {
			if due := reviewDue(e, cat); due != "" && due < today {
				st.ReviewDue = due
			}
			if e.Knowledge.Kind == KindCommitment && e.Due != "" && e.Due < today {
				st.OverdueSince = e.Due
			}
		}
		states[e.ID] = st
		if compactMethods && e.Knowledge.Kind == KindMethod {
			methodMisses[e.ID] = nil
		}
	}
	countTests(ctx, entries, states, methodMisses)
	disputes := map[string]map[string]bool{}
	link := func(a, b string) {
		if disputes[a] == nil {
			disputes[a] = map[string]bool{}
		}
		disputes[a][b] = true
	}
	for _, e := range entries {
		if ctx.Err() != nil {
			return nil
		}
		if e.Edge || !states[e.ID].Current() {
			continue
		}
		for _, other := range e.Knowledge.Contradicts {
			if o, ok := states[other]; ok && o.Current() && other != e.ID {
				link(other, e.ID)
				link(e.ID, other)
			}
		}
	}
	for id, set := range disputes {
		if ctx.Err() != nil {
			return nil
		}
		st := states[id]
		st.Status = StatusDisputed
		for result := range methodMisses[id] {
			delete(set, result)
		}
		st.DisputedBy, st.DisputedMore = firstIDs(set)
		states[id] = st
	}
	groups := map[string]map[string][]string{}
	for _, e := range entries {
		if ctx.Err() != nil {
			return nil
		}
		if e.Edge || e.Knowledge.Kind != KindResult || e.Knowledge.Outcome == "" || !states[e.ID].Current() {
			continue
		}
		key := conflictKey(e.Knowledge.Facets)
		if key == "" {
			continue
		}
		if groups[key] == nil {
			groups[key] = map[string][]string{}
		}
		groups[key][e.Knowledge.Outcome] = append(groups[key][e.Knowledge.Outcome], e.ID)
	}
	for _, byOutcome := range groups {
		if ctx.Err() != nil {
			return nil
		}
		if len(byOutcome) < 2 {
			continue
		}
		for outcome, ids := range byOutcome {
			var opponents []string
			for other, list := range byOutcome {
				if other != outcome {
					opponents = append(opponents, list...)
				}
			}
			sort.Strings(opponents)
			first, more := opponents, 0
			if len(first) > MaxFlagIDs {
				first, more = opponents[:MaxFlagIDs], len(opponents)-MaxFlagIDs
			}
			for _, id := range ids {
				st := states[id]
				st.ConflictsWith, st.ConflictsMore = first, int32(more)
				states[id] = st
			}
		}
	}
	for id, st := range states {
		if ctx.Err() != nil {
			return nil
		}
		if st.Current() {
			switch {
			case st.Status == StatusDisputed || len(st.ConflictsWith) > 0:
				st.Status = StatusDisputed
			case st.ReviewDue != "":
				st.Status = StatusStale
			}
		}
		states[id] = st
	}
	return states
}

func countTests(ctx context.Context, entries []KnowledgeEntry, states map[string]KnowledgeState, methodMisses map[string]map[string]bool) {
	for _, e := range entries {
		if ctx.Err() != nil {
			return
		}
		if e.Edge || e.Knowledge.Kind != KindResult || !states[e.ID].Current() {
			continue
		}
		for _, link := range []struct {
			ids, other []string
			held       bool
		}{{e.Knowledge.Supports, e.Knowledge.Contradicts, true}, {e.Knowledge.Contradicts, e.Knowledge.Supports, false}} {
			for _, id := range link.ids {
				st, ok := states[id]
				if !ok || id == e.ID || !st.Current() || contains(link.other, id) {
					continue
				}
				if link.held {
					st.Held++
				} else {
					st.Missed++
					if results, method := methodMisses[id]; method {
						if results == nil {
							results = map[string]bool{}
							methodMisses[id] = results
						}
						results[e.ID] = true
					}
				}
				states[id] = st
			}
		}
	}
}

type HistoryStep struct {
	Entry  KnowledgeEntry `json:"note"`
	Typed  bool           `json:"typed"`
	Branch bool           `json:"branch,omitempty"`
}

func KnowledgeHistory(entries []KnowledgeEntry, id string, load func(string) (KnowledgeEntry, bool)) ([]HistoryStep, error) {
	typed := map[string]KnowledgeEntry{}
	successors := map[string][]string{}
	created := map[string]string{}
	for _, e := range entries {
		if !e.Edge {
			typed[e.ID] = e
		}
		created[e.ID] = e.CreatedAt
		if s := strings.TrimSpace(e.Supersedes); s != "" && !contains(successors[s], e.ID) {
			successors[s] = append(successors[s], e.ID)
		}
	}
	for prior := range successors {
		list := successors[prior]
		sort.SliceStable(list, func(i, j int) bool {
			if created[list[i]] != created[list[j]] {
				return created[list[i]] < created[list[j]]
			}
			return list[i] < list[j]
		})
	}
	lookup := func(id string) (HistoryStep, bool) {
		if e, ok := typed[id]; ok {
			return HistoryStep{Entry: e, Typed: true}, true
		}
		if load != nil {
			if e, ok := load(id); ok {
				return HistoryStep{Entry: e, Typed: e.Knowledge.Kind != ""}, true
			}
		}
		return HistoryStep{}, false
	}
	start, ok := lookup(id)
	if !ok {
		return nil, fmt.Errorf("%s is not a known finding", id)
	}
	chain := []HistoryStep{start}
	seen := map[string]bool{id: true}
	for {
		prior := strings.TrimSpace(chain[0].Entry.Supersedes)
		if prior == "" || seen[prior] {
			break
		}
		step, ok := lookup(prior)
		if !ok {
			break
		}
		seen[prior] = true
		chain = append([]HistoryStep{step}, chain...)
	}
	var out []HistoryStep
	for i, step := range chain {
		out = append(out, step)
		if i+1 < len(chain) {
			for _, sid := range successors[step.Entry.ID] {
				if sid != chain[i+1].Entry.ID && !seen[sid] {
					if branch, ok := lookup(sid); ok {
						branch.Branch = true
						out = append(out, branch)
					}
				}
			}
		}
	}
	for cur := id; ; {
		next := successors[cur]
		if len(next) == 0 {
			break
		}
		if len(next) > 1 {
			for _, sid := range next {
				if branch, ok := lookup(sid); ok && !seen[sid] {
					branch.Branch = true
					out = append(out, branch)
				}
			}
			break
		}
		if seen[next[0]] {
			break
		}
		step, ok := lookup(next[0])
		if !ok {
			break
		}
		seen[next[0]] = true
		out = append(out, step)
		cur = next[0]
	}
	return out, nil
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

func ListKnowledge(homePath string, filter KnowledgeFilter, now time.Time) ([]KnowledgeListItem, []string, error) {
	cat, err := LoadFacetCatalog(homePath)
	if err != nil {
		return nil, nil, err
	}
	entries, problems := LoadKnowledge(homePath, cat)
	want := map[string][]string{}
	for _, raw := range filter.Facets {
		dim, value, err := ParseFacet(raw)
		if err != nil {
			return nil, problems, err
		}
		want[dim] = append(want[dim], value)
	}
	states := KnowledgeStates(entries, cat, now)
	var out []KnowledgeListItem
	for _, e := range entries {
		if e.Edge || e.Feed {
			continue
		}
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
	return out, problems, nil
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
	Missing      []string       `json:"missing_from_index,omitempty"`
	Unfinished   []string       `json:"unfinished_writes,omitempty"`
	Unknown      []string       `json:"unknown_in_index,omitempty"`
	Problems     []string       `json:"problems,omitempty"`
}

func knowledgeDoctor(homePath string, all []Finding, now time.Time) *KnowledgeDoctor {
	var entries []KnowledgeEntry
	home := map[string]bool{}
	for _, f := range all {
		switch {
		case f.Knowledge != nil:
			entries = append(entries, KnowledgeEntryOf(f))
			home[f.ID] = true
		case strings.TrimSpace(f.Supersedes) != "":
			entries = append(entries, KnowledgeEntry{ID: f.ID, Supersedes: strings.TrimSpace(f.Supersedes), Edge: true})
		}
	}
	ids, present, err := KnowledgeIndexIDs(homePath)
	pending := KnowledgeMarkersOlderThan(homePath, KnowledgePendingMaxAge, now)
	cat, catalogErr := LoadFacetCatalog(homePath)
	feed, feedProblems := LoadKnowledgeFeed(homePath, cat)
	if len(home) == 0 && len(ids) == 0 && err == nil && len(pending) == 0 && len(feedProblems) == 0 {
		return nil
	}
	rep := &KnowledgeDoctor{Notes: len(home), ByKind: map[string]int{}, ByCertainty: map[string]int{}, IndexLines: len(ids), IndexPresent: present}
	for id := range home {
		if !ids[id] {
			rep.Missing = append(rep.Missing, id)
		}
	}
	for id := range ids {
		if !home[id] {
			rep.Unknown = append(rep.Unknown, id)
		}
	}
	sort.Strings(rep.Missing)
	sort.Strings(rep.Unknown)
	rep.IndexParity = present && len(rep.Missing) == 0 && len(rep.Unknown) == 0
	rep.Unfinished = pending
	if info, statErr := os.Lstat(knowledgeIndexPath(homePath)); statErr == nil && info.Size() > knowledgeIndexWarnSize {
		rep.Problems = append(rep.Problems, KnowledgeIndexNearCap)
	}
	if err != nil {
		rep.Problems = append(rep.Problems, "knowledge index unreadable: "+err.Error())
	}
	if catalogErr != nil {
		rep.Problems = append(rep.Problems, catalogErr.Error())
	}
	rep.Problems = append(rep.Problems, cat.Problems()...)
	rep.Problems = append(rep.Problems, feedProblems...)
	states := KnowledgeStates(append(entries, feed...), cat, now)
	for _, e := range entries {
		if e.Edge {
			continue
		}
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
		parity = fmt.Sprintf("DOES NOT match (%d missing, %d unknown); run `compound finding reindex`", len(r.Missing), len(r.Unknown))
	}
	if r.IndexPresent || r.Notes > 0 {
		fmt.Fprintf(&b, "- index: %d notes for %d in the home (%s)\n", r.IndexLines, r.Notes, parity)
	}
	if len(r.Unfinished) > 0 {
		fmt.Fprintf(&b, "- unfinished writes older than 2 minutes: %d (%s); the meaning-index job or `compound finding reindex` repairs them\n", len(r.Unfinished), strings.Join(r.Unfinished, ", "))
	}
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
