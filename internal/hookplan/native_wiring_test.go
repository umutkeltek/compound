package hookplan

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"compound/internal/harness"
)

func TestScratchInstallThenRealInstallKeepsEachHookOnce(t *testing.T) {
	base := t.TempDir()
	t.Setenv("COMPOUND_HOME", filepath.Join(base, ".compound"))
	writePromptBriefingHome(t, filepath.Join(base, ".compound"), "true")
	for _, name := range []string{"claude-code", "codex"} {
		install := func(binary string) []byte {
			t.Helper()
			if _, err := InstallHooks(base, binary, "global", []string{name}, false); err != nil {
				t.Fatal(err)
			}
			return installedSettings(t, base, name)
		}
		install("/scratch/compound-r3")
		install("/scratch/compound-r3")
		real := install("/opt/compound")
		if again := install("/opt/compound"); !bytes.Equal(real, again) {
			t.Fatalf("%s: a second real install changed the file:\n%s", name, again)
		}
		if bytes.Contains(real, []byte("compound-r3")) {
			t.Fatalf("%s: the scratch program survived the real install:\n%s", name, real)
		}
		doc := readJSON(t, filepath.Join(base, ConfigRel(name, "global")))
		bindings, _, err := compiledManagedHookBindings("compound", name, "global", nil, filepath.Join(base, ".compound"))
		if err != nil {
			t.Fatal(err)
		}
		hooks := doc["hooks"].(map[string]any)
		for _, binding := range bindings {
			n := 0
			for _, group := range hooks[binding.Event].([]any) {
				for _, hook := range group.(map[string]any)["hooks"].([]any) {
					if _, _, target := compoundHookInvocation(hook.(map[string]any)["command"].(string)); target == runtimeHarnessName(name) {
						n++
					}
				}
			}
			if n != 1 {
				t.Fatalf("%s %s: %d Compound hooks after scratch then real install:\n%s", name, binding.Event, n, real)
			}
		}
	}
}

func TestSessionEndRecogniserIgnoresTheProgramName(t *testing.T) {
	for _, command := range []string{
		"/scratch/compound-r3 hook session-end-adapter --live --harness claude_code",
		"'/tmp/a b/compound-dev' hook session-end-adapter --live --harness claude_code",
		"wrapper hook session-end --live --harness codex",
	} {
		if !hookIsCompoundEvent(map[string]any{"command": command}, "SessionEnd") {
			t.Errorf("not recognised: %q", command)
		}
	}
	for _, command := range []string{
		"hook session-end --live --harness codex",
		"tool hook session-end-adapter --live --harness codex",
		"tool hook session-end --live --harness codex --other",
		"tool session-end --live --harness codex",
	} {
		if hookIsCompoundEvent(map[string]any{"command": command}, "SessionEnd") {
			t.Errorf("recognised: %q", command)
		}
	}
}

type driftFixture struct {
	t        *testing.T
	base     string
	homePath string
	binary   string
}

func newDriftFixture(t *testing.T) driftFixture {
	t.Helper()
	base := t.TempDir()
	f := driftFixture{t: t, base: base, homePath: filepath.Join(base, ".compound"), binary: filepath.Join(base, ".local", "bin", "compound")}
	t.Setenv("HOME", base)
	t.Setenv("COMPOUND_HOME", f.homePath)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("LANES_JSON", filepath.Join(base, "none"))
	t.Setenv("PATH", filepath.Join(base, "empty-path"))
	t.Setenv("GOBIN", "")
	writePromptBriefingHome(t, f.homePath, "true")
	if err := os.MkdirAll(filepath.Dir(f.binary), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.binary, []byte("fixture"), 0o755); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f driftFixture) check(harnessName, who string, fail bool, want ...string) {
	t := f.t
	t.Helper()
	var out, stderr bytes.Buffer
	exit := harness.RunWiringCommand("check", []string{"--harness", harnessName, "--json"}, WiringHookPlan(), &out, &stderr)
	var result struct{ Rows []harness.WiringRow }
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatalf("exit %d: %s %v", exit, stderr.String(), err)
	}
	for _, row := range result.Rows {
		if row.Home != who || row.Fact != harness.FactContext {
			continue
		}
		if fail && (exit != 1 || row.Status != harness.WiringFail) || !fail && row.Status == harness.WiringFail {
			t.Fatalf("%s %s exit %d: %+v", harnessName, who, exit, row)
		}
		if !fail && harnessName == "claude-code" && (row.Status != harness.WiringPass || exit != 0) {
			t.Fatalf("%s %s exit %d: %+v", harnessName, who, exit, row)
		}
		for _, s := range want {
			if !strings.Contains(row.Found, s) {
				t.Fatalf("missing %q in %+v", s, row)
			}
		}
		return
	}
	t.Fatalf("no context row for %s %s", harnessName, who)
}

