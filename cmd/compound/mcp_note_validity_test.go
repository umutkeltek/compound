package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"compound/internal/contract"
	"compound/internal/policy"
)

func callNoteValidityTool(t *testing.T, homePath string, id int, args map[string]any) map[string]interface{} {
	t.Helper()
	argsBytes, _ := json.Marshal(args)
	call, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": id, "method": "tools/call",
		"params": map[string]any{"name": contract.NoteVerdictToolName, "arguments": json.RawMessage(argsBytes)},
	})
	env := rawResp(t, runReadyMCPTransport(t, nil, []string{string(call)}, homePath), id)
	if env["error"] != nil {
		t.Fatalf("JSON-RPC error: %+v", env["error"])
	}
	return env["result"].(map[string]interface{})
}

func writeNoteValidityTestNote(t *testing.T, name, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte("---\nname: "+name+"\ndescription: test note\n---\n"+body+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestMCPNoteValidityMarkAndUndoLandInTheCLILedger(t *testing.T) {
	homePath := initMCPTestHome(t)
	note := writeNoteValidityTestNote(t, "old-port.md", "The gateway listens on port 18774.")
	newer := writeNoteValidityTestNote(t, "new-port.md", "The gateway listens on port 18775.")
	cfg, err := contract.LoadMemoryNotesConfig(homePath)
	if err != nil {
		t.Fatal(err)
	}
	cliLedger, err := contract.NoteValidityLedgerDir(homePath, cfg.Validity, "")
	if err != nil {
		t.Fatal(err)
	}

	res := callNoteValidityTool(t, homePath, 1, map[string]any{
		"action": "mark", "note": note, "by": "claude_code:seat2-c25-test", "status": "replaced",
		"evidence": "lsof shows the gateway on 18775", "replaced_by": []string{newer}, "since": "2026-12-14",
	})
	if isErr, _ := res["isError"].(bool); isErr {
		t.Fatalf("mark refused: %+v", res)
	}
	mark := decodeMCPStructuredContent(t, res)
	if mark["schema"] != contract.NoteVerdictToolAckSchema || mark["action"] != "mark" || mark["status"] != "replaced" || mark["basis"] != contract.NoteBasisChecked {
		t.Fatalf("mark ack = %+v", mark)
	}
	if mark["ledger"] != contract.NoteValidityRelDir {
		t.Fatalf("mark ledger = %v, want the CLI's ledger %s", mark["ledger"], cliLedger)
	}
	hash, err := contract.NoteFileHash(note)
	if err != nil {
		t.Fatal(err)
	}
	ledger, err := contract.LoadNoteValidityLedger(cliLedger)
	if err != nil {
		t.Fatal(err)
	}
	rec, ok := ledger.NewestForHash(note, hash)
	if !ok || rec.ID != mark["id"] || rec.Status != contract.NoteStatusReplaced || rec.Basis != contract.NoteBasisChecked ||
		len(rec.ReplacedBy) != 1 || rec.ReplacedBy[0] != newer || rec.Since != "2026-12-14" {
		t.Fatalf("ledger record = %+v ok=%v, want the tool's checked mark", rec, ok)
	}

	res = callNoteValidityTool(t, homePath, 2, map[string]any{
		"action": "undo", "note": note, "by": "claude_code:seat2-c25-test", "reason": "the port moved back",
	})
	if isErr, _ := res["isError"].(bool); isErr {
		t.Fatalf("undo refused: %+v", res)
	}
	undo := decodeMCPStructuredContent(t, res)
	if undo["undo_of"] != mark["id"] || undo["status"] != contract.NoteStatusCurrent || undo["ledger"] != contract.NoteValidityRelDir {
		t.Fatalf("undo ack = %+v", undo)
	}
	ledger, err = contract.LoadNoteValidityLedger(cliLedger)
	if err != nil {
		t.Fatal(err)
	}
	if !ledger.Undone(mark["id"].(string)) {
		t.Fatalf("ledger does not show %v undone", mark["id"])
	}

	var stdout, stderr bytes.Buffer
	code := contract.RunMemoryValidityCLI(homePath, []string{"note-validity", "show", "--note", note}, &stdout, &stderr)
	if code != 0 || !strings.Contains(stdout.String(), "pinned") {
		t.Fatalf("CLI show exit=%d out=%q err=%q, want the tool's undo seen by the CLI", code, stdout.String(), stderr.String())
	}
}

func TestMCPNoteValidityRefusesIncompleteVerdicts(t *testing.T) {
	homePath := initMCPTestHome(t)
	note := writeNoteValidityTestNote(t, "a.md", "A fact.")
	for _, tc := range []struct {
		name string
		args map[string]any
		code string
	}{
		{"no evidence", map[string]any{"action": "mark", "note": note, "by": "x", "status": "ended"}, "invalid_evidence"},
		{"judge status", map[string]any{"action": "mark", "note": note, "by": "x", "status": "check", "evidence": "e"}, "invalid_status"},
		{"relative note", map[string]any{"action": "mark", "note": "a.md", "by": "x", "status": "ended", "evidence": "e"}, "invalid_note"},
		{"bad date", map[string]any{"action": "mark", "note": note, "by": "x", "status": "ended", "evidence": "e", "since": "14.12.2026"}, "invalid_since"},
		{"undo without reason", map[string]any{"action": "undo", "note": note, "by": "x"}, "invalid_reason"},
		{"undo with status", map[string]any{"action": "undo", "note": note, "by": "x", "reason": "r", "status": "current"}, "undo_takes_only_note_by_reason"},
		{"undo with nothing to undo", map[string]any{"action": "undo", "note": note, "by": "x", "reason": "r"}, "note_validity_undo_refused"},
		{"unknown action", map[string]any{"action": "judge", "note": note, "by": "x"}, "invalid_action"},
		{"ledger override", map[string]any{"action": "undo", "note": note, "by": "x", "reason": "r", "ledger": "/tmp"}, "invalid_arguments"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := callNoteValidityTool(t, homePath, 3, tc.args)
			if isErr, _ := res["isError"].(bool); !isErr {
				t.Fatalf("accepted %+v: %+v", tc.args, res)
			}
			block := res["content"].([]interface{})[0].(map[string]interface{})
			if !strings.Contains(block["text"].(string), `"`+tc.code+`"`) {
				t.Fatalf("error = %s, want %s", block["text"], tc.code)
			}
		})
	}
	if entries, _ := os.ReadDir(filepath.Join(homePath, filepath.FromSlash(contract.NoteValidityRelDir))); len(entries) != 0 {
		t.Fatalf("refused calls wrote %d ledger files", len(entries))
	}
}

func TestNoteValidityMarkAndUndoAreGovernedCommands(t *testing.T) {
	catalog := firstPartyCommandCatalog()
	for _, tc := range []struct {
		args string
		want policy.FirstPartyCommandAdmission
	}{
		{"note-validity mark /n.md --status current --by a --evidence b", policy.FirstPartyCommandGoverned},
		{"note-validity undo /n.md --by a --reason b", policy.FirstPartyCommandGoverned},
		{"note-validity show /n.md", policy.FirstPartyCommandRead},
	} {
		args := strings.Fields(tc.args)
		got, ok := catalog.LookupSubcommandWithFlags("memory", args[0], args)
		if !ok || got != tc.want {
			t.Fatalf("memory %s admission = %q, want %q", tc.args, got, tc.want)
		}
	}
	got, ok := catalog.LookupSubcommandWithFlags("memory", "note-validity", strings.Fields("note-validity judge --limit 1"))
	if !ok || got == policy.FirstPartyCommandGoverned || got == policy.FirstPartyCommandRead {
		t.Fatalf("note-validity judge admission = %q, want it held", got)
	}
}
