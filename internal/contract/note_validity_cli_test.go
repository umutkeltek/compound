package contract

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

func runValidityCLI(t *testing.T, home string, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := RunMemoryValidityCLI(home, args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func homeSnapshot(t *testing.T, root string) string {
	t.Helper()
	var rows []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rows = append(rows, path+"|"+info.Mode().String()+"|"+info.ModTime().String()+"|"+string(rune(info.Size())))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(rows)
	return strings.Join(rows, "\n")
}

func writeClaims(t *testing.T, home string, rows ...map[string]any) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(home, "ledger"), 0o755); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, r := range rows {
		raw, _ := json.Marshal(r)
		b.Write(raw)
		b.WriteByte('\n')
	}
	if err := os.WriteFile(filepath.Join(home, "ledger", "claims.jsonl"), []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
}

func changesFixture(t *testing.T) (home, notes string) {
	t.Helper()
	home, notes = validityTestHome(t)
	setValiditySection(t, home, "  min_confidence: 0.8\n")
	now := time.Now()
	recordVerdict(t, defaultLedger(home), filepath.Join(notes, "acme-release-steps.md"), NoteStatusReplaced, []string{filepath.Join(notes, "shipping-checklist-v2.md")}, "one script does it", "2026-02-20", now.Add(-3*time.Hour))
	undone := recordVerdict(t, defaultLedger(home), filepath.Join(notes, "lamp-timer.md"), NoteStatusEnded, nil, "", "2026-02-01", now.Add(-2*time.Hour))
	if _, err := AppendNoteValidityRecord(defaultLedger(home), NoteValidityRecord{Note: undone.Note, NoteHash: undone.NoteHash, Status: NoteStatusCurrent, UndoOf: undone.ID, By: "operator:test", Reason: "timer still used"}, now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	recordVerdict(t, defaultLedger(home), filepath.Join(notes, "garden-hose.md"), NoteStatusPartly, nil, "old", "", now.Add(-30*24*time.Hour))
	stamp := func(d time.Duration) string { return now.Add(d).UTC().Format(time.RFC3339) }
	writeClaims(t, home,
		map[string]any{"id": "c_status", "entity": "system", "predicate": "doctor_count", "object": "54 missing", "claim_type": "status", "supersedes": "c_status_old", "visibility": "ambient", "created_at": stamp(-time.Hour)},
		map[string]any{"id": "c_price", "entity": "app", "predicate": "price", "object": "five", "claim_type": "fact", "supersedes": "c_price_old", "visibility": "ambient", "created_at": stamp(-90 * time.Minute)},
		map[string]any{"id": "c_gone", "entity": "app", "predicate": "region", "object": "north", "claim_type": "fact", "visibility": "retired", "created_at": stamp(-100 * time.Minute)},
		map[string]any{"id": "c_plain", "entity": "app", "predicate": "name", "object": "kept", "claim_type": "fact", "visibility": "ambient", "created_at": stamp(-time.Hour)},
		map[string]any{"id": "c_old", "entity": "app", "predicate": "price", "object": "four", "claim_type": "fact", "supersedes": "c_older", "visibility": "ambient", "created_at": stamp(-40 * 24 * time.Hour)},
	)
	return home, notes
}

func TestMemoryChangesPutsCorrectionsFirstAndPages(t *testing.T) {
	home, _ := changesFixture(t)
	before := homeSnapshot(t, home)
	code, out, errOut := runValidityCLI(t, home, "changes", "--since", "7d", "--limit", "3")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if !strings.HasPrefix(lines[0], "Changes since ") || !strings.Contains(lines[0], "2 note corrections, 2 fact corrections, 4 new or changed notes (showing 1-3 of 8)") {
		t.Fatalf("header with counts per kind:\n%s", out)
	}
	if len(lines) != 5 || !strings.Contains(lines[1], "note verdict undone: lamp-timer.md") || !strings.Contains(lines[2], "fact replaced: app.price = five") || !strings.Contains(lines[3], "fact retired: app.region") {
		t.Fatalf("corrections first, newest first:\n%s", out)
	}
	if !strings.HasPrefix(lines[4], "next_offset 3: compound memory changes --since 7d --offset 3") {
		t.Fatalf("next page named:\n%s", out)
	}
	code, out, _ = runValidityCLI(t, home, "changes", "--since", "7d", "--limit", "3", "--offset", "3")
	if code != 0 || !strings.Contains(out, "note replaced: acme-release-steps.md -> shipping-checklist-v2.md since 2026-02-20: now one script does it") || !strings.Contains(out, "- note: ") {
		t.Fatalf("second page: the last correction then new notes:\n%s", out)
	}
	for _, text := range []string{out} {
		if strings.Contains(text, "54 missing") || strings.Contains(text, "lamp-timer.md ended") || strings.Contains(text, "garden-hose.md") && strings.Contains(text, "partly") || strings.Contains(text, "c_old") {
			t.Fatalf("status rows, undone and old corrections excluded:\n%s", text)
		}
	}
	_, all, _ := runValidityCLI(t, home, "changes", "--since", "7d", "--limit", "100", "--json")
	var report MemoryChangesReport
	if err := json.Unmarshal([]byte(all), &report); err != nil {
		t.Fatal(err)
	}
	seenNote := false
	for _, e := range report.Events {
		if len(e.Line) > memoryChangesLineMax {
			t.Fatalf("line over %d bytes: %q", memoryChangesLineMax, e.Line)
		}
		if e.Kind == "notes" {
			seenNote = true
		} else if seenNote {
			t.Fatalf("a correction after a note: %+v", report.Events)
		}
		if strings.Contains(e.Line, "54 missing") {
			t.Fatalf("status row served: %q", e.Line)
		}
	}
	if report.Total != 8 || report.NextOffset != 0 {
		t.Fatalf("json total and no next page: %+v", report)
	}
	if after := homeSnapshot(t, home); after != before {
		t.Fatalf("changes wrote to the home:\n--- before\n%s\n--- after\n%s", before, after)
	}
}

func TestMemoryChangesRefusesUnknownFlagsAndReadsAnEmptyHomeInOneLine(t *testing.T) {
	home, _ := changesFixture(t)
	for _, args := range [][]string{
		{"changes", "--since", "7d", "--flag-ratchet-unknown-probe"},
		{"changes"},
		{"changes", "--since", "7w"},
		{"changes", "--since", "7d", "--kinds", "notes,claims"},
		{"changes", "--since", "7d", "--limit", "-1"},
	} {
		code, _, errOut := runValidityCLI(t, home, args...)
		if code != 2 || !strings.Contains(errOut, "usage: compound memory changes") {
			t.Fatalf("%v: refused with usage, got %d %q", args, code, errOut)
		}
	}
	if _, errOut := runValidityCLIArgs(t, home, "changes", "--since", "7d", "--flag-ratchet-unknown-probe"); !strings.Contains(errOut, "--flag-ratchet-unknown-probe") {
		t.Fatalf("the unknown flag is named: %q", errOut)
	}
	empty := t.TempDir()
	before := homeSnapshot(t, empty)
	code, out, _ := runValidityCLI(t, empty, "changes", "--since", "2026-01-01T00:00:00Z")
	if code != 0 || strings.Count(strings.TrimSpace(out), "\n") != 0 || !strings.Contains(out, "nothing to compare") {
		t.Fatalf("empty home: one line, exit 0: %d %q", code, out)
	}
	if homeSnapshot(t, empty) != before {
		t.Fatal("changes created files in an empty home")
	}
	code, out, _ = runValidityCLI(t, home, "changes", "--since", "7d", "--kinds", "facts")
	if code != 0 || strings.Contains(out, "note:") || !strings.Contains(out, "fact replaced") {
		t.Fatalf("kinds filter: %s", out)
	}
}

func runValidityCLIArgs(t *testing.T, home string, args ...string) (int, string) {
	t.Helper()
	code, _, errOut := runValidityCLI(t, home, args...)
	return code, errOut
}

func TestNoteValidityShowAndUndoFromTheCommandLine(t *testing.T) {
	home, notes := validityTestHome(t)
	setValiditySection(t, home, "  min_confidence: 0.8\n")
	note := filepath.Join(notes, "acme-release-steps.md")
	code, out, _ := runValidityCLI(t, home, "note-validity", "show")
	if code != 0 || !strings.HasPrefix(out, "No note verdicts in ") {
		t.Fatalf("empty ledger: %d %q", code, out)
	}
	rec := recordVerdict(t, defaultLedger(home), note, NoteStatusReplaced, []string{filepath.Join(notes, "shipping-checklist-v2.md")}, "one script", "2026-02-20", time.Now().Add(-time.Hour))
	code, out, _ = runValidityCLI(t, home, "note-validity", "show", "--status", "replaced")
	if code != 0 || !strings.Contains(out, "replaced acme-release-steps.md -> shipping-checklist-v2.md since 2026-02-20: one script ("+rec.ID) {
		t.Fatalf("show: %q", out)
	}
	code, _, errOut := runValidityCLI(t, home, "note-validity", "undo", note, "--by", "operator:test")
	if code != 2 || !strings.Contains(errOut, "--reason") {
		t.Fatalf("undo without a reason refused: %d %q", code, errOut)
	}
	code, out, errOut = runValidityCLI(t, home, "note-validity", "undo", note, "--by", "operator:test", "--reason", "still true")
	if code != 0 || !strings.Contains(out, "undid "+rec.ID) {
		t.Fatalf("undo: %d %q %q", code, out, errOut)
	}
	_, out, _ = runValidityCLI(t, home, "note-validity", "show", "--note", note)
	if !strings.HasPrefix(strings.Split(out, "\n")[1], "current acme-release-steps.md (pinned: undid "+rec.ID+" by operator:test: still true)") {
		t.Fatalf("show after undo: %q", out)
	}
	if code, _, _ := runValidityCLI(t, home, "note-validity", "undo", note, "--by", "operator:test", "--reason", "again"); code != 1 {
		t.Fatal("nothing left to undo")
	}
	writeNote(t, notes, "acme-release-steps.md", "acme-release-steps", "acme release steps: bump the build and run the tests", "edited")
	_, out, _ = runValidityCLI(t, home, "note-validity", "show", "--status", "changed", "--json")
	if !strings.Contains(out, `"note_changed": true`) {
		t.Fatalf("a changed note shows as changed: %s", out)
	}
	for _, args := range [][]string{
		{"note-validity", "--flag-ratchet-unknown-probe"},
		{"note-validity", "show", "--flag-ratchet-unknown-probe"},
		{"note-validity", "judge", "--flag-ratchet-unknown-probe"},
		{"note-validity", "undo", note, "--by", "a", "--reason", "b", "--flag-ratchet-unknown-probe"},
		{"note-validity", "show", "--status", "stale"},
		{"note-validity", "judge", "--limit", "many"},
	} {
		code, _, errOut := runValidityCLI(t, home, args...)
		if code != 2 || !strings.Contains(errOut, "usage: compound memory note-validity") {
			t.Fatalf("%v refused: %d %q", args, code, errOut)
		}
	}
	code, _, errOut = runValidityCLI(t, home, "note-validity", "judge", "--dry-run")
	if code != 1 || !strings.Contains(errOut, "exactly two judges") {
		t.Fatalf("judge needs two judges: %d %q", code, errOut)
	}
}
