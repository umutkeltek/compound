package contract

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAJudgedReplacementMarksTheNoteAndNeverHidesIt(t *testing.T) {
	home, notes := validityTestHome(t)
	setValiditySection(t, home, "  min_confidence: 0.8\n")
	old, newer := filepath.Join(notes, "acme-release-steps.md"), filepath.Join(notes, "shipping-checklist-v2.md")
	recordVerdict(t, defaultLedger(home), old, NoteStatusReplaced, []string{newer}, "one script does every step", "2026-02-20", briefTestNow.Add(-time.Hour))
	out := validityBrief(home)
	if !strings.Contains(out, "- acme-release-steps.md: [OUT OF DATE since 2026-02-20, see shipping-checklist-v2.md] acme release steps") {
		t.Fatalf("a judged verdict keeps the note, marked, with a pointer to the newer note:\n%s", out)
	}
	if len(out) > OrientBriefMaxBytes {
		t.Fatalf("cap: %d bytes", len(out))
	}
}

func TestACheckedReplacementStopsAtAJudgedLink(t *testing.T) {
	home, notes := validityTestHome(t)
	writeNote(t, notes, "shipping-script-v3.md", "shipping-script-v3", "the shipping script now runs in the build server", "v3")
	setValiditySection(t, home, "  min_confidence: 0.8\n")
	a, b, c := filepath.Join(notes, "acme-release-steps.md"), filepath.Join(notes, "shipping-checklist-v2.md"), filepath.Join(notes, "shipping-script-v3.md")
	recordChecked(t, defaultLedger(home), a, NoteStatusReplaced, []string{b}, "", "", briefTestNow.Add(-3*time.Hour))
	recordVerdict(t, defaultLedger(home), b, NoteStatusReplaced, []string{c}, "", "", briefTestNow.Add(-2*time.Hour))
	out := validityBrief(home)
	if strings.Contains(out, "acme-release-steps.md") || !strings.Contains(out, "- shipping-checklist-v2.md: [OUT OF DATE, see shipping-script-v3.md] ") {
		t.Fatalf("checked A -> B serves B; judged B -> C only marks B:\n%s", out)
	}
}

func TestTwoDoubtingJudgesGiveAMayBeOutOfDateMarker(t *testing.T) {
	home, notes := validityTestHome(t)
	setValiditySection(t, home, "  min_confidence: 0.8\n")
	note := filepath.Join(notes, "acme-release-steps.md")
	rec := NoteValidityRecord{}
	combineNoteVotes(&rec, []NoteValidityVote{
		{Status: NoteStatusPartly, Confidence: 0.55, NowTrue: "weak guess"},
		{Status: NoteStatusEnded, Confidence: 0.7, NowTrue: "the release moved to one script"},
	}, 0.8)
	if rec.Status != NoteStatusCheck || rec.NowTrue != "the release moved to one script" || len(rec.ReplacedBy) != 0 {
		t.Fatalf("two doubting judges: check, with the surer judge's words and no replacement: %+v", rec)
	}
	recordVerdict(t, defaultLedger(home), note, rec.Status, nil, rec.NowTrue, "", briefTestNow.Add(-time.Hour))
	out := validityBrief(home)
	if !strings.Contains(out, "- acme-release-steps.md: [MAY BE OUT OF DATE: the release moved to one script] acme release steps") {
		t.Fatalf("check marks the note and keeps it:\n%s", out)
	}
	if strings.Contains(out, "Memory corrections in the last 7 days") {
		t.Fatalf("a doubt is not counted as a correction:\n%s", out)
	}
}

func TestMarkRecordsACheckedVerdictJudgesDoNotOverwrite(t *testing.T) {
	f := newJudgeFixture(t)
	f.build(t)
	ledger := defaultLedger(f.home)
	if _, err := MarkNoteVerdict(ledger, NoteMark{Note: f.old, Status: NoteStatusCurrent, By: "agent:test"}, briefTestNow); err == nil {
		t.Fatal("a mark with no evidence must be refused")
	}
	if _, err := MarkNoteVerdict(ledger, NoteMark{Note: f.old, Status: NoteStatusCheck, By: "agent:test", Evidence: "x"}, briefTestNow); err == nil {
		t.Fatal("check is a judges' status, not one a person can mark")
	}
	if _, err := MarkNoteVerdict(ledger, NoteMark{Note: f.old, Status: NoteStatusReplaced, ReplacedBy: []string{filepath.Join(filepath.Dir(f.old), "no-such-note.md")}, By: "agent:test", Evidence: "x"}, briefTestNow); err == nil {
		t.Fatal("a replacement that is not a readable note must be refused")
	}
	rec, err := MarkNoteVerdict(ledger, NoteMark{Note: f.old, Status: NoteStatusCurrent, By: "agent:test", Evidence: "ran the release steps today; they still work"}, briefTestNow)
	if err != nil || rec.Basis != NoteBasisChecked || rec.Reason == "" {
		t.Fatalf("mark: %v %+v", err, rec)
	}
	f.server.setAnswer(bothSay(f.old, NoteStatusReplaced, []string{"acme-release-script.md"}))
	report, err := f.judge(t, NoteValidityJudgeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := f.verdict(t, f.old); got.ID != rec.ID || got.Status != NoteStatusCurrent || report.Pinned != 1 {
		t.Fatalf("two sure judges must not overwrite a checked verdict: %+v report %+v", got, report)
	}
	reqs, _ := f.server.sent()
	for _, req := range reqs {
		for _, m := range req.Messages {
			if strings.Contains(m.Content, "NOTE "+filepath.Base(f.old)+" ") {
				t.Fatalf("a checked note is not sent to the judges again: %+v", req)
			}
		}
	}
}

func TestMarkFromTheCommandLineRefusesUnknownFlagsAndWritesOneRecord(t *testing.T) {
	home, notes := validityTestHome(t)
	setValiditySection(t, home, "  min_confidence: 0.8\n")
	note := filepath.Join(notes, "acme-release-steps.md")
	if code, _, errOut := runValidityCLI(t, home, "note-validity", "mark", note, "--status", "ended", "--by", "agent:test", "--evidence", "x", "--force"); code != 2 || !strings.Contains(errOut, "unknown flag --force") {
		t.Fatalf("unknown flag: %d %s", code, errOut)
	}
	if code, _, errOut := runValidityCLI(t, home, "note-validity", "mark", note, "--status", "ended", "--by", "agent:test"); code != 2 || !strings.Contains(errOut, "--evidence") {
		t.Fatalf("no evidence: %d %s", code, errOut)
	}
	code, out, errOut := runValidityCLI(t, home, "note-validity", "mark", note, "--status", "ended", "--since", "2026-02-20", "--now-true", "the release moved", "--by", "agent:test", "--evidence", "the script the note names is gone")
	if code != 0 || !strings.Contains(out, "marked "+note+" as ended, checked by agent:test") {
		t.Fatalf("mark: %d %s %s", code, out, errOut)
	}
	brief := validityBrief(home)
	if !strings.Contains(brief, "- acme-release-steps.md: [ENDED 2026-02-20] acme release steps") {
		t.Fatalf("the brief follows a checked verdict:\n%s", brief)
	}
}
