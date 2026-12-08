package hookplan

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"compound/internal/harness"
	"compound/internal/home"
)

func writePromptBriefingHome(t *testing.T, homePath, setting string) {
	t.Helper()
	path := home.HomeConfigPath(homePath)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	body := "schema_version: " + home.HomeConfigSchemaVersion + "\n"
	if setting != "" {
		body += "prompt_briefing: " + setting + "\n"
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func compileClaudeCodeDefault(t *testing.T, promptBriefing bool) CompiledPosture {
	t.Helper()
	compiled, err := CompileDefaultPosture(DefaultPostureRequest{
		Harness:         "claude-code",
		Registry:        harness.DefaultRegistry(),
		HandlerRef:      "compound",
		HandlerRevision: "sha256:handler-fixture",
		PromptBriefing:  promptBriefing,
	})
	if err != nil {
		t.Fatal(err)
	}
	return compiled
}

func TestDefaultPostureAddsClaudeCodePromptHookOnlyForPromptBriefing(t *testing.T) {
	off := compileClaudeCodeDefault(t, false)
	plain, err := CompileDefaultPosture(DefaultPostureRequest{
		Harness:         "claude-code",
		Registry:        harness.DefaultRegistry(),
		HandlerRef:      "compound",
		HandlerRevision: "sha256:handler-fixture",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(off, plain) {
		t.Fatalf("setting off changed the claude-code plan:\noff   %+v\nplain %+v", off, plain)
	}
	for _, binding := range off.HookPlan.Bindings {
		if binding.Event == "UserPromptSubmit" {
			t.Fatalf("setting off bound UserPromptSubmit: %+v", binding)
		}
	}

	on := compileClaudeCodeDefault(t, true)
	assertCompiledIntention(t, on, IntentionPrepareTurnContext, DispositionNative, []string{"UserPromptSubmit"})
	if err := validateInstallableDefaultPosture("claude-code", on); err != nil {
		t.Fatalf("claude-code plan with the prompt briefing is not installable: %v", err)
	}
	if len(on.HookPlan.Bindings) != len(off.HookPlan.Bindings)+1 {
		t.Fatalf("setting on bindings = %d, want off (%d) plus one", len(on.HookPlan.Bindings), len(off.HookPlan.Bindings))
	}

	for _, other := range []string{"codex", "claude-zai", "claude-minimax", "claude-qwen"} {
		a, errA := CompileDefaultPosture(DefaultPostureRequest{Harness: other, Registry: harness.DefaultRegistry(), HandlerRef: "compound", HandlerRevision: "sha256:handler-fixture"})
		b, errB := CompileDefaultPosture(DefaultPostureRequest{Harness: other, Registry: harness.DefaultRegistry(), HandlerRef: "compound", HandlerRevision: "sha256:handler-fixture", PromptBriefing: true})
		if errA != nil || errB != nil {
			t.Fatalf("%s: %v %v", other, errA, errB)
		}
		if !reflect.DeepEqual(a, b) {
			t.Fatalf("%s plan changed with PromptBriefing", other)
		}
	}
}

func installedSettings(t *testing.T, base, harnessName string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(base, ConfigRel(harnessName, "global")))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestInstallClaudeCodePromptHookFollowsHomeSetting(t *testing.T) {
	const binary = "/usr/local/bin/compound"
	promptCommand := HookCommandForEvent(binary, "claude-code", "UserPromptSubmit")
	if promptCommand != "'"+binary+"' hook user-prompt-submit --live --harness claude_code" {
		t.Fatalf("unexpected prompt hook command %q", promptCommand)
	}

	offBase, offHome := t.TempDir(), t.TempDir()
	t.Setenv("COMPOUND_HOME", offHome)
	if _, err := InstallHooks(offBase, binary, "global", []string{"claude-code", "codex"}, false); err != nil {
		t.Fatal(err)
	}
	offClaude := installedSettings(t, offBase, "claude-code")
	offCodex := installedSettings(t, offBase, "codex")
	if bytes.Contains(offClaude, []byte("UserPromptSubmit")) {
		t.Fatalf("setting absent installed a prompt hook:\n%s", offClaude)
	}

	base, homePath := t.TempDir(), t.TempDir()
	t.Setenv("COMPOUND_HOME", homePath)
	writePromptBriefingHome(t, homePath, "false")
	if _, err := InstallHooks(base, binary, "global", []string{"claude-code", "codex"}, false); err != nil {
		t.Fatal(err)
	}
	if got := installedSettings(t, base, "claude-code"); !bytes.Equal(got, offClaude) {
		t.Fatalf("prompt_briefing: false changed the claude-code install:\n%s", got)
	}

	writePromptBriefingHome(t, homePath, "true")
	check, err := InstallHooks(base, binary, "global", []string{"claude-code"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if action := hookInstallEntryForHarness(t, check, "claude-code").Action; action != "absent" {
		t.Fatalf("check with the setting on = %q, want absent until installed", action)
	}
	rep, err := InstallHooks(base, binary, "global", []string{"claude-code", "codex"}, false)
	if err != nil {
		t.Fatal(err)
	}
	on := installedSettings(t, base, "claude-code")
	if !bytes.Contains(on, []byte(`"UserPromptSubmit"`)) || !strings.Contains(string(on), promptCommand) {
		t.Fatalf("setting on did not install the prompt hook:\n%s", on)
	}
	if got := installedSettings(t, base, "codex"); !bytes.Equal(got, offCodex) {
		t.Fatalf("setting on changed the codex install:\n%s", got)
	}
	found := false
	for _, binding := range hookInstallEntryForHarness(t, rep, "claude-code").Bindings {
		found = found || binding.Event == "UserPromptSubmit"
	}
	if !found {
		t.Fatalf("install report omits the prompt hook: %+v", rep)
	}

	writePromptBriefingHome(t, homePath, "")
	if _, err := InstallHooks(base, binary, "global", []string{"claude-code"}, false); err != nil {
		t.Fatal(err)
	}
	if got := installedSettings(t, base, "claude-code"); !bytes.Equal(got, offClaude) {
		t.Fatalf("reinstall with the setting off left a different file:\n%s\nwant\n%s", got, offClaude)
	}
}
