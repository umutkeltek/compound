package hookplan

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"compound/internal/harness"
	"compound/internal/home"
	"compound/internal/lanemanifest"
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
		install("/scratch/compound")
		install("/scratch/compound")
		real := install("/opt/compound")
		if again := install("/opt/compound"); !bytes.Equal(real, again) {
			t.Fatalf("%s: a second real install changed the file:\n%s", name, again)
		}
		if bytes.Contains(real, []byte("/scratch/compound")) {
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

func TestSessionEndRecogniserKeepsForeignWrappers(t *testing.T) {
	for _, command := range []string{
		"/scratch/compound hook session-end-adapter --live --harness claude_code",
		"'/tmp/a b/compound' hook session-end-adapter --live --harness claude_code",
		"compound hook session-end --live --harness codex",
	} {
		if !hookIsCompoundEvent(map[string]any{"command": command}, "SessionEnd") {
			t.Errorf("not recognised: %q", command)
		}
	}
	for _, command := range []string{
		"foreign-wrapper hook session-end-adapter --live --harness claude_code",
		"/scratch/compound-r3 hook session-end-adapter --live --harness claude_code",
		"wrapper hook session-end --live --harness codex",
		"hook session-end --live --harness codex",
		"compound hook session-end-adapter --live --harness codex",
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

func (f driftFixture) context(harnessName, who string) (harness.WiringRow, int) {
	t := f.t
	t.Helper()
	var out, stderr bytes.Buffer
	exit := harness.RunWiringCommand("check", []string{"--harness", harnessName, "--json"}, WiringHookPlan(), &out, &stderr)
	var result struct{ Rows []harness.WiringRow }
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatalf("exit %d: %s %v", exit, stderr.String(), err)
	}
	for _, row := range result.Rows {
		if row.Home == who && row.Fact == harness.FactContext {
			return row, exit
		}
	}
	t.Fatalf("no context row for %s %s", harnessName, who)
	return harness.WiringRow{}, exit
}

func (f driftFixture) check(harnessName, who string, fail bool, want ...string) {
	t := f.t
	t.Helper()
	row, exit := f.context(harnessName, who)
	if fail && (exit != 1 || row.Status != harness.WiringFail || row.Fix == "") || !fail && row.Status == harness.WiringFail {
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
}

func (f driftFixture) info(who, want string) {
	f.t.Helper()
	row, exit := f.context("claude-code", who)
	if exit != 0 || row.Status != harness.WiringInfo || !strings.Contains(row.Found, want) || row.Fix != "" {
		f.t.Errorf("%s exit %d: %+v, want INFO %q", who, exit, row, want)
	}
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
			if path == mixed {
				f.info(name, "partial: missing SessionEnd")
			} else {
				f.check("claude-code", name, true, "missing Compound SessionEnd")
			}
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

func TestHarnessCheckUnenrolledClaudeProfiles(t *testing.T) {
	f := newDriftFixture(t)
	root := filepath.Join(f.base, launcherProviderProfileRel(""))
	writeJSONFile(t, filepath.Join(f.base, ".claude.json"), map[string]any{"mcpServers": map[string]any{"compound": map[string]string{"command": "compound"}}})
	writeJSONFile(t, filepath.Join(root, "deepseek-flash-nvidia", "settings.json"), map[string]any{})
	if _, err := InstallHooks(f.base, f.binary, "global", []string{"claude-code", ProviderLanesHarness}, false); err != nil {
		t.Fatal(err)
	}
	gateways := []string{"gateway-lmstudio", "gateway-openrouter-free", "gateway-deepseek-flash-nvidia"}
	empty := []string{"kimi-lane", "gpt56-sol-wpcom-lane", "zai-direct"}
	for _, name := range gateways {
		writeJSONFile(t, filepath.Join(root, name, "settings.json"), map[string]any{"hooks": map[string]any{
			"SessionStart": []any{hookGroup(f.binary + " doors serve")},
		}})
	}
	for _, name := range empty {
		writeJSONFile(t, filepath.Join(root, name, "settings.json"), map[string]any{})
	}
	taps := []string{"codex-tap", "qwen-tap"}
	tap := readJSON(t, filepath.Join(f.base, ConfigRel("claude-code", "global")))
	delete(tap["hooks"].(map[string]any), "SessionEnd")
	for _, name := range taps {
		writeJSONFile(t, filepath.Join(filepath.Dir(root), name, "settings.json"), tap)
	}
	for _, name := range append(gateways, empty...) {
		f.info(name, "lane not enrolled in the hook plan")
	}
	for _, name := range taps {
		f.info(name, "partial: missing SessionEnd")
	}
	other := filepath.Join(root, empty[0], "settings.json")
	cmd := hookGroup("/opt/other hook session-start --live --harness claude_code")
	writeJSONFile(t, other, map[string]any{"hooks": map[string]any{"SessionStart": []any{cmd, cmd}}})
	f.info(empty[0], "lane not enrolled in the hook plan")
	alias := filepath.Join(f.base, "renamed")
	if err := os.Symlink(f.binary, alias); err != nil {
		t.Fatal(err)
	}
	writeJSONFile(t, other, map[string]any{"hooks": map[string]any{
		"SessionEnd": []any{hookGroup(alias + " hook session-end --live --harness claude_code")},
	}})
	f.info(empty[0], "partial: missing SessionStart")
	path := filepath.Join(filepath.Dir(root), taps[0], "settings.json")
	editHooks(t, path, func(hooks map[string]any) {
		groups := hooks["PreToolUse"].([]any)
		hooks["PreToolUse"] = append(groups, groups[0])
	})
	f.check("claude-code", taps[0], true, "duplicate Compound PreToolUse (2)")
	writeJSONFile(t, path, tap)
	editHooks(t, path, func(hooks map[string]any) {
		hooks["SessionStart"] = []any{hookGroup("/scratch/compound-r4 hook session-start --live --harness claude_code")}
	})
	f.check("claude-code", taps[0], true, "runs /scratch/compound-r4")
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

func TestHarnessCheckIgnoresPathAndGobinForTheInstalledCompound(t *testing.T) {
	f := newDriftFixture(t)
	scratchDir := filepath.Join(f.base, "scratch-bin")
	scratch := filepath.Join(scratchDir, "compound")
	if err := os.MkdirAll(scratchDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(scratch, []byte("scratch"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", scratchDir)
	t.Setenv("GOBIN", scratchDir)
	if _, err := InstallHooks(f.base, scratch, "global", []string{"claude-code"}, false); err != nil {
		t.Fatal(err)
	}
	f.check("claude-code", "default", true, "runs "+scratch+", not the installed compound")
	if _, err := InstallHooks(f.base, f.binary, "global", []string{"claude-code"}, false); err != nil {
		t.Fatal(err)
	}
	if row, _ := f.context("claude-code", "default"); row.Status != harness.WiringPass {
		t.Fatalf("installed hooks with a scratch PATH and GOBIN: %+v", row)
	}
	path := filepath.Join(f.base, ConfigRel("claude-code", "global"))
	data := bytes.ReplaceAll(installedSettings(t, f.base, "claude-code"), []byte("'"+f.binary+"'"), []byte("compound"))
	if err := os.WriteFile(path, bytes.ReplaceAll(data, []byte(f.binary), []byte("compound")), 0o600); err != nil {
		t.Fatal(err)
	}
	if row, _ := f.context("claude-code", "default"); row.Status != harness.WiringFail || !strings.Contains(row.Found, "runs compound, not the installed compound") {
		t.Fatalf("bare compound resolving to the scratch build: %+v", row)
	}
	if err := os.Remove(scratch); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(f.binary, scratch); err != nil {
		t.Fatal(err)
	}
	if row, _ := f.context("claude-code", "default"); row.Status != harness.WiringPass {
		t.Fatalf("installed hooks with a scratch PATH and GOBIN: %+v", row)
	}
}

func TestHookplanRegistersTheSeatProfileRoots(t *testing.T) {
	account := t.TempDir()
	saved := home.AccountHome
	t.Cleanup(func() { home.AccountHome = saved })
	home.AccountHome = func() string { return account }
	for _, rel := range []string{".switchback/config/claude/seat1/settings.json", ".switchback/config/codex/seat2/hooks.json", ".switchback/config/claude/_providers/kimi/settings.json"} {
		if _, real := home.AccountProfileLocation(filepath.Join(account, filepath.FromSlash(rel))); !real {
			t.Errorf("%s is not treated as a real profile", rel)
		}
	}
}

func TestHarnessCheckComparesAgainstTheInstalledRoster(t *testing.T) {
	f := newDriftFixture(t)
	path := filepath.Join(f.base, ConfigRel("claude-code", "global"))
	seat := filepath.Join(f.base, ".switchback", "config", "claude", "seat1")
	profile := map[string]any{"oauthAccount": map[string]any{"id": "fixture"}, "mcpServers": map[string]any{"compound": map[string]string{"command": "compound"}}}
	writeJSONFile(t, filepath.Join(f.base, ".claude.json"), profile)
	writeJSONFile(t, filepath.Join(seat, ".claude.json"), profile)
	install := func(roster lanemanifest.Roster, configDir string) {
		t.Helper()
		events, err := RosterEventSet(roster)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := InstallHooksWithRoster(f.base, f.binary, "global", []string{"claude-code"}, configDir, events, false, nil); err != nil {
			t.Fatal(err)
		}
	}
	install(lanemanifest.RosterMinimal, "")
	install(lanemanifest.RosterMinimal, seat)
	f.check("claude-code", "default", false, "all required Compound hooks are present once")
	f.check("claude-code", "seat1", false, "all required Compound hooks are present once")
	for who, target := range map[string]string{"default": path, "seat1": filepath.Join(seat, "settings.json")} {
		editHooks(t, target, func(hooks map[string]any) { delete(hooks, "PreToolUse") })
		f.check("claude-code", who, true, "missing Compound PreToolUse")
	}
	install(lanemanifest.RosterMinimal, seat)
	if _, err := os.Stat(filepath.Join(f.homePath, "config", "native-hook-rosters.json")); err != nil {
		t.Fatalf("the roster record belongs in the Compound home: %v", err)
	}

	install(lanemanifest.RosterFull, "")
	f.check("claude-code", "default", false, "all required Compound hooks are present once")
	editHooks(t, path, func(hooks map[string]any) { delete(hooks, "PostToolUse") })
	f.check("claude-code", "default", true, "missing Compound PostToolUse")

	install(lanemanifest.RosterMinimal, "")
	f.check("claude-code", "default", false, "all required Compound hooks are present once")
	if _, err := InstallHooks(f.base, f.binary, "global", []string{"claude-code"}, false); err != nil {
		t.Fatal(err)
	}
	f.check("claude-code", "default", false, "all required Compound hooks are present once")
	editHooks(t, path, func(hooks map[string]any) { delete(hooks, "SessionEnd") })
	f.check("claude-code", "default", true, "missing Compound SessionEnd")

	if _, err := InstallHooks(f.base, f.binary, "global", []string{"claude-code"}, true); err != nil {
		t.Fatal(err)
	}
	f.check("claude-code", "default", true, "missing Compound SessionEnd")
	row, _ := f.context("claude-code", "seat1")
	if row.Status != harness.WiringPass {
		t.Fatalf("the seat keeps its own minimal roster: %+v", row)
	}
}
