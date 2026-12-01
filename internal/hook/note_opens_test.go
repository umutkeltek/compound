package hook

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/contract"
)

func noteOpensFixtureHome(t *testing.T) (home, notes string) {
	t.Helper()
	home = t.TempDir()
	notes = t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "config"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, filepath.FromSlash(contract.MemoryNotesRelPath)), []byte("dirs:\n  - "+notes+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return home, notes
}

func jsonString(t *testing.T, s string) string {
	t.Helper()
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func readNoteOpensLines(t *testing.T, home string) []NoteOpensRecord {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(home, "observed", "note-opens", "*.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	var out []NoteOpensRecord
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			var rec NoteOpensRecord
			if err := json.Unmarshal([]byte(line), &rec); err != nil {
				t.Fatalf("bad line %q: %v", line, err)
			}
			out = append(out, rec)
		}
	}
	return out
}

func TestSessionEndRecordsNoteOpensAndBriefPackIDs(t *testing.T) {
	home, notes := noteOpensFixtureHome(t)
	outside := t.TempDir()
	noteA := filepath.Join(notes, "shelf-rotation.md")
	noteB := filepath.Join(notes, "shelf-labels.md")
	elsewhere := filepath.Join(outside, "garden-plan.md")
	grepResult := "Found 1 file\n" + noteB
	briefResult := "Example facts\nFull pack: compound orient --harness claude_code (this brief's pack: ctx_0123456789abcdef)"
	path := writeTranscript(t, t.TempDir(), strings.Join([]string{
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"compound orient --harness claude_code --task x --brief"}}]}}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":` + jsonString(t, briefResult) + `}]}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"t2","name":"Read","input":{"file_path":` + jsonString(t, noteA) + `}}]}}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t2","content":"note body"}]}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"t3","name":"Grep","input":{"pattern":"labels","path":` + jsonString(t, notes) + `}}]}}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t3","content":[{"type":"text","text":` + jsonString(t, grepResult) + `}]}]}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"t4","name":"Read","input":{"file_path":` + jsonString(t, elsewhere) + `}}]}}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t4","content":"ctx_ffffffffffffffff appears in a file, not a shell result"}]}}`,
	}, "\n")+"\n")
	deps := baseDeps()
	deps.HomePath = home
	if _, err := Run(Fixture{Hook: "session-end", Harness: "claude_code", SessionID: "sess_notes", Cwd: outside, TranscriptPath: path}, deps, fixedNow); err != nil {
		t.Fatal(err)
	}
	recs := readNoteOpensLines(t, home)
	if len(recs) != 1 {
		t.Fatalf("want one opens line, got %+v", recs)
	}
	rec := recs[0]
	if rec.Schema != NoteOpensSchema || rec.SessionID != "sess_notes" || rec.Harness != "claude_code" {
		t.Fatalf("header = %+v", rec)
	}
	if strings.Join(rec.Opened, ",") != noteA || strings.Join(rec.Listed, ",") != noteB {
		t.Fatalf("opened = %v, listed = %v, want opened [%s] listed [%s]", rec.Opened, rec.Listed, noteA, noteB)
	}
	if strings.Join(rec.PackIDs, ",") != "ctx_0123456789abcdef" {
		t.Fatalf("pack ids = %v", rec.PackIDs)
	}
	if len(rec.IndexOpened) != 0 {
		t.Fatalf("index opened = %v", rec.IndexOpened)
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "garden-plan") || strings.Contains(string(raw), "note body") || strings.Contains(string(raw), "labels\"") {
		t.Fatalf("opens line holds more than note paths and pack ids: %s", raw)
	}
}

func TestNoteOpensListsIndexReadsApartAndReadsShellCommands(t *testing.T) {
	notes := t.TempDir()
	index := filepath.Join(notes, "MEMORY.md")
	topic := filepath.Join(notes, "index-shelves.md")
	catted := filepath.Join(notes, "shelf-space.md")
	sedded := filepath.Join(notes, "shelf-owner.md")
	nested := filepath.Join(notes, "archive", "old-shelf.md")
	globbed := filepath.Join(notes, "shelf-keys.md")
	path := writeTranscript(t, t.TempDir(), strings.Join([]string{
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"a","name":"Read","input":{"file_path":` + jsonString(t, index) + `}}]}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"b","name":"Bash","input":{"command":` + jsonString(t, "cat '"+topic+"' && sed -n 1,20p "+catted+"; echo "+sedded) + `}}]}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"c","name":"Bash","input":{"command":` + jsonString(t, "ls "+sedded) + `}}]}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"d","name":"Read","input":{"file_path":` + jsonString(t, nested) + `}}]}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"e","name":"Bash","input":{"command":` + jsonString(t, "grep -l shelf "+notes) + `}}]}}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"e","content":` + jsonString(t, catted+"\n"+sedded) + `}]}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"f","name":"Bash","input":{"command":` + jsonString(t, "grep -l owner "+filepath.Join(notes, "*.md")) + `}}]}}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"f","content":` + jsonString(t, globbed) + `}]}}`,
	}, "\n")+"\n")
	scan, err := scanNoteOpens(path, []string{notes})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(scan.IndexOpened, ",") != index+","+topic {
		t.Fatalf("index opened = %v", scan.IndexOpened)
	}
	if strings.Join(scan.Opened, ",") != catted+","+sedded {
		t.Fatalf("opened = %v (a reader command names both; ls is not a read; a nested file is not a note)", scan.Opened)
	}
	if strings.Join(scan.Listed, ",") != globbed {
		t.Fatalf("listed = %v (a glob search printed the file and nothing read it)", scan.Listed)
	}
	if len(scan.PackIDs) != 0 {
		t.Fatalf("pack ids = %v", scan.PackIDs)
	}
}

