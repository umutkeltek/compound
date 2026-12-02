package finding

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func knowledgeNote(topic, body string, k Knowledge) Finding {
	return Finding{Topic: topic, Body: body, ProducedBy: "agent:example", Knowledge: &k}
}

func mustRecordKnowledge(t *testing.T, home string, f Finding) Finding {
	t.Helper()
	res, err := RecordWithStatus(home, f, fixedNow)
	if err != nil {
		t.Fatalf("record %s: %v", f.Topic, err)
	}
	return res.Finding
}

func mustCatalog(t *testing.T, home string) FacetCatalog {
	t.Helper()
	cat, err := LoadFacetCatalog(home)
	if err != nil {
		t.Fatal(err)
	}
	return cat
}

func findingFiles(t *testing.T, home string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(home, Subdir))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestKnowledgeRefusesWhoMaySayWhatAndWritesNothing(t *testing.T) {
	home := t.TempDir()
	base := mustRecordKnowledge(t, home, knowledgeNote("base", "a measured base", Knowledge{Kind: KindObservation, Certainty: CertaintyMeasured, Source: "https://metrics.example/base", Facets: map[string][]string{"channel": {"search"}}}))
	before := findingFiles(t, home)
	cases := []struct {
		name string
		f    Finding
		want string
	}{
		{"operator without quote", knowledgeNote("t1", "b1", Knowledge{Kind: KindInstruction, By: ByOperator, Source: "chat:example"}), "needs --quote"},
		{"operator without source", knowledgeNote("t2", "b2", Knowledge{Kind: KindInstruction, By: ByOperator, Quote: "do it"}), "--source"},
		{"idea by an agent", knowledgeNote("t3", "b3", Knowledge{Kind: KindIdea}), "only for the user's own words"},
		{"objective by an agent", knowledgeNote("t4", "b4", Knowledge{Kind: KindObjective}), "only for the user's own words"},
		{"suggestion by operator", knowledgeNote("t5", "b5", Knowledge{Kind: KindSuggestion, By: ByOperator, Quote: "q", Source: "s"}), "a suggestion is an agent's"},
		{"agent decision without scope", knowledgeNote("t6", "b6", Knowledge{Kind: KindDecision}), "--scope campaign:<name>"},
		{"measured observation without source", knowledgeNote("t7", "b7", Knowledge{Kind: KindObservation, Certainty: CertaintyMeasured}), "needs --source or at least one --evidence"},
		{"observed observation without source", knowledgeNote("t8", "b8", Knowledge{Kind: KindObservation, Certainty: CertaintyObserved}), "needs --source or at least one --evidence"},
		{"result without outcome", knowledgeNote("t9", "b9", Knowledge{Kind: KindResult, Facets: map[string][]string{"channel": {"email"}}}), "needs --outcome"},
		{"result without channel or experiment", knowledgeNote("t10", "b10", Knowledge{Kind: KindResult, Outcome: OutcomeFailed}), "channel=<value> or --facet experiment"},
		{"unknown dimension", knowledgeNote("t11", "b11", Knowledge{Kind: KindSuggestion, Facets: map[string][]string{"colour": {"red"}}}), "dimension \"colour\" is unknown"},
		{"bad facet value", knowledgeNote("t12", "b12", Knowledge{Kind: KindSuggestion, Facets: map[string][]string{"channel": {"a+b"}}}), "may hold only"},
		{"supersedes missing", Finding{Topic: "t13", Body: "b13", Supersedes: "find_000000000000", Knowledge: &Knowledge{Kind: KindSuggestion}}, "names no existing finding"},
		{"contradicts missing", knowledgeNote("t14", "b14", Knowledge{Kind: KindSuggestion, Contradicts: []string{"find_111111111111"}}), "names no existing finding"},
		{"supports malformed", knowledgeNote("t14b", "b14b", Knowledge{Kind: KindSuggestion, Supports: []string{"no-prefix"}}), "neither a finding id"},
		{"supersedes a feed line", Finding{Topic: "t14c", Body: "b14c", Supersedes: "his:sc90f87a6", Knowledge: &Knowledge{Kind: KindSuggestion}}, "names no existing finding"},
		{"correction without supersedes", knowledgeNote("t15", "b15", Knowledge{Kind: KindSuggestion, Correction: "wrong"}), "--correction needs --supersedes"},
		{"bad date", knowledgeNote("t16", "b16", Knowledge{Kind: KindSuggestion, OccurredFrom: "30/11/2026"}), "is not a date"},
		{"outcome on a suggestion", knowledgeNote("t17", "b17", Knowledge{Kind: KindSuggestion, Outcome: OutcomeWorked}), "only for a result"},
		{"unknown kind", knowledgeNote("t18", "b18", Knowledge{Kind: "rumour"}), "is unknown"},
	}
	for _, c := range cases {
		_, err := RecordWithStatus(home, c.f, fixedNow)
		var refusal *KnowledgeRefusal
		if !errors.As(err, &refusal) || !strings.Contains(refusal.Reason, c.want) {
			t.Errorf("%s: got %v, want a refusal containing %q", c.name, err, c.want)
		}
	}
	if after := findingFiles(t, home); strings.Join(after, ",") != strings.Join(before, ",") {
		t.Fatalf("a refused note wrote a file: before %v after %v", before, after)
	}
	ids, _, err := KnowledgeIndexIDs(home)
	if err != nil || len(ids) != 1 || !ids[base.ID] {
		t.Fatalf("index ids = %v (%v), want only the accepted base note", ids, err)
	}
	ok := mustRecordKnowledge(t, home, Finding{Topic: "ev", Body: "seen with evidence", EvidenceRefs: []string{"artifact:example"}, Knowledge: &Knowledge{Kind: KindObservation, Certainty: CertaintyObserved, Contradicts: []string{base.ID}}})
	if ok.Knowledge.By != "agent:agent" || ok.Knowledge.Certainty != CertaintyObserved {
		t.Fatalf("defaults not applied: %+v", ok.Knowledge)
	}
	feedRef := mustRecordKnowledge(t, home, knowledgeNote("feed ref", "the study found the test too short", Knowledge{Kind: KindObservation, Contradicts: []string{"his:sc90f87a6"}, Supports: []string{"try:try_g_example", "row:L-154"}}))
	if strings.Join(feedRef.Knowledge.Contradicts, ",") != "his:sc90f87a6" {
		t.Fatalf("a feed line id must be accepted without an existence check: %+v", feedRef.Knowledge)
	}
	scoped := mustRecordKnowledge(t, home, knowledgeNote("scoped", "only mornings for this push", Knowledge{Kind: KindDecision, Scope: "campaign:Spring Push"}))
	if scoped.Knowledge.Scope != "campaign:spring-push" || strings.Join(scoped.Knowledge.Facets["campaign"], ",") != "spring-push" {
		t.Fatalf("scope must normalize and join the facets: %+v", scoped.Knowledge)
	}
	assumed := mustRecordKnowledge(t, home, knowledgeNote("assume", "buyers read at night", Knowledge{Kind: KindAssumption, Certainty: CertaintyMeasured}))
	if assumed.Knowledge.Certainty != CertaintyAssumed {
		t.Fatalf("assumption certainty = %q, want forced assumed", assumed.Knowledge.Certainty)
	}
}

