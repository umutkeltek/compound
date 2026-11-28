package contract

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTheServedRecordNamesTheNotesTheBriefPrintedAfterVerdicts(t *testing.T) {
	home, notes := validityTestHome(t)
	setValiditySection(t, home, "  min_confidence: 0.8\n")
	old, newer := filepath.Join(notes, "acme-release-steps.md"), filepath.Join(notes, "shipping-checklist-v2.md")
	in := OrientBriefInput{HomePath: home, Input: validityTestInput, Pack: briefTestPack(), Now: briefTestNow}

	recordVerdict(t, defaultLedger(home), old, NoteStatusReplaced, []string{newer}, "one script", "2026-02-20", briefTestNow.Add(-2*time.Hour))
	out, served := RenderOrientBriefServed(in)
	rec := NewBriefServedRecord(in, served, out)
	if !strings.Contains(out, "- acme-release-steps.md: [OUT OF DATE") || strings.Join(rec.Notes, "\n") != old {
		t.Fatalf("a judged verdict keeps the note: served %v\n%s", rec.Notes, out)
	}

	recordChecked(t, defaultLedger(home), old, NoteStatusReplaced, []string{newer}, "one script", "2026-02-20", briefTestNow.Add(-time.Hour))
	out, served = RenderOrientBriefServed(in)
	rec = NewBriefServedRecord(in, served, out)
	if strings.Contains(out, "acme-release-steps.md") || strings.Join(rec.Notes, "\n") != newer {
		t.Fatalf("a checked verdict serves the replacement, and the record says so: served %v\n%s", rec.Notes, out)
	}
}
