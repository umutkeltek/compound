package hook

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"compound/internal/home"
	"compound/internal/hookplan"
)

var pluginTestNow = time.Date(2026, 6, 28, 12, 0, 0, 0, time.UTC)

type pluginMachine struct {
	homePath, userHome string
	env                map[string]string
}

func newPluginMachine(t *testing.T, withHome bool) pluginMachine {
	t.Helper()
	root := t.TempDir()
	m := pluginMachine{homePath: filepath.Join(root, "compound-home"), userHome: filepath.Join(root, "user"), env: map[string]string{}}
	if err := os.MkdirAll(filepath.Join(m.userHome, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if withHome {
		if err := home.Init(m.homePath, home.HomeKindGlobal, pluginTestNow); err != nil {
			t.Fatal(err)
		}
	}
	return m
}

func (m pluginMachine) route(args ...string) ([]string, bool, error) {
	return pluginRoute{homePath: m.homePath, userHome: m.userHome, getenv: func(k string) string { return m.env[k] }, now: pluginTestNow}.route(args)
}

func writeDirectConnection(t *testing.T, settingsPath string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"theme":"dark","hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"'/somewhere/.local/bin/compound' hook session-start --live --harness claude_code"}]}]}}`
	if err := os.WriteFile(settingsPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func pluginArgs(verb string, extra ...string) []string {
	return append([]string{verb, "--live", "--harness", "claude_code", "--source", "plugin"}, extra...)
}

func TestPluginCallRunsWhenItIsTheOnlyConnection(t *testing.T) {
	m := newPluginMachine(t, true)
	for _, verb := range pluginHookVerbs {
		rest, silent, err := m.route(pluginArgs(verb, "--spool")...)
		if err != nil || silent {
			t.Fatalf("%s through the plugin alone must run: silent=%v err=%v", verb, silent, err)
		}
		if want := []string{verb, "--live", "--harness", "claude_code", "--spool"}; !slices.Equal(rest, want) {
			t.Fatalf("%s: the program must see the call without --source: %v", verb, rest)
		}
	}
}

func TestPluginCallDoesNothingWhileTheDirectConnectionExists(t *testing.T) {
	m := newPluginMachine(t, true)
	writeDirectConnection(t, filepath.Join(m.userHome, ".claude", "settings.json"))
	for _, verb := range pluginHookVerbs {
		if _, silent, err := m.route(pluginArgs(verb)...); err != nil || !silent {
			t.Fatalf("%s through the plugin must do nothing while init's direct connection exists: silent=%v err=%v", verb, silent, err)
		}
		direct := []string{verb, "--live", "--harness", "claude_code"}
		if rest, silent, err := m.route(direct...); err != nil || silent || !slices.Equal(rest, direct) {
			t.Fatalf("the direct call %s must pass unchanged: %v %v %v", verb, rest, silent, err)
		}
	}
}

func TestPluginCallReadsTheSettingsOfTheClaudeProfileInUse(t *testing.T) {
	m := newPluginMachine(t, true)
	profile := filepath.Join(t.TempDir(), "profile")
	m.env["CLAUDE_CONFIG_DIR"] = profile
	writeDirectConnection(t, filepath.Join(m.userHome, ".claude", "settings.json"))
	if _, silent, _ := m.route(pluginArgs("pre-tool-use")...); silent {
		t.Fatal("a direct connection in a profile Claude Code does not read must not silence the plugin")
	}
	writeDirectConnection(t, filepath.Join(profile, "settings.json"))
	if _, silent, _ := m.route(pluginArgs("pre-tool-use")...); !silent {
		t.Fatal("a direct connection in the profile Claude Code reads must silence the plugin")
	}
}

func TestPluginSessionStartRecordsWhenThePluginWasSeen(t *testing.T) {
	m := newPluginMachine(t, true)
	if _, _, err := m.route(pluginArgs("pre-tool-use")...); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(hookplan.ClaudePluginStatePath(m.homePath)); !os.IsNotExist(err) {
		t.Fatalf("only a session start records the plugin as seen: %v", err)
	}
	writeDirectConnection(t, filepath.Join(m.userHome, ".claude", "settings.json"))
	if _, _, err := m.route(pluginArgs("session-start")...); err != nil {
		t.Fatal(err)
	}
	state, err := hookplan.LoadClaudePluginState(m.homePath)
	if err != nil || state.LastSeen != "2026-06-28T12:00:00Z" || !state.SeenRecently(pluginTestNow.Add(6*24*time.Hour)) || state.SeenRecently(pluginTestNow.Add(8*24*time.Hour)) {
		t.Fatalf("a plugin session start must record when it was seen, also while it stays quiet: %+v %v", state, err)
	}
}

func TestPluginCallWithoutAHomeWritesNothing(t *testing.T) {
	m := newPluginMachine(t, false)
	if _, silent, err := m.route(pluginArgs("session-start")...); err != nil || silent {
		t.Fatalf("without a home the call goes on to the program's own no-home path: %v %v", silent, err)
	}
	if _, err := os.Stat(m.homePath); !os.IsNotExist(err) {
		t.Fatalf("a plugin call must never create the Compound home: %v", err)
	}
}

func TestPluginCallsStopWhileCompoundIsTurnedOff(t *testing.T) {
	m := newPluginMachine(t, true)
	if err := hookplan.SaveClaudePluginState(m.homePath, hookplan.ClaudePluginState{LastSeen: "2026-06-27T12:00:00Z", Off: true}); err != nil {
		t.Fatal(err)
	}
	for _, verb := range pluginHookVerbs {
		if _, silent, err := m.route(pluginArgs(verb)...); err != nil || !silent {
			t.Fatalf("%s through the plugin must do nothing while Compound is off: %v %v", verb, silent, err)
		}
	}
	if state, _ := hookplan.LoadClaudePluginState(m.homePath); state.LastSeen != "2026-06-27T12:00:00Z" {
		t.Fatalf("an off plugin's session start must write nothing: %+v", state)
	}
}

func TestPluginSourceRefusesWhatItDoesNotKnow(t *testing.T) {
	m := newPluginMachine(t, true)
	for name, args := range map[string][]string{
		"other source":    {"session-start", "--live", "--harness", "claude_code", "--source", "elsewhere"},
		"no value":        {"session-start", "--live", "--harness", "claude_code", "--source"},
		"twice":           {"session-start", "--live", "--harness", "claude_code", "--source", "plugin", "--source", "plugin"},
		"other harness":   {"session-start", "--live", "--harness", "codex", "--source", "plugin"},
		"not a live call": {"session-start", "--harness", "claude_code", "--source", "plugin"},
	} {
		if _, _, err := m.route(args...); err == nil {
			t.Fatalf("%s: %v must be refused", name, args)
		}
	}
	for _, args := range [][]string{{"install", "--source", "plugin"}, {"session-start", "fixture.json"}} {
		if rest, silent, err := m.route(args...); err != nil || silent || !slices.Equal(rest, args) {
			t.Fatalf("%v is not a plugin call and must pass unchanged: %v %v %v", args, rest, silent, err)
		}
	}
	if _, silent, err := m.route(PluginCheckVerb); err != nil || !silent {
		t.Fatalf("the launcher's probe must succeed quietly: %v %v", silent, err)
	}
}

func seePlugin(t *testing.T, m setupMachine, at time.Time) {
	t.Helper()
	if err := hookplan.SaveClaudePluginState(m.compoundHome, hookplan.ClaudePluginState{LastSeen: at.UTC().Format(time.RFC3339)}); err != nil {
		t.Fatal(err)
	}
}

func TestInitLeavesClaudeCodeToARecentlySeenPlugin(t *testing.T) {
	m := newSetupMachine(t)
	m.withClaude(t)
	if code, out, errOut := m.run(t, initCmd, "--plugin"); code != 0 || !strings.Contains(out, "Claude Code: left to the Compound plugin") || !strings.Contains(out, "Next: start a new chat in Claude Code. The Compound plugin") {
		t.Fatalf("init --plugin (exit %d):\n%s%s", code, out, errOut)
	}
	settings := filepath.Join(m.userHome, ".claude", "settings.json")
	if hookplan.ClaudeCodeDirectConnectionPresent(settings) {
		t.Fatal("init --plugin must write no direct connection")
	}
	seePlugin(t, m, time.Now().Add(-time.Hour))
	code, out, _ := m.run(t, initCmd, "--check")
	if code != 0 || !strings.Contains(out, "Claude Code: connected through the Compound plugin (it last started a chat ") || strings.Contains(out, "not wired") || strings.Contains(out, "Run `compound init`") {
		t.Fatalf("init --check with only the plugin must say connected and nothing broken (exit %d):\n%s", code, out)
	}
	if code, out, _ := m.run(t, initCmd); code != 0 || !strings.Contains(out, "connected through the Compound plugin") || hookplan.ClaudeCodeDirectConnectionPresent(settings) {
		t.Fatalf("plain init after a recent plugin chat must write no direct connection (exit %d):\n%s", code, out)
	}
	if code, out, _ := m.run(t, initCmd, "--harness", "claude-code"); code != 0 || !strings.Contains(out, "Claude Code: wired") || !strings.Contains(out, "The Compound plugin is also there") || !hookplan.ClaudeCodeDirectConnectionPresent(settings) {
		t.Fatalf("--harness claude-code must write the direct connection anyway (exit %d):\n%s", code, out)
	}
	if code, out, _ := m.run(t, initCmd, "--check"); code != 0 || !strings.Contains(out, "Claude Code: wired") || !strings.Contains(out, "The Compound plugin is also there") {
		t.Fatalf("init --check with both must name both and nothing broken (exit %d):\n%s", code, out)
	}
	if code, _, errOut := m.run(t, initCmd, "--plugin", "--harness", "claude-code"); code != 2 || !strings.Contains(errOut, "Pick one") {
		t.Fatalf("--plugin with --harness claude-code must be refused: %d %s", code, errOut)
	}
}

func TestInitWiresDirectlyWhenThePluginWasNotSeenLately(t *testing.T) {
	m := newSetupMachine(t)
	m.withClaude(t)
	if code, _, _ := m.run(t, initCmd, "--check"); code != 1 {
		t.Fatal("setup must be needed first")
	}
	if code, _, _ := m.run(t, initCmd); code != 0 {
		t.Fatal("init failed")
	}
	if _, err := hookplan.LoadClaudePluginState(m.compoundHome); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(hookplan.ClaudePluginStatePath(m.compoundHome)); !os.IsNotExist(err) {
		t.Fatalf("init without a plugin must not write plugin state: %v", err)
	}
	if code, _, _ := m.run(t, uninstallCmd); code != 0 {
		t.Fatal("uninstall failed")
	}
	seePlugin(t, m, time.Now().Add(-8*24*time.Hour))
	if code, out, _ := m.run(t, initCmd); code != 0 || !strings.Contains(out, "Claude Code: wired") {
		t.Fatalf("a plugin last seen more than 7 days ago must not stop init (exit %d):\n%s", code, out)
	}
}

func TestTurningCompoundOffSilencesThePluginAndInitTurnsItOn(t *testing.T) {
	m := newSetupMachine(t)
	m.withClaude(t)
	if code, _, _ := m.run(t, initCmd); code != 0 {
		t.Fatal("init failed")
	}
	seePlugin(t, m, time.Now().Add(-time.Hour))
	code, out, _ := m.run(t, uninstallCmd)
	if code != 0 || !strings.Contains(out, "- Claude Code plugin: turned off; its calls record nothing until `compound init`") || !strings.Contains(out, "- Claude Code: removed") {
		t.Fatalf("hook uninstall must turn the plugin off too (exit %d):\n%s", code, out)
	}
	route := pluginRoute{homePath: m.compoundHome, userHome: m.userHome, getenv: func(string) string { return "" }, now: time.Now()}
	if _, silent, _ := route.route(pluginArgs("post-tool-use")); !silent {
		t.Fatal("after turn-off a plugin call must do nothing")
	}
	if code, out, _ := m.run(t, initCmd, "--check"); code != 1 || !strings.Contains(out, "Claude Code: turned off; the Compound plugin's calls record nothing") {
		t.Fatalf("init --check must say Compound is off (exit %d):\n%s", code, out)
	}
	if code, out, _ := m.run(t, uninstallCmd); code != 0 || strings.Contains(out, "nothing to remove") {
		t.Fatalf("a second turn-off still names the plugin (exit %d):\n%s", code, out)
	}
	code, out, _ = m.run(t, initCmd)
	if code != 0 || !strings.Contains(out, "Claude Code plugin: on again") || !strings.Contains(out, "connected through the Compound plugin") {
		t.Fatalf("init must turn the plugin on again (exit %d):\n%s", code, out)
	}
	if _, silent, _ := route.route(pluginArgs("post-tool-use")); silent {
		t.Fatal("after init a plugin call must run again")
	}
}

func TestTurnOffWithoutAPluginKeepsTheOldWords(t *testing.T) {
	m := newSetupMachine(t)
	m.withClaude(t)
	if code, _, _ := m.run(t, initCmd); code != 0 {
		t.Fatal("init failed")
	}
	code, out, _ := m.run(t, uninstallCmd)
	if code != 0 || strings.Contains(out, "Claude Code plugin") || !strings.Contains(out, "- Claude Code: removed") {
		t.Fatalf("without a plugin the turn-off output must not change (exit %d):\n%s", code, out)
	}
	if code, out, _ := m.run(t, uninstallCmd, "--harness", "codex"); code != 0 || strings.Contains(out, "Claude Code plugin") {
		t.Fatalf("turning off another assistant must not mention the plugin (exit %d):\n%s", code, out)
	}
}

func TestDoctorCheckReportsThePluginConnection(t *testing.T) {
	m := newSetupMachine(t)
	m.withClaude(t)
	if code, _, _ := m.run(t, initCmd, "--plugin"); code != 0 {
		t.Fatal("init failed")
	}
	actionFor := func() string {
		report, err := hookplan.InstallHooks(m.userHome, m.binary, "", nil, true)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range report.Entries {
			if e.Harness == "claude-code" {
				return e.Action
			}
		}
		return ""
	}
	if got := actionFor(); got != "absent" {
		t.Fatalf("before any plugin chat the doctor sees no connection: %q", got)
	}
	seePlugin(t, m, time.Now().Add(-time.Hour))
	if got := actionFor(); got != hookplan.ClaudePluginAction {
		t.Fatalf("after a plugin chat the doctor must see the plugin connection: %q", got)
	}
	if code, _, _ := m.run(t, initCmd, "--harness", "claude-code"); code != 0 {
		t.Fatal("init failed")
	}
	if got := actionFor(); got != "ok" {
		t.Fatalf("with both the doctor reports the direct connection: %q", got)
	}
}
