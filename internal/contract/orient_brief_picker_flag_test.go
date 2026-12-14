package contract

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNotePickerIndexCarriesTheOutOfDateFlagAsText(t *testing.T) {
	picker := &pickerServer{reply: answerNames("lamp-timer.md")}
	srv := httptest.NewServer(http.HandlerFunc(picker.handler))
	defer srv.Close()
	home, notes := pickerTestHome(t, "", "")
	setPickerSection(t, home, pickerSection(srv.URL, 2000, ""))
	setValiditySection(t, home, "  min_confidence: 0.8\n")
	ledger := defaultLedger(home)
	recordVerdict(t, ledger, filepath.Join(notes, "lamp-timer.md"), NoteStatusCheck, nil, "the timer moved to the hall", "", briefTestNow)
	recordVerdict(t, ledger, filepath.Join(notes, "garden-hose.md"), NoteStatusCurrent, nil, "", "", briefTestNow)
	recordVerdict(t, ledger, filepath.Join(notes, "bike-chain.md"), NoteStatusEnded, nil, "", "2026-11-01", briefTestNow)

	out := renderPickerBrief(home, pickerTestInput)
	reqs, _ := picker.sent()
	if len(reqs) != 1 {
		t.Fatalf("want one picker request, got %d", len(reqs))
	}
	system := reqs[0].Messages[0].Content
	for _, want := range []string{
		"\nlamp-timer.md: [MAY BE OUT OF DATE: the timer moved to the hall] xxx lamp-timer unrelated notes about lamp-timer\n",
		"\nbike-chain.md: [ENDED 2026-11-01] xxxxx bike-chain unrelated notes about bike-chain\n",
		"\ngarden-hose.md: xxxx garden-hose unrelated notes about garden-hose\n",
		"\nacme-release-steps.md: acme release steps: bump the build and run the tests\n",
		"prefer a current note on the same subject over it",
	} {
		if !strings.Contains(system+"\n", want) {
			t.Fatalf("picker index lacks %q:\n%s", want, system)
		}
	}
	if !strings.Contains(out, "lamp-timer.md") || strings.Contains(out, "Note picker off") {
		t.Fatalf("a flagged note stays pickable; the flag is text, not a filter:\n%s", out)
	}
}

func TestNotePickerIndexHasNoFlagWithoutVerdicts(t *testing.T) {
	index := []pickerEntry{{name: "a.md", key: "/n/a.md", line: "a line"}}
	if got := withPickerValidityFlags(index, nil); got[0].text() != "a.md: a line" {
		t.Fatalf("no ledger keeps the line as it was: %q", got[0].text())
	}
}

func TestNotePickerIndexLeavesOutAFutureEnd(t *testing.T) {
	picker := &pickerServer{reply: answerNames("lamp-timer.md")}
	srv := httptest.NewServer(http.HandlerFunc(picker.handler))
	defer srv.Close()
	home, notes := pickerTestHome(t, "", "")
	setPickerSection(t, home, pickerSection(srv.URL, 2000, ""))
	setValiditySection(t, home, "  min_confidence: 0.8\n")
	ledger := defaultLedger(home)
	recordVerdict(t, ledger, filepath.Join(notes, "lamp-timer.md"), NoteStatusEnded, nil, "", "2099-01-01", briefTestNow)
	recordVerdict(t, ledger, filepath.Join(notes, "bike-chain.md"), NoteStatusEnded, nil, "", "2026-11-01", briefTestNow)

	renderPickerBrief(home, pickerTestInput)
	reqs, _ := picker.sent()
	if len(reqs) != 1 {
		t.Fatalf("want one picker request, got %d", len(reqs))
	}
	system := reqs[0].Messages[0].Content + "\n"
	if strings.Contains(system, "[ENDS") || !strings.Contains(system, "\nlamp-timer.md: xxx lamp-timer unrelated notes about lamp-timer\n") {
		t.Fatalf("a note that ends in the future is true today and carries no flag:\n%s", system)
	}
	if !strings.Contains(system, "\nbike-chain.md: [ENDED 2026-11-01] ") {
		t.Fatalf("a past end keeps its flag:\n%s", system)
	}
}

