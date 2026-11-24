package contract

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// pickerServer is a chat server double: it records every request body and
// answers with the handler's reply to the user message.
type pickerServer struct {
	mu     sync.Mutex
	bodies []string
	reply  func(w http.ResponseWriter, r *http.Request, user string)
}

func (p *pickerServer) handler(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	p.mu.Lock()
	p.bodies = append(p.bodies, string(raw))
	p.mu.Unlock()
	var req pickerRequest
	_ = json.Unmarshal(raw, &req)
	user := ""
	if len(req.Messages) == 2 {
		user = req.Messages[1].Content
	}
	p.reply(w, r, user)
}

func (p *pickerServer) requests() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.bodies...)
}

// answerPick writes a chat answer whose content is the given text.
func answerPick(w http.ResponseWriter, content string) {
	_ = json.NewEncoder(w).Encode(map[string]any{"choices": []map[string]any{{"message": map[string]string{"role": "assistant", "content": content}}}})
}

// lineNumber is the number the request gave the note file, or 0.
func lineNumber(user, file string) int {
	for _, line := range strings.Split(user, "\n") {
		var n int
		var rest string
		if _, err := fmt.Sscanf(line, "%d. %s", &n, &rest); err == nil && strings.TrimSuffix(rest, ":") == file {
			return n
		}
	}
	return 0
}

// pickerTestHome is meaningTestHome with a picker section and notes: one
// that matches "prepare the next Acme release" by words and meaning, a trap
// note that matches neither, and unrelated filler. Every body holds a
// marker that must never leave the machine.
func pickerTestHome(t *testing.T, embedderURL, picker string) (home, notes string) {
	t.Helper()
	home, notes = meaningTestHome(t, embedderURL)
	writeNote(t, notes, "acme-release-steps.md", "acme-release-steps", "acme release steps: bump the build and run the tests", "BODY-MARKER-steps")
	writeNote(t, notes, "upload-replace-trap.md", "upload-replace-trap", "the replace flag deletes old frames before the new upload succeeds", "BODY-MARKER-trap")
	for i, name := range []string{"theme-colors", "font-cache", "lamp-timer", "garden-hose", "bike-chain", "tea-kettle", "desk-lamp", "door-bell"} {
		writeNote(t, notes, name+".md", name, strings.Repeat("x", i+1)+" "+name+" unrelated notes about "+name, "BODY-MARKER-"+name)
	}
	setPickerSection(t, home, picker)
	return home, notes
}

