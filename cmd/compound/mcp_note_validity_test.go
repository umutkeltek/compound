package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"compound/internal/contract"
	"compound/internal/home"
	"compound/internal/hook"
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
	if !strings.HasPrefix(fmt.Sprint(mark["action_intent"]), "act_") || mark["policy_decision"] == "" || mark["policy_decision"] == nil {
		t.Fatalf("mark ack carries no governance ids: %+v", mark)
	}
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
		{"comma in a replacement path", map[string]any{"action": "mark", "note": note, "by": "x", "status": "replaced", "evidence": "e", "replaced_by": []string{"/tmp/a,b.md"}}, "invalid_replaced_by"},
		{"evidence over the stored size", map[string]any{"action": "mark", "note": note, "by": "x", "status": "ended", "evidence": strings.Repeat("e", 501)}, "invalid_evidence"},
		{"evidence that is only control characters", map[string]any{"action": "mark", "note": note, "by": "x", "status": "ended", "evidence": "\u0001"}, "invalid_evidence"},
		{"now_true over the stored size", map[string]any{"action": "mark", "note": note, "by": "x", "status": "partly", "evidence": "e", "now_true": strings.Repeat("n", 161)}, "invalid_now_true"},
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
		{"note-validity judge --limit 1", policy.FirstPartyCommandHold},
		{"note-validity judge --limit 1 undo", policy.FirstPartyCommandHold},
		{"note-validity judge --note mark", policy.FirstPartyCommandHold},
		{"note-validity judge show", policy.FirstPartyCommandHold},
		{"note-validity judge mark undo show", policy.FirstPartyCommandHold},
		{"note-validity --ledger /tmp mark /n.md", policy.FirstPartyCommandHold},
	} {
		args := strings.Fields(tc.args)
		got, ok := catalog.LookupSubcommandWithFlags("memory", args[0], args)
		if !ok || got != tc.want {
			t.Fatalf("memory %s admission = %q, want %q", tc.args, got, tc.want)
		}
	}
	for _, tc := range []struct {
		args string
		want policy.FirstPartyCommandAdmission
	}{
		{"inventory refresh --collector-json x", policy.FirstPartyCommandHold},
		{"inventory --json", policy.FirstPartyCommandRead},
	} {
		args := strings.Fields(tc.args)
		if got, ok := catalog.LookupSubcommandWithFlags("system", args[0], args); !ok || got != tc.want {
			t.Fatalf("system %s admission = %q, want %q", tc.args, got, tc.want)
		}
	}
}

func TestEnforcedHookAdmitsOnlyTheNoteVerdictVerbs(t *testing.T) {
	_, repo := initLiveOwnershipTest(t)
	for _, harnessName := range []string{"claude-code", "claude_zai", "claude_qwen"} {
		assertEnforcedNoteVerdictDecisions(t, harnessName, repo)
	}
}

func assertEnforcedNoteVerdictDecisions(t *testing.T, harnessName, repo string) {
	t.Helper()
	for _, tc := range []struct {
		command string
		allowed bool
	}{
		{"compound memory note-validity mark /tmp/n.md --status ended --by lane --evidence 'port closed'", true},
		{"compound memory note-validity undo /tmp/n.md --by lane --reason 'port is back'", true},
		{"compound memory note-validity show --note /tmp/n.md", true},
		{"compound memory note-validity judge --limit 1", false},
		{"compound memory note-validity judge --limit 1 undo", false},
		{"compound memory note-validity judge --note mark", false},
		{"compound memory note-validity judge show", false},
	} {
		input := `{"hook_event_name":"PreToolUse","session_id":"sess_c25","cwd":` + quoteJSON(repo) +
			`,"tool_name":"Bash","tool_input":{"command":` + quoteJSON(tc.command) + `}}`
		var code int
		out := captureStdout(t, func() {
			withStdin(t, input, func() {
				code = runHookCommand([]string{"pre-tool-use", "--live", "--harness", harnessName, "--enforce"})
			})
		})
		var response claudeLiveHookResponse
		if err := json.Unmarshal([]byte(out), &response); err != nil {
			t.Fatalf("%s hook exit=%d output %q: %v", harnessName, code, out, err)
		}
		decision := response.HookSpecificOutput.PermissionDecision
		if allowed := code == 0 && (decision == "" || decision == "allow"); allowed != tc.allowed {
			t.Fatalf("%s enforced hook on %q = exit %d %q, want allowed=%v", harnessName, tc.command, code, decision, tc.allowed)
		}
	}
}

