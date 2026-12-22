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
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// pickerServer is a chat server double: it records every request and
// answers with the handler's reply.
type pickerServer struct {
	mu          sync.Mutex
	requests    []pickerRequest
	bodies      []string
	inFlight    int
	maxInFlight int
	reply       func(w http.ResponseWriter, r *http.Request)
	part        func(names []string, w http.ResponseWriter, r *http.Request)
}

func (p *pickerServer) handler(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var req pickerRequest
	_ = json.Unmarshal(raw, &req)
	p.mu.Lock()
	p.bodies = append(p.bodies, string(raw))
	p.requests = append(p.requests, req)
	p.inFlight++
	p.maxInFlight = max(p.maxInFlight, p.inFlight)
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		p.inFlight--
		p.mu.Unlock()
	}()
	if p.part != nil {
		p.part(pickerPartNames(req), w, r)
		return
	}
	p.reply(w, r)
}

func pickerPartNames(req pickerRequest) []string {
	if len(req.Messages) == 0 {
		return nil
	}
	_, index, _ := strings.Cut(req.Messages[0].Content, "NOTE INDEX\n")
	var names []string
	for _, line := range strings.Split(index, "\n") {
		names = append(names, strings.SplitN(line, ": ", 2)[0])
	}
	return names
}

func (p *pickerServer) sent() ([]pickerRequest, []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]pickerRequest(nil), p.requests...), append([]string(nil), p.bodies...)
}

// answerPick writes a chat answer whose content is the given text.
func answerPick(w http.ResponseWriter, content string) {
	_ = json.NewEncoder(w).Encode(map[string]any{"choices": []map[string]any{{"message": map[string]string{"role": "assistant", "content": content}}}})
}

func answerNames(names ...string) func(w http.ResponseWriter, r *http.Request) {
	raw, _ := json.Marshal(map[string][]string{"pick": names})
	return func(w http.ResponseWriter, r *http.Request) { answerPick(w, string(raw)) }
}

const pickerTrapLine = "- upload-replace-trap.md: the replace flag deletes old frames before the new upload succeeds\n"

// pickerTestHome is meaningTestHome with notes: one that matches "prepare
// the next Acme release" by words and meaning, a trap note that matches
// neither, and unrelated filler. Every body holds a marker that must never
// leave the machine. The notes are written out of name order.
func pickerTestHome(t *testing.T, embedderURL, picker string) (home, notes string) {
	t.Helper()
	home, notes = meaningTestHome(t, embedderURL)
	fillers := []string{"theme-colors", "font-cache", "lamp-timer", "garden-hose", "bike-chain", "tea-kettle", "desk-lamp", "door-bell"}
	for i, name := range fillers {
		writeNote(t, notes, name+".md", name, strings.Repeat("x", i+1)+" "+name+" unrelated notes about "+name, "BODY-MARKER-"+name)
		if i == 3 {
			writeNote(t, notes, "upload-replace-trap.md", "upload-replace-trap", "the replace flag deletes old frames before the new upload succeeds", "BODY-MARKER-trap")
			writeNote(t, notes, "acme-release-steps.md", "acme-release-steps", "acme release steps: bump the build and run the tests", "BODY-MARKER-steps")
		}
	}
	setPickerSection(t, home, picker)
	return home, notes
}

// pickerTestNonPersonal is how many notes pickerTestHome writes.
const pickerTestNonPersonal = 10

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

// renderPickerBrief renders the brief the way `orient --brief` does: the
// meaning query and the picker request started first.
func renderPickerBrief(home string, in Input) string {
	meaning := StartOrientBriefMeaning(home, in)
	picker := StartOrientBriefPicker(home, in)
	return RenderOrientBrief(OrientBriefInput{HomePath: home, Input: in, Pack: briefTestPack(), Now: briefTestNow, Meaning: meaning, Picker: picker})
}

// plainBrief is the brief with no picker request.
func plainBrief(home string, in Input) string {
	return RenderOrientBrief(OrientBriefInput{HomePath: home, Input: in, Pack: briefTestPack(), Now: briefTestNow, Meaning: StartOrientBriefMeaning(home, in)})
}

