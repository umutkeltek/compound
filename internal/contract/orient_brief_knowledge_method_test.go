package contract

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"compound/internal/finding"
	"gopkg.in/yaml.v3"
)

func knowledgeDay(years, days int) string {
	return knowledgeTestNow.AddDate(years, 0, days).Format("2006-01-02")
}

func methodKnowledge(area string, edit func(*finding.Knowledge)) finding.Knowledge {
	k := finding.Knowledge{
		Kind: finding.KindMethod, Certainty: finding.CertaintyObserved, Source: "https://study.example/method",
		ReviewBy: knowledgeDay(1, 0), WrongIf: "Our own test shows the opposite",
		Facets: map[string][]string{"area": {area}},
	}
	if edit != nil {
		edit(&k)
	}
	return k
}

func productEvidence(t *testing.T, home string, n int) []finding.Finding {
	t.Helper()
	var out []finding.Finding
	for i := 0; i < n; i++ {
		out = append(out, recordNote(t, home, fmt.Sprintf("lantern email %d", i), fmt.Sprintf("Lantern email open rate note number %d about the weekly letter.", i), finding.Knowledge{
			Kind: finding.KindObservation, Certainty: finding.CertaintyObserved, Source: "https://metrics.example/lantern",
			OccurredFrom: knowledgeDay(0, -i), Facets: lantern(map[string][]string{"channel": {"email"}, "audience": {"founders"}}),
		}))
	}
	return out
}

func TestMethodFloorKeepsAreaTaggedMethodAboveFresherProductNotes(t *testing.T) {
	home := t.TempDir()
	productEvidence(t, home, 6)
	method := recordNote(t, home, "paywall timing", "When a user finishes the first task: show the paywall then.", methodKnowledge("monetization_purchase_prompt", nil))
	q := KnowledgeQuery{Task: "decide the paywall for the weekly email", Facets: []string{"product=example-lantern", "channel=email", "audience=founders"}, Limit: orientBriefKnowledgeLimit, Mix: true}
	plain := recallFor(t, home, q)
	if _, ok := hitByID(plain, method.ID); ok {
		t.Fatalf("the fixture must let six product notes outrank the method without floors: %+v", plain.Hits)
	}
	q.Floors = true
	floored := recallFor(t, home, q)
	hit, ok := hitByID(floored, method.ID)
	if !ok || !hit.floor || len(floored.Hits) != orientBriefKnowledgeLimit {
		t.Fatalf("the area-tagged method must be kept by its floor: %+v", floored.Hits)
	}
	if !strings.HasPrefix(hit.Line, "Method, observed: When a user finishes") || !strings.Contains(hit.Line, "why: area") {
		t.Fatalf("method line = %q", hit.Line)
	}
	brief, _ := briefWithKnowledge(t, home, "decide the paywall for the weekly email", "/work/example-lantern", "channel=email", "audience=founders")
	if !strings.Contains(brief, "["+method.ID+"] why: area") {
		t.Fatalf("the brief must show the method line:\n%s", brief)
	}
}

func TestMethodAdmittedByHopGetsNoFloor(t *testing.T) {
	home := t.TempDir()
	productEvidence(t, home, 6)
	method := recordNote(t, home, "offer timing", "When a buyer hesitates: offer the yearly plan.", methodKnowledge("monetization_offers", func(k *finding.Knowledge) {
		k.Facets["audience"] = []string{"founders"}
	}))
	out := recallFor(t, home, KnowledgeQuery{Task: "plan the weekly email", Facets: []string{"product=example-lantern", "channel=email"}, Limit: orientBriefKnowledgeLimit, Mix: true, Floors: true})
	if hit, ok := hitByID(out, method.ID); ok {
		t.Fatalf("a method reached only through a hop must not take the floor: %+v", hit)
	}
	wide := recallFor(t, home, KnowledgeQuery{Task: "plan the weekly email", Facets: []string{"product=example-lantern", "channel=email"}, Limit: 20, Mix: true, Floors: true})
	hit, ok := hitByID(wide, method.ID)
	if !ok || hit.Parts.Hop <= 0 || hit.areaTag {
		t.Fatalf("the fixture must admit the method by a hop only: %+v", wide.Hits)
	}
}

