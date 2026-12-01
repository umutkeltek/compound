package finding

import (
	"strings"
	"testing"
	"unsafe"
)

func methodNote(edit func(*Knowledge)) Finding {
	k := Knowledge{
		Kind: KindMethod, Certainty: CertaintyObserved, Source: "https://study.example/paywall",
		ReviewBy: fixedNow.AddDate(0, 6, 0).Format(knowledgeDayLayout), WrongIf: "Trial starts per install drop in our own test",
		Facets: map[string][]string{"area": {"monetization_purchase_prompt"}},
	}
	if edit != nil {
		edit(&k)
	}
	return knowledgeNote("method", "When a user finishes the first task: show the paywall then.", k)
}

func TestMethodNeedsSourceCertaintyReviewWrongIfAndArea(t *testing.T) {
	home := t.TempDir()
	cases := []struct {
		name string
		f    Finding
		want string
	}{
		{"no source", methodNote(func(k *Knowledge) { k.Source = " " }), "a method needs --source"},
		{"inferred", methodNote(func(k *Knowledge) { k.Certainty = CertaintyInferred }), "--kind assumption"},
		{"no certainty", methodNote(func(k *Knowledge) { k.Certainty = "" }), "--certainty measured or observed"},
		{"no review date", methodNote(func(k *Knowledge) { k.ReviewBy = "" }), "a method needs --review-by"},
		{"no wrong-if", methodNote(func(k *Knowledge) { k.WrongIf = "" }), "a method needs --wrong-if"},
		{"no area", methodNote(func(k *Knowledge) { k.Facets = map[string][]string{"channel": {"email"}} }), "--facet area=<value>"},
		{"wrong-if on an observation", knowledgeNote("o", "b", Knowledge{Kind: KindObservation, Certainty: CertaintyObserved, Source: "s", WrongIf: "x"}), "--wrong-if is only for a method or an assumption"},
		{"method with an unknown certainty", methodNote(func(k *Knowledge) { k.Certainty = "estimated" }), "--kind assumption"},
		{"result both supports and contradicts", knowledgeNote("r", "b", Knowledge{Kind: KindResult, Outcome: OutcomeWorked, Facets: map[string][]string{"channel": {"email"}}, Supports: []string{"try:x"}, Contradicts: []string{"try:x"}}), "both --supports and --contradicts"},
		{"wrong-if too long", methodNote(func(k *Knowledge) { k.WrongIf = strings.Repeat("w", maxWrongIfBytes+1) }), "longer than 512 bytes"},
	}
	for _, c := range cases {
		_, err := RecordWithStatus(home, c.f, fixedNow)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: err = %v, want %q", c.name, err, c.want)
		}
		if strings.Count(err.Error(), ". ") > 0 {
			t.Fatalf("%s: a refusal is one plain sentence: %v", c.name, err)
		}
	}
	if files := findingFiles(t, home); len(files) != 0 {
		t.Fatalf("a refused method must write nothing: %v", files)
	}
	ok := mustRecordKnowledge(t, home, methodNote(nil))
	if ok.Knowledge.Kind != KindMethod || ok.Knowledge.WrongIf == "" {
		t.Fatalf("a complete method is recorded with its wrong-if: %+v", ok.Knowledge)
	}
	assumption := mustRecordKnowledge(t, home, knowledgeNote("a", "Users may pay more after a free week.", Knowledge{Kind: KindAssumption, WrongIf: "Paid rate after a free week is not higher"}))
	if assumption.Knowledge.WrongIf == "" {
		t.Fatalf("an assumption keeps its wrong-if: %+v", assumption.Knowledge)
	}
	cat := mustCatalog(t, home)
	entries, problems := LoadKnowledgeIndex(home, cat)
	if len(problems) != 0 || len(entries) != 2 {
		t.Fatalf("the index must carry both notes: %+v %v", entries, problems)
	}
	for _, e := range entries {
		if e.Knowledge.WrongIf == "" {
			t.Fatalf("the index line lost wrong_if: %+v", e)
		}
	}
}