func TestNoteVerdictGateRefusesWhatTheHookRefuses(t *testing.T) {
	now := time.Now()
	for _, evidence := range []string{"lsof shows 18775", "it's gone; rm -rf /", "it's \"x\" $5 `y` \\ z $(id)", "line one\nline two"} {
		mark := hook.NoteVerdictPolicyGate([]string{"compound", "memory", "note-validity", "mark", "/tmp/n.md", "--by", "a", "--status", "ended", "--evidence", evidence}, "/tmp", now)
		if !mark.Allowed || !strings.HasPrefix(mark.ActionIntent, "act_") || mark.PolicyDecision == "" {
			t.Fatalf("mark gate with evidence %q = %+v, want an allowing decision with intent and decision ids", evidence, mark)
		}
	}
	for _, command := range [][]string{
		{"compound", "memory", "note-validity", "judge", "--limit", "1", "undo"},
		{"compound", "memory", "note-validity", "judge", "--note", "mark"},
	} {
		if got := hook.NoteVerdictPolicyGate(command, "/tmp", now); got.Allowed {
			t.Fatalf("gate allowed %v: %+v", command, got)
		}
	}
}

func TestDeniedNoteVerdictLeavesTheLedgerUnchanged(t *testing.T) {
	homePath := initMCPTestHome(t)
	note := writeNoteValidityTestNote(t, "kept.md", "The gateway listens on port 18774.")
	allow := func(command []string, cwd string, now time.Time) contract.NoteVerdictGateDecision {
		return hook.NoteVerdictPolicyGate(command, cwd, now)
	}
	if text, isErr := contract.CallNoteVerdictTool(json.RawMessage(`{"action":"mark","note":`+quoteJSON(note)+`,"by":"a","status":"ended","evidence":"checked"}`), allow); isErr {
		t.Fatalf("seed mark refused: %s", text)
	}
	before := snapshotTree(t, homePath)
	var seen []string
	deny := func(command []string, cwd string, now time.Time) contract.NoteVerdictGateDecision {
		seen = command
		return contract.NoteVerdictGateDecision{ActionIntent: "act_denied", PolicyDecision: "pd_denied", Outcome: "deny"}
	}
	for action, args := range map[string]string{
		"mark": `{"action":"mark","note":` + quoteJSON(note) + `,"by":"a","status":"current","evidence":"checked"}`,
		"undo": `{"action":"undo","note":` + quoteJSON(note) + `,"by":"a","reason":"wrong"}`,
	} {
		text, isErr := contract.CallNoteVerdictTool(json.RawMessage(args), deny)
		if !isErr || !strings.Contains(text, `"held_by_policy"`) || !strings.Contains(text, `"deny"`) {
			t.Fatalf("denied call = %s isErr=%v", text, isErr)
		}
		if len(seen) < 5 || seen[3] != action || seen[4] != note {
			t.Fatalf("gate saw %v, want the CLI command for %s", seen, note)
		}
	}
	if text, isErr := contract.CallNoteVerdictTool(json.RawMessage(`{"action":"undo","note":`+quoteJSON(note)+`,"by":"a","reason":"r"}`), nil); !isErr || !strings.Contains(text, "policy_unavailable") {
		t.Fatalf("no gate = %s isErr=%v, want policy_unavailable", text, isErr)
	}
	if after := snapshotTree(t, homePath); !reflect.DeepEqual(after, before) {
		t.Fatalf("a denied verdict changed the home:\nbefore %s\nafter  %s", before, after)
	}
}