func TestMethodAdmittedByMeaningAndProductGetsNoFloor(t *testing.T) {
	home := t.TempDir()
	evidence := productEvidence(t, home, 11)
	method := recordNote(t, home, "retention move", "When a user goes quiet after opening the weekly email: send one plain note.", methodKnowledge("retention_churn", func(k *finding.Knowledge) {
		k.Facets["product"] = []string{"example-lantern"}
	}))
	ix := &MeaningIndex{Dims: 1, pos: map[string]int{}}
	for i, f := range append(append([]finding.Finding{}, evidence...), method) {
		ix.pos[meaningKeyKnowledge+f.ID] = i
		ix.hashes = append(ix.hashes, f.ID)
		v := float32(0)
		if f.ID == method.ID {
			v = 1
		}
		ix.vecs = append(ix.vecs, v)
	}
	sem := briefSemantic{index: ix, query: []float32{1}}
	q := KnowledgeQuery{Task: "plan the weekly email", Facets: []string{"product=example-lantern", "channel=email"}, Now: knowledgeTestNow, Limit: 20, Mix: true, Floors: true}
	wide := recallKnowledge(home, q, sem)
	hit, ok := hitByID(wide, method.ID)
	if !ok || hit.areaTag || !strings.Contains(strings.Join(hit.Why, ","), knowledgeWhyMeaning) {
		t.Fatalf("the fixture must admit the method by meaning with the same product: %+v", wide.Hits)
	}
	q.Limit = orientBriefKnowledgeLimit
	if hit, ok := hitByID(recallKnowledge(home, q, sem), method.ID); ok {
		t.Fatalf("a method without an area match must not take the floor: %+v", hit)
	}
}

func TestBriefShowsAtMostTwoMethods(t *testing.T) {
	home := t.TempDir()
	for i := 0; i < 4; i++ {
		recordNote(t, home, fmt.Sprintf("price move %d", i), fmt.Sprintf("When the price changes: tell buyers first, variant %d.", i), methodKnowledge("monetization_pricing", nil))
	}
	out := recallFor(t, home, KnowledgeQuery{Task: "plan the price change", Limit: orientBriefKnowledgeLimit, Mix: true, Floors: true})
	methods := 0
	for _, h := range out.Hits {
		if h.Kind == finding.KindMethod {
			methods++
		}
	}
	if methods != 2 {
		t.Fatalf("with the mix on a brief keeps at most %d methods, got %d: %+v", knowledgeMethodShare, methods, out.Hits)
	}
}

func TestMethodTimeFactorNeverFadesAndStaleFlagComesFromItsReviewDate(t *testing.T) {
	home := t.TempDir()
	old := recordNote(t, home, "old method", "When a page has one goal: put one button on it.", methodKnowledge("acquisition_landing", func(k *finding.Knowledge) {
		k.OccurredFrom = knowledgeDay(-10, 0)
	}))
	oldObs := recordNote(t, home, "old observation", "A landing page with one button converted better.", finding.Knowledge{
		Kind: finding.KindObservation, Certainty: finding.CertaintyObserved, Source: "https://study.example/old", OccurredFrom: knowledgeDay(-10, 0),
		ReviewBy: knowledgeDay(1, 0), Facets: map[string][]string{"area": {"acquisition_landing"}},
	})
	stale := recordNote(t, home, "stale method", "When a page loads slowly: cut the hero picture.", methodKnowledge("acquisition_landing", func(k *finding.Knowledge) {
		k.ReviewBy = knowledgeDay(0, -1)
	}))
	out := recallFor(t, home, KnowledgeQuery{Task: "rewrite the landing page", Limit: 20})
	h, ok := hitByID(out, old.ID)
	if !ok || h.Parts.Time != 1+knowledgeTimeBonus || len(h.Flags) != 0 {
		t.Fatalf("a 10-year-old method keeps its top time factor and no flag: %+v", out.Hits)
	}
	if o, ok := hitByID(out, oldObs.ID); !ok || o.Parts.Time >= h.Parts.Time {
		t.Fatalf("an observation of the same age still fades: %+v", o)
	}
	s, ok := hitByID(out, stale.ID)
	if !ok || s.Parts.Stale != knowledgeStalePenalty || !strings.Contains(strings.Join(s.Flags, ";"), "may be out of date (review was due "+knowledgeDay(0, -1)+")") {
		t.Fatalf("a method past its check-again date must carry the stale flag: %+v", s)
	}
}