func editHooks(t *testing.T, path string, edit func(map[string]any)) {
	t.Helper()
	doc := readJSON(t, path)
	edit(doc["hooks"].(map[string]any))
	writeJSONFile(t, path, doc)
}

func hookGroup(command string) map[string]any {
	return map[string]any{"hooks": []any{map[string]string{"type": "command", "command": command}}}
}

func TestHarnessCheckNativeClaudeHooks(t *testing.T) {
	f := newDriftFixture(t)
	base := f.base
	if _, err := InstallHooks(base, f.binary, "global", []string{"claude-code"}, false); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(base, ConfigRel("claude-code", "global"))
	seat := filepath.Join(base, ".switchback", "config", "claude", "seat1")
	profile := map[string]any{"oauthAccount": map[string]any{"id": "fixture"}, "mcpServers": map[string]any{"compound": map[string]string{"command": "compound"}}}
	writeJSONFile(t, filepath.Join(base, ".claude.json"), profile)
	writeJSONFile(t, filepath.Join(seat, ".claude.json"), profile)
	clean := installedSettings(t, base, "claude-code")
	seatPath := filepath.Join(seat, "settings.json")
	writeJSONFile(t, seatPath, readJSON(t, path))
	restore := func(target string) {
		if err := os.WriteFile(target, clean, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	scratch := filepath.Join(base, "scratch", "compound-r3")
	if err := os.MkdirAll(filepath.Dir(scratch), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(scratch, []byte("scratch"), 0o755); err != nil {
		t.Fatal(err)
	}
	for who, target := range map[string]string{"default": path, "seat1": seatPath} {
		f.check("claude-code", who, false, "all required Compound hooks are present once")
		for _, event := range []string{"SessionStart", "PreToolUse", "PostToolUse", "UserPromptSubmit", "SessionEnd"} {
			editHooks(t, target, func(hooks map[string]any) {
				hooks[event] = []any{hookGroup("other-tool")}
				if event == "UserPromptSubmit" {
					groups := hooks["SessionEnd"].([]any)
					hooks["SessionEnd"] = append(groups, groups[0])
				}
			})
			want := []string{"missing Compound " + event}
			if event == "UserPromptSubmit" {
				want = append(want, "duplicate Compound SessionEnd (2)")
			}
			f.check("claude-code", who, true, want...)
			restore(target)
		}
		editHooks(t, target, func(hooks map[string]any) {
			hooks["SessionEnd"] = append(hooks["SessionEnd"].([]any), hookGroup(scratch+" hook session-end-adapter --live --harness claude_code"))
		})
		f.check("claude-code", who, true, "duplicate Compound SessionEnd (2)", "runs "+scratch+", not the installed compound")
		restore(target)
		if _, err := InstallHooksWithConfigDir(base, scratch, "global", []string{"claude-code"}, filepath.Dir(target), false); err != nil {
			t.Fatal(err)
		}
		f.check("claude-code", who, true, "runs "+scratch+", not the installed compound")
		restore(target)
	}

	scratchHome := filepath.Join(base, "scratch", "inithome")
	writePromptBriefingHome(t, scratchHome, "false")
	t.Setenv("COMPOUND_HOME", scratchHome)
	editHooks(t, path, func(hooks map[string]any) { delete(hooks, "UserPromptSubmit") })
	f.check("claude-code", "default", true, "missing Compound UserPromptSubmit")
	restore(path)

	t.Setenv("COMPOUND_HOME", f.homePath)
	writePromptBriefingHome(t, f.homePath, "false")
	f.check("claude-code", "default", false, "all required Compound hooks are present once")
	editHooks(t, path, func(hooks map[string]any) {
		groups := hooks["UserPromptSubmit"].([]any)
		hooks["UserPromptSubmit"] = append(groups, groups[0])
	})
	f.check("claude-code", "default", true, "duplicate Compound UserPromptSubmit (2)")
	editHooks(t, path, func(hooks map[string]any) { delete(hooks, "UserPromptSubmit") })
	f.check("claude-code", "default", false)
	editHooks(t, path, func(hooks map[string]any) {
		hooks["Stop"] = []any{hookGroup("other-tool"), hookGroup(f.binary + " hook stop --live --harness claude_code")}
	})
	f.check("claude-code", "default", false)
	editHooks(t, path, func(hooks map[string]any) {
		hooks["Stop"] = append(hooks["Stop"].([]any), hookGroup(f.binary+" hook stop --live --harness claude_kimi"))
	})
	f.check("claude-code", "default", true, "duplicate Compound Stop (2)")
}

func TestHarnessCheckClaudeProviderHooks(t *testing.T) {
	f := newDriftFixture(t)
	provider := filepath.Join(f.base, launcherProviderProfileRel("kimi"), "settings.json")
	writeJSONFile(t, provider, map[string]any{})
	writeJSONFile(t, filepath.Join(f.base, ".claude.json"), map[string]any{"mcpServers": map[string]any{"compound": map[string]string{"command": "compound"}}})
	if _, err := InstallHooks(f.base, f.binary, "global", []string{"claude-code", claudeZaiHarness, ProviderLanesHarness}, false); err != nil {
		t.Fatal(err)
	}
	mixed := filepath.Join(f.base, ".switchback", "config", "claude", "mixed", "settings.json")
	writeJSONFile(t, mixed, readJSON(t, provider))
	for _, path := range []string{provider, filepath.Join(f.base, ConfigRel(claudeZaiHarness, "global")), mixed} {
		name := filepath.Base(filepath.Dir(path))
		t.Run(name, func(t *testing.T) {
			f := f
			f.t = t
			clean := readJSON(t, path)
			f.check("claude-code", name, false)
			editHooks(t, path, func(hooks map[string]any) {
				groups := hooks["SessionEnd"].([]any)
				hooks["SessionEnd"] = append(groups, groups[0])
			})
			f.check("claude-code", name, true, "duplicate Compound SessionEnd (2)")
			editHooks(t, path, func(hooks map[string]any) { delete(hooks, "SessionEnd") })
			f.check("claude-code", name, true, "missing Compound SessionEnd")
			writeJSONFile(t, path, clean)
			editHooks(t, path, func(hooks map[string]any) {
				group := hooks["SessionEnd"].([]any)[0].(map[string]any)
				hook := group["hooks"].([]any)[0].(map[string]any)
				hook["command"] = strings.Replace(hook["command"].(string), f.binary, "/scratch/compound-r3", 1)
			})
			f.check("claude-code", name, true, "runs /scratch/compound-r3, not the installed compound")
			writeJSONFile(t, path, clean)
			f.check("claude-code", name, false, "all required Compound hooks are present once")
		})
	}
}

func TestHarnessCheckCodexHooks(t *testing.T) {
	f := newDriftFixture(t)
	if _, err := InstallHooks(f.base, f.binary, "global", []string{"codex"}, false); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(f.base, ConfigRel("codex", "global"))
	clean := installedSettings(t, f.base, "codex")
	f.check("codex", "", false)
	editHooks(t, path, func(hooks map[string]any) {
		delete(hooks, "UserPromptSubmit")
		hooks["SessionEnd"] = append(hooks["SessionEnd"].([]any), hookGroup("/scratch/compound-r3 hook session-end --live --harness codex"))
	})
	f.check("codex", "", true, "missing Compound UserPromptSubmit", "duplicate Compound SessionEnd (2)", "runs /scratch/compound-r3")
	if err := os.WriteFile(path, clean, 0o600); err != nil {
		t.Fatal(err)
	}
	f.check("codex", "", false)
}