func TestNotePickerAddsItsPicksAfterTheNotesWordsAndMeaningChose(t *testing.T) {
	embedder := httptest.NewServer(http.HandlerFunc(conceptEmbedder{concepts: meaningTestConcepts}.handler))
	defer embedder.Close()
	picker := &pickerServer{reply: answerNames("upload-replace-trap.md", "acme-release-steps.md")}
	srv := httptest.NewServer(http.HandlerFunc(picker.handler))
	defer srv.Close()
	home, _ := pickerTestHome(t, embedder.URL, "")
	buildMeaningIndex(t, home)

	plain := plainBrief(home, pickerTestInput)
	if !strings.Contains(plain, "acme-release-steps.md") || strings.Contains(plain, "upload-replace-trap.md") {
		t.Fatalf("control: words and meaning serve the steps note, not the trap:\n%s", plain)
	}
	setPickerSection(t, home, pickerSection(srv.URL, 2000, ""))
	out := renderPickerBrief(home, pickerTestInput)
	reqs, _ := picker.sent()
	if len(reqs) != 1 {
		t.Fatalf("want one picker request, got %d", len(reqs))
	}
	req := reqs[0]
	if len(req.Messages) != 2 || req.Messages[0].Role != "system" || !strings.HasPrefix(req.Messages[0].Content, pickerInstruction(1)) {
		t.Fatalf("system message must hold the instruction, then the index: %+v", req.Messages)
	}
	if req.Messages[1].Content != "TASK: prepare the next Acme release" {
		t.Fatalf("user message must be the task alone: %q", req.Messages[1].Content)
	}
	if !strings.Contains(req.Messages[0].Content, "\nacme-release-steps.md: acme release steps: bump the build and run the tests\n") {
		t.Fatalf("index line missing:\n%s", req.Messages[0].Content)
	}
	if req.ReasoningEffort != "none" || req.ResponseFormat["type"] != "json_object" || req.Model != "picker-test" {
		t.Fatalf("request options: %+v", req)
	}
	steps, trap := strings.Index(out, "acme-release-steps.md"), strings.Index(out, "upload-replace-trap.md")
	if steps < 0 || trap < 0 || trap < steps {
		t.Fatalf("the word-matched note keeps its place and the pick follows it:\n%s", out)
	}
	if strings.Contains(out, "Note picker off") {
		t.Fatalf("picker answered; no notice:\n%s", out)
	}
	if strings.Replace(out, pickerTrapLine, "", 1) != plain {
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
	// The picker leaves out notes it was shown and names four new ones: the
	// first three new ones are added, in its order.
	picks := []briefDoc{byKey["fxx"], byKey["w2"], byKey["m2"], byKey["fxxx"], byKey["fx"], byKey["fxxxx"]}
	if got := strings.Join(keysOf(addNotePicks(ranked, picks, pickerPlaces)), ","); got != "w1,m1,w2,m2,w3,w4,fxx,fxxx,fx" {
		t.Fatalf("every note words and meaning chose keeps its place; picks follow in the picker's order: %s", got)
	}
	if got := strings.Join(keysOf(addNotePicks(ranked, []briefDoc{byKey["m1"], byKey["w4"]}, pickerPlaces)), ","); got != "w1,m1,w2,m2,w3,w4" {
		t.Fatalf("known picks add nothing: %s", got)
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
		name      string
		reply     func(w http.ResponseWriter, r *http.Request)
		url       string
		extra     string
		notice    string
		noRequest bool
	}{
		{name: "timeout", notice: "no answer within 200 ms", reply: func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-time.After(3 * time.Second):
			case <-r.Context().Done():
			}
		}},
		{name: "refused", url: dead, notice: "picker unavailable"},
		{name: "status 500", notice: "picker answered HTTP 500", reply: func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "down", http.StatusInternalServerError)
		}},
		{name: "not a chat answer", notice: "unreadable answer", reply: func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, "<html>busy</html>")
		}},
		{name: "content not JSON", notice: "unreadable answer", reply: func(w http.ResponseWriter, r *http.Request) {
			answerPick(w, "the trap note, then the steps")
		}},
		{name: "empty pick", notice: "empty answer", reply: answerNames()},
		{name: "only names it was not given", notice: "empty answer", reply: answerNames("no-such-note.md", "Upload-Replace-Trap.md", "upload-replace-trap")},
		{name: "numbers instead of names", notice: "empty answer", reply: func(w http.ResponseWriter, r *http.Request) {
			answerPick(w, `{"pick":[1,2]}`)
		}},
		{name: "index over the note limit", extra: "  candidates: 3\n", noRequest: true,
			notice: fmt.Sprintf("note index too large: %d notes, limit 3", pickerTestNonPersonal), reply: answerNames("upload-replace-trap.md")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			url := tc.url
			server := &pickerServer{reply: tc.reply}
			if tc.reply != nil {
				srv := httptest.NewServer(http.HandlerFunc(server.handler))
				defer srv.Close()
				url = srv.URL
			}
			home, _ := pickerTestHome(t, embedder.URL, "")
			buildMeaningIndex(t, home)
			plain := plainBrief(home, pickerTestInput)
			setPickerSection(t, home, pickerSection(url, 200, tc.extra))
			started := time.Now()
			out := renderPickerBrief(home, pickerTestInput)
			if elapsed := time.Since(started); elapsed > 1500*time.Millisecond {
				t.Fatalf("brief took %s with a 200 ms picker budget", elapsed)
			}
			line := "- " + pickerOffLine(tc.notice) + "\n"
			if strings.Count(out, "Note picker off") != 1 || !strings.Contains(out, line) {
				t.Fatalf("want exactly the notice %q:\n%s", line, out)
			}
			if strings.Replace(out, line, "", 1) != plain {
				t.Fatalf("the brief must be the picker-off brief plus the notice:\n--- off\n%s\n--- failed picker\n%s", plain, out)
			}
			if reqs, _ := server.sent(); tc.noRequest && len(reqs) != 0 {
				t.Fatalf("an index over the limit must not be sent, %d requests", len(reqs))
			}
		})
	}
}

func TestNotePickerDropsNamesItWasNotGiven(t *testing.T) {
	picker := &pickerServer{reply: answerNames("no-such-note.md", "owner-garden-days.md", "upload-replace-trap.md", "upload-replace-trap.md", "lamp-timer.MD")}
	srv := httptest.NewServer(http.HandlerFunc(picker.handler))
	defer srv.Close()
	home, notes := pickerTestHome(t, "", "")
	// A personal note the task does not match: never sent, so never pickable.
	personal := "---\nname: owner-garden-days\ndescription: the owner waters the garden on quiet days\ntype: user\n---\nBODY-MARKER-owner\n"
	if err := os.WriteFile(filepath.Join(notes, "owner-garden-days.md"), []byte(personal), 0o600); err != nil {
		t.Fatal(err)
	}
	plain := plainBrief(home, pickerTestInput)
	setPickerSection(t, home, pickerSection(srv.URL, 2000, ""))
	out := renderPickerBrief(home, pickerTestInput)
	if strings.Contains(out, "Note picker off") || strings.Contains(out, "owner-garden-days.md") || strings.Contains(out, "lamp-timer.md") {
		t.Fatalf("unknown, personal and misspelt names are dropped, the rest is used:\n%s", out)
	}
	if strings.Count(out, "upload-replace-trap.md") != 1 || strings.Replace(out, pickerTrapLine, "", 1) != plain {
		t.Fatalf("the one valid name is added once:\n--- plain\n%s\n--- picked\n%s", plain, out)
	}
}

