package contract

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func namedLine(brief string) string {
	for _, line := range strings.Split(brief, "\n") {
		if strings.HasPrefix(line, orientBriefNamedNotesHead) || strings.HasPrefix(line, strings.TrimPrefix(orientBriefNamedNotesHead, "- ")) {
			return line
		}
	}
	return ""
}

func TestPicksPastTheFullLinesAreListedByName(t *testing.T) {
	home, notes := validityTestHome(t)
	for _, name := range []string{"upload-replace-trap", "theme-colors", "font-cache", "lamp-timer", "tea-kettle", "bike-chain", "desk-lamp", "door-bell"} {
		writeNote(t, notes, name+".md", name, name+" unrelated words about "+name, "body")
	}
	setValiditySection(t, home, "  min_confidence: 0.8\n")
	at := briefTestNow.Add(-time.Hour)
	recordVerdict(t, defaultLedger(home), filepath.Join(notes, "tea-kettle.md"), NoteStatusPartly, nil, "the kettle moved", "", at)
	recordChecked(t, defaultLedger(home), filepath.Join(notes, "bike-chain.md"), NoteStatusReplaced, []string{filepath.Join(notes, "door-bell.md")}, "", "", at)
	picker := &pickerServer{reply: func(w http.ResponseWriter, _ *http.Request) {
		answerPick(w, `{"pick":[{"file":"upload-replace-trap.md","score":9},{"file":"theme-colors.md","score":9},{"file":"font-cache.md","score":9},{"file":"lamp-timer.md","score":8},{"file":"tea-kettle.md","score":8},{"file":"bike-chain.md","score":7},{"file":"desk-lamp.md","score":6},{"file":"unknown.md","score":6}]}`)
	}}
	srv := httptest.NewServer(http.HandlerFunc(picker.handler))
	defer srv.Close()
	plain := plainBrief(home, pickerTestInput)
	if namedLine(plain) != "" {
		t.Fatalf("no picker, no names:\n%s", plain)
	}
	setPickerSection(t, home, pickerSection(srv.URL, 2000, ""))
	in := OrientBriefInput{HomePath: home, Input: pickerTestInput, Pack: briefTestPack(), Now: briefTestNow, Picker: StartOrientBriefPicker(home, pickerTestInput)}
	out, served := RenderOrientBriefServed(in)
	if got, want := namedLine(out), orientBriefNamedNotesHead+"lamp-timer.md, door-bell.md, desk-lamp.md"; got != want {
		t.Fatalf("names in picker order, replaced by their successor, flagged ones out:\n got %q\nwant %q\n%s", got, want, out)
	}
	rec := NewBriefServedRecord(in, served, out)
	if len(rec.Picked) != 3 || len(rec.Named) != 3 || rec.Named[0] != filepath.Join(notes, "lamp-timer.md") {
		t.Fatalf("record: picked %v named %v", rec.Picked, rec.Named)
	}
	for _, line := range strings.Split(plain, "\n") {
		if !strings.Contains(out, line) {
			t.Fatalf("the names line moved %q out:\n%s", line, out)
		}
	}
}

func TestPicksCutAtTheCapAreListedByNameInTheRoomLeft(t *testing.T) {
	var base, picked, named []BriefNote
	for _, n := range []string{"a", "b", "c", "d", "e", "f"} {
		base = append(base, BriefNote{Dir: "/notes", File: "base-" + n + ".md", Line: strings.Repeat("words ", 33)})
	}
	picked = append(picked, base...)
	for _, n := range []string{"a", "b", "c"} {
		picked = append(picked, BriefNote{Dir: "/notes", File: "pick-" + n + ".md", Line: strings.Repeat("words ", 33)})
	}
	for _, n := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l"} {
		named = append(named, BriefNote{Dir: "/notes", File: "rest-" + strings.Repeat(n, 24) + ".md", Line: "rest"})
	}
	recall := OrientBriefRecall{NotesBeforePicker: base, Notes: picked}
	for i := 0; i < 3; i++ {
		recall.Decisions = append(recall.Decisions, BriefMemoryItem{Ref: "d", Text: strings.Repeat("decision words ", 30)})
		recall.Rules = append(recall.Rules, BriefMemoryItem{Ref: "rule", Text: strings.Repeat("rule words ", 38)})
		recall.Lessons = append(recall.Lessons, BriefMemoryItem{Ref: "l", Text: strings.Repeat("lesson words ", 22)})
	}
	for size := 0; size < 900; size += 30 {
		r := recall
		r.Decisions = append(slices.Clone(recall.Decisions), BriefMemoryItem{Ref: "pad", Text: strings.Repeat("p", size)})
		render := func(rest []BriefNote) (string, OrientBriefServed) {
			r.NotesNamed = rest
			return RenderOrientBriefServed(OrientBriefInput{HomePath: t.TempDir(), Input: Input{Cwd: "/nonexistent", Task: "example task"}, Pack: briefTestPack(), Now: briefTestNow, Recall: &r})
		}
		out, served := render(named)
		line := namedLine(out)
		if len(out) > OrientBriefMaxBytes || strings.Contains(out, orientBriefTruncatedLine) || len(line) > orientBriefNamedNotesMax {
			t.Fatalf("size %d: %d bytes, line %d:\n%s", size, len(out), len(line), out)
		}
		if line == "" || len(served.Named) == 0 {
			t.Fatalf("size %d: no names in %d bytes:\n%s", size, len(out), out)
		}
		for _, n := range picked[len(base):] {
			if strings.Count(out, n.File) != 1 {
				t.Fatalf("size %d: %s must be shown once, in full or by name:\n%s", size, n.File, out)
			}
		}
		for _, n := range base {
			if strings.Contains(line, n.File) {
				t.Fatalf("size %d: %s is not a pick: %s", size, n.File, line)
			}
		}
	}
}

func TestANamedNoteWithNoFolderHeaderKeepsItsPath(t *testing.T) {
	picks := []BriefNote{{Dir: "/other", File: "x.md"}, {Dir: "/notes", File: "y.md"}}
	line, named := namedNotesLine(picks, []BriefNote{{Dir: "/notes", File: "shown.md"}}, 200)
	if line != orientBriefNamedNotesHead+"/other/x.md, y.md" || len(named) != 2 {
		t.Fatalf("%q %v", line, named)
	}
	if line, named = namedNotesLine(picks, nil, len(orientBriefNamedNotesHead)+3); line != "" || named != nil {
		t.Fatalf("no room, no line: %q %v", line, named)
	}
	body := withNamedNotes([]string{"facts", "", "offers"}, 2, 0, orientBriefNamedNotesHead+"x.md")
	if strings.Join(body, "|") != "facts||Also picked, by file name only (open what fits): x.md||offers" {
		t.Fatalf("%q", body)
	}
}
