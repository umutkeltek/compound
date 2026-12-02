package contract

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/envelope"
	"compound/internal/finding"
)

var knowledgeTestNow = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

func recordNote(t *testing.T, home, topic, body string, k finding.Knowledge, opts ...func(*finding.Finding)) finding.Finding {
	t.Helper()
	f := finding.Finding{Topic: topic, Body: body, ProducedBy: "agent:example", Knowledge: &k}
	for _, o := range opts {
		o(&f)
	}
	res, err := finding.RecordWithStatus(home, f, knowledgeTestNow.Add(-time.Hour))
	if err != nil {
		t.Fatalf("record %q: %v", topic, err)
	}
	return res.Finding
}

func recallFor(t *testing.T, home string, q KnowledgeQuery) KnowledgeRecall {
	t.Helper()
	if q.Now.IsZero() {
		q.Now = knowledgeTestNow
	}
	if q.Limit == 0 {
		q.Limit = orientBriefKnowledgeLimit
		q.Mix = true
	}
	return recallKnowledge(home, q, briefSemantic{})
}

func hitByID(r KnowledgeRecall, id string) (KnowledgeHit, bool) {
	for _, h := range r.Hits {
		if h.ID == id {
			return h, true
		}
	}
	return KnowledgeHit{}, false
}

