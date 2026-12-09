package contract

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func validityTestHome(t *testing.T) (home, notes string) {
	t.Helper()
	home, notes = meaningTestHome(t, "")
	writeNote(t, notes, "acme-release-steps.md", "acme-release-steps", "acme release steps: bump the build and run the tests", "Run the release steps in order.")
	writeNote(t, notes, "shipping-checklist-v2.md", "shipping-checklist-v2", "the shipping checklist moved into a single script", "One script now does every step.")
	writeNote(t, notes, "lamp-timer.md", "lamp-timer", "lamp timer notes unrelated to anything", "BODY lamp")
	writeNote(t, notes, "garden-hose.md", "garden-hose", "garden hose notes unrelated to anything", "BODY hose")
	return home, notes
}

func setValiditySection(t *testing.T, home, section string) {
	t.Helper()
	path := filepath.Join(home, MemoryNotesRelPath)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if i := strings.Index(text, "validity:\n"); i >= 0 {
		text = text[:i]
	}
	if section != "" {
		text += "validity:\n" + section
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func defaultLedger(home string) string {
	return filepath.Join(home, filepath.FromSlash(NoteValidityRelDir))
}

func recordVerdict(t *testing.T, ledger, note, status string, replacedBy []string, nowTrue, since string, at time.Time) NoteValidityRecord {
	t.Helper()
	hash, err := NoteFileHash(note)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := AppendNoteValidityRecord(ledger, NoteValidityRecord{Note: note, NoteHash: hash, Status: status, ReplacedBy: replacedBy, NowTrue: nowTrue, Since: since, EndedOn: since, By: "agent:test"}, at)
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

func recordChecked(t *testing.T, ledger, note, status string, replacedBy []string, nowTrue, since string, at time.Time) NoteValidityRecord {
	t.Helper()
	rec, err := MarkNoteVerdict(ledger, NoteMark{Note: note, Status: status, ReplacedBy: replacedBy, NowTrue: nowTrue, Since: since, By: "agent:test", Evidence: "read the real file"}, at)
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

var validityTestInput = Input{Cwd: "/nonexistent/checkout", Task: "prepare the next Acme release"}

func validityBrief(home string) string {
	return RenderOrientBrief(OrientBriefInput{HomePath: home, Input: validityTestInput, Pack: briefTestPack(), Now: briefTestNow})
}

func TestNoteValidityLedgerIsAppendOnlyAndReadsTheNewestVerdictForTheNoteHash(t *testing.T) {
	_, notes := validityTestHome(t)
	ledger := t.TempDir()
	note := filepath.Join(notes, "acme-release-steps.md")
	first := recordVerdict(t, ledger, note, NoteStatusReplaced, nil, "first", "", briefTestNow.Add(-2*time.Hour))
	files, _ := filepath.Glob(filepath.Join(ledger, "*.ndjson"))
	if len(files) != 1 {
		t.Fatalf("one month file, got %v", files)
	}
	before, _ := os.ReadFile(files[0])
	second := recordVerdict(t, ledger, note, NoteStatusCurrent, nil, "second", "", briefTestNow.Add(-1*time.Hour))
	after, _ := os.ReadFile(files[0])
	if !strings.HasPrefix(string(after), string(before)) || strings.Count(string(after), "\n") != 2 {
		t.Fatalf("the second record must be appended, the first kept byte for byte:\n%s", after)
	}
	l, err := LoadNoteValidityLedger(ledger)
	if err != nil || len(l.Records) != 2 {
		t.Fatalf("load: %v, %d records", err, len(l.Records))
	}
	got, ok := l.NewestForHash(note, first.NoteHash)
	if !ok || got.ID != second.ID || got.Status != NoteStatusCurrent {
		t.Fatalf("newest for the hash is the second record, got %+v", got)
	}
	if _, ok := l.NewestForHash(note, "sha256:other"); ok {
		t.Fatal("a record for another hash is not this note's verdict")
	}
	if first.Schema != NoteValiditySchema || !strings.HasPrefix(first.ID, "nv_") || first.ID == second.ID {
		t.Fatalf("schema and ids: %+v %+v", first, second)
	}
}

func TestNoteValidityRecordRefusesWhatItCannotStore(t *testing.T) {
	ledger := t.TempDir()
	cases := []NoteValidityRecord{
		{Note: "/n/a.md", NoteHash: "sha256:x", Status: "stale", By: "agent:test"},
		{Note: "a.md", NoteHash: "sha256:x", Status: NoteStatusCurrent, By: "agent:test"},
		{Note: "/n/a.md", Status: NoteStatusCurrent, By: "agent:test"},
		{Note: "/n/a.md", NoteHash: "sha256:x", Status: NoteStatusCurrent},
	}
	for i, rec := range cases {
		if _, err := AppendNoteValidityRecord(ledger, rec, briefTestNow); err == nil {
			t.Fatalf("case %d stored: %+v", i, rec)
		}
	}
	long, err := AppendNoteValidityRecord(ledger, NoteValidityRecord{Note: "/n/a.md", NoteHash: "sha256:x", Status: NoteStatusPartly, NowTrue: strings.Repeat("w", 400), Since: "not a date", By: "agent:test"}, briefTestNow)
	if err != nil || len(long.NowTrue) > noteValidityNowTrueMax || long.Since != "" {
		t.Fatalf("now_true clipped to %d bytes and a bad date dropped: %v %d %q", noteValidityNowTrueMax, err, len(long.NowTrue), long.Since)
	}
}

func TestNoteValidityOffBriefIsByteIdenticalToBefore(t *testing.T) {
	embedder := httptest.NewServer(http.HandlerFunc(conceptEmbedder{concepts: meaningTestConcepts}.handler))
	defer embedder.Close()
	want, err := os.ReadFile(filepath.Join("testdata", "orient_brief_picker_off.golden"))
	if err != nil {
		t.Fatal(err)
	}
	home, notes := pickerTestHome(t, embedder.URL, "")
	buildMeaningIndex(t, home)
	recordVerdict(t, defaultLedger(home), filepath.Join(notes, "acme-release-steps.md"), NoteStatusReplaced, []string{filepath.Join(notes, "upload-replace-trap.md")}, "", "", briefTestNow.Add(-time.Hour))
	got := strings.ReplaceAll(renderPickerBrief(home, pickerTestInput), notes, "<notes>")
	if got != string(want) {
		t.Fatalf("no validity section must render the brief before:\n--- want\n%s\n--- got\n%s", want, got)
	}
	setValiditySection(t, home, "  min_confidence: 0.8\n")
	if on := strings.ReplaceAll(renderPickerBrief(home, pickerTestInput), notes, "<notes>"); on == string(want) {
		t.Fatalf("with the section the same ledger must change the brief:\n%s", on)
	}
}

func TestReplacedNoteServesItsReplacementInItsPlace(t *testing.T) {
	home, notes := validityTestHome(t)
	before := validityBrief(home)
	if !strings.Contains(before, "acme-release-steps.md: ") || strings.Contains(before, "shipping-checklist-v2.md") {
		t.Fatalf("fixture: the old note matches by words, the new one does not:\n%s", before)
	}
	setValiditySection(t, home, "  min_confidence: 0.8\n")
	recordChecked(t, defaultLedger(home), filepath.Join(notes, "acme-release-steps.md"), NoteStatusReplaced, []string{filepath.Join(notes, "shipping-checklist-v2.md")}, "one script does every step", "2026-02-20", briefTestNow.Add(-time.Hour))
	out := validityBrief(home)
	if strings.Contains(out, "acme-release-steps.md") {
		t.Fatalf("the replaced note must not be served:\n%s", out)
	}
	if !strings.Contains(out, "- shipping-checklist-v2.md: the shipping checklist moved into a single script\n") {
		t.Fatalf("the replacement must take its place, unmarked:\n%s", out)
	}
	if len(out) > OrientBriefMaxBytes {
		t.Fatalf("cap: %d bytes", len(out))
	}
}

func TestReplacementAlreadyChosenGivesThePlaceToTheNextRankedNote(t *testing.T) {
	home, notes := meaningTestHome(t, "")
	names := []string{"acme-release-a", "acme-release-b", "acme-release-c", "acme-release-d", "acme-release-e", "acme-release-f", "acme-release-g"}
	for i, name := range names {
		writeNote(t, notes, name+".md", name, "acme release prepare note "+strings.Repeat("z", i+1), "body "+name)
	}
	before := validityBrief(home)
	shown := 0
	var reserve string
	for _, name := range names {
		if strings.Contains(before, name+".md: ") {
			shown++
		} else {
			reserve = name
		}
	}
	if shown != orientBriefNoteLimit || reserve == "" {
		t.Fatalf("fixture: %d of 7 shown:\n%s", shown, before)
	}
	var old, replacement string
	for _, name := range names {
		if name == reserve {
			continue
		}
		if old == "" {
			old = name
		} else if replacement == "" {
			replacement = name
		}
	}
	setValiditySection(t, home, "  min_confidence: 0.8\n")
	recordChecked(t, defaultLedger(home), filepath.Join(notes, old+".md"), NoteStatusReplaced, []string{filepath.Join(notes, replacement+".md")}, "", "", briefTestNow.Add(-time.Hour))
	out := validityBrief(home)
	if strings.Contains(out, old+".md") || strings.Count(out, replacement+".md: ") != 1 || !strings.Contains(out, reserve+".md: ") {
		t.Fatalf("old %s gone, %s once, the next ranked %s in:\n%s", old, replacement, reserve, out)
	}
}

func TestOutOfDateNotesStayWithAMarkerBeforeTheDescription(t *testing.T) {
	cases := []struct {
		status, since, nowTrue string
		replacedBy             []string
		marker                 string
	}{
		{NoteStatusReplaced, "2026-02-08", "the release runs from one script", nil, "[OUT OF DATE since 2026-02-08: the release runs from one script] "},
		{NoteStatusReplaced, "", "", []string{"/nonexistent/gone.md"}, "[OUT OF DATE] "},
		{NoteStatusPartly, "", "the test step moved", nil, "[PARTLY OUT OF DATE: the test step moved] "},
		{NoteStatusEnded, "2026-02-27", "", nil, "[ENDED 2026-02-27] "},
		{NoteStatusEnded, "2026-03-30", "", nil, "[ENDS 2026-03-30] "},
	}
	for _, c := range cases {
		home, notes := validityTestHome(t)
		setValiditySection(t, home, "  min_confidence: 0.8\n")
		recordVerdict(t, defaultLedger(home), filepath.Join(notes, "acme-release-steps.md"), c.status, c.replacedBy, c.nowTrue, c.since, briefTestNow.Add(-time.Hour))
		out := validityBrief(home)
		if !strings.Contains(out, "- acme-release-steps.md: "+c.marker+"acme release steps") {
			t.Fatalf("%s: marker %q then the description:\n%s", c.status, c.marker, out)
		}
		if len(out) > OrientBriefMaxBytes {
			t.Fatalf("cap: %d", len(out))
		}
	}
}

func TestALongMarkerIsClippedAndTheBriefKeepsItsCap(t *testing.T) {
	home, notes := meaningTestHome(t, "")
	setValiditySection(t, home, "  min_confidence: 0.8\n")
	for i := 0; i < 40; i++ {
		name := "acme-release-" + strings.Repeat("n", 30) + "-" + string(rune('a'+i%26)) + string(rune('a'+i/26))
		writeNote(t, notes, name+".md", name, "acme release prepare "+strings.Repeat("long words ", 30), "body")
		recordVerdict(t, defaultLedger(home), filepath.Join(notes, name+".md"), NoteStatusPartly, nil, strings.Repeat("now true ", 30), "", briefTestNow.Add(-time.Hour))
	}
	out := validityBrief(home)
	if len(out) > OrientBriefMaxBytes {
		t.Fatalf("cap: %d bytes", len(out))
	}
	marked := 0
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "[PARTLY OUT OF DATE: ") {
			marked++
			warningStart, warningEnd := strings.Index(line, "[PARTLY OUT OF DATE: "), strings.Index(line, "] ")
			if warningStart < 0 || warningEnd < warningStart || !strings.Contains(line, "] acme release") || len(line) > orientBriefNoteLineMax+(warningEnd+1-warningStart)+3 {
				t.Fatalf("a long warning is clipped, the description after it starts inside the line it has without a warning: %q", line)
			}
		}
	}
	if marked == 0 {
		t.Fatalf("no marked line:\n%s", out)
	}
}

func TestAFreshnessWarningRidesBesideTheDescription(t *testing.T) {
	home, notes := validityTestHome(t)
	description := "acme release storage rule: rebuildable things are removed by class, the rest moves with a checked copy; the NAS fills first; no copy outside the house"
	writeNote(t, notes, "acme-release-storage.md", "acme-release-storage", description, "")
	setValiditySection(t, home, "  min_confidence: 0.8\n")
	recordVerdict(t, defaultLedger(home), filepath.Join(notes, "acme-release-storage.md"), NoteStatusCheck, nil,
		"the tiers moved and the forecast changed; the rule stands", "", briefTestNow.Add(-time.Hour))
	out := validityBrief(home)
	marker := "[MAY BE OUT OF DATE: the tiers moved and the forecast changed; the rule stands]"
	i := strings.Index(out, "- acme-release-storage.md: "+marker+" ")
	if i < 0 {
		t.Fatalf("the warning, then the description:\n%s", out)
	}
	line := out[i:]
	if end := strings.Index(line, "\n"); end >= 0 {
		line = line[:end]
	}
	if want := "- acme-release-storage.md: " + marker + " " + description; line != want {
		t.Fatalf("a warning must not cost the description its end:\n got %s\nwant %s", line, want)
	}
	if max := orientBriefNoteLineMax + len(marker) + 3; len(line) > max {
		t.Fatalf("a line grows by its warning and one space only: %d bytes, %d allowed", len(line), max)
	}
	if !strings.Contains(out, "- acme-release-steps.md: acme release steps: bump the build and run the tests") {
		t.Fatalf("fixture, the note without a warning:\n%s", out)
	}
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "- ") && strings.Contains(l, ".md: ") && !strings.Contains(l, ".md: [") && len(l) > orientBriefNoteLineMax+2 {
			t.Fatalf("a note without a warning keeps the line limit: %q", l)
		}
	}
	if len(out) > OrientBriefMaxBytes {
		t.Fatalf("cap: %d bytes", len(out))
	}
}