func TestHeldAndMissedShowInTheLineAndScore(t *testing.T) {
	home := t.TempDir()
	method := recordNote(t, home, "trial length", "When a trial is too short to reach value: make it seven days.", methodKnowledge("monetization_free_tier", nil))
	result := func(outcome string, link func(*finding.Knowledge)) {
		k := finding.Knowledge{Kind: finding.KindResult, Outcome: outcome, Certainty: finding.CertaintyMeasured, Facets: map[string][]string{"experiment": {"trial-" + outcome}}}
		link(&k)
		recordNote(t, home, "trial "+outcome, "Seven-day trial test ended "+outcome+".", k)
	}
	result(finding.OutcomeWorked, func(k *finding.Knowledge) { k.Supports = []string{method.ID} })
	result(finding.OutcomeWorked+"-again", func(k *finding.Knowledge) {
		k.Outcome, k.Supports = finding.OutcomeWorked, []string{method.ID}
	})
	result(finding.OutcomeFailed, func(k *finding.Knowledge) { k.Contradicts = []string{method.ID} })
	recordNote(t, home, "comment", "I agree with the trial method.", finding.Knowledge{Kind: finding.KindSuggestion, Supports: []string{method.ID}})
	out := recallFor(t, home, KnowledgeQuery{Task: "set the free trial length", Limit: 20})
	h, ok := hitByID(out, method.ID)
	if !ok || !strings.Contains(h.Line, "held in 2 of 3 own tests") || fmt.Sprintf("%.2f", h.Parts.Tests) != "1.10" {
		t.Fatalf("held/missed must come from results only: %+v", h)
	}
	p := h.Parts
	if want := math.Round((p.Facet+p.Word+p.Meaning+p.Hop)*p.Time*p.Kind*p.Stale*1.1*1000) / 1000; h.Score != want {
		t.Fatalf("the score must include the tests factor: %v, want %v (%+v)", h.Score, want, p)
	}
	var b bytes.Buffer
	if code := FindingKnowledgeCLI(home, []string{"recall", "--task", "set the free trial length"}, &b, &b, knowledgeTestNow); code != 0 || !strings.Contains(b.String(), " x tests 1.10") {
		t.Fatalf("finding recall must print the tests factor: %d\n%s", code, b.String())
	}
}

func TestTestsFactorStaysInsideItsBounds(t *testing.T) {
	cases := []struct {
		held, missed int32
		want         float64
	}{{0, 0, 1}, {2, 1, 1.1}, {1, 3, 0.8}, {10, 0, 1.3}, {0, 10, 0.7}}
	for _, c := range cases {
		if got := knowledgeTestsFactor(c.held, c.missed); fmt.Sprintf("%.3f", got) != fmt.Sprintf("%.3f", c.want) {
			t.Fatalf("factor(%d, %d) = %v, want %v", c.held, c.missed, got, c.want)
		}
	}
}