func TestKnowledgeRetryWithDifferentBlockKeepsFirstRecord(t *testing.T) {
	home := t.TempDir()
	first := mustRecordKnowledge(t, home, knowledgeNote("retry", "same words", Knowledge{Kind: KindSuggestion, Facets: map[string][]string{"channel": {"email"}}}))
	res, err := RecordWithStatus(home, knowledgeNote("retry", "same words", Knowledge{Kind: KindAssumption, Facets: map[string][]string{"channel": {"search"}}}), fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusDuplicate || res.Finding.ID != first.ID || res.Finding.Knowledge.Kind != KindSuggestion {
		t.Fatalf("retry must be a duplicate keeping the first block: %+v", res)
	}
	entries, problems := LoadKnowledgeIndex(home, mustCatalog(t, home))
	if len(problems) != 0 || len(entries) != 1 || entries[0].Knowledge.Kind != KindSuggestion {
		t.Fatalf("index after retry = %+v (%v)", entries, problems)
	}
}

func TestKnowledgeIndexAddRebuildMissingParity(t *testing.T) {
	home := t.TempDir()
	if _, err := Record(home, Finding{Topic: "old", Body: "an old finding without a block"}, fixedNow); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(knowledgeIndexPath(home)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("an old finding must not create the knowledge index: %v", err)
	}
	a := mustRecordKnowledge(t, home, knowledgeNote("a", strings.Repeat("long body ", 100), Knowledge{Kind: KindSuggestion, Facets: map[string][]string{"channel": {"email"}}}))
	b := mustRecordKnowledge(t, home, knowledgeNote("b", "second", Knowledge{Kind: KindSuggestion, Facets: map[string][]string{"channel": {"search"}}}))
	added, err := os.ReadFile(knowledgeIndexPath(home))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(added)), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], `{"id":"`+a.ID+`",`) || !strings.HasPrefix(lines[1], `{"id":"`+b.ID+`",`) {
		t.Fatalf("index lines = %q", lines)
	}
	var first KnowledgeEntry
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil || len(first.Body) != knowledgeBodyClip {
		t.Fatalf("body must be clipped to %d bytes in the index: %d (%v)", knowledgeBodyClip, len(first.Body), err)
	}
	n, _, err := RebuildKnowledgeIndex(home)
	if err != nil || n != 2 {
		t.Fatalf("rebuild = %d, %v", n, err)
	}
	rebuilt, err := os.ReadFile(knowledgeIndexPath(home))
	if err != nil || string(rebuilt) != string(added) {
		t.Fatalf("rebuild must give the same lines:\n%s\nvs\n%s", rebuilt, added)
	}
	if err := os.Remove(knowledgeIndexPath(home)); err != nil {
		t.Fatal(err)
	}
	entries, problems := LoadKnowledgeIndex(home, mustCatalog(t, home))
	if len(entries) != 0 || strings.Join(problems, ";") != KnowledgeIndexMissing {
		t.Fatalf("a read must never build the index: %d entries, problems %v", len(entries), problems)
	}
	if _, err := os.Stat(knowledgeIndexPath(home)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a read created the index: %v", err)
	}
	if state, _, err := RefreshKnowledgeIndex(home); err != nil || state != "rebuilt: 2 notes" {
		t.Fatalf("refresh = %q %v", state, err)
	}
	if again, _ := os.ReadFile(knowledgeIndexPath(home)); string(again) != string(added) {
		t.Fatalf("refreshed index differs:\n%s", again)
	}
	rep, err := Doctor(home, fixedNow, 0)
	if err != nil || rep.Knowledge == nil || !rep.Knowledge.IndexParity || rep.Knowledge.Notes != 2 || rep.Knowledge.IndexLines != 2 {
		t.Fatalf("doctor parity = %+v (%v)", rep.Knowledge, err)
	}
	if err := os.WriteFile(knowledgeIndexPath(home), []byte(lines[0]+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rep, _ = Doctor(home, fixedNow, 0)
	if rep.Knowledge.IndexParity || !strings.Contains(rep.Knowledge.Text(), "DOES NOT match") {
		t.Fatalf("doctor must report broken parity: %+v\n%s", rep.Knowledge, rep.Knowledge.Text())
	}
	swapped := strings.Replace(lines[0], a.ID, "find_ffffffffffff", 1) + "\n" + lines[1] + "\n"
	if err := os.WriteFile(knowledgeIndexPath(home), []byte(swapped), 0o600); err != nil {
		t.Fatal(err)
	}
	rep, _ = Doctor(home, fixedNow, 0)
	if rep.Knowledge.IndexParity || rep.Knowledge.IndexLines != 2 || strings.Join(rep.Knowledge.Missing, ",") != a.ID || strings.Join(rep.Knowledge.Unknown, ",") != "find_ffffffffffff" {
		t.Fatalf("doctor must compare id sets, not counts: %+v", rep.Knowledge)
	}
}

func TestKnowledgeIndexConcurrentWritersLeaveOneLinePerNote(t *testing.T) {
	home := t.TempDir()
	const writers = 24
	var wg sync.WaitGroup
	errs := make(chan error, writers*2+1)
	ids := make(chan string, writers*2)
	for i := 0; i < writers; i++ {
		for copy := 0; copy < 2; copy++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				res, err := RecordWithStatus(home, knowledgeNote(fmt.Sprintf("topic-%02d", i), fmt.Sprintf("body %02d", i), Knowledge{Kind: KindSuggestion, Facets: map[string][]string{"channel": {"email"}}}), fixedNow)
				errs <- err
				ids <- res.Finding.ID
			}(i)
		}
		if i == writers/2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, _, err := RebuildKnowledgeIndex(home)
				errs <- err
			}()
		}
	}
	wg.Wait()
	close(errs)
	close(ids)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	written := map[string]bool{}
	for id := range ids {
		written[id] = true
	}
	if len(written) != writers {
		t.Fatalf("writers returned %d distinct notes, want %d", len(written), writers)
	}
	indexed := knowledgeIndexLinesForTest(t, home)
	for id := range written {
		if indexed[id] == 0 {
			if _, err := os.Stat(knowledgeMarkerPath(home, id)); err != nil {
				t.Fatalf("note %s is neither in the index nor marked pending: %v", id, err)
			}
		}
	}
	for id, n := range indexed {
		if !written[id] || n != 1 {
			t.Fatalf("index has %d lines for note %s (written: %v)", n, id, written[id])
		}
	}
	if _, _, err := RebuildKnowledgeIndex(home); err != nil {
		t.Fatal(err)
	}
	rebuilt := knowledgeIndexLinesForTest(t, home)
	if len(rebuilt) != writers {
		t.Fatalf("index holds %d notes after a rebuild, want %d", len(rebuilt), writers)
	}
	for id, n := range rebuilt {
		if !written[id] || n != 1 {
			t.Fatalf("after a rebuild the index has %d lines for note %s (written: %v)", n, id, written[id])
		}
	}
}