func writeFeed(t *testing.T, home string, lines []string) {
	t.Helper()
	path := filepath.Join(home, filepath.FromSlash(finding.KnowledgeFeedRelPath))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func lantern(facets map[string][]string) map[string][]string {
	facets["product"] = append(facets["product"], "example-lantern")
	return facets
}

func TestKnowledgeRecallKeepsCampaignDecisionInsideItsCampaign(t *testing.T) {
	home := t.TempDir()
	decision := recordNote(t, home, "push timing", "Post only before nine in the morning during this push.", finding.Knowledge{Kind: finding.KindDecision, Scope: "campaign:spring-sale", Facets: lantern(map[string][]string{})})
	cwd := "/work/example-lantern"
	in := recallFor(t, home, KnowledgeQuery{Task: "plan the spring sale emails", Cwd: cwd})
	hit, ok := hitByID(in, decision.ID)
	if !ok || !strings.Contains(strings.Join(hit.Why, ","), "campaign") || !strings.Contains(hit.Line, "Agent decision for campaign:spring-sale") {
		t.Fatalf("scoped decision must be shown for its campaign: %+v", in)
	}
	if out := recallFor(t, home, KnowledgeQuery{Task: "fix the onboarding screen layout", Cwd: cwd}); len(out.Hits) != 0 {
		t.Fatalf("scoped decision leaked outside its campaign: %+v", out.Hits)
	}
	if out := recallFor(t, home, KnowledgeQuery{Task: "fix the onboarding screen layout before nine in the morning", Cwd: cwd}); len(out.Hits) != 0 {
		t.Fatalf("shared words must not carry a scoped note out of its campaign: %+v", out.Hits)
	}
	if out := recallFor(t, home, KnowledgeQuery{Task: "fix the onboarding screen layout", Cwd: cwd, Facets: []string{"campaign=spring-sale"}}); len(out.Hits) != 1 {
		t.Fatalf("an explicit campaign facet must reach the scoped note: %+v", out.Hits)
	}
}

func TestKnowledgeRecallShowsCorrectionNotTheOldNoteAndHistoryKeepsBoth(t *testing.T) {
	home := t.TempDir()
	facets := lantern(map[string][]string{"channel": {"email"}})
	a := recordNote(t, home, "newsletter rate", "The lantern newsletter converts at four percent.", finding.Knowledge{Kind: finding.KindObservation, Certainty: finding.CertaintyObserved, Source: "https://metrics.example/newsletter", Facets: facets})
	b := recordNote(t, home, "newsletter rate corrected", "The lantern newsletter converts at two percent.", finding.Knowledge{Kind: finding.KindObservation, Certainty: finding.CertaintyObserved, Source: "https://metrics.example/newsletter", Correction: "the first count included a test account", Facets: facets}, func(f *finding.Finding) { f.Supersedes = a.ID })
	out := recallFor(t, home, KnowledgeQuery{Task: "improve the lantern newsletter email", Cwd: "/work/example-lantern"})
	if _, ok := hitByID(out, b.ID); !ok {
		t.Fatalf("the correction must be shown: %+v", out.Hits)
	}
	if _, ok := hitByID(out, a.ID); ok {
		t.Fatalf("the corrected note must not be shown as current: %+v", out.Hits)
	}
	var buf, errBuf bytes.Buffer
	if code := FindingKnowledgeCLI(home, []string{"history", b.ID}, &buf, &errBuf, knowledgeTestNow); code != 0 {
		t.Fatalf("history exit %d: %s", code, errBuf.String())
	}
	text := buf.String()
	ia, ib := strings.Index(text, "1. "+a.ID), strings.Index(text, "2. "+b.ID)
	if ia < 0 || ib < ia || !strings.Contains(text, "correction of "+a.ID+": the first count included a test account") {
		t.Fatalf("history must print A then B with the correction:\n%s", text)
	}
}

func TestKnowledgeRecallShowsFailedResultForSiblingChannelAndOtherProduct(t *testing.T) {
	home := t.TempDir()
	failed := recordNote(t, home, "alpha post", "Got 3 upvotes and no installs in five days.", finding.Knowledge{Kind: finding.KindResult, Outcome: finding.OutcomeFailed, Certainty: finding.CertaintyMeasured, OccurredFrom: "2026-11-08", Source: "https://forum.example/r/alpha/1", Facets: lantern(map[string][]string{"channel": {"community:reddit:r/alpha"}})})
	same := recallFor(t, home, KnowledgeQuery{Task: "draft a thread for the beta crowd", Cwd: "/work/example-lantern", Facets: []string{"channel=community:reddit:r/beta"}})
	hit, ok := hitByID(same, failed.ID)
	if !ok || !strings.HasPrefix(hit.Line, "Tried and failed, 2026-11-08: ") || strings.Join(hit.Why, ",") != "channel,product" {
		t.Fatalf("failed result must be shown for a sibling channel value: %+v", same.Hits)
	}
	for _, f := range hit.Flags {
		if strings.HasPrefix(f, "from another product") {
			t.Fatalf("same product must not be flagged: %v", hit.Flags)
		}
	}
	other := recallFor(t, home, KnowledgeQuery{Task: "draft a thread for the beta crowd", Cwd: "/work/example-quill", Facets: []string{"channel=community:reddit:r/beta", "product=example-quill"}})
	hit, ok = hitByID(other, failed.ID)
	if !ok || strings.Join(hit.Flags, ";") != "from another product (example-lantern)" || !strings.Contains(hit.Line, "; from another product (example-lantern)") {
		t.Fatalf("failed result must reach another product on the same channel, flagged: %+v", other.Hits)
	}
	parent := recallFor(t, home, KnowledgeQuery{Task: "draft a thread", Cwd: "/work/example-quill", Facets: []string{"channel=community:reddit"}})
	if _, ok := hitByID(parent, failed.ID); !ok {
		t.Fatalf("a parent channel value must match every value below it: %+v", parent)
	}
	unrelated := recallFor(t, home, KnowledgeQuery{Task: "draft a thread", Cwd: "/work/example-quill", Facets: []string{"channel=email"}})
	if len(unrelated.Hits) != 0 {
		t.Fatalf("another channel must not pull the failed result: %+v", unrelated.Hits)
	}
}

func TestKnowledgeLinePrintsDateNotKnownNeverTheSavedDate(t *testing.T) {
	home := t.TempDir()
	undated := recordNote(t, home, "evening idea", "Readers may prefer evening send times.", finding.Knowledge{Kind: finding.KindSuggestion, Facets: map[string][]string{"channel": {"email"}}})
	dated := recordNote(t, home, "range", "Open rate doubled for the trial week.", finding.Knowledge{Kind: finding.KindResult, Outcome: finding.OutcomeWorked, Certainty: finding.CertaintyMeasured, OccurredFrom: "2026-06-07", OccurredUntil: "2026-06-11", Facets: map[string][]string{"channel": {"email"}}})
	out := recallFor(t, home, KnowledgeQuery{Facets: []string{"channel=email"}})
	saved := undated.CreatedAt[:10]
	u, ok1 := hitByID(out, undated.ID)
	d, ok2 := hitByID(out, dated.ID)
	if !ok1 || !ok2 {
		t.Fatalf("both notes expected: %+v", out.Hits)
	}
	if !strings.HasPrefix(u.Line, "Agent suggestion, not checked, date not known: ") || strings.Contains(u.Line, saved) {
		t.Fatalf("undated note line = %q (saved %s)", u.Line, saved)
	}
	if !strings.HasPrefix(d.Line, "Result, measured, 2026-06-07 to 2026-06-11, worked: ") || strings.Contains(d.Line, saved) {
		t.Fatalf("dated note line = %q", d.Line)
	}
}

func TestKnowledgeRecallFlagsStaleNoteAndRanksItLower(t *testing.T) {
	home := t.TempDir()
	k := finding.Knowledge{Kind: finding.KindObservation, OccurredFrom: "2026-09-01", Facets: map[string][]string{"channel": {"search"}}}
	stale := k
	stale.ReviewBy = "2026-10-01"
	fresh := k
	fresh.ReviewBy = "2027-01-01"
	s := recordNote(t, home, "rank a", "Ranked third for the main query.", stale)
	f := recordNote(t, home, "rank b", "Ranked third for the main query!", fresh)
	out := recallFor(t, home, KnowledgeQuery{Facets: []string{"channel=search"}})
	if len(out.Hits) != 2 || out.Hits[0].ID != f.ID || out.Hits[1].ID != s.ID || out.Hits[1].Score >= out.Hits[0].Score || out.Hits[1].Parts.Stale >= 1 {
		t.Fatalf("stale note must score below the same note not stale: %+v", out.Hits)
	}
	if strings.Join(out.Hits[1].Flags, ";") != "may be out of date (review was due 2026-10-01)" || len(out.Hits[0].Flags) != 0 {
		t.Fatalf("flags = %v / %v", out.Hits[1].Flags, out.Hits[0].Flags)
	}
	undated := recordNote(t, home, "old obs", "A search observation without review date.", finding.Knowledge{Kind: finding.KindObservation, OccurredFrom: "2025-01-10", Facets: map[string][]string{"channel": {"search"}}})
	out = recallFor(t, home, KnowledgeQuery{Facets: []string{"channel=search"}})
	h, ok := hitByID(out, undated.ID)
	if !ok || strings.Join(h.Flags, ";") != "may be out of date (review was due 2025-07-09)" {
		t.Fatalf("stale_after_days for observation must apply when review_by is empty: %+v", h)
	}
}

func TestKnowledgeRecallFlagsDisputedAndConflictingAcrossIndexAndFeed(t *testing.T) {
	home := t.TempDir()
	facets := func() map[string][]string {
		return lantern(map[string][]string{"channel": {"email"}, "audience": {"night-readers"}})
	}
	worked := recordNote(t, home, "push a", "The evening push lifted trials.", finding.Knowledge{Kind: finding.KindResult, Outcome: finding.OutcomeWorked, Facets: facets()})
	failed := recordNote(t, home, "push b", "The evening push changed nothing.", finding.Knowledge{Kind: finding.KindResult, Outcome: finding.OutcomeFailed, Facets: facets()})
	claim := recordNote(t, home, "claim", "Night readers open email after ten.", finding.Knowledge{Kind: finding.KindSuggestion, Facets: map[string][]string{"channel": {"email"}}})
	counter := recordNote(t, home, "counter", "Night readers open email before eight.", finding.Knowledge{Kind: finding.KindObservation, Contradicts: []string{claim.ID}, Facets: map[string][]string{"channel": {"email"}}})
	writeFeed(t, home, []string{
		`{"id":"his:sc90f87a6","topic":"price","body":"Keep the one-time price.","created_at":"2026-10-01T00:00:00Z","knowledge":{"kind":"decision","by":"operator","quote":"keep the one-time price","source":"chat:example","facets":{"product":["example-lantern"],"offer":["one-time-price"]}}}`,
	})
	study := recordNote(t, home, "price study", "The price test ran four days, too short to judge.", finding.Knowledge{Kind: finding.KindObservation, Contradicts: []string{"his:sc90f87a6"}, Facets: lantern(map[string][]string{"offer": {"one-time-price"}})})
	out := recallFor(t, home, KnowledgeQuery{Facets: []string{"channel=email", "audience=night-readers", "product=example-lantern"}, Limit: 10})
	checks := map[string]string{
		worked.ID:  "conflicts with " + failed.ID,
		failed.ID:  "conflicts with " + worked.ID,
		claim.ID:   "disputed by " + counter.ID,
		counter.ID: "disputed by " + claim.ID,
	}
	for id, want := range checks {
		h, ok := hitByID(out, id)
		if !ok || !strings.Contains(strings.Join(h.Flags, ";"), want) || !strings.Contains(h.Line, want) {
			t.Fatalf("%s must carry %q: %+v\n%+v", id, want, h, out.Hits)
		}
	}
	price := recallFor(t, home, KnowledgeQuery{Facets: []string{"offer=one-time-price", "product=example-lantern"}, Limit: 10})
	feedHit, ok1 := hitByID(price, "his:sc90f87a6")
	studyHit, ok2 := hitByID(price, study.ID)
	if !ok1 || !ok2 || strings.Join(feedHit.Flags, ";") != "disputed by "+study.ID || strings.Join(studyHit.Flags, ";") != "disputed by his:sc90f87a6" {
		t.Fatalf("a dispute between a note and a feed line must flag both:\n%+v\n%+v", feedHit, studyHit)
	}
	if !strings.HasPrefix(feedHit.Line, `The user's words, date not known, decision: "keep the one-time price"`) {
		t.Fatalf("feed decision line = %q", feedHit.Line)
	}
}

func TestKnowledgeRecallNeverShowsOldFindings(t *testing.T) {
	home := t.TempDir()
	for i := 0; i < 3; i++ {
		if _, err := finding.Record(home, finding.Finding{Topic: fmt.Sprintf("lantern newsletter %d", i), Body: "the lantern newsletter email converts well at night"}, knowledgeTestNow); err != nil {
			t.Fatal(err)
		}
	}
	out := recallFor(t, home, KnowledgeQuery{Task: "improve the lantern newsletter email", Cwd: "/work/example-lantern"})
	if len(out.Hits) != 0 || out.Candidates != 0 {
		t.Fatalf("old findings must never be recalled: %+v", out)
	}
	note := recordNote(t, home, "typed", "A typed newsletter note.", finding.Knowledge{Kind: finding.KindSuggestion, Facets: map[string][]string{"channel": {"email"}}})
	cat, _ := finding.LoadFacetCatalog(home)
	entries, problems := finding.LoadKnowledgeIndex(home, cat)
	if len(problems) != 0 || len(entries) != 1 || entries[0].ID != note.ID {
		t.Fatalf("the index must hold only the typed note: %+v (%v)", entries, problems)
	}
	out = recallFor(t, home, KnowledgeQuery{Task: "improve the lantern newsletter email", Cwd: "/work/example-lantern"})
	if len(out.Hits) != 1 || out.Hits[0].ID != note.ID {
		t.Fatalf("only the typed note may be shown: %+v", out.Hits)
	}
}

func TestOrientBriefServedRecordCarriesKnowledgeReasonsAndServedPackPrintsThem(t *testing.T) {
	home := t.TempDir()
	failed := recordNote(t, home, "alpha", "Got no installs from the launch thread.", finding.Knowledge{Kind: finding.KindResult, Outcome: finding.OutcomeFailed, Facets: lantern(map[string][]string{"channel": {"community:reddit:r/alpha"}})})
	in := OrientBriefInput{HomePath: home, Input: Input{Harness: "codex", Cwd: "/work/example-quill", Task: "draft a thread for r/alpha", RepoKind: "product"}, Pack: envelope.ContextPack{Header: envelope.Header{ID: "ctx_00000000000000aa"}}, FullCommand: "compound orient --harness codex", Now: knowledgeTestNow, Facets: []string{"product=example-quill"}}
	brief, served := RenderOrientBriefServed(in)
	if len(served.Knowledge) != 1 || served.Knowledge[0].ID != failed.ID || strings.Join(served.Knowledge[0].Why, ",") != "channel,words" || served.KnowledgeCandidates != 1 || served.KnowledgeBytes <= 0 {
		t.Fatalf("served knowledge = %+v\n%s", served, brief)
	}
	if !strings.Contains(brief, orientBriefKnowledgeHeader) || !strings.Contains(brief, "["+failed.ID+"] why: channel, words; from another product (example-lantern)") {
		t.Fatalf("brief must show the note with why and flags:\n%s", brief)
	}
	rec := NewBriefServedRecord(in, served, brief)
	if err := AppendBriefServed(home, rec); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(home, filepath.FromSlash(BriefServedRelDir), knowledgeTestNow.Format("2006-01-02")+".ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	var old struct {
		Schema string   `json:"schema"`
		Notes  []string `json:"notes"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(raw), &old); err != nil || old.Schema != BriefServedSchema {
		t.Fatalf("an old reader must still parse the record: %v %s", err, raw)
	}
	for _, key := range []string{`"knowledge":[{"id":"` + failed.ID, `"knowledge_ms":`, `"knowledge_bytes":`, `"knowledge_candidates":1`} {
		if !bytes.Contains(raw, []byte(key)) {
			t.Fatalf("served record missing %s: %s", key, raw)
		}
	}
	var buf, errBuf bytes.Buffer
	if code := FindingKnowledgeCLI(home, []string{"served", "--pack", "ctx_00000000000000aa"}, &buf, &errBuf, knowledgeTestNow); code != 0 {
		t.Fatalf("served exit %d: %s", code, errBuf.String())
	}
	if !strings.Contains(buf.String(), "- "+failed.ID+" score ") || !strings.Contains(buf.String(), "why: channel, words; from another product (example-lantern)") {
		t.Fatalf("served --pack must print the reasons:\n%s", buf.String())
	}
	buf.Reset()
	if code := FindingKnowledgeCLI(home, []string{"served", "--since", "2d"}, &buf, &errBuf, knowledgeTestNow); code != 0 || !strings.Contains(buf.String(), ": 1 (with knowledge notes: 1)") {
		t.Fatalf("served summary:\n%s%s", buf.String(), errBuf.String())
	}
}

func TestOrientBriefWithKnowledgeStaysInCapAndKeepsEveryLine(t *testing.T) {
	var entries []finding.KnowledgeEntry
	for i := 0; i < 8; i++ {
		entries = append(entries, finding.KnowledgeEntry{
			ID: fmt.Sprintf("find_%012d", i), Topic: "t", CreatedAt: "2026-11-01T00:00:00Z",
			Body:      strings.Repeat(fmt.Sprintf("lantern release word %d ", i), 30),
			Knowledge: finding.Knowledge{Kind: finding.KindObservation, Certainty: finding.CertaintyObserved, Source: "https://metrics.example/" + strings.Repeat("x", 120), Facets: map[string][]string{"channel": {"email"}}},
		})
	}
	cat, err := finding.LoadFacetCatalog("")
	if err != nil {
		t.Fatal(err)
	}
	hits := recallKnowledgeEntries(entries, cat, KnowledgeQuery{Facets: []string{"channel=email"}, Now: knowledgeTestNow, Limit: orientBriefKnowledgeLimit, Mix: true}, briefSemantic{}).Hits
	if len(hits) != orientBriefKnowledgeLimit {
		t.Fatalf("hits = %d", len(hits))
	}
	for _, c := range briefGoldenCases(t)[:2] {
		in := c.in
		recall := *in.Recall
		recall.Knowledge = hits
		in.Recall = &recall
		with, served := RenderOrientBriefServed(in)
		if len(with) > OrientBriefMaxBytes {
			t.Fatalf("brief with knowledge is %d bytes, cap %d", len(with), OrientBriefMaxBytes)
		}
		section := orientBriefKnowledge(hits)
		size := 1
		for _, l := range section {
			size += len(l) + 1
		}
		if size > orientBriefKnowledgeMaxBytes || len(section) < 3 || served.KnowledgeBytes != size {
			t.Fatalf("section %d bytes (%d lines), served bytes %d", size, len(section), served.KnowledgeBytes)
		}
		at := 0
		for _, line := range strings.Split(strings.TrimSuffix(c.out, "\n"), "\n") {
			i := strings.Index(with[at:], line+"\n")
			if i < 0 {
				t.Fatalf("line removed to make room for knowledge: %q\n%s", line, with)
			}
			at += i + len(line) + 1
		}
		if mem, know := strings.Index(with, "Memory for this task"), strings.Index(with, orientBriefKnowledgeHeader); know < mem || know > strings.Index(with, "Notes for this task") {
			t.Fatalf("knowledge section must follow the memory lines:\n%s", with)
		}
	}
}

func TestKnowledgeRecallAtFiveThousandIndexLines(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, filepath.FromSlash(finding.KnowledgeIndexRelPath))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	channels := []string{"email", "search", "community:reddit:r/alpha", "community:reddit:r/beta", "outreach:dm", "content"}
	kinds := []string{finding.KindObservation, finding.KindSuggestion, finding.KindResult, finding.KindAssumption}
	var buf bytes.Buffer
	for i := 0; i < 5000; i++ {
		k := finding.Knowledge{Kind: kinds[i%len(kinds)], Certainty: finding.CertaintyObserved, Source: "https://metrics.example/" + fmt.Sprint(i),
			Facets: map[string][]string{"product": {fmt.Sprintf("example-app-%d", i%40)}, "channel": {channels[i%len(channels)]}, "audience": {fmt.Sprintf("group-%d", i%25)}, "problem": {fmt.Sprintf("problem-%d", i%60)}}}
		if k.Kind == finding.KindResult {
			k.Outcome = finding.OutcomeFailed
		}
		e := finding.KnowledgeEntry{ID: fmt.Sprintf("find_%012x", i), Topic: fmt.Sprintf("note %d about app %d", i, i%40), CreatedAt: "2026-10-01T00:00:00Z",
			Body: strings.Repeat(fmt.Sprintf("observation %d on landing copy pricing onboarding retention word%d ", i, i%300), 6), Knowledge: k}
		line, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		buf.Write(append(line, '\n'))
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	var feed []string
	for i := 0; i < 458; i++ {
		feed = append(feed, fmt.Sprintf(`{"id":"his:s%05d","topic":"words","body":"%s","created_at":"2026-10-01T00:00:00Z","knowledge":{"kind":"instruction","by":"operator","quote":"keep it plain %d","source":"chat:example","facets":{"product":["example-app-%d"]}}}`, i, strings.Repeat("plain words ", 70), i, i%40))
	}
	writeFeed(t, home, feed)
	q := KnowledgeQuery{Task: "rewrite the landing copy for app 7 to fix onboarding retention", Cwd: "/work/example-app-7", Facets: []string{"channel=community:reddit"}, Now: knowledgeTestNow, Limit: orientBriefKnowledgeLimit, Mix: true}
	recallKnowledge(home, q, briefSemantic{})
	best := time.Duration(1 << 62)
	var out KnowledgeRecall
	for i := 0; i < 3; i++ {
		started := time.Now()
		out = recallKnowledge(home, q, briefSemantic{})
		if d := time.Since(started); d < best {
			best = d
		}
	}
	t.Logf("recall over %d index lines + %d feed lines: best %v (recorded %.2f ms), %d hits", 5000, len(feed), best, out.Millis, len(out.Hits))
	if out.Candidates != 5000+len(feed) || len(out.Hits) != orientBriefKnowledgeLimit {
		t.Fatalf("candidates %d hits %d", out.Candidates, len(out.Hits))
	}
	if best > 2*time.Second {
		t.Fatalf("recall over 5,000 lines took %v; the bound on a quiet machine is 150 ms and this test allows 2 s", best)
	}
}

func TestPromptRecallCarriesKnowledge(t *testing.T) {
	home := t.TempDir()
	note := recordNote(t, home, "subject lines", "Short subject lines raised newsletter opens for lantern readers.", finding.Knowledge{Kind: finding.KindResult, Outcome: finding.OutcomeWorked, Certainty: finding.CertaintyMeasured, Facets: lantern(map[string][]string{"channel": {"email"}})})
	r := PromptRecallWith(home, "please write the next newsletter email for the lantern readers", PromptRecallOptions{Now: knowledgeTestNow})
	if len(r.Knowledge) != 1 || r.Knowledge[0].ID != note.ID || r.Empty() {
		t.Fatalf("prompt-check knowledge = %+v", r.Knowledge)
	}
	text := r.Render()
	if !strings.Contains(text, orientBriefKnowledgeHeader) || !strings.Contains(text, "["+note.ID+"]") || len(text) > PromptRecallMaxBytes {
		t.Fatalf("prompt-check text:\n%s", text)
	}
	data, err := json.Marshal(r)
	if err != nil || !bytes.Contains(data, []byte(`"knowledge":[{"id":"`+note.ID)) {
		t.Fatalf("prompt-check JSON must carry knowledge: %s", data)
	}
	for i := 0; i < 6; i++ {
		recordNote(t, home, fmt.Sprintf("more %d", i), fmt.Sprintf("Newsletter email note %d for lantern readers.", i), finding.Knowledge{Kind: finding.KindSuggestion, Facets: lantern(map[string][]string{"channel": {"email"}})})
	}
	if r := PromptRecallWith(home, "please write the next newsletter email for the lantern readers", PromptRecallOptions{Now: knowledgeTestNow}); len(r.Knowledge) != promptRecallKnowledgeLimit {
		t.Fatalf("prompt-check must stop at %d notes, got %d", promptRecallKnowledgeLimit, len(r.Knowledge))
	}
}

func TestKnowledgeRecallOneHopThroughAudience(t *testing.T) {
	home := t.TempDir()
	direct := recordNote(t, home, "direct", "Weekly digest kept trial users.", finding.Knowledge{Kind: finding.KindResult, Outcome: finding.OutcomeWorked, Facets: map[string][]string{"channel": {"email"}, "audience": {"night-readers"}}})
	related := recordNote(t, home, "related", "This group buys gift copies in December.", finding.Knowledge{Kind: finding.KindObservation, Facets: map[string][]string{"channel": {"search"}, "audience": {"night-readers"}}})
	outside := recordNote(t, home, "outside", "Students skim the store page.", finding.Knowledge{Kind: finding.KindObservation, Facets: map[string][]string{"channel": {"search"}, "audience": {"students"}}})
	out := recallFor(t, home, KnowledgeQuery{Facets: []string{"channel=email"}})
	if _, ok := hitByID(out, direct.ID); !ok {
		t.Fatalf("direct hit missing: %+v", out.Hits)
	}
	h, ok := hitByID(out, related.ID)
	if !ok || strings.Join(h.Why, ",") != "related through audience=night-readers" || h.Parts.Hop <= 0 || h.Parts.Facet != 0 {
		t.Fatalf("one hop through the audience must show the related note: %+v", out.Hits)
	}
	if _, ok := hitByID(out, outside.ID); ok {
		t.Fatalf("a note sharing nothing with a direct hit must stay out: %+v", out.Hits)
	}
	if noHop := recallFor(t, home, KnowledgeQuery{Facets: []string{"channel=email"}, NoHop: true, Limit: 6}); len(noHop.Hits) != 1 {
		t.Fatalf("without the hop only the direct hit is shown: %+v", noHop.Hits)
	}
}

func TestKnowledgeRecallProductOnlyShowsHisWordsNotAgentNotes(t *testing.T) {
	home := t.TempDir()
	agent := recordNote(t, home, "agent", "Bundles might lift average order value.", finding.Knowledge{Kind: finding.KindSuggestion, Facets: lantern(map[string][]string{})})
	his := recordNote(t, home, "his", "No ads inside the app.", finding.Knowledge{Kind: finding.KindInstruction, By: finding.ByOperator, Quote: "never put ads in the app", Source: "chat:example", Facets: lantern(map[string][]string{})})
	out := recallFor(t, home, KnowledgeQuery{Task: "tidy the settings screen", Cwd: "/work/example-lantern"})
	if _, ok := hitByID(out, agent.ID); ok {
		t.Fatalf("an agent note sharing only the product must not be shown: %+v", out.Hits)
	}
	h, ok := hitByID(out, his.ID)
	if !ok || strings.Join(h.Why, ",") != "product" || !strings.HasPrefix(h.Line, `The user's words, date not known, instruction: "never put ads in the app" (chat:example)`) {
		t.Fatalf("his instruction for the product must be shown: %+v", out.Hits)
	}
	if other := recallFor(t, home, KnowledgeQuery{Task: "tidy the settings screen", Cwd: "/work/example-quill"}); len(other.Hits) != 0 {
		t.Fatalf("his words for one product must not reach another by product alone: %+v", other.Hits)
	}
}

func TestKnowledgeRecallMixKeepsHisWordsFromCrowdingOutResults(t *testing.T) {
	home := t.TempDir()
	var feed []string
	for i := 0; i < 200; i++ {
		feed = append(feed, fmt.Sprintf(`{"id":"his:s%03d","topic":"words","body":"statement %d","created_at":"2026-10-01T00:00:00Z","knowledge":{"kind":"instruction","by":"operator","quote":"statement %d","source":"chat:example","facets":{"product":["example-lantern"]}}}`, i, i, i))
	}
	writeFeed(t, home, feed)
	var results []string
	for i := 0; i < 3; i++ {
		results = append(results, recordNote(t, home, fmt.Sprintf("result %d", i), fmt.Sprintf("Push %d moved trials.", i), finding.Knowledge{Kind: finding.KindResult, Outcome: finding.OutcomeWorked, Facets: lantern(map[string][]string{"channel": {"email"}})}).ID)
	}
	out := recallFor(t, home, KnowledgeQuery{Task: "plan the next email push", Cwd: "/work/example-lantern"})
	operator, found := 0, map[string]bool{}
	for _, h := range out.Hits {
		if strings.HasPrefix(h.ID, "his:") {
			operator++
		}
		found[h.ID] = true
	}
	if operator != 2 || len(out.Hits) != 5 {
		t.Fatalf("mix must give 2 of his lines and the 3 results, got %d operator of %d: %+v", operator, len(out.Hits), out.Hits)
	}
	for _, id := range results {
		if !found[id] {
			t.Fatalf("result %s crowded out: %+v", id, out.Hits)
		}
	}
	if lines := orientBriefKnowledge(out.Hits); len(lines) != 6 {
		t.Fatalf("brief section lines = %d", len(lines))
	}
}

func TestRelatedKnowledgeForTheRecordAck(t *testing.T) {
	home := t.TempDir()
	failed := recordNote(t, home, "alpha", "No installs from the thread.", finding.Knowledge{Kind: finding.KindResult, Outcome: finding.OutcomeFailed, Facets: lantern(map[string][]string{"channel": {"community:reddit:r/alpha"}})})
	recordNote(t, home, "product only", "Lantern icon test pending.", finding.Knowledge{Kind: finding.KindSuggestion, Facets: lantern(map[string][]string{})})
	fresh := recordNote(t, home, "beta", "Planning a thread in r/beta.", finding.Knowledge{Kind: finding.KindSuggestion, Facets: map[string][]string{"product": {"example-quill"}, "channel": {"community:reddit:r/beta"}}})
	related := RelatedKnowledge(home, fresh, knowledgeTestNow)
	if len(related) != 1 || related[0].ID != failed.ID || related[0].Kind != finding.KindResult || related[0].Text != "No installs from the thread." {
		t.Fatalf("related = %+v", related)
	}
}