// setPickerSection replaces the picker section of the home's config ("" removes it).
func setPickerSection(t *testing.T, home, picker string) {
	t.Helper()
	path := filepath.Join(home, MemoryNotesRelPath)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if i := strings.Index(text, "picker:\n"); i >= 0 {
		text = text[:i]
	}
	if picker != "" {
		text += "picker:\n" + picker
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func pickerSection(url string, budgetMS int, extra string) string {
	return fmt.Sprintf("  base_url: %s/v1\n  model: picker-test\n  budget_ms: %d\n  effort: none\n%s", url, budgetMS, extra)
}

var pickerTestInput = Input{Cwd: "/nonexistent/checkout", Task: "prepare the next Acme release"}

func renderPickerBrief(home string) string {
	return RenderOrientBrief(OrientBriefInput{HomePath: home, Input: pickerTestInput, Pack: briefTestPack(), Now: briefTestNow, Meaning: StartOrientBriefMeaning(home, pickerTestInput)})
}

func TestNotePickerAddsItsPicksAfterTheNotesWordsAndMeaningChose(t *testing.T) {
	embedder := httptest.NewServer(http.HandlerFunc(conceptEmbedder{concepts: meaningTestConcepts}.handler))
	defer embedder.Close()
	picker := &pickerServer{reply: func(w http.ResponseWriter, r *http.Request, user string) {
		// The trap first, then the word-matched note (already placed).
		answerPick(w, fmt.Sprintf(`{"pick":[%d,%d]}`, lineNumber(user, "upload-replace-trap.md"), lineNumber(user, "acme-release-steps.md")))
	}}
	srv := httptest.NewServer(http.HandlerFunc(picker.handler))
	defer srv.Close()
	home, _ := pickerTestHome(t, embedder.URL, "")
	buildMeaningIndex(t, home)

	plain := renderPickerBrief(home)
	if !strings.Contains(plain, "acme-release-steps.md") || strings.Contains(plain, "upload-replace-trap.md") {
		t.Fatalf("control: words and meaning serve the steps note, not the trap:\n%s", plain)
	}
	setPickerSection(t, home, pickerSection(srv.URL, 2000, ""))
	out := renderPickerBrief(home)
	if len(picker.requests()) != 1 {
		t.Fatalf("want one picker request, got %d", len(picker.requests()))
	}
	steps, trap := strings.Index(out, "acme-release-steps.md"), strings.Index(out, "upload-replace-trap.md")
	if steps < 0 || trap < 0 || trap < steps {
		t.Fatalf("the word-matched note keeps its first place and the pick follows it:\n%s", out)
	}
	if strings.Contains(out, "Note picker off") {
		t.Fatalf("picker answered; no notice:\n%s", out)
	}
	// Only the notes section changed.
	if strings.Replace(out, "- upload-replace-trap.md: the replace flag deletes old frames before the new upload succeeds\n", "", 1) != plain {
		t.Fatalf("the pick must be the only change:\n--- plain\n%s\n--- picked\n%s", plain, out)
	}
}

func TestAddNotePicksKeepsEveryNoteAndFollowsThePickerOrder(t *testing.T) {
	var docs []briefDoc
	sem := map[string]float64{}
	query := briefTokens("archive shelf backup")
	for i, name := range []string{"w1", "w2", "w3", "w4", "w5", "w6"} {
		docs = append(docs, briefDoc{key: name, title: strings.Repeat("archive shelf backup ", 6-i), text: "archive shelf backup"})
		sem[name] = 0.1
	}
	docs = append(docs, briefDoc{key: "m1", text: "copies need a checked second place"}, briefDoc{key: "m2", text: "nothing irreplaceable is lost"})
	sem["m1"], sem["m2"] = 0.95, 0.9
	for i := 0; i < 30; i++ {
		key := "f" + strings.Repeat("x", i+1)
		docs = append(docs, briefDoc{key: key, text: "unrelated filler " + key})
		sem[key] = 0.1 + float64(i%3)*0.01
	}
	opt := briefRank{minShared: 2, relative: 0.45, normalize: true}
	ranked, _ := wordsFirstThenMeaning(docs, query, opt, sem, briefNoteMeaningGate, 6, 2, nil)
	if got := strings.Join(keysOf(ranked), ","); got != "w1,m1,w2,m2,w3,w4" {
		t.Fatalf("today's list: %s", got)
	}
	byKey := map[string]briefDoc{}
	for _, d := range docs {
		byKey[d.key] = d
	}
	// The picker leaves out a word note and a meaning note it was shown and
	// names three new ones: the first two new ones are added, in its order.
	picks := []briefDoc{byKey["fxx"], byKey["w2"], byKey["m2"], byKey["fxxx"], byKey["fx"]}
	if got := strings.Join(keysOf(addNotePicks(ranked, picks, pickerPlaces)), ","); got != "w1,m1,w2,m2,w3,w4,fxx,fxxx" {
		t.Fatalf("every note words and meaning chose keeps its place; picks follow in the picker's order: %s", got)
	}
	// Picks it already holds add nothing.
	if got := strings.Join(keysOf(addNotePicks(ranked, []briefDoc{byKey["m1"], byKey["w4"]}, pickerPlaces)), ","); got != "w1,m1,w2,m2,w3,w4" {
		t.Fatalf("known picks: %s", got)
	}
}

func TestNotePickerFailureLeavesTheNotesAndAddsOneLine(t *testing.T) {
	embedder := httptest.NewServer(http.HandlerFunc(conceptEmbedder{concepts: meaningTestConcepts}.handler))
	defer embedder.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dead := "http://" + ln.Addr().String()
	ln.Close()
	cases := []struct {
		name   string
		reply  func(w http.ResponseWriter, r *http.Request, user string)
		url    string
		notice string
	}{
		{name: "timeout", notice: "Note picker off (no answer within 200 ms); notes chosen by words and meaning.", reply: func(w http.ResponseWriter, r *http.Request, user string) {
			select {
			case <-time.After(3 * time.Second):
			case <-r.Context().Done():
			}
		}},
		{name: "refused", url: dead, notice: "Note picker off (picker unavailable); notes chosen by words and meaning."},
		{name: "status 500", notice: "Note picker off (picker answered HTTP 500); notes chosen by words and meaning.", reply: func(w http.ResponseWriter, r *http.Request, user string) {
			http.Error(w, "down", http.StatusInternalServerError)
		}},
		{name: "not a chat answer", notice: "Note picker off (unreadable answer); notes chosen by words and meaning.", reply: func(w http.ResponseWriter, r *http.Request, user string) {
			_, _ = io.WriteString(w, "<html>busy</html>")
		}},
		{name: "content not JSON", notice: "Note picker off (unreadable answer); notes chosen by words and meaning.", reply: func(w http.ResponseWriter, r *http.Request, user string) {
			answerPick(w, "the trap note, then the steps")
		}},
		{name: "number out of range", notice: "Note picker off (answer named a note it was not given); notes chosen by words and meaning.", reply: func(w http.ResponseWriter, r *http.Request, user string) {
			answerPick(w, `{"pick":[2,99]}`)
		}},
		{name: "number zero", notice: "Note picker off (answer named a note it was not given); notes chosen by words and meaning.", reply: func(w http.ResponseWriter, r *http.Request, user string) {
			answerPick(w, `{"pick":[0]}`)
		}},
		{name: "duplicate number", notice: "Note picker off (answer named a note twice); notes chosen by words and meaning.", reply: func(w http.ResponseWriter, r *http.Request, user string) {
			n := lineNumber(user, "upload-replace-trap.md")
			answerPick(w, fmt.Sprintf(`{"pick":[%d,%d]}`, n, n))
		}},
		{name: "empty pick", notice: "Note picker off (empty answer); notes chosen by words and meaning.", reply: func(w http.ResponseWriter, r *http.Request, user string) {
			answerPick(w, `{"pick":[]}`)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			url := tc.url
			if tc.reply != nil {
				srv := httptest.NewServer(http.HandlerFunc((&pickerServer{reply: tc.reply}).handler))
				defer srv.Close()
				url = srv.URL
			}
			home, _ := pickerTestHome(t, embedder.URL, "")
			buildMeaningIndex(t, home)
			plain := renderPickerBrief(home)
			setPickerSection(t, home, pickerSection(url, 200, ""))
			started := time.Now()
			out := renderPickerBrief(home)
			if elapsed := time.Since(started); elapsed > 1500*time.Millisecond {
				t.Fatalf("brief took %s with a 200 ms picker budget", elapsed)
			}
			if strings.Count(out, "Note picker off") != 1 || !strings.Contains(out, "- "+tc.notice+"\n") {
				t.Fatalf("want exactly the notice %q:\n%s", tc.notice, out)
			}
			if strings.Replace(out, "- "+tc.notice+"\n", "", 1) != plain {
				t.Fatalf("the brief must be the picker-off brief plus the notice:\n--- off\n%s\n--- failed picker\n%s", plain, out)
			}
		})
	}
}

func TestNotePickerNeverSeesAPersonalNoteOrANoteBody(t *testing.T) {
	embedder := httptest.NewServer(http.HandlerFunc(conceptEmbedder{concepts: meaningTestConcepts}.handler))
	defer embedder.Close()
	picker := &pickerServer{reply: func(w http.ResponseWriter, r *http.Request, user string) { answerPick(w, `{"pick":[1]}`) }}
	srv := httptest.NewServer(http.HandlerFunc(picker.handler))
	defer srv.Close()
	home, notes := pickerTestHome(t, embedder.URL, pickerSection(srv.URL, 2000, ""))
	// Two personal notes, top-level and under metadata, that match the task
	// by words and by meaning: the best candidates there are.
	personal := map[string]string{
		"owner-release-habits.md": "---\nname: owner-release-habits\ndescription: acme release habits of the owner and his release days\ntype: user\n---\nBODY-MARKER-owner-a\n",
		"owner-ship-days.md":      "---\nname: owner-ship-days\ndescription: the owner ships acme release builds on quiet days\nmetadata:\n  node_type: memory\n  type: user\n---\nBODY-MARKER-owner-b\n",
	}
	for file, text := range personal {
		if err := os.WriteFile(filepath.Join(notes, file), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	buildMeaningIndex(t, home)
	out := renderPickerBrief(home)
	sent := picker.requests()
	if len(sent) != 1 {
		t.Fatalf("want one picker request, got %d:\n%s", len(sent), out)
	}
	for _, secret := range []string{"owner-release-habits", "owner-ship-days", "habits of the owner", "ships acme release builds", "BODY-MARKER"} {
		if strings.Contains(sent[0], secret) {
			t.Fatalf("request carried %q:\n%s", secret, sent[0])
		}
	}
	if !strings.Contains(sent[0], "acme-release-steps.md: acme release steps") || !strings.Contains(sent[0], "TASK: prepare the next Acme release") {
		t.Fatalf("request lacks the task or a candidate line:\n%s", sent[0])
	}
	// The ranking without the picker may still show a personal note.
	if !strings.Contains(out, "owner-release-habits.md") {
		t.Fatalf("a personal note that matches stays in the brief:\n%s", out)
	}
}

func TestNotePickerCandidatesAreCapped(t *testing.T) {
	embedder := httptest.NewServer(http.HandlerFunc(conceptEmbedder{concepts: meaningTestConcepts}.handler))
	defer embedder.Close()
	picker := &pickerServer{reply: func(w http.ResponseWriter, r *http.Request, user string) { answerPick(w, `{"pick":[1]}`) }}
	srv := httptest.NewServer(http.HandlerFunc(picker.handler))
	defer srv.Close()
	home, notes := pickerTestHome(t, embedder.URL, "")
	for i := 0; i < 60; i++ {
		name := fmt.Sprintf("filler-%02d", i)
		writeNote(t, notes, name+".md", name, strings.Repeat("y", i%13+1)+" more unrelated notes "+name, "BODY-MARKER-"+name)
	}
	buildMeaningIndex(t, home)
	numbered := regexp.MustCompile(`(?m)^\d+\. `)
	for _, tc := range []struct {
		extra string
		want  int
	}{{"", 30}, {"  candidates: 5\n", 5}, {"  candidates: 100\n", 40}} {
		setPickerSection(t, home, pickerSection(srv.URL, 2000, tc.extra))
		before := len(picker.requests())
		renderPickerBrief(home)
		sent := picker.requests()
		if len(sent) != before+1 {
			t.Fatalf("%q: no picker request", tc.extra)
		}
		var req pickerRequest
		if err := json.Unmarshal([]byte(sent[len(sent)-1]), &req); err != nil || len(req.Messages) != 2 {
			t.Fatalf("request: %v", err)
		}
		if got := len(numbered.FindAllString(req.Messages[1].Content, -1)); got != tc.want {
			t.Fatalf("%q: %d candidates sent, want %d", tc.extra, got, tc.want)
		}
		if !strings.Contains(req.Messages[0].Content, fmt.Sprintf("Below are %d notes", tc.want)) {
			t.Fatalf("system prompt must count the notes sent:\n%s", req.Messages[0].Content)
		}
		if req.ReasoningEffort != "none" || req.ResponseFormat["type"] != "json_object" {
			t.Fatalf("request options: %+v", req)
		}
		if strings.Contains(sent[len(sent)-1], "BODY-MARKER") {
			t.Fatalf("a note body left the machine:\n%s", sent[len(sent)-1])
		}
	}
}

func TestNoPickerSectionMakesNoRequestAndChangesNothing(t *testing.T) {
	embedder := httptest.NewServer(http.HandlerFunc(conceptEmbedder{concepts: meaningTestConcepts}.handler))
	defer embedder.Close()
	picker := &pickerServer{reply: func(w http.ResponseWriter, r *http.Request, user string) {
		answerPick(w, fmt.Sprintf(`{"pick":[%d]}`, lineNumber(user, "upload-replace-trap.md")))
	}}
	srv := httptest.NewServer(http.HandlerFunc(picker.handler))
	defer srv.Close()
	home, _ := pickerTestHome(t, embedder.URL, "")
	buildMeaningIndex(t, home)
	plain := renderPickerBrief(home)
	if len(picker.requests()) != 0 || strings.Contains(plain, "picker") {
		t.Fatalf("no picker section: no request, no picker line:\n%s", plain)
	}
	// A picker section without meaning match for this brief (no query
	// vector started) is not used either, and the brief is the same.
	setPickerSection(t, home, pickerSection(srv.URL, 2000, ""))
	wordsOnly := RenderOrientBrief(OrientBriefInput{HomePath: home, Input: pickerTestInput, Pack: briefTestPack(), Now: briefTestNow})
	setPickerSection(t, home, "")
	wordsOnlyPlain := RenderOrientBrief(OrientBriefInput{HomePath: home, Input: pickerTestInput, Pack: briefTestPack(), Now: briefTestNow})
	if len(picker.requests()) != 0 || wordsOnly != wordsOnlyPlain {
		t.Fatalf("picker without meaning match must not run (%d requests):\n%s", len(picker.requests()), wordsOnly)
	}
}

func TestFitPickedNotesKeepsTheNotesShownBeforeAtTheCap(t *testing.T) {
	note := func(file string, size int) BriefNote {
		return BriefNote{Dir: "/notes", File: file, Line: strings.Repeat("x", size)}
	}
	w1, w2, p1, p2 := note("w1.md", 10), note("w2.md", 10), note("p1.md", 100), note("p2.md", 10)
	fits := func(list []BriefNote) bool {
		n := 0
		for _, b := range list {
			n += len(b.Line)
		}
		return n <= 35
	}
	got := fitPickedNotes([]BriefNote{w1, p1, w2, p2}, []BriefNote{w1, note("m1.md", 10), w2}, fits)
	var files []string
	for _, n := range got {
		files = append(files, n.File)
	}
	if strings.Join(files, ",") != "w1.md,w2.md,p2.md" {
		t.Fatalf("a note shown before stays; a long pick gives way: %v", files)
	}
}

// At the size cap, picked notes that are longer than the ones they replace
// take room from notes only: every memory line stays as without the picker.
func TestPickedNotesNeverPushOutAMemoryLine(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	var facts []string
	for i := 0; i < 5; i++ {
		facts = append(facts, fmt.Sprintf("fact %d %s", i, strings.Repeat("f", 280)))
	}
	writeRepoBriefs(t, home, RepoBriefs{GeneratedAt: briefTestNow.Format(time.RFC3339), Briefs: []RepoBrief{{RepoRoot: repo, Title: "Example", Lines: facts}}})
	recall := OrientBriefRecall{}
	for i := 0; i < 3; i++ {
		recall.Decisions = append(recall.Decisions, BriefMemoryItem{Ref: fmt.Sprintf("d%d", i), Text: strings.Repeat("decision words ", 30)})
		recall.Rules = append(recall.Rules, BriefMemoryItem{Ref: "rule", Text: strings.Repeat("rule words ", 38)})
		recall.Lessons = append(recall.Lessons, BriefMemoryItem{Ref: fmt.Sprintf("claim_%d", i), Text: strings.Repeat("lesson words ", 22)})
	}
	var short, long []BriefNote
	for i := 0; i < 6; i++ {
		short = append(short, BriefNote{Dir: "/notes", File: fmt.Sprintf("short-%d.md", i), Line: "short"})
		long = append(long, BriefNote{Dir: "/notes", File: fmt.Sprintf("long-%d.md", i), Line: strings.Repeat("long ", 40)})
	}
	in := Input{Cwd: repo, Task: "example task"}
	base := recall
	base.Notes = short
	picked := recall
	picked.Notes, picked.NotesBeforePicker = long, short
	render := func(r OrientBriefRecall) string {
		return RenderOrientBrief(OrientBriefInput{HomePath: home, Input: in, Pack: briefTestPack(), Now: briefTestNow, Recall: &r})
	}
	plain, withPicks := render(base), render(picked)
	memoryOf := func(brief string) string {
		start := strings.Index(brief, "Memory")
		end := strings.Index(brief, orientBriefNotesHeader)
		if start < 0 || end < start {
			t.Fatalf("no memory or notes section:\n%s", brief)
		}
		return brief[start:end]
	}
	if memoryOf(plain) != memoryOf(withPicks) {
		t.Fatalf("memory lines changed:\n--- before\n%s\n--- with picks\n%s", memoryOf(plain), memoryOf(withPicks))
	}
	if strings.Count(memoryOf(plain), "- Lesson:") != 3 {
		t.Fatalf("test setup: all three lessons fit without the picker:\n%s", plain)
	}
	if !strings.Contains(withPicks, "long-0.md") || strings.Contains(withPicks, "long-5.md") || len(withPicks) > OrientBriefMaxBytes {
		t.Fatalf("picked notes fit the room left, best first, under the cap (%d bytes):\n%s", len(withPicks), withPicks)
	}
}
