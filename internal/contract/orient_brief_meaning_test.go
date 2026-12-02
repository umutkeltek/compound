package contract

import (
	"compound/internal/envelope"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/mem"
)

// conceptEmbedder gives each text a vector along the first concept whose
// words it holds, so two texts mean the same thing without sharing a word.
// Texts with no concept word get their own direction from their length.
type conceptEmbedder struct {
	concepts [][]string
	delay    time.Duration
}

func (c conceptEmbedder) handler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Input []string `json:"input"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	if c.delay > 0 {
		for _, text := range req.Input {
			if strings.HasPrefix(text, "q: ") {
				select {
				case <-time.After(c.delay):
				case <-r.Context().Done():
					return
				}
			}
		}
	}
	dims := len(c.concepts) + 16
	type row struct {
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	}
	var data []row
	for i, text := range req.Input {
		vec := make([]float32, dims)
		low := strings.ToLower(text)
		hit := false
		for k, words := range c.concepts {
			for _, word := range words {
				if strings.Contains(low, word) {
					vec[k] = 1
					hit = true
					break
				}
			}
			if hit {
				break
			}
		}
		if !hit {
			vec[len(c.concepts)+len(text)%16] = 1
		}
		data = append(data, row{Index: i, Embedding: vec})
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
}

var meaningTestConcepts = [][]string{
	{"release", "submission", "ship"},
}

// meaningTestHome writes a home whose standing rules hold one rule about
// shipping that shares no word with "prepare the next Acme release", plus
// eleven unrelated rules, and a note folder.
func meaningTestHome(t *testing.T, embedderURL string) (home, notes string) {
	t.Helper()
	home = t.TempDir()
	notes = t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	rules := "# Operator model\n\n## Standing constraints for agents\n" +
		"- Store submission only with a QA PASS certificate for that exact build.\n" +
		"- Ads stay under the daily cap.\n- Bank statements are read-only.\n- No screen takeover.\n" +
		"- Honest marketing only.\n- Storage moves with a checked copy.\n- Never post from personal accounts.\n" +
		"- Price changes need a recorded decision.\n- Deletes go through recorded commands.\n" +
		"- Private folders are never tracked.\n- Spending needs an approved budget.\n- Questions to him are one yes/no line.\n"
	if err := os.WriteFile(filepath.Join(home, "config", "operator-model.md"), []byte(rules), 0o600); err != nil {
		t.Fatal(err)
	}
	config := "dirs:\n  - " + notes + "\n"
	if embedderURL != "" {
		config += "meaning:\n  provider: openai\n  base_url: " + embedderURL + "/v1\n  model: concept\n  query_prefix: \"q: \"\n  doc_prefix: \"d: \"\n  budget_ms: 300\n"
	}
	if err := os.WriteFile(filepath.Join(home, MemoryNotesRelPath), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	return home, notes
}

func buildMeaningIndex(t *testing.T, home string) {
	t.Helper()
	cfg, err := LoadMemoryNotesConfig(home)
	if err != nil {
		t.Fatal(err)
	}
	items, problems := BriefMeaningItems(home, nil)
	if len(problems) > 0 {
		t.Fatalf("items problems: %v", problems)
	}
	if _, err := RefreshMeaningIndex(context.Background(), home, cfg.Meaning, items); err != nil {
		t.Fatal(err)
	}
}

const meaningShipRule = "Rule (Standing constraints for agents): Store submission only with a QA PASS certificate for that exact build."

func TestBriefRuleLinesCarryTheirSectionHeading(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	rules := "# My rules\n\n## Ask me first\n- Deleting files that existed before this chat.\n\n## Done without asking\n- Read and summarize the files of this project.\n"
	if err := os.WriteFile(filepath.Join(home, "config", "operator-model.md"), []byte(rules), 0o600); err != nil {
		t.Fatal(err)
	}
	items, _, problems := briefRules(home, briefQueryTokens(Input{Task: "delete the old files that existed before"}), briefSemantic{})
	if len(problems) > 0 || len(items) == 0 {
		t.Fatalf("no rule matched a delete task: %v %v", items, problems)
	}
	line := briefRuleLine(items[0])
	if line != "Rule (Ask me first): Deleting files that existed before this chat." {
		t.Fatalf("a quoted rules line must carry its heading: %q", line)
	}
	memory := orientBriefMemory(Input{Task: "delete the old files"}, envelope.ContextPack{}, OrientBriefRecall{Rules: items})
	if !strings.Contains(strings.Join(memory, "\n"), "- Rule (Ask me first): Deleting files") {
		t.Fatalf("the brief must show the heading next to the line:\n%s", strings.Join(memory, "\n"))
	}
}

func TestOrientBriefServesAStandingRuleByMeaningWithNoSharedWord(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(conceptEmbedder{concepts: meaningTestConcepts}.handler))
	defer srv.Close()
	home, _ := meaningTestHome(t, srv.URL)
	buildMeaningIndex(t, home)
	in := Input{Cwd: t.TempDir(), Task: "prepare the next Acme release"}

	meaning := StartOrientBriefMeaning(home, in)
	if meaning == nil {
		t.Fatal("meaning match configured but not started")
	}
	out := RenderOrientBrief(OrientBriefInput{HomePath: home, Input: in, Pack: briefTestPack(), Now: briefTestNow, Meaning: meaning})
	if !strings.Contains(out, meaningShipRule) {
		t.Fatalf("the shipping rule shares no word with the task and must come by meaning:\n%s", out)
	}
	if strings.Contains(out, "Meaning match off") {
		t.Fatalf("meaning match was on:\n%s", out)
	}
	for _, unrelated := range []string{"daily cap", "checked copy", "yes/no line"} {
		if strings.Contains(out, unrelated) {
			t.Fatalf("unrelated rule %q served:\n%s", unrelated, out)
		}
	}

	// Word match alone cannot find it: the same home without meaning.
	plain := RenderOrientBrief(OrientBriefInput{HomePath: home, Input: in, Pack: briefTestPack(), Now: briefTestNow})
	if strings.Contains(plain, meaningShipRule) {
		t.Fatalf("without meaning the rule must not match (no shared word):\n%s", plain)
	}
}

func TestOrientBriefFallsBackToWordsWhenTheEmbedderIsDown(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(conceptEmbedder{concepts: meaningTestConcepts}.handler))
	home, notes := meaningTestHome(t, srv.URL)
	writeNote(t, notes, "acme-release-steps.md", "acme-release-steps", "acme release steps: bump the build and run the tests", "")
	buildMeaningIndex(t, home)
	srv.Close() // the embedder stops after the index was built

	in := Input{Cwd: t.TempDir(), Task: "prepare the next Acme release"}
	started := time.Now()
	out := RenderOrientBrief(OrientBriefInput{HomePath: home, Input: in, Pack: briefTestPack(), Now: briefTestNow, Meaning: StartOrientBriefMeaning(home, in)})
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("brief took %s with the embedder down", elapsed)
	}
	if !strings.Contains(out, "Meaning match off (embedder unavailable); word match only.") {
		t.Fatalf("missing the one-line fallback notice:\n%s", out)
	}
	if !strings.Contains(out, "acme-release-steps.md") {
		t.Fatalf("word match must still serve the matching note:\n%s", out)
	}
	if strings.Contains(out, meaningShipRule) {
		t.Fatalf("no meaning vector, so no meaning-only rule:\n%s", out)
	}
}

func TestOrientBriefWaitsForASlowEmbedderOnlyTheBudget(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(conceptEmbedder{concepts: meaningTestConcepts, delay: 3 * time.Second}.handler))
	defer srv.Close()
	home, _ := meaningTestHome(t, srv.URL)
	buildMeaningIndex(t, home) // documents answer at once; only queries are slow

	in := Input{Cwd: t.TempDir(), Task: "prepare the next Acme release"}
	meaning := StartOrientBriefMeaning(home, in)
	started := time.Now()
	out := RenderOrientBrief(OrientBriefInput{HomePath: home, Input: in, Pack: briefTestPack(), Now: briefTestNow, Meaning: meaning})
	elapsed := time.Since(started)
	if elapsed > time.Second {
		t.Fatalf("brief waited %s; the budget is 300 ms", elapsed)
	}
	if !strings.Contains(out, "Meaning match off (embedder did not answer within 300 ms); word match only.") {
		t.Fatalf("missing the slow-embedder notice:\n%s", out)
	}
}

func TestOrientBriefSaysWhenTheMeaningIndexIsMissing(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	home, _ := meaningTestHome(t, "http://"+addr)
	in := Input{Cwd: t.TempDir(), Task: "prepare the next Acme release"}
	out := RenderOrientBrief(OrientBriefInput{HomePath: home, Input: in, Pack: briefTestPack(), Now: briefTestNow, Meaning: StartOrientBriefMeaning(home, in)})
	if !strings.Contains(out, "Meaning match off (no meaning index yet;") {
		t.Fatalf("missing index notice:\n%s", out)
	}
}

func TestOrientBriefLinkedNoteComesWithItsSeed(t *testing.T) {
	concepts := [][]string{{"release", "submission", "ship", "frames"}}
	srv := httptest.NewServer(http.HandlerFunc(conceptEmbedder{concepts: concepts}.handler))
	defer srv.Close()
	home, notes := meaningTestHome(t, srv.URL)
	writeNote(t, notes, "acme-release-steps.md", "acme-release-steps", "acme release steps: bump the build and run the tests", "Related: [[upload-replace-trap]]")
	// Shares no word with the task; reachable only through the link.
	writeNote(t, notes, "upload-replace-trap.md", "upload-replace-trap", "the replace flag deletes old frames before the new upload succeeds", "")
	for i, name := range []string{"theme-colors", "font-cache", "lamp-timer", "garden-hose", "bike-chain", "tea-kettle"} {
		writeNote(t, notes, name+".md", name, strings.Repeat("x", i+1)+" "+name+" unrelated notes about "+name, "")
	}
	buildMeaningIndex(t, home)
	in := Input{Cwd: t.TempDir(), Task: "prepare the next Acme release"}
	out := RenderOrientBrief(OrientBriefInput{HomePath: home, Input: in, Pack: briefTestPack(), Now: briefTestNow, Meaning: StartOrientBriefMeaning(home, in)})
	if !strings.Contains(out, "acme-release-steps.md") || !strings.Contains(out, "upload-replace-trap.md") {
		t.Fatalf("the matching note must bring the trap note it links:\n%s", out)
	}
	if strings.Contains(out, "lamp-timer.md") {
		t.Fatalf("unlinked unrelated note served:\n%s", out)
	}
}

func TestOrientBriefLabelsAgentJudgedLessons(t *testing.T) {
	docs := lessonDocs([]mem.Claim{
		{ID: "claim_a", ClaimType: mem.ClaimTypeLesson, Object: "Check archive shelf space before moving backups.", PromotionBasis: mem.BasisAgentTwoJudge},
		{ID: "claim_b", ClaimType: mem.ClaimTypeLesson, Object: "Rebuild the font cache after a theme change."},
	})
	if len(docs) != 2 || !docs[0].agentJudged || docs[1].agentJudged {
		t.Fatalf("agent-judged flag: %+v", docs)
	}
	recall := OrientBriefRecall{Lessons: []BriefMemoryItem{
		{Ref: "claim_a", Text: "Check archive shelf space before moving backups.", AgentJudged: true},
		{Ref: "claim_b", Text: "Rebuild the font cache after a theme change."},
	}}
	lines := strings.Join(orientBriefMemory(Input{}, briefTestPack(), recall), "\n")
	if !strings.Contains(lines, "- Agent-judged lesson: Check archive shelf space") {
		t.Fatalf("agent-promoted lesson must be marked:\n%s", lines)
	}
	if !strings.Contains(lines, "- Lesson: Rebuild the font cache") {
		t.Fatalf("other lessons keep the plain label:\n%s", lines)
	}
}

func TestOrientBriefRecallReusesThePacksMemoryView(t *testing.T) {
	packHome := t.TempDir()
	store, err := mem.Open(packHome)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.WriteLesson(mem.LessonInput{Why: "the archive shelf filled while copies ran", How: "Check archive shelf space before moving backup files.", Actor: "agent:test"}, briefTestNow); err != nil {
		t.Fatal(err)
	}
	view, err := store.CurrentView()
	if err != nil {
		t.Fatal(err)
	}
	// The brief's own home has an empty, unreadable ledger: a second read
	// would find nothing (or fail), so a served lesson proves the view was used.
	briefHome := t.TempDir()
	if err := os.MkdirAll(filepath.Join(briefHome, "ledger", "claims.jsonl"), 0o755); err != nil {
		t.Fatal(err)
	}
	in := Input{Cwd: t.TempDir(), Task: "move backup files to the archive shelf"}
	recall := LoadOrientBriefRecallWith(briefHome, in, briefTestPack(), briefTestNow, view, nil)
	if len(recall.Lessons) != 1 || !strings.Contains(recall.Lessons[0].Text, "archive shelf space") {
		t.Fatalf("lesson from the pack's view not served: %+v", recall)
	}
	for _, p := range recall.Problems {
		if strings.Contains(p, "Memory store unreadable") {
			t.Fatalf("brief read the ledger again: %v", recall.Problems)
		}
	}
	// Without the view the same home cannot serve it.
	again := LoadOrientBriefRecallWith(briefHome, in, briefTestPack(), briefTestNow, nil, nil)
	if len(again.Lessons) != 0 {
		t.Fatalf("control: no view must mean no lesson from the pack home: %+v", again.Lessons)
	}
}

func TestRuleChunksSplitALongRuleIntoSentenceGroups(t *testing.T) {
	long := "Before dispatch, read the limits on the routing host. Check the exact account, model, effort and windows and their freshness before trusting any of them. " +
		"On stale evidence refresh them first and read again. Missing windows stay unknown and are never guessed. Provider X: canceled (confirmed 11-23); send no work to it."
	chunks := ruleChunks(long)
	if len(chunks) < 2 {
		t.Fatalf("long rule not split: %q", chunks)
	}
	last := chunks[len(chunks)-1]
	if !strings.Contains(last, "Provider X: canceled") {
		t.Fatalf("last sentence lost: %q", chunks)
	}
	for _, c := range chunks {
		if len(c) > ruleChunkBytes {
			t.Fatalf("chunk over %d bytes: %q", ruleChunkBytes, c)
		}
	}
	if got := ruleChunks("Short rule."); len(got) != 1 || got[0] != "Short rule." {
		t.Fatalf("short rule: %q", got)
	}
}

func TestMeaningAddsButNeverReplacesTheBestWordMatches(t *testing.T) {
	var docs []briefDoc
	sem := map[string]float64{}
	query := briefTokens("archive shelf backup")
	// Six word matches, best first; none is close in meaning.
	for i, name := range []string{"w1", "w2", "w3", "w4", "w5", "w6"} {
		docs = append(docs, briefDoc{key: name, title: strings.Repeat("archive shelf backup ", 6-i), text: "archive shelf backup"})
		sem[name] = 0.1
	}
	// Two items that share no word but match in meaning, and filler for
	// the meaning statistics.
	docs = append(docs, briefDoc{key: "m1", text: "copies need a checked second place"}, briefDoc{key: "m2", text: "nothing irreplaceable is lost"})
	sem["m1"], sem["m2"] = 0.95, 0.9
	for i := 0; i < 30; i++ {
		key := "f" + strings.Repeat("x", i+1)
		docs = append(docs, briefDoc{key: key, text: "unrelated filler " + key})
		sem[key] = 0.1 + float64(i%3)*0.01
	}
	opt := briefRank{minShared: 2, relative: 0.45, normalize: true}
	words := rankBriefDocs(docs, query, opt)
	if len(words) < 4 || words[0].key != "w1" {
		t.Fatalf("word ranking: %v", keysOf(words))
	}
	out, more := wordsFirstThenMeaning(docs, query, opt, sem, briefNoteMeaningGate, 6, 2, nil)
	got := keysOf(out)
	for _, k := range keysOf(words[:4]) {
		if !strings.Contains(strings.Join(got, ","), k) {
			t.Fatalf("word match %s lost its place: %v", k, got)
		}
	}
	if !strings.Contains(strings.Join(got, ","), "m1") || !strings.Contains(strings.Join(got, ","), "m2") {
		t.Fatalf("meaning matches not added: %v", got)
	}
	if len(out) != 6 || more < 1 {
		t.Fatalf("limit 6 with more left: %v more %d", got, more)
	}
	// Without meaning it is the word ranking alone.
	plain, _ := wordsFirstThenMeaning(docs, query, opt, nil, briefNoteMeaningGate, 6, 2, nil)
	if strings.Join(keysOf(plain), ",") != strings.Join(keysOf(words[:6]), ",") {
		t.Fatalf("meaning off must equal the word ranking: %v vs %v", keysOf(plain), keysOf(words))
	}
}

func keysOf(docs []briefDoc) []string {
	out := make([]string, 0, len(docs))
	for _, d := range docs {
		out = append(out, d.key)
	}
	return out
}