func TestNotePickerNeverSeesAPersonalNoteOrANoteBody(t *testing.T) {
	embedder := httptest.NewServer(http.HandlerFunc(conceptEmbedder{concepts: meaningTestConcepts}.handler))
	defer embedder.Close()
	picker := &pickerServer{reply: answerNames("upload-replace-trap.md")}
	srv := httptest.NewServer(http.HandlerFunc(picker.handler))
	defer srv.Close()
	home, notes := pickerTestHome(t, embedder.URL, pickerSection(srv.URL, 2000, ""))
	// Two personal notes, top-level and under metadata, that match the task
	// by words and by meaning.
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
	out := renderPickerBrief(home, pickerTestInput)
	reqs, bodies := picker.sent()
	if len(reqs) != 1 {
		t.Fatalf("want one picker request, got %d:\n%s", len(reqs), out)
	}
	for _, secret := range []string{"owner-release-habits", "owner-ship-days", "habits of the owner", "ships acme release builds", "BODY-MARKER"} {
		if strings.Contains(bodies[0], secret) {
			t.Fatalf("request carried %q:\n%s", secret, bodies[0])
		}
	}
	// The whole index: every other note, not a shortlist.
	if got := strings.Count(reqs[0].Messages[0].Content, ".md: "); got != pickerTestNonPersonal {
		t.Fatalf("index has %d lines, want every one of the %d non-personal notes:\n%s", got, pickerTestNonPersonal, reqs[0].Messages[0].Content)
	}
	if !strings.Contains(out, "owner-release-habits.md") {
		t.Fatalf("a personal note that matches stays in the brief:\n%s", out)
	}
}

func TestNotePickerIndexIsTheSameForEveryTask(t *testing.T) {
	embedder := httptest.NewServer(http.HandlerFunc(conceptEmbedder{concepts: [][]string{{"release", "ship"}, {"garden", "hose", "water"}}}.handler))
	defer embedder.Close()
	picker := &pickerServer{reply: answerNames("tea-kettle.md")}
	srv := httptest.NewServer(http.HandlerFunc(picker.handler))
	defer srv.Close()
	home, _ := pickerTestHome(t, embedder.URL, pickerSection(srv.URL, 2000, ""))
	buildMeaningIndex(t, home)
	renderPickerBrief(home, pickerTestInput)
	renderPickerBrief(home, Input{Cwd: "/nonexistent/other", Task: "water the garden hose and fix its timer"})
	reqs, _ := picker.sent()
	if len(reqs) != 2 {
		t.Fatalf("want two requests, got %d", len(reqs))
	}
	if reqs[0].Messages[0].Content != reqs[1].Messages[0].Content {
		t.Fatalf("the index must not depend on the task:\n--- 1\n%s\n--- 2\n%s", reqs[0].Messages[0].Content, reqs[1].Messages[0].Content)
	}
	var names []string
	for _, line := range strings.Split(strings.TrimPrefix(reqs[0].Messages[0].Content, pickerInstruction(1)), "\n") {
		names = append(names, strings.SplitN(line, ": ", 2)[0])
	}
	if !sort.StringsAreSorted(names) || len(names) != pickerTestNonPersonal {
		t.Fatalf("index lines must be in file name order: %v", names)
	}
}