func TestAChangedNoteIgnoresItsVerdict(t *testing.T) {
	home, notes := validityTestHome(t)
	setValiditySection(t, home, "  min_confidence: 0.8\n")
	note := filepath.Join(notes, "acme-release-steps.md")
	recordVerdict(t, defaultLedger(home), note, NoteStatusReplaced, []string{filepath.Join(notes, "shipping-checklist-v2.md")}, "", "", briefTestNow.Add(-time.Hour))
	writeNote(t, notes, "acme-release-steps.md", "acme-release-steps", "acme release steps: bump the build and run the tests", "Run the release steps in order. Edited after the verdict.")
	out := validityBrief(home)
	if !strings.Contains(out, "- acme-release-steps.md: acme release steps") || strings.Contains(out, "shipping-checklist-v2.md") {
		t.Fatalf("a note changed after its verdict is served as before:\n%s", out)
	}
}

func TestAnUndoPinsTheNoteCurrentInTheBrief(t *testing.T) {
	home, notes := validityTestHome(t)
	setValiditySection(t, home, "  min_confidence: 0.8\n")
	note := filepath.Join(notes, "acme-release-steps.md")
	judged := recordVerdict(t, defaultLedger(home), note, NoteStatusReplaced, []string{filepath.Join(notes, "shipping-checklist-v2.md")}, "", "", briefTestNow.Add(-2*time.Hour))
	if _, err := AppendNoteValidityRecord(defaultLedger(home), NoteValidityRecord{Note: note, NoteHash: judged.NoteHash, Status: NoteStatusCurrent, UndoOf: judged.ID, By: "operator:test", Reason: "still true"}, briefTestNow.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	out := validityBrief(home)
	if !strings.Contains(out, "- acme-release-steps.md: acme release steps") || strings.Contains(out, "Memory corrections") {
		t.Fatalf("undone verdict: note served as before, no correction counted:\n%s", out)
	}
}

func TestReplacementChainsResolveAndALoopStopsWithAMarker(t *testing.T) {
	home, notes := validityTestHome(t)
	writeNote(t, notes, "shipping-script-v3.md", "shipping-script-v3", "the shipping script now runs in the build server", "v3")
	setValiditySection(t, home, "  min_confidence: 0.8\n")
	a, b, c := filepath.Join(notes, "acme-release-steps.md"), filepath.Join(notes, "shipping-checklist-v2.md"), filepath.Join(notes, "shipping-script-v3.md")
	recordChecked(t, defaultLedger(home), a, NoteStatusReplaced, []string{b}, "", "", briefTestNow.Add(-3*time.Hour))
	recordChecked(t, defaultLedger(home), b, NoteStatusReplaced, []string{c}, "", "", briefTestNow.Add(-2*time.Hour))
	out := validityBrief(home)
	if strings.Contains(out, "acme-release-steps.md") || strings.Contains(out, "shipping-checklist-v2.md") || !strings.Contains(out, "- shipping-script-v3.md: the shipping script") {
		t.Fatalf("A -> B -> C serves C:\n%s", out)
	}
	recordChecked(t, defaultLedger(home), b, NoteStatusReplaced, []string{a}, "", "", briefTestNow.Add(-time.Hour))
	done := make(chan string, 1)
	go func() { done <- validityBrief(home) }()
	select {
	case out = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a replacement loop must not hang the brief")
	}
	if !strings.Contains(out, "- acme-release-steps.md: [OUT OF DATE (checked)] acme release steps") {
		t.Fatalf("A -> B -> A stops and serves A with a marker:\n%s", out)
	}
}

func TestTheBriefCountsRecentCorrectionsInOneLine(t *testing.T) {
	home, notes := validityTestHome(t)
	setValiditySection(t, home, "  min_confidence: 0.8\n")
	recordVerdict(t, defaultLedger(home), filepath.Join(notes, "lamp-timer.md"), NoteStatusEnded, nil, "", "2026-02-01", briefTestNow.Add(-10*24*time.Hour))
	if out := validityBrief(home); strings.Contains(out, "Memory corrections") {
		t.Fatalf("a correction older than 7 days is not counted:\n%s", out)
	}
	recordVerdict(t, defaultLedger(home), filepath.Join(notes, "garden-hose.md"), NoteStatusPartly, nil, "hose moved", "", briefTestNow.Add(-24*time.Hour))
	recordVerdict(t, defaultLedger(home), filepath.Join(notes, "acme-release-steps.md"), NoteStatusCurrent, nil, "", "", briefTestNow.Add(-24*time.Hour))
	out := validityBrief(home)
	line := "Memory corrections in the last 7 days: 1. compound memory changes --since 7d\n"
	if !strings.Contains(out, line) {
		t.Fatalf("one recent correction, one line:\n%s", out)
	}
	if strings.Index(out, line) < strings.Index(out, "acme-release-steps.md") {
		t.Fatalf("the line comes after the notes:\n%s", out)
	}
}

func TestTheCorrectionsLineGoesAfterTheNotesOnlyWhenThereIsRoom(t *testing.T) {
	offers := []string{"Capabilities: none offered for this task."}
	line := "Memory corrections in the last 7 days: 2. compound memory changes --since 7d"
	withNotes := []string{"facts", "", "Memory: x", "", "Notes for this task (open the file in /n before acting):", "- a.md: a", "", offers[0], ""}
	got := withNoteCorrections(withNotes, withNotes[4:6], offers, line, 1000)
	if strings.Join(got, "\n") != strings.Join([]string{"facts", "", "Memory: x", "", "Notes for this task (open the file in /n before acting):", "- a.md: a", line, "", offers[0], ""}, "\n") {
		t.Fatalf("after the notes:\n%s", strings.Join(got, "\n"))
	}
	noNotes := []string{"facts", "", "Memory: x", "- a rule", "", offers[0], ""}
	got = withNoteCorrections(noNotes, nil, offers, line, 1000)
	if strings.Join(got, "\n") != strings.Join([]string{"facts", "", "Memory: x", "- a rule", "", line, "", offers[0], ""}, "\n") {
		t.Fatalf("its own block when there are no notes:\n%s", strings.Join(got, "\n"))
	}
	if got := withNoteCorrections(withNotes, withNotes[4:6], offers, line, 100); len(got) != len(withNotes) {
		t.Fatalf("no room, no line: %v", got)
	}
	if got := withNoteCorrections(withNotes, withNotes[4:6], offers, "", 1000); len(got) != len(withNotes) {
		t.Fatal("no corrections, body unchanged")
	}
}
