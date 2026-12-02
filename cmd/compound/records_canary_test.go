package main

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"compound/internal/home"
	"compound/internal/hook"
)

const recordsCanary = "CANARYq7Zt"

func writeRecordsSettingFile(t *testing.T, homePath, body string) {
	t.Helper()
	path := filepath.Join(homePath, "config", "records.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func runLiveHookStdin(t *testing.T, input string, args ...string) {
	t.Helper()
	var code int
	captureStdout(t, func() {
		withStdin(t, input, func() {
			code = runHookCommand(args)
		})
	})
	if code != 0 {
		t.Fatalf("hook %v exit %d", args, code)
	}
}

func driveEveryHookWithCanary(t *testing.T, homePath string) {
	t.Helper()
	repo := t.TempDir()
	cwd := quoteJSON(repo)
	file := quoteJSON(filepath.Join(repo, "letter.txt"))
	longCommand := "echo " + strings.Repeat("x", 320) + " " + recordsCanary
	written := "Dear client, " + recordsCanary + " owes 1200."
	toolCalls := []string{
		`"tool_name":"Write","tool_input":{"file_path":` + file + `,"content":` + quoteJSON(written) + `}`,
		`"tool_name":"Edit","tool_input":{"file_path":` + file + `,"old_string":` + quoteJSON("old "+recordsCanary) + `,"new_string":` + quoteJSON("new "+recordsCanary) + `}`,
		`"tool_name":"Bash","tool_input":{"command":` + quoteJSON(longCommand) + `,"description":` + quoteJSON("say "+recordsCanary) + `}`,
		`"tool_name":"NotebookEdit","tool_input":{"notebook_path":` + quoteJSON(filepath.Join(repo, "a.ipynb")) + `,"new_source":` + quoteJSON("print('"+recordsCanary+"')") + `,"cell_type":"code"}`,
		`"tool_name":"mcp__mail__send","tool_input":{"to":"client","body":` + quoteJSON("letter "+recordsCanary) + `,"extra":{"note":` + quoteJSON(recordsCanary) + `}}`,
	}
	type shape struct {
		harness, sessionEnd string
		spool, prompt       bool
	}
	shapes := []shape{
		{harness: "claude_code", sessionEnd: "session-end", spool: true},
		{harness: "codex", sessionEnd: "session-end", spool: true, prompt: true},
		{harness: "opencode", prompt: true},
		{harness: "oh_my_pi", sessionEnd: "session-end", prompt: true},
	}
	for _, s := range shapes {
		session := quoteJSON("sess_records_" + s.harness)
		runLiveHookStdin(t, `{"hook_event_name":"SessionStart","session_id":`+session+`,"cwd":`+cwd+`,"source":"startup"}`, "session-start", "--live", "--harness", s.harness)
		if s.prompt {
			runLiveHookStdin(t, `{"hook_event_name":"UserPromptSubmit","session_id":`+session+`,"cwd":`+cwd+`,"prompt":`+quoteJSON("write the letter "+recordsCanary)+`}`, "user-prompt-submit", "--live", "--harness", s.harness)
		}
		for _, call := range toolCalls {
			pre := `{"hook_event_name":"PreToolUse","session_id":` + session + `,"cwd":` + cwd + `,` + call + `}`
			if s.spool {
				if _, code := runSpool(t, s.harness, pre); code != 0 {
					t.Fatalf("%s spool exit %d", s.harness, code)
				}
			} else if s.harness != "opencode" {
				runLiveHookStdin(t, pre, "pre-tool-use", "--live", "--harness", s.harness)
			}
			post := `{"hook_event_name":"PostToolUse","session_id":` + session + `,"cwd":` + cwd + `,` + call + `,"tool_response":` + quoteJSON("ok "+recordsCanary) + `}`
			runLiveHookStdin(t, post, "post-tool-use", "--live", "--harness", s.harness)
		}
		if s.sessionEnd != "" {
			runLiveHookStdin(t, `{"hook_event_name":"SessionEnd","session_id":`+session+`,"cwd":`+cwd+`,"reason":"exit"}`, s.sessionEnd, "--live", "--harness", s.harness)
		}
	}
	var stdout, stderr bytes.Buffer
	if code := hook.RunDrainCommand([]string{"--once"}, &stdout, &stderr, newHookSpoolReplay); code != 0 {
		t.Fatalf("drain exit %d: %s", code, stderr.String())
	}
}

func filesHoldingCanary(t *testing.T, homePath string) []string {
	t.Helper()
	var found []string
	err := filepath.WalkDir(homePath, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if bytes.Contains(data, []byte(recordsCanary)) {
			rel, _ := filepath.Rel(homePath, path)
			found = append(found, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestLightHomeKeepsNoDocumentTextFromAnyHook(t *testing.T) {
	homePath := initSpoolTestHome(t)
	writeRecordsSettingFile(t, homePath, `{"schema_version":"compound.records_setting.v0.1","mode":"light","keep_days":30}`)
	driveEveryHookWithCanary(t, homePath)
	if found := filesHoldingCanary(t, homePath); len(found) > 0 {
		t.Fatalf("a light home kept document text in %v", found)
	}
	lines := spoolLines(t, homePath)
	if len(lines) != 10 {
		t.Fatalf("spool lines = %d, want 10 (5 calls x 2 spooled harnesses)", len(lines))
	}
	for _, line := range lines {
		if !bytes.Contains(line.Input, []byte(`"session_id"`)) || !bytes.Contains(line.Input, []byte(`"tool_input"`)) {
			t.Fatalf("light line lost its naming fields: %s", line.Input)
		}
	}
}

func TestFullHomeCanaryScanSeesTheText(t *testing.T) {
	homePath := initSpoolTestHome(t)
	driveEveryHookWithCanary(t, homePath)
	found := filesHoldingCanary(t, homePath)
	if len(found) == 0 {
		t.Fatal("the canary scan found nothing in a full home, so it cannot prove a light home clean")
	}
	for _, rel := range found {
		if !strings.HasPrefix(filepath.ToSlash(rel), hook.SpoolRelDir+"/") {
			t.Fatalf("document text outside the spool in a full home: %s", rel)
		}
	}
}

func TestInitWritesLightOnlyForTheHomeItCreates(t *testing.T) {
	base := t.TempDir()
	for _, existing := range []bool{false, true} {
		homePath := filepath.Join(t.TempDir(), "home")
		t.Setenv("COMPOUND_HOME", homePath)
		if existing {
			if err := home.Init(homePath, home.HomeKindGlobal, cliTestNow); err != nil {
				t.Fatal(err)
			}
		}
		var stdout, stderr bytes.Buffer
		hook.RunInitCommand([]string{"--base", base, "--binary", filepath.Join(base, "compound")}, &stdout, &stderr)
		_, err := os.Stat(filepath.Join(homePath, "config", "records.json"))
		out := stdout.String()
		if existing {
			if err == nil || !strings.Contains(out, "Records: full") || !strings.Contains(out, "compound records light") {
				t.Fatalf("existing home: setting written=%v, out=%s", err == nil, out)
			}
			continue
		}
		if err != nil || !strings.Contains(out, "Records: light") {
			t.Fatalf("new home: setting err=%v, out=%s stderr=%s", err, out, stderr.String())
		}
	}
}