// A file name in two folders is listed once, for the first folder's note.
func TestNotePickerListsADuplicateFileNameOnce(t *testing.T) {
	picker := &pickerServer{reply: answerNames("shared-name.md")}
	srv := httptest.NewServer(http.HandlerFunc(picker.handler))
	defer srv.Close()
	home := t.TempDir()
	first, second := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	config := "dirs:\n  - " + first + "\n  - " + second + "\npicker:\n" + pickerSection(srv.URL, 2000, "")
	if err := os.WriteFile(filepath.Join(home, MemoryNotesRelPath), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	writeNote(t, second, "shared-name.md", "shared-name", "second copy about lamp wiring", "")
	writeNote(t, first, "shared-name.md", "shared-name", "first copy about lamp wiring", "")
	writeNote(t, second, "kettle.md", "kettle", "kettle scale removal", "")
	out := renderPickerBrief(home, pickerTestInput)
	reqs, _ := picker.sent()
	if len(reqs) != 1 {
		t.Fatalf("want one request, got %d", len(reqs))
	}
	index := reqs[0].Messages[0].Content
	if strings.Count(index, "shared-name.md: ") != 1 || !strings.Contains(index, "shared-name.md: first copy") || !strings.Contains(index, "kettle.md: ") {
		t.Fatalf("duplicate name listed once, for the first folder:\n%s", index)
	}
	if !strings.Contains(out, "shared-name.md: first copy") || strings.Contains(out, "second copy") {
		t.Fatalf("the pick is the first folder's note:\n%s", out)
	}
}

func TestNotePickerNeedsATaskText(t *testing.T) {
	picker := &pickerServer{reply: answerNames("upload-replace-trap.md")}
	srv := httptest.NewServer(http.HandlerFunc(picker.handler))
	defer srv.Close()
	home, _ := pickerTestHome(t, "", pickerSection(srv.URL, 2000, ""))
	for _, task := range []string{"", "   "} {
		in := Input{Cwd: "/nonexistent/checkout", Task: task}
		if p := StartOrientBriefPicker(home, in); p != nil {
			t.Fatalf("task %q: picker started", task)
		}
		renderPickerBrief(home, in)
	}
	// A picker started for one task is not used for a brief without one.
	started := StartOrientBriefPicker(home, pickerTestInput)
	out := RenderOrientBrief(OrientBriefInput{HomePath: home, Input: Input{Cwd: "/nonexistent/checkout"}, Pack: briefTestPack(), Now: briefTestNow, Picker: started})
	if strings.Contains(out, "upload-replace-trap.md") {
		t.Fatalf("no task text, no pick:\n%s", out)
	}
	time.Sleep(100 * time.Millisecond)
	if reqs, _ := picker.sent(); len(reqs) != 1 {
		t.Fatalf("only the start with a task may send a request, got %d", len(reqs))
	}
}

func TestNoPickerSectionMakesNoRequestAndChangesNothing(t *testing.T) {
	embedder := httptest.NewServer(http.HandlerFunc(conceptEmbedder{concepts: meaningTestConcepts}.handler))
	defer embedder.Close()
	home, _ := pickerTestHome(t, embedder.URL, "")
	buildMeaningIndex(t, home)
	if p := StartOrientBriefPicker(home, pickerTestInput); p != nil {
		t.Fatal("no picker section: nothing started")
	}
	if out, plain := renderPickerBrief(home, pickerTestInput), plainBrief(home, pickerTestInput); out != plain || strings.Contains(out, "picker") {
		t.Fatalf("no picker section must render the brief of before:\n--- with start\n%s\n--- without\n%s", out, plain)
	}
}

// The golden file is the brief the build before the note picker rendered for
// this fixture (meaning match on, no picker section), byte for byte.
func TestNotePickerOffBriefIsByteIdenticalToBefore(t *testing.T) {
	embedder := httptest.NewServer(http.HandlerFunc(conceptEmbedder{concepts: meaningTestConcepts}.handler))
	defer embedder.Close()
	want, err := os.ReadFile(filepath.Join("testdata", "orient_brief_picker_off.golden"))
	if err != nil {
		t.Fatal(err)
	}
	home, notes := pickerTestHome(t, embedder.URL, "")
	buildMeaningIndex(t, home)
	got := strings.ReplaceAll(renderPickerBrief(home, pickerTestInput), notes, "<notes>")
	if got != string(want) {
		t.Fatalf("picker off must render the brief of before:\n--- want\n%s\n--- got\n%s", want, got)
	}
}

func TestNotePickerRunsWithoutMeaningMatch(t *testing.T) {
	picker := &pickerServer{reply: answerNames("upload-replace-trap.md")}
	srv := httptest.NewServer(http.HandlerFunc(picker.handler))
	defer srv.Close()
	home, _ := pickerTestHome(t, "", "") // no meaning section
	plain := plainBrief(home, pickerTestInput)
	setPickerSection(t, home, pickerSection(srv.URL, 2000, ""))
	out := renderPickerBrief(home, pickerTestInput)
	if strings.Replace(out, pickerTrapLine, "", 1) != plain || !strings.Contains(out, pickerTrapLine) {
		t.Fatalf("with word match only the pick is still added:\n--- plain\n%s\n--- picked\n%s", plain, out)
	}
}

// The request starts with the brief and is waited on at the end, so a picker
// that answers while the rest of the brief is built costs no extra time.
func TestNotePickerOverlapsTheRestOfTheBrief(t *testing.T) {
	picker := &pickerServer{reply: func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(800 * time.Millisecond)
		answerNames("upload-replace-trap.md")(w, r)
	}}
	srv := httptest.NewServer(http.HandlerFunc(picker.handler))
	defer srv.Close()
	home, _ := pickerTestHome(t, "", pickerSection(srv.URL, 3000, ""))
	started := StartOrientBriefPicker(home, pickerTestInput)
	time.Sleep(900 * time.Millisecond) // the pack being built
	t0 := time.Now()
	out := RenderOrientBrief(OrientBriefInput{HomePath: home, Input: pickerTestInput, Pack: briefTestPack(), Now: briefTestNow, Picker: started})
	if elapsed := time.Since(t0); elapsed > 400*time.Millisecond {
		t.Fatalf("the brief waited %s for an answer that had arrived", elapsed)
	}
	if !strings.Contains(out, pickerTrapLine) {
		t.Fatalf("pick missing:\n%s", out)
	}
}