func TestMethodFlagsAndSchema(t *testing.T) {
	k, err := KnowledgeFromFlags(func(name string) []string {
		return map[string][]string{"--kind": {"method"}, "--wrong-if": {"conversion falls"}}[name]
	})
	if err != nil || k == nil || k.Kind != KindMethod || k.WrongIf != "conversion falls" {
		t.Fatalf("--wrong-if must be read from the flags: %+v %v", k, err)
	}
	if _, err := KnowledgeFromFlags(func(name string) []string {
		return map[string][]string{"--kind": {"observation"}, "--wrong-if": {"  "}}[name]
	}); err == nil || !strings.Contains(err.Error(), "--wrong-if is empty") {
		t.Fatalf("an empty --wrong-if must be refused, got %v", err)
	}
	props := KnowledgeJSONSchema()["properties"].(map[string]any)
	if _, ok := props["wrong_if"]; !ok {
		t.Fatalf("the schema must carry wrong_if: %v", props)
	}
	kinds := props["kind"].(map[string]any)["enum"].([]string)
	if strings.Join(kinds, ",") == "" || !strings.Contains(strings.Join(kinds, ","), KindMethod) {
		t.Fatalf("the schema must list the method kind: %v", kinds)
	}
}

func TestHeldAndMissedCountOnlyCurrentResults(t *testing.T) {
	cat := FacetCatalog{weights: map[string]float64{"channel": 1, "area": 0.6}, staleDays: map[string]int{}}
	day := fixedNow.Format(knowledgeDayLayout)
	note := func(id, kind, outcome string, supports, contradicts []string) KnowledgeEntry {
		return KnowledgeEntry{ID: id, CreatedAt: day + "T00:00:00Z", Knowledge: Knowledge{Kind: kind, Outcome: outcome, Supports: supports, Contradicts: contradicts, Facets: map[string][]string{"channel": {"email"}}}}
	}
	target := "find_aaaaaaaaaaaa"
	entries := []KnowledgeEntry{
		{ID: target, CreatedAt: day + "T00:00:00Z", Knowledge: Knowledge{Kind: KindMethod, Certainty: CertaintyObserved, ReviewBy: fixedNow.AddDate(1, 0, 0).Format(knowledgeDayLayout), Facets: map[string][]string{"area": {"monetization_pricing"}}}},
		note("find_bbbbbbbbbbbb", KindResult, OutcomeWorked, []string{target}, nil),
		note("try:one", KindResult, OutcomeWorked, []string{target}, nil),
		note("find_cccccccccccc", KindResult, OutcomeFailed, nil, []string{target}),
		note("find_dddddddddddd", KindSuggestion, "", []string{target}, nil),
		note("find_eeeeeeeeeeee", KindObservation, "", []string{target}, nil),
		note("find_ffffffffffff", KindResult, OutcomeWorked, []string{target}, nil),
		{ID: "find_999999999999", Supersedes: "find_ffffffffffff", Edge: true},
	}
	entries = append(entries, KnowledgeEntry{ID: "try:both", CreatedAt: day + "T00:00:00Z", Knowledge: Knowledge{Kind: KindResult, Outcome: OutcomeWorked, Supports: []string{target}, Contradicts: []string{target}, Facets: map[string][]string{"experiment": {"both"}}}})
	if size := unsafe.Sizeof(KnowledgeState{}); size > 128 {
		t.Fatalf("KnowledgeState is %d bytes; above 128 a map stores each state on the heap", size)
	}
	st := KnowledgeStates(entries, cat, fixedNow)[target]
	if st.Held != 2 || st.Missed != 1 {
		t.Fatalf("held/missed must count current results only (2 held, 1 missed): %+v", st)
	}
	if other := KnowledgeStates(entries, cat, fixedNow)["find_bbbbbbbbbbbb"]; other.Held != 0 || other.Missed != 0 {
		t.Fatalf("a note nobody links keeps zero counts: %+v", other)
	}
}