func TestNoteOpensReadsCodexRolloutCommandsAndOutputs(t *testing.T) {
	notes := t.TempDir()
	note := filepath.Join(notes, "shelf-rotation.md")
	args, err := json.Marshal(map[string]any{"cmd": "sed -n 1,40p " + note})
	if err != nil {
		t.Fatal(err)
	}
	path := writeTranscript(t, t.TempDir(), strings.Join([]string{
		`{"type":"session_meta","payload":{"id":"s"}}`,
		`{"type":"response_item","payload":{"type":"function_call","name":"exec_command","call_id":"c1","arguments":` + jsonString(t, `{"cmd":"compound orient --harness codex --task x --brief"}`) + `}}`,
		`{"type":"response_item","payload":{"type":"function_call_output","call_id":"c1","output":` + jsonString(t, "(this brief's pack: ctx_00000000000000aa)") + `}}`,
		`{"type":"response_item","payload":{"type":"function_call","name":"exec_command","call_id":"c2","arguments":` + jsonString(t, string(args)) + `}}`,
	}, "\n")+"\n")
	scan, err := scanNoteOpens(path, []string{notes})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(scan.PackIDs, ",") != "ctx_00000000000000aa" || strings.Join(scan.Opened, ",") != note {
		t.Fatalf("codex: pack ids %v, opened %v", scan.PackIDs, scan.Opened)
	}
}

