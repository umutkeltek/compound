package hook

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

	"compound/internal/contract"
)

func TestJoinNoteUseHitMissUnused(t *testing.T) {
	j := JoinNoteUse(NoteUseSession{
		Briefs: []contract.BriefServedRecord{{PackID: "ctx_0000000000000001", Notes: []string{"/n/a.md", "/n/b.md"}}},
		Opened: []string{"/n/b.md", "/n/c.md"},
	})
	if strings.Join(j.Hits, ",") != "/n/b.md" || strings.Join(j.Misses, ",") != "/n/c.md" || strings.Join(j.Unused, ",") != "/n/a.md" {
		t.Fatalf("join = %+v, want hit b, miss c, unused a", j)
	}
}

func writeNDJSON(t *testing.T, dir, day string, rows ...any) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	for _, r := range rows {
		data, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(append(data, '\n'))
	}
	if err := os.WriteFile(filepath.Join(dir, day+".ndjson"), b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func noteUseFixture(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	at := "2026-03-04T10:00:00Z"
	writeNDJSON(t, filepath.Join(home, "observed", "brief-served"), "2026-03-04",
		contract.BriefServedRecord{Schema: contract.BriefServedSchema, At: at, PackID: "ctx_00000000000000a1", Cwd: "/work/example", Notes: []string{"/n/a.md", "/n/b.md"}},
		contract.BriefServedRecord{Schema: contract.BriefServedSchema, At: at, PackID: "ctx_00000000000000a2", Cwd: "/work/example", Notes: []string{"/n/b.md"}},
	)
	writeNDJSON(t, filepath.Join(home, "observed", "note-opens"), "2026-03-04",
		NoteOpensRecord{Schema: NoteOpensSchema, At: at, SessionID: "s1", Harness: "claude_code", PackIDs: []string{"ctx_00000000000000a1"}, Opened: []string{"/n/b.md", "/n/c.md"}},
		NoteOpensRecord{Schema: NoteOpensSchema, At: at, SessionID: "s2", Harness: "claude_code", PackIDs: []string{}, Opened: []string{"/n/d.md"}},
		NoteOpensRecord{Schema: NoteOpensSchema, At: at, SessionID: "s3", Harness: "codex", PackIDs: []string{"ctx_00000000000000a2", "ctx_00000000000000ff"}, Opened: []string{"/n/c.md"}},
	)
	if err := os.MkdirAll(filepath.Join(home, "context", "packs"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "context", "packs", "ctx_00000000000000a1.json"), []byte(`{"id":"ctx_00000000000000a1","task_contract":{"intent":"rotate the archive shelf"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return home
}

func TestNoteUseReportJoinsByPackIDAndCountsNoBriefApart(t *testing.T) {
	home := noteUseFixture(t)
	report, err := BuildNoteUseReport(home, time.Time{}, 20)
	if err != nil {
		t.Fatal(err)
	}
	if report.Sessions != 3 || report.SessionsWithBrief != 2 || report.NoBrief != 1 || report.Briefs != 2 {
		t.Fatalf("sessions = %+v", report)
	}
	if report.NotesServed != 3 || report.Hits != 1 || report.Misses != 2 || report.Unused != 2 {
		t.Fatalf("counts = served %d hits %d misses %d unused %d", report.NotesServed, report.Hits, report.Misses, report.Unused)
	}
	if len(report.MostMissed) != 1 || report.MostMissed[0] != (NoteUseRow{Count: 2, File: "/n/c.md"}) {
		t.Fatalf("most missed = %+v (the no-brief session's d.md must not count)", report.MostMissed)
	}
	if len(report.ServedNeverOpened) != 2 || report.ServedNeverOpened[0].File != "/n/a.md" || report.ServedNeverOpened[1].File != "/n/b.md" {
		t.Fatalf("served never opened = %+v", report.ServedNeverOpened)
	}
	since, err := time.Parse(time.RFC3339, "2026-03-05T00:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	later, err := BuildNoteUseReport(home, since, 20)
	if err != nil {
		t.Fatal(err)
	}
	if later.Sessions != 0 {
		t.Fatalf("--since must drop older sessions: %+v", later)
	}
}

func TestNoteUseExportsMissesInTheMeasureScriptShape(t *testing.T) {
	home := noteUseFixture(t)
	out := filepath.Join(t.TempDir(), "must-see-use.json")
	var stdout, stderr bytes.Buffer
	if code := RunNoteUse([]string{"--export-must-see", out}, home, time.Now(), &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "exported 1 must-see entries") || !strings.Contains(stdout.String(), "(1 skipped: pack gone)") {
		t.Fatalf("stdout = %s", stdout.String())
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	tasks, _ := raw["tasks"].([]any)
	if len(tasks) != 1 {
		t.Fatalf("tasks = %v", raw["tasks"])
	}
	task := tasks[0].(map[string]any)
	facts, _ := task["facts"].([]any)
	if task["task"] != "rotate the archive shelf" || task["cwd"] != "/work/example" || task["id"] == "" || task["label"] == "" || len(facts) != 1 {
		t.Fatalf("task entry = %v", task)
	}
	fact := facts[0].(map[string]any)
	markers, _ := fact["markers"].([]any)
	if fact["id"] == "" || len(markers) != 1 || markers[0] != "c.md" {
		t.Fatalf("fact = %v", fact)
	}
}

func treeSnapshot(t *testing.T, root string) string {
	t.Helper()
	var lines []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		lines = append(lines, path+" "+info.Mode().String()+" "+info.ModTime().String())
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

func TestNoteUseRefusesUnknownFlagAndWritesNothing(t *testing.T) {
	home := noteUseFixture(t)
	exportDir := t.TempDir()
	out := filepath.Join(exportDir, "must-see-use.json")
	before, beforeExport := treeSnapshot(t, home), treeSnapshot(t, exportDir)
	var stdout, stderr bytes.Buffer
	code := RunNoteUse([]string{"--export-must-see", out, "--bogus"}, home, time.Now(), &stdout, &stderr)
	if code != 2 || !strings.Contains(stderr.String(), `unknown argument "--bogus"`) {
		t.Fatalf("exit %d, stderr %q", code, stderr.String())
	}
	if treeSnapshot(t, home) != before || treeSnapshot(t, exportDir) != beforeExport {
		t.Fatal("a refused note-use run changed the home or wrote the export")
	}
	empty := t.TempDir()
	emptyBefore := treeSnapshot(t, empty)
	if code := RunNoteUse([]string{"--json"}, empty, time.Now(), &stdout, &stderr); code != 0 {
		t.Fatalf("read on an empty home: exit %d, %s", code, stderr.String())
	}
	if treeSnapshot(t, empty) != emptyBefore {
		t.Fatal("note-use must not create anything in the home")
	}
}

func TestNoteUseCountsReadsAndKeepsV1SessionsOutOfTheExport(t *testing.T) {
	home := t.TempDir()
	at := "2026-03-04T10:00:00Z"
	writeNDJSON(t, filepath.Join(home, "observed", "brief-served"), "2026-03-04",
		contract.BriefServedRecord{Schema: contract.BriefServedSchema, At: at, PackID: "ctx_00000000000000b1", Cwd: "/work/example", Notes: []string{"/n/a.md"}},
	)
	writeNDJSON(t, filepath.Join(home, "observed", "note-opens"), "2026-03-04",
		map[string]any{"schema": "compound.note-opens.v1", "at": at, "session_id": "s_old", "harness": "claude_code", "pack_ids": []string{"ctx_00000000000000b1"}, "opened": []string{"/n/c.md"}},
		map[string]any{"schema": "compound.note-opens.v2", "at": at, "session_id": "s_new", "harness": "claude_code", "pack_ids": []string{"ctx_00000000000000b1"},
			"opened": []string{"/n/e.md"}, "listed": []string{"/n/f.md", "/n/g.md"}},
	)
	if err := os.MkdirAll(filepath.Join(home, "context", "packs"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "context", "packs", "ctx_00000000000000b1.json"), []byte(`{"id":"ctx_00000000000000b1","task_contract":{"intent":"sort the archive shelf"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	report, err := BuildNoteUseReport(home, time.Time{}, 20)
	if err != nil {
		t.Fatal(err)
	}
	if report.Sessions != 2 || report.SessionsWithBrief != 1 || report.V1Sessions != 1 || report.Listed != 2 || report.Misses != 1 || report.Hits != 0 || len(report.Problems) != 0 {
		t.Fatalf("report = %+v", report)
	}
	for _, row := range report.MostMissed {
		if row.File == "/n/f.md" || row.File == "/n/g.md" {
			t.Fatalf("a listing-only note counted as a miss: %+v", report.MostMissed)
		}
	}
	out := filepath.Join(t.TempDir(), "must-see.json")
	var stdout, stderr bytes.Buffer
	if code := RunNoteUse([]string{"--export-must-see", out}, home, time.Now(), &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "1 sessions were recorded under compound.note-opens.v1: they count search listings as opens, so they are left out of these numbers") || !strings.Contains(stdout.String(), "notes only listed by a search, never read: 2") {
		t.Fatalf("stdout = %s", stdout.String())
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var set MustSeeSet
	if err := json.Unmarshal(data, &set); err != nil {
		t.Fatal(err)
	}
	var markers []string
	for _, task := range set.Tasks {
		for _, fact := range task.Facts {
			markers = append(markers, fact.Markers...)
		}
	}
	if strings.Join(markers, ",") != "e.md" {
		t.Fatalf("export markers = %v, want only the v2 read e.md", markers)
	}
}

func TestNoteUseNumbersLeaveV1SessionsOut(t *testing.T) {
	at := "2026-03-04T10:00:00Z"
	build := func(withV1 bool) NoteUseReport {
		t.Helper()
		home := t.TempDir()
		writeNDJSON(t, filepath.Join(home, "observed", "brief-served"), "2026-03-04",
			contract.BriefServedRecord{Schema: contract.BriefServedSchema, At: at, PackID: "ctx_00000000000000c1", Cwd: "/work/example", Notes: []string{"/n/a.md", "/n/b.md"}},
			contract.BriefServedRecord{Schema: contract.BriefServedSchema, At: at, PackID: "ctx_00000000000000c2", Cwd: "/work/example", Notes: []string{"/n/x.md", "/n/y.md"}},
		)
		rows := []any{
			map[string]any{"schema": NoteOpensSchema, "at": at, "session_id": "s_new", "harness": "claude_code", "pack_ids": []string{"ctx_00000000000000c1"},
				"opened": []string{"/n/a.md", "/n/c.md"}, "listed": []string{"/n/d.md"}},
		}
		if withV1 {
			rows = append(rows,
				map[string]any{"schema": NoteOpensSchemaV1, "at": at, "session_id": "s_old", "harness": "claude_code", "pack_ids": []string{"ctx_00000000000000c2"}, "opened": []string{"/n/x.md", "/n/z.md"}},
				map[string]any{"schema": NoteOpensSchemaV1, "at": at, "session_id": "s_mixed", "harness": "codex", "pack_ids": []string{"ctx_00000000000000c1"}, "opened": []string{"/n/c.md"}},
				map[string]any{"schema": NoteOpensSchema, "at": at, "session_id": "s_mixed", "harness": "codex", "pack_ids": []string{}, "opened": []string{"/n/b.md"}, "listed": []string{"/n/e.md"}},
			)
		}
		writeNDJSON(t, filepath.Join(home, "observed", "note-opens"), "2026-03-04", rows...)
		report, err := BuildNoteUseReport(home, time.Time{}, 20)
		if err != nil {
			t.Fatal(err)
		}
		return report
	}
	mixed, v2only := build(true), build(false)
	if mixed.Sessions != 3 || mixed.V1Sessions != 2 || v2only.Sessions != 1 || v2only.V1Sessions != 0 {
		t.Fatalf("session counts: mixed %d (v1 %d), v2 only %d (v1 %d)", mixed.Sessions, mixed.V1Sessions, v2only.Sessions, v2only.V1Sessions)
	}
	mixed.Sessions, mixed.V1Sessions = v2only.Sessions, v2only.V1Sessions
	got, _ := json.Marshal(mixed)
	want, _ := json.Marshal(v2only)
	if string(got) != string(want) || len(mixed.misses) != len(v2only.misses) {
		t.Fatalf("numbers with v1 sessions must equal the v2-only numbers:\n mixed  %s\n v2only %s", got, want)
	}
}
