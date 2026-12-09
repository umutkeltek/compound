package contract

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
)

func noteFiles(notes []BriefNote) string {
	out := make([]string, 0, len(notes))
	for _, n := range notes {
		out = append(out, n.File)
	}
	return strings.Join(out, ",")
}

func TestACutBriefKeepsTheNotesTheCombinedRankingPutsFirst(t *testing.T) {
	embedder := httptest.NewServer(http.HandlerFunc(conceptEmbedder{concepts: meaningTestConcepts}.handler))
	defer embedder.Close()
	home, notes := meaningTestHome(t, embedder.URL)
	wordMatch, secondWordMatch, wordMatchCloseInMeaning := "acme", "acme-bb", "acme-ship-rule"
	writeNote(t, notes, wordMatch+".md", wordMatch, wordMatch, "")
	writeNote(t, notes, secondWordMatch+".md", secondWordMatch, secondWordMatch+" bb", "")
	writeNote(t, notes, wordMatchCloseInMeaning+".md", wordMatchCloseInMeaning, wordMatchCloseInMeaning+" ship", "")
	meaningMatch, secondMeaningMatch := "ship-checklist", "submission-log"
	writeNote(t, notes, meaningMatch+".md", meaningMatch, "the shipping checklist", "")
	writeNote(t, notes, secondMeaningMatch+".md", secondMeaningMatch, "the submission log", "")
	for i := 0; i < 44; i++ {
		name := fmt.Sprintf("filler-%02d", i)
		writeNote(t, notes, name+".md", name, "filler note "+strings.TrimPrefix(name, "filler-"), "")
	}
	buildMeaningIndex(t, home)
	in := Input{Cwd: "/nonexistent/checkout", Task: "prepare the next Acme release"}
	meaning := StartOrientBriefMeaning(home, in)
	recall := LoadOrientBriefRecallWith(home, in, briefTestPack(), briefTestNow, nil, meaning)
	if recall.MeaningOff != "" {
		t.Fatalf("fixture, meaning match must be on: %s", recall.MeaningOff)
	}
	chosen := strings.Split(noteFiles(recall.Notes), ",")
	sort.Strings(chosen)
	if got := strings.Join(chosen, ","); got != "acme-bb.md,acme-ship-rule.md,acme.md,ship-checklist.md,submission-log.md" {
		t.Fatalf("fixture, five notes chosen:\n%s\nmore %d", noteFiles(recall.Notes), recall.More)
	}
	for i := 0; i < 30; i++ {
		recall.Lessons = append(recall.Lessons, BriefMemoryItem{Ref: fmt.Sprintf("claim_%02d", i), Text: "filler lesson " + strings.Repeat("w", 200)})
	}
	out, served := RenderOrientBriefServed(OrientBriefInput{HomePath: home, Input: in, Pack: briefTestPack(), Now: briefTestNow, Recall: &recall})
	if len(out) > OrientBriefMaxBytes {
		t.Fatalf("cap: %d bytes", len(out))
	}
	if got, want := noteFiles(served.Notes), "acme-ship-rule.md,acme.md,ship-checklist.md"; got != want {
		notesAt := strings.Index(out, "Notes for this task")
		t.Fatalf("the size cap drops the last note of the list first, so a brief cut to three notes keeps the top of the word plus meaning ranking"+
			" (the word match that is close in meaning, the best word match, a meaning match), not the second word match:"+
			"\n got %s\nwant %s\nbrief notes:\n%s", got, want, out[notesAt:])
	}
}

func TestTheNoteListEndsWhereTheRankingEnds(t *testing.T) {
	var docs []briefDoc
	sem := map[string]float64{}
	query := briefTokens("archive shelf backup")
	for _, d := range []struct{ key, title, text string }{
		{"w1", "archive shelf backup", "archive shelf backup"},
		{"w2", "archive shelf backup w2", "archive shelf backup"},
		{"rule", "archive shelf backup rule", "archive shelf backup rule"},
		{"w4", "archive shelf backup w4 more words", "archive shelf backup w4 more words again"},
	} {
		docs = append(docs, briefDoc{key: d.key, title: d.title, text: d.text})
		sem[d.key] = 0.1
	}
	sem["rule"] = 0.4
	docs = append(docs,
		briefDoc{key: "m1", text: "copies need a checked second place"},
		briefDoc{key: "m2", text: "nothing irreplaceable is lost"})
	sem["m1"], sem["m2"] = 0.4, 0.4
	for i := 0; i < 60; i++ {
		key := "f" + strings.Repeat("x", i+1)
		docs = append(docs, briefDoc{key: key, text: "unrelated filler " + key})
		sem[key] = 0.1 + float64(i%3)*0.05
	}
	opt := briefRank{minShared: 2, relative: 0.45, normalize: true}
	words := rankBriefDocs(docs, query, opt)
	withMeaning := opt
	withMeaning.sem, withMeaning.semGate = sem, briefNoteMeaningGate
	hybrid := rankBriefDocs(docs, query, withMeaning)
	if got := strings.Join(keysOf(words), ","); got != "w1,w2,rule,w4" {
		t.Fatalf("fixture, word ranking: %s", got)
	}
	if got := strings.Join(keysOf(hybrid), ","); got != "rule,w1,w2,m1,m2" {
		t.Fatalf("fixture, word plus meaning ranking: %s", got)
	}
	alternated, alternatedMore := wordsFirstThenMeaning(docs, query, opt, sem, briefNoteMeaningGate, 6, 2, nil)
	if got := strings.Join(keysOf(alternated), ","); got != "w1,m1,w2,m2,rule,w4" {
		t.Fatalf("decisions and lessons keep the alternated order: %s", got)
	}
	ranked, more := notesBestFirst(docs, query, opt, sem, briefNoteMeaningGate, 6, 2, nil)
	got := strings.Join(keysOf(ranked), ",")
	sorted := append([]string(nil), keysOf(ranked)...)
	sort.Strings(sorted)
	want := append([]string(nil), keysOf(alternated)...)
	sort.Strings(want)
	if strings.Join(sorted, ",") != strings.Join(want, ",") || more != alternatedMore {
		t.Fatalf("the order may change, the choice may not:\n got %s more %d\n alt %s more %d", got, more, strings.Join(keysOf(alternated), ","), alternatedMore)
	}
	if got != "rule,w1,w2,m1,m2,w4" {
		t.Fatalf("notes best first by the ranking that kept them, the word plus meaning ranking's notes in its order then the notes only the word ranking kept: %s", got)
	}
	inRanked := map[string]bool{}
	for _, k := range keysOf(ranked) {
		inRanked[k] = true
	}
	inHybrid := map[string]bool{}
	for _, d := range hybrid {
		inHybrid[d.key] = true
	}
	var order []string
	for _, d := range hybrid {
		if inRanked[d.key] {
			order = append(order, d.key)
		}
	}
	for _, d := range words {
		if inRanked[d.key] && !inHybrid[d.key] {
			order = append(order, d.key)
		}
	}
	if strings.Join(order, ",") != got {
		t.Fatalf("every note in the place its ranking gives it: %s", strings.Join(order, ","))
	}
	plain, _ := notesBestFirst(docs, query, opt, nil, briefNoteMeaningGate, 6, 2, nil)
	if strings.Join(keysOf(plain), ",") != strings.Join(keysOf(words), ",") {
		t.Fatalf("meaning off must equal the word ranking: %v", keysOf(plain))
	}
}
