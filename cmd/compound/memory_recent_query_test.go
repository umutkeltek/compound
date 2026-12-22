package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/candidates"
	"compound/internal/contract"
	"compound/internal/mem"
)

func TestMemoryQueryShowsCurrentOpusNoteBeforeBranchAndHandoff(t *testing.T) {
	t.Setenv("COMPOUND_MEM_ENGINE_BIN", "")
	home := initializedTestHome(t)
	dir := t.TempDir()
	cfg := filepath.Join(home, contract.MemoryNotesRelPath)
	if err := os.WriteFile(cfg, []byte("dirs:\n  - "+dir+"\nvalidity: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	const latest = "opus-56-switch-20261221.md"
	const previous = "opus-switch-20260721.md"
	for file, note := range map[string]string{
		latest:   "---\nname: Current Opus 5.6 switch\ndescription: 12-21 switch to Opus 5.6, the current version as verified on the installed client\nmodified: 2026-12-21\n---\n",
		previous: "---\nname: Opus version current after the switch\ndescription: The old Opus version was current after the July switch\nmodified: 2026-07-21\n---\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(note), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Date(2026, 12, 21, 14, 0, 0, 0, time.UTC)
	_, err := contract.MarkNoteVerdict(filepath.Join(home, contract.NoteValidityRelDir), contract.NoteMark{
		Note: filepath.Join(dir, previous), Status: contract.NoteStatusReplaced, ReplacedBy: []string{filepath.Join(dir, latest)},
		Since: "2026-12-21", By: "agent:test", Evidence: "verified installed Opus 5.6 client",
	}, at)
	if err != nil {
		t.Fatal(err)
	}
	store, err := mem.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct{ entity, predicate, object string }{
		{"repo:fixture", "current_branch", "main"},
		{"knowledge:session_handoff:july", "reference_title", "Which Opus version is current after the 12-21 switch"},
	} {
		captured, err := store.Capture([]mem.Candidate{{Entity: row.entity, Predicate: row.predicate, Object: row.object,
			Confidence: 0.99, Derivation: "deterministic", ClaimType: "architecture", PromotionBasis: candidates.BasisExplicitConfirmation,
			SourceTraceRef: "trace_fixture_" + row.predicate}}, at.AddDate(0, -5, 0))
		if err != nil || len(captured) != 1 {
			t.Fatalf("capture %s: %v, %v", row.predicate, captured, err)
		}
		id := captured[0].ID
		if _, err := store.Adjudicate(id, candidates.Park, "work_fixture", at); err != nil {
			t.Fatal(err)
		}
		confirmed, err := store.RecordOperatorConfirmation(id, "fixture confirmation "+id, "operator:test", at)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.AdjudicateExplicitConfirmation(id, confirmed.ID, "work_fixture", at); err != nil {
			t.Fatal(err)
		}
	}
	out, err := runCompound(t, home, "memory", "query", "which Opus version is current after the 12-21 switch")
	note, branch, handoff := strings.Index(out, latest), strings.Index(out, "repo:fixture.current_branch"), strings.Index(out, "knowledge:session_handoff:july.reference_title")
	if err != nil || note < 0 || branch < note || handoff < note || strings.Contains(out, previous) {
		t.Fatalf("memory query must show the replacement above stale breadth evidence: %v\n%s", err, out)
	}
}