func TestPickerRequestOverTheByteLimitIsNotBuilt(t *testing.T) {
	var index []pickerEntry
	for i := 0; i < 1900; i++ {
		index = append(index, pickerEntry{name: fmt.Sprintf("note-%04d.md", i), key: fmt.Sprintf("/n/note-%04d.md", i), line: strings.Repeat("d", pickerDescriptionRunes)})
	}
	body, reason := buildPickerRequest(PickerConfig{BaseURL: "http://x", Model: "m"}, "a task", pickerInstruction(1), index)
	if body != nil || !strings.HasPrefix(reason, "note index too large: ") || !strings.HasSuffix(reason, fmt.Sprintf("bytes, limit %d", pickerMaxRequestBytes)) {
		t.Fatalf("over %d bytes: body %d bytes, reason %q", pickerMaxRequestBytes, len(body), reason)
	}
	body, reason = buildPickerRequest(PickerConfig{BaseURL: "http://x", Model: "m"}, "a task", pickerInstruction(1), index[:100])
	if body == nil || reason != "" {
		t.Fatalf("a small index is sent: %q", reason)
	}
	if _, reason = planPickerRequests(PickerConfig{BaseURL: "http://x", Model: "m", Candidates: 5000}, "a task", append(index, index[:200]...)); reason != "note index too large: 2100 notes, limit 2000" {
		t.Fatalf("hard note cap: %q", reason)
	}
	bodies, reason := planPickerRequests(PickerConfig{BaseURL: "http://x", Model: "m"}, "a task", index)
	if reason != "" || len(bodies) < 2 {
		t.Fatalf("an index over one request is sent in parts: %d parts, %q", len(bodies), reason)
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
	// m1 was in the list without the picker but the cap left it out: it
	// stays out even though it would fit; only picks take the room left.
	m1 := note("m1.md", 10)
	got := fitPickedNotes([]BriefNote{w1, m1, p1, w2, p2}, []BriefNote{w1, m1, w2}, []BriefNote{w1, w2}, fits)
	var files []string
	for _, n := range got {
		files = append(files, n.File)
	}
	if strings.Join(files, ",") != "w1.md,w2.md,p2.md" {
		t.Fatalf("a note shown before stays, a note cut before stays out, a long pick gives way: %v", files)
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
	if !strings.Contains(withPicks, "- long-0.md: ") || strings.Contains(withPicks, "- long-5.md: ") || len(withPicks) > OrientBriefMaxBytes {
		t.Fatalf("picked notes fit the room left, best first, under the cap (%d bytes):\n%s", len(withPicks), withPicks)
	}
}

func pickerTestEntries(sizes []int) []pickerEntry {
	var index []pickerEntry
	for i, size := range sizes {
		name := fmt.Sprintf("n-%04d.md", i)
		index = append(index, pickerEntry{name: name, key: "/n/" + name, line: strings.Repeat("d", size)})
	}
	return index
}

func pickerEntryBytes(entries []pickerEntry) int {
	n := 0
	for _, e := range entries {
		n += len(e.name) + 2 + len(e.line) + 1
	}
	return n
}

func TestSplitPickerIndexMakesNearEqualRunsInOrder(t *testing.T) {
	sizesOf := func(n int, size func(i int) int) []int {
		var out []int
		for i := 0; i < n; i++ {
			out = append(out, size(i))
		}
		return out
	}
	cases := []struct {
		name      string
		sizes     []int
		partBytes int
	}{
		{name: "small index is one part", sizes: sizesOf(10, func(int) int { return 50 }), partBytes: 8000},
		{name: "exactly one part", sizes: sizesOf(50, func(int) int { return 145 }), partBytes: 8000},
		{name: "equal lines", sizes: sizesOf(120, func(int) int { return 137 }), partBytes: 8000},
		{name: "varied lines", sizes: sizesOf(700, func(i int) int { return 20 + (i*37)%180 }), partBytes: 8000},
		{name: "just over one part", sizes: sizesOf(83, func(int) int { return 85 }), partBytes: 8000},
		{name: "default part size", sizes: sizesOf(666, func(i int) int { return 120 + (i*53)%100 }), partBytes: pickerPartBytes},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			index := pickerTestEntries(tc.sizes)
			total := pickerEntryBytes(index)
			want := (total + tc.partBytes - 1) / tc.partBytes
			parts := splitPickerIndex(index, tc.partBytes)
			if len(parts) != want {
				t.Fatalf("%d bytes in parts of %d: %d parts, want %d", total, tc.partBytes, len(parts), want)
			}
			var joined []string
			longest := 0
			for _, e := range index {
				longest = max(longest, pickerEntryBytes([]pickerEntry{e}))
			}
			for i, part := range parts {
				if len(part) == 0 {
					t.Fatalf("part %d is empty", i)
				}
				if size, target := pickerEntryBytes(part), total/want; size < target-longest || size > target+longest {
					t.Fatalf("part %d holds %d bytes, want %d within %d: sizes %v", i, size, target, longest, pickerPartSizes(parts))
				}
				for _, e := range part {
					joined = append(joined, e.name)
				}
			}
			var names []string
			for _, e := range index {
				names = append(names, e.name)
			}
			if strings.Join(joined, ",") != strings.Join(names, ",") {
				t.Fatalf("every entry once, in index order")
			}
		})
	}
}

func pickerPartSizes(parts [][]pickerEntry) []int {
	var sizes []int
	for _, p := range parts {
		sizes = append(sizes, pickerEntryBytes(p))
	}
	return sizes
}

func TestPickerPartLimitHasADefaultAndBounds(t *testing.T) {
	for _, tc := range []struct{ set, want int }{
		{0, pickerPartBytes}, {-5, pickerPartBytes}, {100, 8000}, {8000, 8000}, {50000, 50000},
		{pickerMaxRequestBytes / 2, pickerMaxRequestBytes / 2}, {10 << 20, pickerMaxRequestBytes / 2},
	} {
		if got := (PickerConfig{PartBytes: tc.set}).PartLimit(); got != tc.want {
			t.Fatalf("part_bytes %d: limit %d, want %d", tc.set, got, tc.want)
		}
	}
}

func TestPlanPickerRequestsSendsOneRequestPerPartUpToEight(t *testing.T) {
	cfg := PickerConfig{BaseURL: "http://x", Model: "small-model", PartBytes: 8000}
	cases := []struct {
		name   string
		notes  int
		parts  int
		reason string
	}{
		{name: "one part", notes: 60, parts: 1},
		{name: "eight parts", notes: 550, parts: 8},
		{name: "ten parts are refused", notes: 700, reason: "note index too large: 10 parts, limit 8"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sizes := make([]int, tc.notes)
			for i := range sizes {
				sizes[i] = 100
			}
			bodies, reason := planPickerRequests(cfg, "a task", pickerTestEntries(sizes))
			if reason != tc.reason || len(bodies) != tc.parts {
				t.Fatalf("%d parts, reason %q; want %d parts, reason %q", len(bodies), reason, tc.parts, tc.reason)
			}
			for _, body := range bodies {
				var req pickerRequest
				if err := json.Unmarshal(body, &req); err != nil {
					t.Fatal(err)
				}
				if !strings.HasPrefix(req.Messages[0].Content, pickerInstruction(tc.parts)) {
					t.Fatalf("each request holds the instruction for %d parts:\n%s", tc.parts, req.Messages[0].Content)
				}
			}
		})
	}
}