func TestServedRecordCarriesTaskFacetsNotTaskText(t *testing.T) {
	home := t.TempDir()
	task := "decide the paywall and the free trial length"
	in := briefInputFor(home, task)
	brief, served := RenderOrientBriefServed(in)
	rec := NewBriefServedRecord(in, served, brief)
	if err := AppendBriefServed(home, rec); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(home, filepath.FromSlash(BriefServedRelDir), knowledgeTestNow.Format("2006-01-02")+".ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		TaskFacets []string `json:"task_facets"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(raw), &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"area=monetization_purchase_prompt": true, "area=monetization_free_tier": true}
	for _, f := range got.TaskFacets {
		delete(want, f)
	}
	if len(want) != 0 || bytes.Contains(raw, []byte("paywall and the free")) {
		t.Fatalf("the served record must hold the task's facets and never its text: %s", raw)
	}
	engineering := briefInputFor(home, "fix the failing Go test")
	b2, s2 := RenderOrientBriefServed(engineering)
	if rec := NewBriefServedRecord(engineering, s2, b2); rec.TaskFacets == nil || len(rec.TaskFacets) != 0 {
		t.Fatalf("an engineering task logs an empty facet list: %+v", rec.TaskFacets)
	}
}

func briefInputFor(home, task string) OrientBriefInput {
	return OrientBriefInput{HomePath: home, Input: Input{Harness: "codex", Cwd: "/work/example-quill", Task: task, RepoKind: "product"}, FullCommand: "compound orient --harness codex", Now: knowledgeTestNow}
}

func TestAreaAliasesMapGrowthTasksAndLeaveEngineeringTasksAlone(t *testing.T) {
	cat, err := finding.LoadFacetCatalog("")
	if err != nil {
		t.Fatal(err)
	}
	areas := func(task string) []string {
		facets, _ := knowledgeTaskFacets(nil, cat, KnowledgeQuery{Task: task})
		var out []string
		for _, f := range facets {
			if f.dim == "area" {
				out = append(out, f.value)
			}
		}
		return out
	}
	cases := map[string]string{
		"decide the paywall":                     "monetization_purchase_prompt",
		"plan a price increase":                  "monetization_pricing",
		"run a price test in two stores":         "monetization_price_tests",
		"pick the trial length":                  "monetization_free_tier",
		"add an upsell after export":             "monetization_triggers",
		"write the money-back guarantee":         "monetization_offers",
		"fix dunning for failed payments":        "monetization_billing_recovery",
		"set a regional price for one store":     "monetization_regional",
		"shorten onboarding":                     "activation_onboarding",
		"cut time to value":                      "activation_time_to_value",
		"reduce subscriber churn":                "retention_churn",
		"add a cancellation survey":              "retention_churn",
		"plan the annual bundle":                 "monetization_offers",
		"refresh screenshots and keywords":       "acquisition_listing",
		"write the launch day post":              "acquisition_launches",
		"set up a creator deal":                  "acquisition_partnerships",
		"improve the first-run experience":       "activation_onboarding",
		"improve seo for the help pages":         "acquisition_search",
		"update the app store listing":           "acquisition_listing",
		"tune the aso keywords":                  "acquisition_listing",
		"rewrite the website copy":               "acquisition_landing",
		"cap the ad spend":                       "acquisition_paid",
		"draft a reddit post":                    "acquisition_community",
		"prepare the product hunt launch":        "acquisition_launches",
		"find an influencer":                     "acquisition_partnerships",
		"write a win-back message":               "retention_winback",
		"draft the onboarding email":             "retention_lifecycle_messages",
		"write a support reply":                  "customer_support",
		"answer with a review reply":             "customer_ratings",
		"pick a tagline":                         "brand_messaging",
		"write the experiment design":            "analytics_experiment_design",
		"set up an a/b test":                     "analytics_ab_tests",
		"plan a split test for the landing page": "analytics_ab_tests",
	}
	for task, want := range cases {
		if got := strings.Join(areas(task), ","); !strings.Contains(","+got+",", ","+want+",") {
			t.Fatalf("%q -> %q, want it to include %s", task, got, want)
		}
	}
	for _, task := range []string{
		"fix the failing Go test in internal/work",
		"rebase the branch and push it to main with git",
		"handle context cancellation in the bundle loader",
		"launch the simulator and run the release build",
		"search the code for the test page helper",
		"add the creator harness flag to work create",
		"run the first run of the migration test",
		"reduce allocation churn in the Go decoder",
		"restore the first session after a restart",
		"refresh the simulator screenshots in the ui test",
		"index the search keywords for the memory tree",
		"promote the claim through the promotion door",
	} {
		if got := areas(task); len(got) != 0 {
			t.Fatalf("engineering task %q must get no area, got %v", task, got)
		}
	}
}

func TestKnowledgeMeaningCannotAdmitAnUnrelatedProductOnSharedWords(t *testing.T) {
	home := t.TempDir()
	evidence := productEvidence(t, home, 12)
	unrelated := recordNote(t, home, "landing components", "Remove the old landing components and update tests/pricing-copy.test.js.", finding.Knowledge{
		Kind:   finding.KindObservation,
		Facets: map[string][]string{"product": {"example-card"}},
	})
	ix := &MeaningIndex{Dims: 1, pos: map[string]int{}}
	for i, f := range append(evidence, unrelated) {
		ix.pos[meaningKeyKnowledge+f.ID] = i
		ix.hashes = append(ix.hashes, f.ID)
		score := float32(0)
		if f.ID == unrelated.ID {
			score = 1
		}
		ix.vecs = append(ix.vecs, score)
	}
	sem := briefSemantic{index: ix, query: []float32{1}}
	q := KnowledgeQuery{
		Task:   "fix a flaky Go test in the land lease package",
		Facets: []string{"product=example-lantern", "channel=email"},
		Now:    knowledgeTestNow, NoHop: true, Limit: 20,
	}
	if hit, ok := hitByID(recallKnowledge(home, q, sem), unrelated.ID); ok {
		t.Fatalf("meaning exposed an unrelated product without a matching tag: %+v", hit)
	}
	otherProduct := q
	otherProduct.Task = "fix pricing tests in the land lease package"
	if hit, ok := hitByID(recallKnowledge(home, otherProduct, sem), unrelated.ID); ok {
		t.Fatalf("a path in another product mentioned generic test terms: %+v", hit)
	}
	q.Facets = append(q.Facets, "product=example-card")
	if hit, ok := hitByID(recallKnowledge(home, q, sem), unrelated.ID); !ok ||
		!strings.Contains(strings.Join(hit.Why, ", "), "product, words, meaning") {
		t.Fatalf("a matching product and shared words should corroborate the meaning match: %+v", hit)
	}
}

func TestKnowledgeMeaningNeedsWordsAndCorroboration(t *testing.T) {
	home := t.TempDir()
	evidence := productEvidence(t, home, 50)
	note := func(topic, body, source, product string) finding.Finding {
		t.Helper()
		return recordNote(t, home, topic, body, finding.Knowledge{
			Kind: finding.KindObservation, Source: source,
			Facets: map[string][]string{"product": {product}},
		})
	}
	relevant := note("clean funnel totals", "Exclude sample installs from the funnel counts.", "ops/tools/collector.py:118 parse", "example-studio")
	local := note("first open review", "Compare the funnel with the reference rate.", "https://metrics.example/audit", "example-lantern")
	coupon := note("lantern coupon sharing", "The app sends coupons as plain text.", "https://metrics.example/coupon", "example-lantern")
	backup := note("old funnel counts", "Exclude sample installs from the funnel counts.", "ops/tools/collector.py.backup:128", "example-studio")
	ix := &MeaningIndex{Dims: 1, pos: map[string]int{}}
	for i, f := range append(evidence, relevant, local, coupon, backup) {
		ix.pos[meaningKeyKnowledge+f.ID] = i
		ix.hashes = append(ix.hashes, f.ID)
		score := float32(0)
		if f.ID == relevant.ID || f.ID == local.ID || f.ID == coupon.ID || f.ID == backup.ID {
			score = 1
		}
		ix.vecs = append(ix.vecs, score)
	}
	sem := briefSemantic{index: ix, query: []float32{1}}
	out := recallKnowledge(home, KnowledgeQuery{
		Task:   "collector.py: exclude sample installs from lantern funnel counts",
		Facets: []string{"product=example-lantern"},
		Now:    knowledgeTestNow, NoHop: true, Limit: 20,
	}, sem)
	hit, ok := hitByID(out, relevant.ID)
	if !ok || !strings.Contains(strings.Join(hit.Why, ", "), "source") {
		t.Errorf("missing observation with a named source: %+v", hit)
	}
	if hit, ok := hitByID(out, local.ID); !ok || !strings.Contains(strings.Join(hit.Why, ", "), "product, words, meaning") {
		t.Errorf("missing same-product note that shares one word: %+v", hit)
	}
	for _, f := range []finding.Finding{coupon, backup} {
		if hit, ok := hitByID(out, f.ID); ok {
			t.Errorf("admitted unrelated observation %s: %+v", f.Topic, hit)
		}
	}
}

func TestNamedProductCanRecoverItsRequestFiledAgainstAnotherProduct(t *testing.T) {
	home := t.TempDir()
	evidence := productEvidence(t, home, 60)
	const title = "A map for the reader"
	makeNote := func(body string) finding.Finding {
		return recordNote(t, home, title, body, finding.Knowledge{
			Kind: finding.KindObservation, Facets: map[string][]string{"product": {"example-scope"}},
		})
	}
	relevant := makeNote("The example-lantern request mentions brightness and two distances for the map.")
	other := makeNote("Use brightness and two distances to build the map for example-scope.")
	generic := makeNote("The example-lantern team wants to build the map in a different style.")
	ix := &MeaningIndex{Dims: 1, pos: map[string]int{}}
	for i, f := range append(evidence, relevant, other, generic) {
		ix.pos[meaningKeyKnowledge+f.ID] = i
		ix.hashes = append(ix.hashes, f.ID)
		value := float32(0)
		if i >= len(evidence) {
			value = 1
		}
		ix.vecs = append(ix.vecs, value)
	}
	q := KnowledgeQuery{Task: "Compare brightness and two distances with example-lantern fixtures", Facets: []string{"product=example-lantern"}, NoHop: true, Limit: 20}
	hits := recallKnowledge(home, q, briefSemantic{index: ix, query: []float32{1}})
	if _, ok := hitByID(hits, relevant.ID); !ok {
		t.Error("lost the request that names the product and repeats the task phrase")
	}
	for _, note := range []finding.Finding{other, generic} {
		if _, ok := hitByID(hits, note.ID); ok {
			t.Errorf("unrelated note %s entered the brief", note.ID)
		}
	}
}

func TestQualifiedKnowledgeSourceRequiresDirectoryEvidence(t *testing.T) {
	files := knowledgeTaskFiles("Recount sample installs using billing/collector.py:118.")
	if knowledgeSourceFileMatches("collector.py:12", files) {
		t.Fatal("a bare citation cannot confirm the requested directory")
	}
}

func TestMethodBriefUsesRuleRoomForThreeOwnResults(t *testing.T) {
	home := t.TempDir()
	rule := "When an upgrade prompt interrupts the first task: let the reader finish it before explaining the upgrade offer."
	method := recordNote(t, home, "trial offer", rule+" Evidence: Detailed fixture study.", methodKnowledge("monetization_free_tier", func(k *finding.Knowledge) {
		k.Source = "experiment: https://study.example/trial-method (read from a longer source description)"
	}))
	for i := 0; i < 3; i++ {
		result := finding.Knowledge{Kind: finding.KindResult, Outcome: finding.OutcomeFailed, Facets: map[string][]string{"experiment": {fmt.Sprintf("trial-%d", i)}}}
		if i == 0 {
			result.Outcome, result.Supports = finding.OutcomeWorked, []string{method.ID}
		} else {
			result.Contradicts = []string{method.ID}
		}
		recordNote(t, home, fmt.Sprintf("trial result %d", i), fmt.Sprintf("The trial result number %d.", i), result)
	}
	q := KnowledgeQuery{Task: "set the free trial offer", Limit: 20}
	h, ok := hitByID(recallFor(t, home, q), method.ID)
	if !ok || !strings.Contains(h.Line, rule) || !strings.Contains(h.Line, "held in 1 of 3 own tests") ||
		strings.Contains(h.Line, "disputed by") || !strings.Contains(h.Line, "study.example/trial-method") || len(h.Line)+2 > knowledgeLineMax {
		t.Fatalf("own results should leave room for the method rule: %q", h.Line)
	}
	external := recordNote(t, home, "external objection", "An observation disputes the method.",
		finding.Knowledge{Kind: finding.KindObservation, Contradicts: []string{method.ID}})
	other := recordNote(t, home, "another external objection", "Another observation disputes the method.",
		finding.Knowledge{Kind: finding.KindObservation, Contradicts: []string{method.ID}})
	h, ok = hitByID(recallFor(t, home, q), method.ID)
	if !ok || !strings.Contains(h.Line, rule) || !strings.Contains(h.Line, "held in 1 of 3 own tests") ||
		!strings.Contains(h.Line, "disputed by") || !strings.Contains(h.Line, external.ID) || !strings.Contains(h.Line, other.ID) {
		t.Fatalf("both complete objections and the rule should stay visible: %q", h.Line)
	}
}

func TestMethodLineKeepsRuleAndSourcesUnderPressure(t *testing.T) {
	const rule = "When you set a free-trial length: A/B test a shorter trial against the current one; do not assume longer wins."
	const evidence = " Evidence: A randomized field test compared multiple trial lengths in a controlled setting."
	const count = "held in 1 of 3 own tests"
	const first = "find_aaaaaaaaaaaa"
	const second = "find_bbbbbbbbbbbb"
	for _, tc := range []struct {
		name, rule, source string
		objections         bool
		keep               []string
	}{
		{"grade", rule, "experiment: https://study.example/trial-method (read 2026-01-01)", false, []string{"experiment: study.example/trial-method"}},
		{"full rule with objections", strings.Replace(rule, "longer wins.", "the longer trial wins.", 1), "", true, []string{first, second}},
		{"just fits", rule, "https://study.example/controlled-trial-with-holdout", false, []string{"study.example/controlled-trial-with-holdout"}},
		{"drop secondary reason", rule, "https://study.example/controlled-trial-with-a-holdout", false, []string{"study.example/controlled-trial-with-a-holdout"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			k := methodKnowledge("monetization_free_tier", func(k *finding.Knowledge) { k.Source = tc.source })
			h := KnowledgeHit{ID: "find_cccccccccccc", Kind: finding.KindMethod, Entry: finding.KnowledgeEntry{
				Body: tc.rule + evidence, Knowledge: k,
			}, Why: []string{"area", "words"}, Flags: []string{count}}
			if tc.objections {
				h.Flags = append([]string{"disputed by " + first + ", " + second}, h.Flags...)
			}
			line := knowledgeLine(h)
			for _, want := range append([]string{tc.rule, h.ID, count}, tc.keep...) {
				if !strings.Contains(line, want) {
					t.Errorf("missing %q in %q", want, line)
				}
			}
			if len(line)+len("- ") > knowledgeLineMax {
				t.Fatalf("method line exceeds %d bytes: %q", knowledgeLineMax, line)
			}
		})
	}
}
func TestNamedSourceDirectoryDistinguishesMatchingBasenames(t *testing.T) {
	files := knowledgeTaskFiles("Recount sample installs using billing/collector.py:118.")
	if knowledgeSourceFileMatches("old/collector.py:25", files) || !knowledgeSourceFileMatches("/repo/billing/collector.py:33", files) {
		t.Fatal("the task named a directory but an unrelated source matched or the named source was lost")
	}
}

func TestMethodPressureKeepsDisputeIDsAndOverdueDate(t *testing.T) {
	const rule = "When comparing trial lengths, compare both groups after every participant has had time to renew once."
	const warnings = "disputed by find_aaaaaaaaaaaa, find_bbbbbbbbbbbb"
	h := KnowledgeHit{ID: "find_cccccccccccc", Kind: finding.KindMethod, Entry: finding.KnowledgeEntry{
		Body: rule, Knowledge: methodKnowledge("monetization_free_tier", nil),
	}, Why: []string{"area", "words"}, Flags: []string{"may be out of date (review was due 2026-10-01)", warnings, "held in 1 of 3 own tests"}}
	line := knowledgeLine(h)
	for _, want := range []string{rule, "2026-10-01", warnings, "held in 1 of 3 own tests"} {
		if !strings.Contains(line, want) {
			t.Errorf("missing %q in %q", want, line)
		}
	}
}

func TestLongExternalObjectionKeepsMethodRuleAndCount(t *testing.T) {
	const rule = "When comparing trial lengths, compare both groups after every participant has had time to renew once."
	h := KnowledgeHit{ID: "find_cccccccccccc", Kind: finding.KindMethod, Entry: finding.KnowledgeEntry{
		Body: rule, Knowledge: methodKnowledge("monetization_free_tier", nil),
	}, Flags: []string{"disputed by his:" + strings.Repeat("a", 110) + ", row:" + strings.Repeat("b", 110), "held in 1 of 3 own tests"}}
	line := knowledgeLine(h)
	for _, want := range []string{h.ID, rule, "disputed", "held in 1 of 3 own tests"} {
		if !strings.Contains(line, want) {
			t.Errorf("missing %q in %q", want, line)
		}
	}
}

func TestMeaningKeepsCorroboratedOperationalNotesAcrossTopics(t *testing.T) {
	home := t.TempDir()
	evidence := productEvidence(t, home, 50)
	makeNote := func(title, body, source string) finding.Finding {
		return recordNote(t, home, title, body, finding.Knowledge{Kind: finding.KindObservation, Source: source})
	}
	disk := makeNote("Archive disk capacity", "Moving the archive to cold storage freed disk space.", "metrics.example/capacity")
	decision := makeNote("Earlier reading decision", "The analyst accepted the comparison for this audit, as recorded in reports/retention-cohort-review/decision.md.", "session:prior")
	alarm := makeNote("Alarm job rule", "The alarm owner is checked when the listener changes.", "jobs.py (owner_check, alarm_log)")
	scoped := func(topic, body string) finding.Finding {
		return recordNote(t, home, topic, body, finding.Knowledge{Kind: finding.KindObservation, Facets: map[string][]string{"product": {"legacy-label"}}})
	}
	report := scoped("Earlier measurement", "The conversion report counts published changes across products.")
	check := scoped("A small display exposed the issue", "Nightlamp inspection: three runs per build. Larger devices missed the failure.")
	for _, tc := range []struct {
		task string
		note finding.Finding
	}{
		{"Free disk space by moving the archive to cold storage", disk},
		{"Review archive disk capacity after writes reach 3.6 MB/s", disk},
		{"Review archive disk capacity between a11bc22..c33de44", disk},
		{"Review archive disk capacity for version v1.2.3", disk},
		{"Read the retention cohort article and audit the comparison", decision},
		{"Review alarm owner changes in the listener", alarm},
		{"Read the conversion report and compare the changes", report},
		{"Nightlamp mobile screens, inspection and build", check},
	} {
		ix := &MeaningIndex{Dims: 1, pos: map[string]int{}}
		for i, f := range append(append([]finding.Finding{}, evidence...), disk, decision, alarm, report, check) {
			ix.pos[meaningKeyKnowledge+f.ID] = i
			ix.hashes = append(ix.hashes, f.ID)
			score := float32(0)
			if f.ID == tc.note.ID {
				score = 1
			}
			ix.vecs = append(ix.vecs, score)
		}
		hits := recallKnowledge(home, KnowledgeQuery{Task: tc.task, Now: knowledgeTestNow, NoHop: true, Limit: 20}, briefSemantic{index: ix, query: []float32{1}})
		if _, ok := hitByID(hits, tc.note.ID); !ok {
			t.Errorf("lost an independently corroborated note for %q", tc.task)
		}
	}
}

func TestMethodRuleRemainsWholeAcrossDisputeIdentifierLengths(t *testing.T) {
	const rule = "When you set a free-trial length: A/B test a shorter trial against the current one; do not assume longer wins."
	for length := 14; length <= 128; length++ {
		id := "row:" + strings.Repeat("a", length-4)
		h := KnowledgeHit{ID: "find_aaaaaaaaaaaa", Kind: finding.KindMethod, Entry: finding.KnowledgeEntry{
			Body: rule + " Evidence: A randomized test.", Knowledge: methodKnowledge("monetization_free_tier", nil),
		}, Why: []string{"area", "words"}, Flags: []string{"disputed by " + id, "held in 1 of 3 own tests"}}
		line := knowledgeLine(h)
		if !strings.Contains(line, rule) || !strings.Contains(line, "disputed") || !strings.Contains(line, "held in 1 of 3 own tests") || len(line)+2 > knowledgeLineMax || h.Flags[0] != "disputed by "+id {
			t.Fatalf("objection of %d bytes: %q, flags %v", length, line, h.Flags)
		}
	}
}

func TestQualifiedVersionsAndRevisionRangesDoNotSuppressTopicEvidence(t *testing.T) {
	for _, value := range []string{
		"v1.2.3-rc.1", "v0.4.252-pictures3", "1.2.3+build.7",
		"HEAD~2..HEAD", "main...feature", "refs/heads/main..HEAD",
	} {
		s := knowledgeTaskSignals("Inspect archive throughput at "+value, briefTokens("archive throughput"))
		if why := s.corroboration(finding.KnowledgeEntry{Topic: "Archive throughput"}); why != "topic" {
			t.Errorf("%q prevented topic evidence: files %v, reason %q", value, s.files, why)
		}
	}
	for _, file := range []string{"archive.go", "v1.2.3-rc.1/archive.go", "release/v1.2.3.md", "../archive.go", ".ci/timing.json", "report..final.md"} {
		if !knowledgeTaskFiles("Inspect " + file)[filepath.Clean(file)] {
			t.Errorf("lost explicitly named file %q", file)
		}
	}
}

func TestOneWordGrowthAreaNeedsOneOfItsPhrases(t *testing.T) {
	cat, err := finding.LoadFacetCatalog("")
	if err != nil {
		t.Fatal(err)
	}
	var entries []finding.KnowledgeEntry
	for _, area := range []string{"retention", "operations", "analytics", "ops", "storage"} {
		entries = append(entries, finding.KnowledgeEntry{ID: "find_" + area, Knowledge: finding.Knowledge{
			Kind: finding.KindObservation, Facets: map[string][]string{"area": {area}},
		}})
	}
	areas := func(task string) map[string]bool {
		facets, _ := knowledgeTaskFacets(entries, cat, KnowledgeQuery{Task: task, Cwd: "/work/compound"})
		out := map[string]bool{}
		for _, f := range facets {
			if f.dim == "area" {
				out[f.value] = true
			}
		}
		return out
	}
	falseBriefs := map[string]string{
		"Fix ad validation across sequential operations and incomplete account inventories":                                                                               "operations",
		"A-example-110: a self-hoster is stuck on example-server#50 (Server reached, but /api/health didn't return JSON); add a part to docs/operations/remote-access.md": "operations",
		"Read-only C544 financial policy functional review at 38674fc0c, isolated build and policy tests, no real financial operations":                                   "operations",
		"CP-S3-FIX Example Card partner import corrections staff queue and retention; freeze for review":                                                                  "retention",
		"Fix partner file corrections staff reviews and refused sale retention":                                                                                           "retention",
		"Mac disk low, retention pack artifacts error, mirror backup failed":                                                                                              "retention",
		"disk guard error compound retention pack private-artifacts alarm":                                                                                                "retention",
		"Review disk reclaim proof cache retention and check disk alarm":                                                                                                  "retention",
		"Repair interrupted private artifact retention pack and verify disk job":                                                                                          "retention",
		"Independent read-only review CHECK-25d7abe92-codex-20261214 retention duplicate packing, parent tests, live readback and lane ancestry, write private RESULT.md": "retention",
		"A-example-29 followup PR persistent guide, 27.3 clipboard retention and Store copy":                                                                              "retention",
		"Shorten the log retention window for the brief-served files":                                                                                                     "retention",
		"Check the analytics collector after the restart":                                                                                                                 "analytics",
	}
	for task, area := range falseBriefs {
		if got := areas(task); got[area] {
			t.Errorf("%q must not get area=%s from the bare word, got %v", task, area, got)
		}
	}
	realWork := map[string]string{
		"Measure user retention after the paywall change":         "retention",
		"Compare the day 7 retention of the two onboarding flows": "retention",
		"Raise the subscription renewal rate for Example Lantern": "retention",
		"Build the cash forecast for the next three months":       "operations",
		"Work out the unit economics of the ads":                  "operations",
		"Clean the ops scratch folder":                            "ops",
		"Free storage on the worker disk":                         "storage",
	}
	for task, area := range realWork {
		if got := areas(task); !got[area] {
			t.Errorf("%q must get area=%s, got %v", task, area, got)
		}
	}
}

func TestEveryOneWordGrowthGroupIsListedInTheFacetCatalog(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "product", "growth_catalog", "00-core.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var core struct {
		Groups []struct {
			ID string `yaml:"id"`
		} `yaml:"groups"`
	}
	if err := yaml.Unmarshal(raw, &core); err != nil {
		t.Fatal(err)
	}
	cat, err := finding.LoadFacetCatalog("")
	if err != nil {
		t.Fatal(err)
	}
	if len(core.Groups) == 0 {
		t.Fatal("the growth catalog lists no groups")
	}
	for _, g := range core.Groups {
		if len(knowledgeWords(g.ID)) == 1 && !cat.Listed("area", g.ID) {
			t.Errorf("growth group %q is one word and is not listed under area in knowledge_facets.yaml, so a bare word would tag it", g.ID)
		}
	}
}