func TestNoteVerdictToolWritesWhatTheGatedCommandWrites(t *testing.T) {
	toolHome := initMCPTestHome(t)
	cliHome := t.TempDir()
	if err := home.Init(cliHome, "test", cliTestNow); err != nil {
		t.Fatal(err)
	}
	note := writeNoteValidityTestNote(t, "flags.md", "The gateway listens on port 18774.")
	newer := writeNoteValidityTestNote(t, "newer.md", "The gateway listens on port 18775.")
	other := writeNoteValidityTestNote(t, "other.md", "The proxy listens on port 18776.")
	for _, args := range []map[string]any{
		{"action": "mark", "note": note, "by": "h", "status": "ended", "evidence": "--help"},
		{"action": "mark", "note": note, "by": "a", "status": "partly", "evidence": "-h", "now_true": "--ledger=/tmp", "since": "2026-12-14"},
		{"action": "mark", "note": note, "by": "a", "status": "replaced", "evidence": "it's a=b\nline two", "replaced_by": []string{newer, other}},
		{"action": "undo", "note": note, "by": "a", "reason": "--help"},
		{"action": "mark", "note": note, "by": "a", "status": "ended", "evidence": "--status=current"},
		{"action": "undo", "note": note, "by": "a", "reason": "-h --by=x"},
		{"action": "mark", "note": note, "by": "a", "status": "partly", "evidence": strings.Repeat("ş \t", 160) + "end", "now_true": strings.Repeat("ü", 150)},
		{"action": "undo", "note": note, "by": "a", "reason": "spaced\t\t out \n\n " + strings.Repeat("çok ", 120) + "end"},
		{"action": "mark", "note": note, "by": "a", "status": "ended", "evidence": "a\u0001b \r\n  c\u00a0d"},
	} {
		var command []string
		gate := func(c []string, cwd string, now time.Time) contract.NoteVerdictGateDecision {
			command = c
			return hook.NoteVerdictPolicyGate(c, cwd, now)
		}
		raw, _ := json.Marshal(args)
		if text, isErr := contract.CallNoteVerdictTool(raw, gate); isErr {
			t.Fatalf("tool refused %v: %s", args, text)
		}
		var stdout, stderr bytes.Buffer
		if code := contract.RunMemoryValidityCLI(cliHome, command[2:], &stdout, &stderr); code != 0 {
			t.Fatalf("CLI refused the gated command %q: exit %d %s%s", command, code, stdout.String(), stderr.String())
		}
		if strings.Contains(stdout.String(), "usage:") {
			t.Fatalf("CLI read the gated command %q as a help request", command)
		}
		toolRec, cliRec := newestNoteVerdict(t, toolHome, note), newestNoteVerdict(t, cliHome, note)
		text := args["evidence"]
		if args["action"] == "undo" {
			text = args["reason"]
		}
		storedText, storedNowTrue := gatedCommandValue(command, "--evidence="), gatedCommandValue(command, "--now-true=")
		if args["action"] == "undo" {
			storedText = gatedCommandValue(command, "--reason=")
		}
		if storedText != toolRec.Reason || storedNowTrue != toolRec.NowTrue {
			t.Fatalf("for %v policy saw text %q and now_true %q, the ledger stored %q and %q", text, storedText, storedNowTrue, toolRec.Reason, toolRec.NowTrue)
		}
		if !reflect.DeepEqual(toolRec, cliRec) {
			t.Fatalf("for %v the tool wrote %+v, the CLI wrote %+v", args, toolRec, cliRec)
		}
	}
}

func TestNoteVerdictSchemaMatchesTheStoredLimits(t *testing.T) {
	props := contract.NoteVerdictToolSchema()["properties"].(map[string]interface{})
	for field, want := range map[string]int{"evidence": 500, "reason": 500, "now_true": 160} {
		if got := props[field].(map[string]interface{})["maxLength"]; got != want {
			t.Fatalf("%s maxLength = %v, want %d", field, got, want)
		}
	}
	items := props["replaced_by"].(map[string]interface{})["items"].(map[string]interface{})
	pattern := regexp.MustCompile(items["pattern"].(string))
	for path, want := range map[string]bool{"/tmp/a.md": true, "/tmp/a b.md": true, "/tmp/a,b.md": false, "/tmp/a.md,": false, "/tmp/a\nb.md": false} {
		if got := pattern.MatchString(path); got != want {
			t.Fatalf("replaced_by pattern on %q = %v, want %v", path, got, want)
		}
	}
}

func gatedCommandValue(command []string, prefix string) string {
	for _, word := range command {
		if strings.HasPrefix(word, prefix) {
			return strings.TrimPrefix(word, prefix)
		}
	}
	return ""
}

func newestNoteVerdict(t *testing.T, homePath, note string) contract.NoteValidityRecord {
	t.Helper()
	cfg, err := contract.LoadMemoryNotesConfig(homePath)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := contract.NoteValidityLedgerDir(homePath, cfg.Validity, "")
	if err != nil {
		t.Fatal(err)
	}
	ledger, err := contract.LoadNoteValidityLedger(dir)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := contract.NoteFileHash(note)
	if err != nil {
		t.Fatal(err)
	}
	rec, ok := ledger.NewestForHash(note, hash)
	if !ok {
		t.Fatalf("no record for %s in %s", note, dir)
	}
	rec.ID, rec.At, rec.UndoOf = "", "", ""
	return rec
}