func TestPickerInstructionAsksForScoresPerPart(t *testing.T) {
	parts := "An agent is about to start a task for the owner of a small software company. Below is ONE PART of the index of the company memory: one line per note (file name: one-line summary). Pick at most 4 notes from this part that the agent must read BEFORE acting: the ones whose rule, trap or decision would change what the agent does on this task. Prefer a note that prevents a costly mistake over a note that is merely about the same topic. A summary that starts with a flag in brackets such as [OUT OF DATE], [PARTLY OUT OF DATE], [MAY BE OUT OF DATE] or [ENDED <date>] was judged no longer fully true: prefer a current note on the same subject over it. Give each pick a score from 0 to 10: 9-10 = ignoring it would likely cause a costly mistake on this task; 6-8 = it changes how the task should be done; 3-5 = useful background; below 3 = only the same topic. If nothing in this part matters for the task, return an empty list. Return JSON: {\"pick\": [{\"file\": \"<file name exactly as written>\", \"score\": <number>}]}\n\nNOTE INDEX\n"
	if got := pickerInstruction(3); got != parts {
		t.Fatalf("instruction for parts:\n%q\nwant\n%q", got, parts)
	}
	whole := strings.NewReplacer("ONE PART of the index", "the index", "this part", "the index").Replace(parts)
	if got := pickerInstruction(1); got != whole || strings.Contains(got, "part") {
		t.Fatalf("instruction for one part:\n%q\nwant\n%q", got, whole)
	}
}

func TestParsePickerAnswerReadsScoredAndPlainPicks(t *testing.T) {
	byName := map[string]string{}
	for _, name := range []string{"a.md", "b.md", "c.md", "d.md", "e.md"} {
		byName[name] = "/n/" + name
	}
	cases := []struct {
		name, content, want, reason string
	}{
		{name: "scored", content: `{"pick":[{"file":"a.md","score":9},{"file":"b.md","score":4.5}]}`, want: "a.md=9,b.md=4.5"},
		{name: "plain names score by place", content: `{"pick":["a.md","b.md","zz.md","c.md","d.md","e.md","a.md"]}`, want: "a.md=8,b.md=7,c.md=5,d.md=4,e.md=3"},
		{name: "both shapes in one answer", content: `{"pick":["a.md",{"file":"b.md","score":9}]}`, want: "a.md=8,b.md=9"},
		{name: "a bad entry keeps the good ones", content: `{"pick":[{"file":7,"score":9},{"file":"b.md","score":"high"},{"file":"c.md","score":6},true,null,[1]]}`, want: "c.md=6"},
		{name: "scores clamp to 0..10", content: `{"pick":[{"file":"a.md","score":15},{"file":"b.md","score":-4},{"file":"c.md","score":1e400},{"file":"d.md","score":-1e400},{"file":"e.md"}]}`, want: "a.md=10,c.md=10,e.md=4"},
		{name: "below three dropped", content: `{"pick":[{"file":"a.md","score":2.9},{"file":"b.md","score":3}]}`, want: "b.md=3"},
		{name: "unknown names dropped", content: `{"pick":[{"file":"zz.md","score":10},"A.md",{"file":"/n/a.md","score":9}]}`, want: ""},
		{name: "empty list", content: `{"pick":[]}`, want: ""},
		{name: "not JSON", content: "a.md, then b.md", reason: "unreadable answer"},
		{name: "pick not a list", content: `{"pick":"a.md"}`, reason: "unreadable answer"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, _ := json.Marshal(map[string]any{"choices": []map[string]any{{"message": map[string]string{"content": tc.content}}}})
			picks, reason := parsePickerAnswer(raw, byName)
			var got []string
			for _, p := range picks {
				got = append(got, filepath.Base(p.key)+"="+strconv.FormatFloat(p.score, 'g', -1, 64))
			}
			if strings.Join(got, ",") != tc.want || reason != tc.reason {
				t.Fatalf("picks %v, reason %q; want %q, reason %q", got, reason, tc.want, tc.reason)
			}
		})
	}
}

func TestPickerOutcomeMergesThePartsByScore(t *testing.T) {
	pick := func(name string, score float64) pickerPick { return pickerPick{key: "/n/" + name, score: score} }
	cases := []struct {
		name    string
		reason  string
		answers []pickerPartAnswer
		want    string
		notice  string
	}{
		{name: "every part answered", answers: []pickerPartAnswer{{picks: []pickerPick{pick("a", 6), pick("b", 9)}}, {picks: []pickerPick{pick("c", 9), pick("d", 7)}}}, want: "b,c,d,a"},
		{name: "a note named twice keeps its best score", answers: []pickerPartAnswer{{picks: []pickerPick{pick("a", 6), pick("n", 4)}}, {picks: []pickerPick{pick("n", 9), pick("m", 5)}}}, want: "n,a,m"},
		{name: "one of two parts failed", answers: []pickerPartAnswer{{picks: []pickerPick{pick("a", 7)}}, {reason: "no answer within 500 ms"}}, want: "a",
			notice: "Note picker partly off (1 of 2 parts: no answer within 500 ms); the other notes were chosen by words and meaning."},
		{name: "two of three parts failed", answers: []pickerPartAnswer{{reason: "picker answered HTTP 500"}, {picks: []pickerPick{pick("a", 5)}}, {reason: "unreadable answer"}}, want: "a",
			notice: "Note picker partly off (2 of 3 parts: picker answered HTTP 500); the other notes were chosen by words and meaning."},
		{name: "no part answered", answers: []pickerPartAnswer{{reason: "picker unavailable"}, {reason: "unreadable answer"}}, notice: pickerOffLine("picker unavailable")},
		{name: "answers with nothing usable", answers: []pickerPartAnswer{{}, {}}, notice: pickerOffLine("empty answer")},
		{name: "refused before sending", reason: "note index too large: 9 parts, limit 8", notice: pickerOffLine("note index too large: 9 parts, limit 8")},
		{name: "no index", want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			keys, notice := pickerOutcome(tc.reason, tc.answers)
			var got []string
			for _, k := range keys {
				got = append(got, filepath.Base(k))
			}
			if strings.Join(got, ",") != tc.want || notice != tc.notice {
				t.Fatalf("picks %v, notice %q; want %q, notice %q", got, notice, tc.want, tc.notice)
			}
		})
	}
}