func TestPickerFlagIndexIsReusedUntilANoteOrTheLedgerChanges(t *testing.T) {
	home, notes := pickerTestHome(t, "", "")
	setValiditySection(t, home, "  min_confidence: 0.8\n")
	cfg, err := LoadMemoryNotesConfig(home)
	if err != nil || cfg.Validity == nil {
		t.Fatalf("config: %v", err)
	}
	ledger := defaultLedger(home)
	lamp := filepath.Join(notes, "lamp-timer.md")
	recordVerdict(t, ledger, lamp, NoteStatusCheck, nil, "moved", "", briefTestNow)

	first := pickerValidityFlags(home, cfg.Validity, briefTestNow)
	if first[lamp] != "[MAY BE OUT OF DATE: moved]" {
		t.Fatalf("first read: %v", first)
	}
	saved := filepath.Join(home, filepath.FromSlash(PickerFlagsRelPath))
	raw, err := os.ReadFile(saved)
	if err != nil {
		t.Fatalf("flag index not written: %v", err)
	}
	before, err := os.Stat(saved)
	if err != nil {
		t.Fatal(err)
	}
	if got := pickerValidityFlags(home, cfg.Validity, briefTestNow); got[lamp] != first[lamp] {
		t.Fatalf("second read: %v", got)
	}
	if after, err := os.Stat(saved); err != nil || !os.SameFile(before, after) {
		t.Fatalf("an unchanged ledger and notes reuse the saved index without writing it again")
	}

	for name, spoil := range map[string]func(map[string]any){
		"missing files":   func(m map[string]any) { delete(m, "files") },
		"missing flags":   func(m map[string]any) { delete(m, "flags") },
		"tampered flag":   func(m map[string]any) { m["flags"].(map[string]any)[lamp] = "[SENTINEL]" },
		"flag of no file": func(m map[string]any) { m["flags"].(map[string]any)["/elsewhere/x.md"] = "[OUT OF DATE]" },
	} {
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		spoil(m)
		spoiled, _ := json.Marshal(m)
		if err := os.WriteFile(saved, spoiled, 0o600); err != nil {
			t.Fatal(err)
		}
		got := pickerValidityFlags(home, cfg.Validity, briefTestNow)
		if got[lamp] != first[lamp] || len(got) != len(first) {
			t.Fatalf("%s: a damaged saved index is rebuilt from the ledger, got %v", name, got)
		}
		if again, err := os.ReadFile(saved); err != nil || string(again) != string(raw) {
			t.Fatalf("%s: the rebuilt index is written back whole", name)
		}
	}

	hose := filepath.Join(notes, "garden-hose.md")
	recordVerdict(t, ledger, hose, NoteStatusCheck, nil, "new hose", "", briefTestNow.Add(time.Minute))
	got := pickerValidityFlags(home, cfg.Validity, briefTestNow)
	if got[lamp] != "[MAY BE OUT OF DATE: moved]" || got[hose] != "[MAY BE OUT OF DATE: new hose]" {
		t.Fatalf("a new ledger line rebuilds the index: %v", got)
	}

	writeNote(t, notes, "lamp-timer.md", "lamp-timer", "lamp timer rewritten today", "BODY lamp v2")
	if got := pickerValidityFlags(home, cfg.Validity, briefTestNow); got[lamp] != "" || got[hose] == "" {
		t.Fatalf("a changed note loses the verdict of its old text: %v", got)
	}

	if got := pickerValidityFlags(home, cfg.Validity, briefTestNow.Add(48*time.Hour)); got[hose] == "" {
		t.Fatalf("a new day rebuilds and keeps the flags: %v", got)
	}
}
