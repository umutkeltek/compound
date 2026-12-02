package hook

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestLightLineKeepsOnlyNamesAndFingerprintsEverythingElse(t *testing.T) {
	long := strings.Repeat("é", 299) + "xyCANARY"
	raw, _ := json.Marshal(map[string]any{
		"hook_event_name": "PreToolUse", "session_id": "s1", "cwd": "/w", "tool_name": "Grep",
		"transcript_path": "/t.jsonl", "prompt_echo": "CANARY top-level text",
		"tool_input": map[string]any{
			"pattern": "invoice", "path": "/w", "paths": []string{"/w/a", "/w/b"}, "url": "https://example.com",
			"command": long, "content": "CANARY body", "edits": []map[string]string{{"old_string": "CANARY"}},
			"file_path": map[string]string{"nested": "CANARY"},
		},
	})
	line := LightSpoolLine(NewSpoolLine("pre-tool-use", "claude_code", DecodeSpoolInput(raw), recordsTestNow, nil))
	encoded, _ := json.Marshal(line)
	if bytes.Contains(encoded, []byte("CANARY")) {
		t.Fatalf("light line kept free text: %s", encoded)
	}
	var input struct {
		Cwd        string         `json:"cwd"`
		Session    string         `json:"session_id"`
		Transcript string         `json:"transcript_path"`
		ToolInput  map[string]any `json:"tool_input"`
	}
	if err := json.Unmarshal(line.Input, &input); err != nil {
		t.Fatal(err)
	}
	if input.Cwd != "/w" || input.Session != "s1" || input.Transcript != "/t.jsonl" || input.ToolInput["pattern"] != "invoice" ||
		input.ToolInput["path"] != "/w" || input.ToolInput["url"] != "https://example.com" || len(input.ToolInput["paths"].([]any)) != 2 {
		t.Fatalf("light line lost a naming field: %s", line.Input)
	}
	if cmd := input.ToolInput["command"].(string); len([]rune(cmd)) != RecordsCommandMaxRunes || !strings.HasSuffix(cmd, "éx") {
		t.Fatalf("command not cut to %d characters: %q", RecordsCommandMaxRunes, cmd)
	}
	for _, key := range []string{"prompt_echo", "tool_input.command", "tool_input.content", "tool_input.edits", "tool_input.file_path"} {
		if fp, ok := line.Omitted[key]; !ok || len(fp.SHA256) != 64 || fp.Bytes == 0 {
			t.Fatalf("omitted[%s] = %+v (all: %+v)", key, fp, line.Omitted)
		}
	}
	if line.Records != RecordsLight {
		t.Fatalf("records marker = %q", line.Records)
	}
}

func TestUnknownToolInputShapeLandsAsFingerprints(t *testing.T) {
	for _, raw := range []string{
		`{"session_id":"s1","tool_name":"mcp__new__tool","tool_input":{"subject":"CANARY","body":{"html":"CANARY"},"count":3}}`,
		`{"session_id":"s1","tool_name":"mcp__new__tool","tool_input":"CANARY as a bare string"}`,
		`{"session_id":"s1","tool_name":"mcp__new__tool","tool_input":["CANARY"],"future_field":{"text":"CANARY"}}`,
		`{"session_id":"s1","tool_name":"Bash","tool_input":{"command":{"script":"CANARY"}}}`,
	} {
		line := LightSpoolLine(NewSpoolLine("pre-tool-use", "codex", DecodeSpoolInput([]byte(raw)), recordsTestNow, nil))
		encoded, _ := json.Marshal(line)
		if bytes.Contains(encoded, []byte("CANARY")) || len(line.Omitted) == 0 {
			t.Fatalf("unknown shape kept text or no fingerprint:\n in %s\nout %s", raw, encoded)
		}
	}
}

func TestRecordsCommandSwitchesAndSaysOldRecordsStay(t *testing.T) {
	homePath := recordsTestHome(t, "")
	runRecordsSpool(t, `{"session_id":"s1","tool_name":"Write","tool_input":{"file_path":"/w/a","content":"full text"}}`, time.Now())
	var stdout, stderr bytes.Buffer
	if code := RunRecordsCommand([]string{"show"}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "Records: full") {
		t.Fatalf("show on a home without the setting: %d %s %s", code, stdout.String(), stderr.String())
	}
	stdout.Reset()
	if code := RunRecordsCommand([]string{"light"}, &stdout, &stderr); code != 0 {
		t.Fatalf("light: %d %s", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "Records: light") || !strings.Contains(out, "not rewritten") || !strings.Contains(out, "delete the day files") {
		t.Fatalf("light output = %s", out)
	}
	setting, exists, err := LoadRecordsSetting(homePath)
	if err != nil || !exists || setting.Mode != RecordsLight || setting.KeepDays != RecordsDefaultKeepDays {
		t.Fatalf("saved setting = %+v exists=%v err=%v", setting, exists, err)
	}
	runRecordsSpool(t, `{"session_id":"s1","tool_name":"Write","tool_input":{"file_path":"/w/a","content":"second text"}}`, time.Now())
	stdout.Reset()
	if code := RunRecordsCommand([]string{"steps", "--last", "5"}, &stdout, &stderr); code != 0 {
		t.Fatalf("steps: %d %s", code, stderr.String())
	}
	if steps := stdout.String(); strings.Count(steps, "\n") != 2 || !strings.Contains(steps, "fingerprint only: content") || strings.Contains(steps, "second text") {
		t.Fatalf("steps output = %s", steps)
	}
	stdout.Reset()
	if code := RunRecordsCommand([]string{"full", "--keep-days", "7"}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "Records: full") {
		t.Fatalf("full: %d %s", code, stdout.String())
	}
	if setting, _, _ := LoadRecordsSetting(homePath); setting.Mode != RecordsFull || setting.KeepDays != 7 {
		t.Fatalf("full setting = %+v", setting)
	}
}