func claudeToolUse(t *testing.T, id, name string, input map[string]any) string {
	t.Helper()
	data, err := json.Marshal(map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant", "content": []any{
		map[string]any{"type": "tool_use", "id": id, "name": name, "input": input}}}})
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func claudeToolResult(t *testing.T, id, text string) string {
	t.Helper()
	data, err := json.Marshal(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": []any{
		map[string]any{"type": "tool_result", "tool_use_id": id, "content": text}}}})
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestNoteOpensRecordsReadsApartFromSearchListings(t *testing.T) {
	home, notes := noteOpensFixtureHome(t)
	first, second, third := filepath.Join(notes, "shelf-one.md"), filepath.Join(notes, "shelf-two.md"), filepath.Join(notes, "shelf-three.md")
	path := writeTranscript(t, t.TempDir(), strings.Join([]string{
		claudeToolUse(t, "s1", "Bash", map[string]any{"command": "grep -rl shelf " + notes}),
		claudeToolResult(t, "s1", first+"\n"+second+"\n"+third),
		claudeToolUse(t, "r1", "Read", map[string]any{"file_path": second}),
		claudeToolResult(t, "r1", "note body"),
	}, "\n")+"\n")
	deps := baseDeps()
	deps.HomePath = home
	if _, err := Run(Fixture{Hook: "session-end", Harness: "claude_code", SessionID: "sess_listing", Cwd: t.TempDir(), TranscriptPath: path}, deps, fixedNow); err != nil {
		t.Fatal(err)
	}
	recs := readNoteOpensLines(t, home)
	if len(recs) != 1 {
		t.Fatalf("want one opens line, got %+v", recs)
	}
	rec := recs[0]
	if rec.Schema != "compound.note-opens.v2" {
		t.Fatalf("schema = %q, want compound.note-opens.v2", rec.Schema)
	}
	if strings.Join(rec.Opened, ",") != second {
		t.Fatalf("opened = %v, want only the note that was read", rec.Opened)
	}
	if strings.Join(rec.Listed, ",") != first+","+third {
		t.Fatalf("listed = %v, want the two notes the search printed and nothing read", rec.Listed)
	}
}

