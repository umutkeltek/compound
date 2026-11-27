package hook

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	if strings.Join(rec.Opened, ",") != noteA+","+noteB {
		t.Fatalf("opened = %v, want [%s %s]", rec.Opened, noteA, noteB)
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
	packIDs, opened, indexOpened, err := scanNoteOpens(path, []string{notes})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(indexOpened, ",") != index+","+topic {
		t.Fatalf("index opened = %v", indexOpened)
	}
	if strings.Join(opened, ",") != catted+","+sedded+","+globbed {
		t.Fatalf("opened = %v (a reader command names both; ls is not a read; a nested file is not a note; a glob is a search whose result names the file)", opened)
	}
	if len(packIDs) != 0 {
		t.Fatalf("pack ids = %v", packIDs)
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
	packIDs, opened, _, err := scanNoteOpens(path, []string{notes})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(packIDs, ",") != "ctx_00000000000000aa" || strings.Join(opened, ",") != note {
		t.Fatalf("codex: pack ids %v, opened %v", packIDs, opened)
	}
}
