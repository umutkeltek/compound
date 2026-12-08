package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/capgraph"
	"compound/internal/home"
	"compound/internal/hook"
	"compound/internal/tooltopology"
)

// Claude Code keeps at most 10,000 bytes of a hook's additional context and
// replaces anything longer with a 2,000-byte preview. These tests pin the
// session-start text that really reaches the harness (the live JSON
// response), built from a forty-door map and an operator model whose rules are
// as large as the real one's or many times larger. The ceiling is enforced when
// the text is composed, so it holds whatever the private home holds.
const (
	sessionStartCeiling     = 9000
	sessionStartPreviewSize = 2000
)

// sessionStartModel is shaped like a real operator model: rule sections, the
// first one long, then one background section. rulesPerSection sets how long
// the first section is.
func sessionStartModel(firstSectionLines int) (string, string) {
	rule := func(heading string, n int) string {
		var b strings.Builder
		b.WriteString("## " + heading + "\n")
		for i := 1; i <= n; i++ {
			fmt.Fprintf(&b, "- Standing rule %d under %q: a plain sentence the operator wrote, about one hundred characters.\n", i, heading)
		}
		return b.String()
	}
	firstRule := "Standing rule 1 under \"Standing constraints\""
	model := "# Operator model\n" +
		rule("Standing constraints", firstSectionLines) +
		rule("What agents may do without asking", 6) +
		rule("How to write to him", 8) +
		rule("Autonomy", 6) +
		rule("Standing decisions", 8) +
		rule("Who", 12)
	return model, firstRule
}