func TestNoteOpensMergesClaudeSubagentRecords(t *testing.T) {
	home, notes := noteOpensFixtureHome(t)
	note := filepath.Join(notes, "shelf-rotation.md")
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "sess_parent.jsonl")
	if err := os.WriteFile(mainPath, []byte(claudeToolUse(t, "m1", "Bash", map[string]any{"command": "ls"})+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	subagents := filepath.Join(dir, "sess_parent", "subagents")
	if err := os.MkdirAll(filepath.Join(subagents, "0-broken.jsonl"), 0o700); err != nil {
		t.Fatal(err)
	}
	sub := strings.Join([]string{
		claudeToolUse(t, "a1", "Bash", map[string]any{"command": "compound orient --harness claude_code --task x --brief"}),
		claudeToolResult(t, "a1", "Example facts (this brief's pack: ctx_00000000000000c1)"),
		claudeToolUse(t, "a2", "Read", map[string]any{"file_path": note}),
		claudeToolResult(t, "a2", "note body"),
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(subagents, "agent-one.jsonl"), []byte(sub), 0o600); err != nil {
		t.Fatal(err)
	}
	rec, err := BuildNoteOpensRecord(home, Fixture{Harness: "claude_code", SessionID: "sess_parent", Cwd: t.TempDir()}, mainPath, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(rec.Opened, ",") != note || strings.Join(rec.PackIDs, ",") != "ctx_00000000000000c1" {
		t.Fatalf("subagent read and pack id not merged: opened %v, pack ids %v", rec.Opened, rec.PackIDs)
	}
}

func TestNoteOpensAcceptsASymlinkedFolderAliasUnderTheCanonicalPath(t *testing.T) {
	notes := t.TempDir()
	alias := filepath.Join(t.TempDir(), "notes-alias")
	if err := os.Symlink(notes, alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	read, printed := filepath.Join(notes, "shelf-read.md"), filepath.Join(notes, "shelf-printed.md")
	path := writeTranscript(t, t.TempDir(), strings.Join([]string{
		claudeToolUse(t, "r1", "Read", map[string]any{"file_path": filepath.Join(alias, "shelf-read.md")}),
		claudeToolResult(t, "r1", "note body"),
		claudeToolUse(t, "s1", "Bash", map[string]any{"command": "grep -l shelf " + alias}),
		claudeToolResult(t, "s1", filepath.Join(alias, "shelf-printed.md")),
	}, "\n")+"\n")
	scan, err := scanNoteOpens(path, []string{notes})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(scan.Opened, ",") != read {
		t.Fatalf("opened = %v, want the canonical path %s", scan.Opened, read)
	}
	if strings.Join(scan.Listed, ",") != printed {
		t.Fatalf("listed = %v, want the canonical path %s", scan.Listed, printed)
	}
}

func stepNoteOpensClock(t *testing.T, calls int) {
	t.Helper()
	clock, deadline := noteOpensClock, sessionEndScanDeadline
	t.Cleanup(func() { noteOpensClock, sessionEndScanDeadline = clock, deadline })
	n := 0
	noteOpensClock = func() time.Time {
		n++
		if n <= calls {
			return fixedNow
		}
		return fixedNow.Add(time.Hour)
	}
	sessionEndScanDeadline = func(Fixture) time.Time { return fixedNow.Add(time.Second) }
}

func subagentRead(t *testing.T, id, note string, padding int) string {
	t.Helper()
	return claudeToolUse(t, id, "Read", map[string]any{"file_path": note}) + "\n" + claudeToolResult(t, id, strings.Repeat("x", padding)) + "\n"
}

func TestNoteOpensSubagentScanStopsAtItsBudgetSmallestFirst(t *testing.T) {
	home, notes := noteOpensFixtureHome(t)
	mainNote, small, mid, big := filepath.Join(notes, "main.md"), filepath.Join(notes, "small.md"), filepath.Join(notes, "mid.md"), filepath.Join(notes, "big.md")
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "sess_parent.jsonl")
	if err := os.WriteFile(mainPath, []byte(subagentRead(t, "m1", mainNote, 10)), 0o600); err != nil {
		t.Fatal(err)
	}
	subagents := filepath.Join(dir, "sess_parent", "subagents")
	if err := os.MkdirAll(subagents, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"a-big.jsonl":   subagentRead(t, "b1", big, 9000),
		"m-mid.jsonl":   subagentRead(t, "d1", mid, 3000),
		"z-small.jsonl": subagentRead(t, "s1", small, 10),
	} {
		if err := os.WriteFile(filepath.Join(subagents, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	build := func() NoteOpensRecord {
		t.Helper()
		rec, err := BuildNoteOpensRecord(home, Fixture{Harness: "claude_code", SessionID: "sess_parent", Cwd: t.TempDir()}, mainPath, fixedNow)
		if err != nil {
			t.Fatal(err)
		}
		return rec
	}

	stepNoteOpensClock(t, 2)
	if rec := build(); strings.Join(rec.Opened, ",") != mainNote+","+small || rec.SubagentsSkipped != 2 {
		t.Fatalf("time for one file must go to the smallest record: opened %v, skipped %d", rec.Opened, rec.SubagentsSkipped)
	}
	noteOpensClock = time.Now
	sessionEndScanDeadline = func(Fixture) time.Time { return time.Now().Add(-time.Second) }
	rec := build()
	if len(rec.Opened) != 0 || rec.SubagentsSkipped != 3 || !rec.Truncated {
		t.Fatalf("a deadline already passed reads nothing and marks the record truncated: opened %v, skipped %d, truncated %v", rec.Opened, rec.SubagentsSkipped, rec.Truncated)
	}
	if raw, _ := json.Marshal(rec); !strings.Contains(string(raw), `"subagents_skipped":3`) || !strings.Contains(string(raw), `"truncated":true`) {
		t.Fatalf("record = %s", raw)
	}
	sessionEndScanDeadline = func(Fixture) time.Time { return time.Time{} }
	if rec := build(); len(rec.Opened) != 4 || rec.SubagentsSkipped != 0 || rec.Truncated {
		t.Fatalf("with time left every record is read: opened %v, skipped %d", rec.Opened, rec.SubagentsSkipped)
	} else if raw, _ := json.Marshal(rec); strings.Contains(string(raw), "subagents_skipped") || strings.Contains(string(raw), "truncated") {
		t.Fatalf("a zero skip count and no truncation must be left out: %s", raw)
	}
}

func TestNoteOpensSubagentScanStopsInsideALongRecordAndKeepsWhatItFound(t *testing.T) {
	home, notes := noteOpensFixtureHome(t)
	early, late := filepath.Join(notes, "early.md"), filepath.Join(notes, "late.md")
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "sess_parent.jsonl")
	if err := os.WriteFile(mainPath, []byte(claudeToolUse(t, "m1", "Bash", map[string]any{"command": "ls"})+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	subagents := filepath.Join(dir, "sess_parent", "subagents")
	if err := os.MkdirAll(subagents, 0o700); err != nil {
		t.Fatal(err)
	}
	body := subagentRead(t, "e1", early, 10) + strings.Repeat(`{"type":"system","content":"filler"}`+"\n", 2*noteOpensClockEveryLines) + subagentRead(t, "l1", late, 10)
	if err := os.WriteFile(filepath.Join(subagents, "agent-long.jsonl"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	stepNoteOpensClock(t, 2)
	rec, err := BuildNoteOpensRecord(home, Fixture{Harness: "claude_code", SessionID: "sess_parent", Cwd: t.TempDir()}, mainPath, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(rec.Opened, ",") != early || rec.SubagentsSkipped != 1 {
		t.Fatalf("a record cut off by the budget keeps what it gave and counts as skipped: opened %v, skipped %d", rec.Opened, rec.SubagentsSkipped)
	}
}

func TestNoteOpensRedirectTargetIsAWriteNotARead(t *testing.T) {
	notes := t.TempDir()
	written, appended, read := filepath.Join(notes, "fresh.md"), filepath.Join(notes, "log.md"), filepath.Join(notes, "source.md")
	path := writeTranscript(t, t.TempDir(), strings.Join([]string{
		claudeToolUse(t, "w1", "Bash", map[string]any{"command": "cat > " + written + " <<'EOF'\nnew note\nEOF"}),
		claudeToolUse(t, "w2", "Bash", map[string]any{"command": "cat " + read + " >>'" + appended + "'"}),
	}, "\n")+"\n")
	scan, err := scanNoteOpens(path, []string{notes})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(scan.Opened, ",") != read {
		t.Fatalf("opened = %v, want only the note that was read (%s), not the redirect targets", scan.Opened, read)
	}
}

func TestNoteOpensScanChecksTheClockAfterAMegabyteOfLongLines(t *testing.T) {
	home, notes := noteOpensFixtureHome(t)
	early, late := filepath.Join(notes, "early.md"), filepath.Join(notes, "late.md")
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "sess_parent.jsonl")
	if err := os.WriteFile(mainPath, []byte(claudeToolUse(t, "m1", "Bash", map[string]any{"command": "ls"})+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	subagents := filepath.Join(dir, "sess_parent", "subagents")
	if err := os.MkdirAll(subagents, 0o700); err != nil {
		t.Fatal(err)
	}
	body := subagentRead(t, "e1", early, noteOpensClockEveryBytes) + subagentRead(t, "l1", late, 10)
	if err := os.WriteFile(filepath.Join(subagents, "agent-wide.jsonl"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	stepNoteOpensClock(t, 2)
	rec, err := BuildNoteOpensRecord(home, Fixture{Harness: "claude_code", SessionID: "sess_parent", Cwd: t.TempDir()}, mainPath, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(rec.Opened, ",") != early || rec.SubagentsSkipped != 1 {
		t.Fatalf("a few lines of a megabyte or more must still reach the clock: opened %v, skipped %d", rec.Opened, rec.SubagentsSkipped)
	}
}