type pickerPartReply struct {
	content string
	delay   time.Duration
	status  int
}

func answerByPart(replies map[string]pickerPartReply) func(names []string, w http.ResponseWriter, r *http.Request) {
	return func(names []string, w http.ResponseWriter, r *http.Request) {
		reply, ok := replies[names[0]]
		if !ok {
			http.Error(w, "no part starts at "+names[0], http.StatusTeapot)
			return
		}
		select {
		case <-time.After(reply.delay):
		case <-r.Context().Done():
			return
		}
		if reply.status != 0 {
			http.Error(w, "down", reply.status)
			return
		}
		answerPick(w, reply.content)
	}
}

func pickerPartsHome(t *testing.T, url string, budgetMS, count int) string {
	t.Helper()
	home, notes := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < count; i++ {
		name := fmt.Sprintf("note-%03d", i)
		writeNote(t, notes, name+".md", name, fmt.Sprintf("%s holds a rule about item %03d %s", name, i, strings.Repeat("w", 100)), "")
	}
	config := "dirs:\n  - " + notes + "\npicker:\n" + pickerSection(url, budgetMS, "  part_bytes: 8000\n")
	if err := os.WriteFile(filepath.Join(home, MemoryNotesRelPath), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	return home
}

func pickNotes(t *testing.T, home string) ([]string, string, *OrientBriefPicker) {
	t.Helper()
	p := StartOrientBriefPicker(home, pickerTestInput)
	if p == nil {
		t.Fatal("picker not started")
	}
	keys, notice := p.wait()
	var files []string
	for _, k := range keys {
		files = append(files, filepath.Base(k))
	}
	return files, notice, p
}

func TestNotePickerMergesThePartsByScore(t *testing.T) {
	server := &pickerServer{part: answerByPart(map[string]pickerPartReply{
		"note-000.md": {content: `{"pick":[{"file":"note-010.md","score":6},{"file":"note-040.md","score":4},{"file":"note-020.md","score":9}]}`},
		"note-030.md": {content: `{"pick":[{"file":"note-040.md","score":9},{"file":"note-050.md","score":7},{"file":"note-055.md","score":2}]}`},
	})}
	srv := httptest.NewServer(http.HandlerFunc(server.handler))
	defer srv.Close()
	home := pickerPartsHome(t, srv.URL, 3000, 60)
	files, notice, _ := pickNotes(t, home)
	if got := strings.Join(files, ","); got != "note-020.md,note-040.md,note-050.md,note-010.md" || notice != "" {
		t.Fatalf("picks by score, a tie in part order, a note named twice once at its best: %s, notice %q", got, notice)
	}
	reqs, _ := server.sent()
	if len(reqs) != 2 {
		t.Fatalf("want one request per part, got %d", len(reqs))
	}
	seen := map[string]int{}
	for _, req := range reqs {
		if !strings.HasPrefix(req.Messages[0].Content, pickerInstruction(2)) || req.Messages[1].Content != "TASK: prepare the next Acme release" {
			t.Fatalf("each part carries the instruction for parts and the task: %+v", req.Messages)
		}
		names := pickerPartNames(req)
		if len(names) != 30 || !sort.StringsAreSorted(names) {
			t.Fatalf("each part is 30 notes in index order: %v", names)
		}
		for _, n := range names {
			seen[n]++
		}
	}
	for i := 0; i < 60; i++ {
		if name := fmt.Sprintf("note-%03d.md", i); seen[name] != 1 {
			t.Fatalf("%s sent %d times", name, seen[name])
		}
	}
}

func TestNotePickerReadsTheOldAndTheNewAnswerShapeTogether(t *testing.T) {
	server := &pickerServer{part: answerByPart(map[string]pickerPartReply{
		"note-000.md": {content: `{"pick":["note-005.md","note-001.md"]}`},
		"note-030.md": {content: `{"pick":[{"file":12,"score":10},{"file":"note-031.md","score":9},{"file":"note-032.md","score":7.5}]}`},
	})}
	srv := httptest.NewServer(http.HandlerFunc(server.handler))
	defer srv.Close()
	files, notice, _ := pickNotes(t, pickerPartsHome(t, srv.URL, 3000, 60))
	if got := strings.Join(files, ","); got != "note-031.md,note-005.md,note-032.md,note-001.md" || notice != "" {
		t.Fatalf("plain names score 8, 7, ...; a bad entry costs only itself: %s, notice %q", got, notice)
	}
}

func TestNotePickerUsesThePartsThatAnswered(t *testing.T) {
	cases := []struct {
		name     string
		notes    int
		budgetMS int
		replies  map[string]pickerPartReply
		pick     string
		notice   string
	}{
		{name: "second part too slow", notes: 60, budgetMS: 1000, pick: "note-003.md",
			replies: map[string]pickerPartReply{"note-000.md": {content: `{"pick":[{"file":"note-003.md","score":9}]}`}, "note-030.md": {delay: 10 * time.Second}},
			notice:  "Note picker partly off (1 of 2 parts: no answer within 1000 ms); the other notes were chosen by words and meaning."},
		{name: "two of three parts fail", notes: 120, budgetMS: 2000, pick: "note-050.md",
			replies: map[string]pickerPartReply{"note-000.md": {status: http.StatusInternalServerError}, "note-040.md": {content: `{"pick":[{"file":"note-050.md","score":8}]}`}, "note-080.md": {content: "not json"}},
			notice:  "Note picker partly off (2 of 3 parts: picker answered HTTP 500); the other notes were chosen by words and meaning."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := &pickerServer{part: answerByPart(tc.replies)}
			srv := httptest.NewServer(http.HandlerFunc(server.handler))
			defer srv.Close()
			home := pickerPartsHome(t, srv.URL, tc.budgetMS, tc.notes)
			started := time.Now()
			files, notice, _ := pickNotes(t, home)
			if elapsed := time.Since(started); elapsed > time.Duration(tc.budgetMS)*time.Millisecond+time.Second {
				t.Fatalf("picker took %s with a %d ms budget", elapsed, tc.budgetMS)
			}
			if strings.Join(files, ",") != tc.pick || notice != tc.notice {
				t.Fatalf("picks %v, notice %q; want %s, notice %q", files, notice, tc.pick, tc.notice)
			}
			out := RenderOrientBrief(OrientBriefInput{HomePath: home, Input: pickerTestInput, Pack: briefTestPack(), Now: briefTestNow, Picker: StartOrientBriefPicker(home, pickerTestInput)})
			if !strings.Contains(out, tc.pick+": ") || !strings.Contains(out, "- "+tc.notice+"\n") || strings.Contains(out, "Note picker off") {
				t.Fatalf("the brief shows the pick that arrived and the notice:\n%s", out)
			}
		})
	}
}