// worstCaseDoorMap writes forty doors: six failing or human-only with long
// causes, the rest passing with long recipes.
func worstCaseDoorMap(t *testing.T, homePath string) {
	t.Helper()
	var doors []string
	for i := 0; i < 40; i++ {
		status := "PASS"
		switch {
		case i < 4:
			status = "FAIL"
		case i < 6:
			status = "HUMAN"
		}
		doors = append(doors, fmt.Sprintf(`{"door":"door%02d","status":%q,"detail":"cause %02d %s","use":"tool%02d run \"<arg>\" --flag %s"}`,
			i, status, i, strings.Repeat("d", 160), i, strings.Repeat("u", 160)))
	}
	if _, err := tooltopology.Refresh(homePath, tooltopology.Inputs{
		DoorsJSON:       []byte("[" + strings.Join(doors, ",") + "]"),
		DoorsObservedAt: time.Now().Add(-time.Hour),
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
}

// liveSessionStartText runs the real live session-start hook for a harness and
// returns exactly the text the harness receives.
func liveSessionStartText(t *testing.T, harnessFlag, model, cwd, t3Thread string) string {
	t.Helper()
	homePath := t.TempDir()
	t.Setenv("COMPOUND_HOME", homePath)
	t.Setenv("COMPOUND_SESSION_PACK", "")
	t.Setenv("T3CODE_THREAD_ID", t3Thread)
	if err := home.Init(homePath, "test", cliTestNow); err != nil {
		t.Fatalf("init home: %v", err)
	}
	worstCaseDoorMap(t, homePath)
	manifest, err := capgraph.LoadSkillManifest(filepath.Join("..", "..", "fixtures", "skills", "harness-split.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := capgraph.ApplySkillManifest(homePath, manifest, cliTestNow); err != nil {
		t.Fatal(err)
	}
	modelPath := filepath.Join(homePath, filepath.FromSlash(tooltopology.OperatorModelPath))
	if err := os.MkdirAll(filepath.Dir(modelPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(modelPath, []byte(model), 0o644); err != nil {
		t.Fatal(err)
	}
	input := fmt.Sprintf(`{"hook_event_name":"SessionStart","session_id":"sess_budget","cwd":%q,"source":"startup"}`, cwd)
	var code int
	out := captureStdout(t, func() {
		withStdin(t, input, func() {
			code = runHookCommand([]string{"session-start", "--live", "--harness", harnessFlag})
		})
	})
	if code != 0 {
		t.Fatalf("live session-start exit = %d\n%s", code, out)
	}
	var resp claudeLiveHookResponse
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatalf("parse live response: %v\n%s", err, out)
	}
	return resp.HookSpecificOutput.AdditionalContext
}

type sessionStartShell struct {
	name     string
	cwdBytes int
	t3Thread string
}

var sessionStartShells = []sessionStartShell{
	{name: "plain", cwdBytes: 64},
	{name: "t3-long-path", cwdBytes: 160, t3Thread: "thread:project:00000000-0000-4000-8000-000000000000:example"},
}

func sessionStartCheckout(t *testing.T, length int) string {
	t.Helper()
	root, err := os.MkdirTemp("/tmp", "ssb-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	principles := filepath.Join("docs", "architecture", "universal-principles.md")
	data, err := os.ReadFile(filepath.Join("..", "..", principles))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(filepath.Join(root, principles)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, principles), data, 0o644); err != nil {
		t.Fatal(err)
	}
	cwd := root + strings.Repeat("/checkout", length/9+1)
	cwd = cwd[:max(length, len(root))]
	if strings.HasSuffix(cwd, "/") {
		cwd = cwd[:len(cwd)-1] + "x"
	}
	return cwd
}

// The fixture this test replaced used a small model, so the real home's text
// (10,654 bytes on 2026-11-20) passed it while every Claude session got a cut
// preview. A first rule section of 30 lines makes the rules a little larger
// than the real ones; 300 lines is many times the ceiling.
func TestLiveSessionStartTextFitsTheHarnessLimit(t *testing.T) {
	if hook.SessionStartMaxBytes != sessionStartCeiling {
		t.Fatalf("hook ceiling %d, want %d", hook.SessionStartMaxBytes, sessionStartCeiling)
	}
	for _, shell := range sessionStartShells {
		for _, firstSection := range []int{30, 300} {
			for _, harnessFlag := range []string{"claude-code", "codex"} {
				t.Run(fmt.Sprintf("%s/%s/rules-%d", shell.name, harnessFlag, firstSection), func(t *testing.T) {
					testLiveSessionStartFits(t, shell, harnessFlag, firstSection)
				})
			}
		}
	}
}

func testLiveSessionStartFits(t *testing.T, shell sessionStartShell, harnessFlag string, firstSection int) {
	model, firstRule := sessionStartModel(firstSection)
	cwd := sessionStartCheckout(t, shell.cwdBytes)
	text := liveSessionStartText(t, harnessFlag, model, cwd, shell.t3Thread)
	t.Logf("%s session-start text = %d bytes (operator model %d bytes, checkout path %d bytes)", harnessFlag, len(text), len(model), len(cwd))
	if len(text) > sessionStartCeiling {
		t.Fatalf("session-start text is %d bytes, ceiling %d; a harness keeps only a %d-byte preview past 10,000", len(text), sessionStartCeiling, sessionStartPreviewSize)
	}
	head := text
	if len(head) > sessionStartPreviewSize {
		head = head[:sessionStartPreviewSize]
	}
	// (a) The operator's rules open inside the preview.
	wants := []string{"## Operator model", "## Standing constraints", firstRule}
	if shell.t3Thread != "" {
		wants = append(wants, "needs no `t3_background_wait`", `{"taskIds": ["<id>"]}`, cwd)
	} else if strings.Contains(text, "t3_background_wait") {
		t.Fatalf("plain-shell session start names the T3 wait rule:\n%s", head)
	}
	for _, want := range wants {
		if !strings.Contains(head, want) {
			t.Fatalf("%q not inside the first %d bytes:\n%s", want, sessionStartPreviewSize, head)
		}
	}
	// (b) The ask-Compound-first line and the process line, naming
	// commands that exist, sit inside it too.
	var ask, process string
	for _, line := range strings.Split(head, "\n") {
		if strings.Contains(line, "Ask Compound first") {
			ask = line
		}
		if strings.Contains(line, "Defined processes are capability nodes of kind `procedure`") {
			process = line
		}
	}
	if ask == "" || process == "" {
		t.Fatalf("ask line %q / process line %q not inside the first %d bytes:\n%s", ask, process, sessionStartPreviewSize, head)
	}
	for _, want := range []string{"compound orient", "compound ask \"<question>\"", "compound doors serve"} {
		if !strings.Contains(ask, want) {
			t.Fatalf("ask-first line lacks %q: %s", want, ask)
		}
	}
	if !strings.Contains(process, "`compound capability resolve --harness ") {
		t.Fatalf("process line lacks the resolve command: %s", process)
	}
	// What was shortened names the command that prints it.
	if !strings.Contains(text, "`compound doors show` prints them in full") {
		t.Fatalf("shortened door map does not name `compound doors show`")
	}
	if !strings.Contains(text, "Tier-0 constitution: Laws") && !strings.Contains(text, "Tier-0 constitution laws are left out here") {
		t.Fatalf("session-start text lost both the laws and the line that names where they are")
	}
	if firstSection == 30 {
		// Every rule section of a real-sized model arrives whole, and
		// so does every failing and human-only door.
		for i := 0; i < 6; i++ {
			if !strings.Contains(text, fmt.Sprintf("door%02d: cause %02d", i, i)) {
				t.Fatalf("failing or human-only door%02d lost", i)
			}
		}
		for _, want := range []string{"Standing rule 30 under \"Standing constraints\"", "## How to write to him", "Standing rule 8 under \"Standing decisions\""} {
			if !strings.Contains(text, want) {
				t.Fatalf("a rule line was lost: %q", want)
			}
		}
	}
}

// Every command the ask-first and process lines name must be a command the CLI has.
func TestSessionStartAskLineNamesRealCommands(t *testing.T) {
	registry := compoundCommandRegistry()
	for _, name := range []string{"orient", "ask", "doors", "capability"} {
		if _, ok := registry[name]; !ok {
			t.Fatalf("compound %s is not a command", name)
		}
	}
	if _, ok := registry["doors"].SubcommandAdmission["serve"]; !ok {
		t.Fatal("compound doors serve is not a command")
	}
}