func knowledgeIndexLinesForTest(t *testing.T, home string) map[string]int {
	t.Helper()
	seen := map[string]int{}
	data, err := os.ReadFile(knowledgeIndexPath(home))
	if os.IsNotExist(err) {
		return seen
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var e KnowledgeEntry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("torn line %q: %v", line, err)
		}
		seen[e.ID]++
	}
	return seen
}

func TestKnowledgeFeedSkipsBadLinesRefusesFindingIDsAndReadsUpToTheLimit(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, filepath.FromSlash(KnowledgeFeedRelPath))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	feed := strings.Join([]string{
		`{"id":"try:one","topic":"t","body":"an open try","created_at":"2026-01-01T00:00:00Z","knowledge":{"kind":"commitment","facets":{"product":["Example-Lantern"]}},"open":true,"due":"2026-02-01"}`,
		`{"id":"try:two",`,
		`{"id":"find_aaaaaaaaaaaa","topic":"t","body":"forged","knowledge":{"kind":"result"}}`,
		`{"id":"words:three","topic":"t","body":"his words","knowledge":{"kind":"instruction","by":"operator"}}`,
		`{"id":"x:four","topic":"t","body":"b","knowledge":{"kind":"gossip"}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(path, []byte(feed), 0o600); err != nil {
		t.Fatal(err)
	}
	entries, problems := LoadKnowledgeFeed(home, mustCatalog(t, home))
	var ids []string
	for _, e := range entries {
		ids = append(ids, e.ID)
	}
	if strings.Join(ids, ",") != "try:one" {
		t.Fatalf("feed ids = %v", ids)
	}
	if entries[0].Knowledge.Facets["product"][0] != "example-lantern" || !entries[0].Open || !entries[0].Feed {
		t.Fatalf("feed entry not normalized: %+v", entries[0])
	}
	text := strings.Join(problems, "\n")
	for _, want := range []string{"line 2 is not valid JSON", "find_aaaaaaaaaaaa starts with find_", "kind \"gossip\" is unknown", "words:three: a note by operator needs --quote"} {
		if !strings.Contains(text, want) {
			t.Fatalf("problems missing %q:\n%s", want, text)
		}
	}
	line := `{"id":"bulk:%06d","topic":"t","body":"%s","knowledge":{"kind":"observation"}}` + "\n"
	var big strings.Builder
	for i := 0; big.Len() < KnowledgeFeedMaxBytes+64<<10; i++ {
		fmt.Fprintf(&big, line, i, strings.Repeat("x", 400))
	}
	if err := os.WriteFile(path, []byte(big.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	entries, problems = LoadKnowledgeFeed(home, mustCatalog(t, home))
	if len(entries) == 0 || !strings.Contains(strings.Join(problems, "\n"), "only the first") {
		t.Fatalf("over-limit feed: %d entries, problems %v", len(entries), problems)
	}
	read := 0
	for range entries {
		read += len(fmt.Sprintf(line, 0, strings.Repeat("x", 400)))
	}
	if read > KnowledgeFeedMaxBytes {
		t.Fatalf("read %d bytes of entries, over the %d limit", read, KnowledgeFeedMaxBytes)
	}
}

func TestKnowledgeStatesDisputedConflictingStaleAndHistory(t *testing.T) {
	home := t.TempDir()
	cat, err := LoadFacetCatalog(home)
	if err != nil {
		t.Fatal(err)
	}
	results := map[string][]string{"product": {"example-lantern"}, "channel": {"email"}, "audience": {"night-readers"}}
	worked := mustRecordKnowledge(t, home, knowledgeNote("r1", "newsletter worked", Knowledge{Kind: KindResult, Outcome: OutcomeWorked, Facets: results}))
	failed := mustRecordKnowledge(t, home, knowledgeNote("r2", "newsletter failed", Knowledge{Kind: KindResult, Outcome: OutcomeFailed, Facets: results}))
	claim := mustRecordKnowledge(t, home, knowledgeNote("c1", "readers prefer mornings", Knowledge{Kind: KindSuggestion}))
	counter := mustRecordKnowledge(t, home, knowledgeNote("c2", "readers prefer nights", Knowledge{Kind: KindSuggestion, Contradicts: []string{claim.ID}}))
	old := mustRecordKnowledge(t, home, knowledgeNote("s1", "price page converts", Knowledge{Kind: KindObservation, ReviewBy: "2025-12-01"}))
	a := mustRecordKnowledge(t, home, knowledgeNote("h1", "first reading", Knowledge{Kind: KindSuggestion}))
	b := mustRecordKnowledge(t, home, Finding{Topic: "h2", Body: "second reading", Supersedes: a.ID, Knowledge: &Knowledge{Kind: KindSuggestion, Correction: "the first count was a test account"}})
	entries, problems := LoadKnowledgeIndex(home, cat)
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	states := KnowledgeStates(entries, cat, fixedNow)
	if s := states[worked.ID]; s.Status != StatusDisputed || strings.Join(s.ConflictsWith, ",") != failed.ID {
		t.Fatalf("worked result state = %+v", s)
	}
	if s := states[claim.ID]; strings.Join(s.DisputedBy, ",") != counter.ID {
		t.Fatalf("contradicted note state = %+v", s)
	}
	if s := states[counter.ID]; strings.Join(s.DisputedBy, ",") != claim.ID {
		t.Fatalf("disputing note must be flagged too: %+v", s)
	}
	if s := states[old.ID]; s.Status != StatusStale || s.ReviewDue != "2025-12-01" {
		t.Fatalf("stale state = %+v", s)
	}
	if s := states[a.ID]; s.Status != StatusSuperseded || s.SupersededBy != b.ID {
		t.Fatalf("superseded state = %+v", s)
	}
	chain, err := KnowledgeHistory(entries, b.ID, nil)
	if err != nil || len(chain) != 2 || chain[0].Entry.ID != a.ID || chain[1].Entry.ID != b.ID || chain[1].Entry.Knowledge.Correction == "" {
		t.Fatalf("history = %+v (%v)", chain, err)
	}
	listed, _, err := ListKnowledge(home, KnowledgeFilter{}, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range listed {
		if it.Entry.ID == a.ID {
			t.Fatal("list without --all must hide the superseded note")
		}
	}
	all, _, _ := ListKnowledge(home, KnowledgeFilter{All: true, Facets: []string{"channel=email"}}, fixedNow)
	if len(all) != 2 {
		t.Fatalf("facet filter = %d items", len(all))
	}
}

func TestFacetMatchFollowsTheHierarchy(t *testing.T) {
	cases := []struct {
		a, b string
		want float64
	}{
		{"community:reddit:r/alpha", "community:reddit:r/alpha", 1},
		{"community:reddit", "community:reddit:r/alpha", 0.75},
		{"community:reddit:r/alpha", "community:reddit:r/beta", 0.5},
		{"community:reddit", "community:forum", 0},
		{"email", "search", 0},
	}
	for _, c := range cases {
		if got := FacetMatch(c.a, c.b); got != c.want {
			t.Errorf("FacetMatch(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestKnowledgeFromFlagsReadsTheRange(t *testing.T) {
	values := map[string][]string{"--kind": {"result"}, "--when": {"2026-06-07..2026-06-11"}, "--facet": {"channel=Search Ads", "experiment=x1"}, "--contradicts": {"find_a,find_b"}}
	k, err := KnowledgeFromFlags(func(name string) []string { return values[name] })
	if err != nil || k.OccurredFrom != "2026-06-07" || k.OccurredUntil != "2026-06-11" || k.Facets["channel"][0] != "Search Ads" || len(k.Contradicts) != 2 {
		t.Fatalf("flags = %+v (%v)", k, err)
	}
	none, err := KnowledgeFromFlags(func(string) []string { return nil })
	if none != nil || err != nil {
		t.Fatalf("no knowledge flags must give no block: %+v %v", none, err)
	}
	if _, err := KnowledgeFromFlags(func(name string) []string {
		if name == "--facet" {
			return []string{"channel=email"}
		}
		return nil
	}); err == nil {
		t.Fatal("a knowledge flag without --kind must be refused")
	}
}