func TestNotePickerOffWhenNoPartAnswers(t *testing.T) {
	cases := []struct {
		name   string
		reply  pickerPartReply
		notice string
	}{
		{name: "every part too slow", reply: pickerPartReply{delay: 10 * time.Second}, notice: "no answer within 300 ms"},
		{name: "every part fails", reply: pickerPartReply{status: http.StatusInternalServerError}, notice: "picker answered HTTP 500"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := &pickerServer{part: answerByPart(map[string]pickerPartReply{"note-000.md": tc.reply, "note-030.md": tc.reply})}
			srv := httptest.NewServer(http.HandlerFunc(server.handler))
			defer srv.Close()
			home := pickerPartsHome(t, srv.URL, 300, 60)
			plain := RenderOrientBrief(OrientBriefInput{HomePath: home, Input: pickerTestInput, Pack: briefTestPack(), Now: briefTestNow})
			out := RenderOrientBrief(OrientBriefInput{HomePath: home, Input: pickerTestInput, Pack: briefTestPack(), Now: briefTestNow, Picker: StartOrientBriefPicker(home, pickerTestInput)})
			line := "- Note picker off (" + tc.notice + "); notes chosen by words and meaning.\n"
			if strings.Count(out, "Note picker") != 1 || strings.Replace(out, line, "", 1) != plain {
				t.Fatalf("want today's off line %q and nothing else:\n%s", line, out)
			}
			if reqs, _ := server.sent(); len(reqs) != 2 {
				t.Fatalf("want two parts sent, got %d", len(reqs))
			}
		})
	}
}

func TestNotePickerSendsThePartsAtTheSameTime(t *testing.T) {
	var firstMu sync.Mutex
	var first time.Time
	server := &pickerServer{part: func(names []string, w http.ResponseWriter, r *http.Request) {
		firstMu.Lock()
		if first.IsZero() {
			first = time.Now()
		}
		firstMu.Unlock()
		time.Sleep(time.Second)
		answerPick(w, `{"pick":[{"file":"`+names[0]+`","score":9}]}`)
	}}
	srv := httptest.NewServer(http.HandlerFunc(server.handler))
	defer srv.Close()
	home := pickerPartsHome(t, srv.URL, 8000, 120)
	files, notice, _ := pickNotes(t, home)
	answered := time.Now()
	if got := strings.Join(files, ","); got != "note-000.md,note-040.md,note-080.md" || notice != "" {
		t.Fatalf("every part answered: %s, notice %q", got, notice)
	}
	firstMu.Lock()
	elapsed := answered.Sub(first)
	firstMu.Unlock()
	if elapsed >= 2*time.Second {
		t.Fatalf("three parts that each take 1 s took %s from the first send: they were not sent at once", elapsed)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if len(server.requests) != 3 || server.maxInFlight != 3 {
		t.Fatalf("want 3 requests in flight together, got %d requests, at most %d at once", len(server.requests), server.maxInFlight)
	}
}

func TestNotePickerRequestCarriesTemperatureZero(t *testing.T) {
	server := &pickerServer{reply: answerNames("note-010.md")}
	srv := httptest.NewServer(http.HandlerFunc(server.handler))
	defer srv.Close()
	home := pickerPartsHome(t, srv.URL, 3000, 60)
	pickNotes(t, home)
	_, bodies := server.sent()
	if len(bodies) != 2 {
		t.Fatalf("want one request per part, got %d", len(bodies))
	}
	for i, body := range bodies {
		var req map[string]json.RawMessage
		if err := json.Unmarshal([]byte(body), &req); err != nil {
			t.Fatalf("part %d: %v", i, err)
		}
		temperature, ok := req["temperature"]
		if !ok {
			keys := make([]string, 0, len(req))
			for key := range req {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			t.Fatalf("part %d was sent with %s and no temperature, so the model samples at its default and the same task gets other notes on a later run", i, strings.Join(keys, ", "))
		}
		if string(temperature) != "0" {
			t.Fatalf("part %d: temperature %s, want 0", i, temperature)
		}
	}
}
