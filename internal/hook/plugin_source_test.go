package hook

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"compound/internal/home"
	"compound/internal/hookplan"
)

var pluginTestNow = time.Date(2026, 6, 28, 12, 0, 0, 0, time.UTC)

const (
	directAllFour   = `{"theme":"dark","hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"'/somewhere/.local/bin/compound' hook session-start --live --harness claude_code"}]}],"PreToolUse":[{"matcher":"*","hooks":[{"type":"command","command":"'/somewhere/.local/bin/compound' hook pre-tool-use --live --harness claude_code --spool"}]}],"PostToolUse":[{"matcher":"*","hooks":[{"type":"command","command":"'/somewhere/.local/bin/compound' hook post-tool-use --live --harness claude_code"}]}],"SessionEnd":[{"hooks":[{"type":"command","command":"'/somewhere/.local/bin/compound' hook session-end-adapter --live --harness claude_code"}]}]}}`
	directOnlyStart = `{"theme":"dark","hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"'/somewhere/.local/bin/compound' hook session-start --live --harness claude_code"}]}]}}`
)

type pluginMachine struct {
	homePath, userHome, workDir string
	env                         map[string]string
}

func newPluginMachine(t *testing.T, withHome bool) pluginMachine {
	t.Helper()
	root := t.TempDir()
	m := pluginMachine{homePath: filepath.Join(root, "compound-home"), userHome: filepath.Join(root, "user"), workDir: filepath.Join(root, "work"), env: map[string]string{}}
	for _, dir := range []string{filepath.Join(m.userHome, ".claude"), m.workDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if withHome {
		if err := home.Init(m.homePath, home.HomeKindGlobal, pluginTestNow); err != nil {
			t.Fatal(err)
		}
	}
	return m
}

func (m pluginMachine) route(args ...string) ([]string, bool, error) {
	return pluginRoute{homePath: m.homePath, userHome: m.userHome, workDir: m.workDir, getenv: func(k string) string { return m.env[k] }, now: pluginTestNow}.route(args)
}

func (m pluginMachine) profile() string {
	return hookplan.ClaudeCodeConfigDir(m.userHome, func(k string) string { return m.env[k] })
}

func writeSettings(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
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

func TestPluginCallStaysQuietOnlyForTheEventsTheDirectConnectionHas(t *testing.T) {
	m := newPluginMachine(t, true)
	settings := filepath.Join(m.userHome, ".claude", "settings.json")
	writeSettings(t, settings, directAllFour)
	for _, verb := range []string{"session-start", "pre-tool-use", "post-tool-use", "session-end-adapter"} {
		if _, silent, err := m.route(pluginArgs(verb)...); err != nil || !silent {
			t.Fatalf("%s through the plugin must do nothing while the direct connection has that event: silent=%v err=%v", verb, silent, err)
		}
		direct := []string{verb, "--live", "--harness", "claude_code"}
		if rest, silent, err := m.route(direct...); err != nil || silent || !slices.Equal(rest, direct) {
			t.Fatalf("the direct call %s must pass unchanged: %v %v %v", verb, rest, silent, err)
		}
	}
	writeSettings(t, settings, directOnlyStart)
	for verb, wantSilent := range map[string]bool{"session-start": true, "pre-tool-use": false, "post-tool-use": false, "session-end-adapter": false} {
		if _, silent, _ := m.route(pluginArgs(verb)...); silent != wantSilent {
			t.Fatalf("with a direct session start only, plugin %s silent=%v, want %v (tool records and the receipt must not be lost)", verb, silent, wantSilent)
		}
	}
}

func TestPluginCallReadsTheSettingsOfTheClaudeProfileInUse(t *testing.T) {
	m := newPluginMachine(t, true)
	profile := filepath.Join(t.TempDir(), "profile")
	m.env["CLAUDE_CONFIG_DIR"] = profile
	writeSettings(t, filepath.Join(m.userHome, ".claude", "settings.json"), directAllFour)
	if _, silent, _ := m.route(pluginArgs("pre-tool-use")...); silent {
		t.Fatal("a direct connection in a profile Claude Code does not read must not silence the plugin")
	}
	writeSettings(t, filepath.Join(profile, "settings.json"), directAllFour)
	if _, silent, _ := m.route(pluginArgs("pre-tool-use")...); !silent {
		t.Fatal("a direct connection in the profile Claude Code reads must silence the plugin")
	}
}

func TestPluginCallSeesADirectConnectionAtProjectScope(t *testing.T) {
	for _, name := range []string{"settings.json", filepath.Base(hookplan.ConfigRel("claude-code", "project"))} {
		m := newPluginMachine(t, true)
		project := filepath.Join(t.TempDir(), "project")
		writeSettings(t, filepath.Join(project, ".claude", name), directAllFour)
		if _, silent, _ := m.route(pluginArgs("post-tool-use")...); silent {
			t.Fatalf("%s: a chat in another folder must still record through the plugin", name)
		}
		m.env["CLAUDE_PROJECT_DIR"] = project
		if _, silent, _ := m.route(pluginArgs("post-tool-use")...); !silent {
			t.Fatalf("%s: a direct connection in the chat's project must silence the plugin", name)
		}
		delete(m.env, "CLAUDE_PROJECT_DIR")
		m.workDir = project
		if _, silent, _ := m.route(pluginArgs("post-tool-use")...); !silent {
			t.Fatalf("%s: without CLAUDE_PROJECT_DIR the hook's own folder decides", name)
		}
	}
}

func TestPluginSessionStartRecordsWhenThePluginWasSeenInItsProfile(t *testing.T) {
	m := newPluginMachine(t, true)
	if _, _, err := m.route(pluginArgs("pre-tool-use")...); err != nil {
		t.Fatal(err)
	}
	if hookplan.LoadClaudePluginState(m.homePath, m.profile()).HaveLastSeen {
		t.Fatal("only a session start records the plugin as seen")
	}
	writeSettings(t, filepath.Join(m.userHome, ".claude", "settings.json"), directAllFour)
	m.env["CLAUDE_CONFIG_DIR"] = filepath.Join(m.userHome, "profile-a")
	if _, _, err := m.route(pluginArgs("session-start")...); err != nil {
		t.Fatal(err)
	}
	state := hookplan.LoadClaudePluginState(m.homePath, m.profile())
	if !state.HaveLastSeen || !state.LastSeen.Equal(pluginTestNow) || !state.SeenRecently(pluginTestNow.Add(6*24*time.Hour)) || state.SeenRecently(pluginTestNow.Add(8*24*time.Hour)) {
		t.Fatalf("a plugin session start must record when it was seen in profile A: %+v", state)
	}
	if other := hookplan.LoadClaudePluginState(m.homePath, filepath.Join(m.userHome, ".claude")); other.HaveLastSeen {
		t.Fatal("a chat in profile A must not mark the default profile as seen")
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
	if err := hookplan.SetClaudePluginOff(m.homePath, m.profile(), pluginTestNow); err != nil {
		t.Fatal(err)
	}
	for _, verb := range pluginHookVerbs {
		if _, silent, err := m.route(pluginArgs(verb)...); err != nil || !silent {
			t.Fatalf("%s through the plugin must do nothing while Compound is off: %v %v", verb, silent, err)
		}
	}
	if hookplan.LoadClaudePluginState(m.homePath, m.profile()).HaveLastSeen {
		t.Fatal("an off plugin's session start must write nothing")
	}
}

func TestPluginCallsRecordNothingWhenTheOffStateCannotBeRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads any folder")
	}
	m := newPluginMachine(t, true)
	if err := hookplan.MarkClaudePluginSeen(m.homePath, m.profile(), pluginTestNow); err != nil {
		t.Fatal(err)
	}
	dir := hookplan.ClaudePluginProfileDir(m.homePath, m.profile())
	if err := os.Chmod(dir, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	if _, silent, err := m.route(pluginArgs("post-tool-use")...); err != nil || !silent {
		t.Fatalf("an unreadable off state must silence the plugin: %v %v", silent, err)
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

func (m setupMachine) profile() string {
	return hookplan.ClaudeCodeConfigDir(m.userHome, os.Getenv)
}

func seePlugin(t *testing.T, m setupMachine, at time.Time) {
	t.Helper()
	if err := hookplan.MarkClaudePluginSeen(m.compoundHome, m.profile(), at); err != nil {
		t.Fatal(err)
	}
}

func (m setupMachine) route(args ...string) bool {
	_, silent, _ := pluginRoute{homePath: m.compoundHome, userHome: m.userHome, workDir: m.userHome, getenv: os.Getenv, now: time.Now()}.route(args)
	return silent
}

func TestInitPluginSavesTheChoiceAndPlainInitRespectsIt(t *testing.T) {
	m := newSetupMachine(t)
	m.withClaude(t)
	settings := filepath.Join(m.userHome, ".claude", "settings.json")
	code, out, errOut := m.run(t, initCmd, "--plugin")
	if code != 0 || !strings.Contains(out, "Claude Code: left to the Compound plugin (chosen with `compound init --plugin`; it has not started a chat yet; no direct connection written; to connect directly: compound init --harness claude-code)") || !strings.Contains(out, "Next: start a new chat in Claude Code. The Compound plugin") {
		t.Fatalf("init --plugin (exit %d):\n%s%s", code, out, errOut)
	}
	if hookplan.ClaudeCodeDirectConnectionPresent(settings) || !hookplan.LoadClaudePluginState(m.compoundHome, m.profile()).Chosen {
		t.Fatal("init --plugin must write no direct connection and must save the choice at once")
	}
	if code, out, _ := m.run(t, initCmd, "--check"); code != 0 || !strings.Contains(out, "Claude Code: connected through the Compound plugin (chosen with `compound init --plugin`") || !strings.Contains(out, "to connect directly: compound init --harness claude-code") || strings.Contains(out, "Run `compound init`") {
		t.Fatalf("init --check right after init --plugin must say connected, before any chat (exit %d):\n%s", code, out)
	}
	if code, out, _ := m.run(t, initCmd); code != 0 || !strings.Contains(out, "connected through the Compound plugin") || hookplan.ClaudeCodeDirectConnectionPresent(settings) {
		t.Fatalf("plain init after init --plugin must write no direct connection, with no chat in between (exit %d):\n%s", code, out)
	}
	seePlugin(t, m, time.Now().Add(-30*24*time.Hour))
	if code, out, _ := m.run(t, initCmd); code != 0 || hookplan.ClaudeCodeDirectConnectionPresent(settings) || !strings.Contains(out, "it last started a chat ") {
		t.Fatalf("the saved choice outlasts the 7-day window (exit %d):\n%s", code, out)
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

func TestInitPluginNeverCompletesADirectConnection(t *testing.T) {
	m := newSetupMachine(t)
	m.withClaude(t)
	settings := filepath.Join(m.userHome, ".claude", "settings.json")
	writeSettings(t, settings, directOnlyStart)
	before, _ := os.ReadFile(settings)
	code, out, errOut := m.run(t, initCmd, "--plugin")
	if code != 0 || !strings.Contains(out, "Claude Code: left to the Compound plugin") || !strings.Contains(out, "a direct connection is also in "+settings) {
		t.Fatalf("init --plugin with a leftover direct entry (exit %d):\n%s%s", code, out, errOut)
	}
	if after, _ := os.ReadFile(settings); !bytes.Equal(before, after) {
		t.Fatalf("init --plugin must not write or complete the direct connection:\n%s", after)
	}
}

func TestInitWiresDirectlyWhenThePluginWasNotSeenLately(t *testing.T) {
	m := newSetupMachine(t)
	m.withClaude(t)
	if code, _, _ := m.run(t, initCmd); code != 0 {
		t.Fatal("init failed")
	}
	if _, err := os.Stat(hookplan.ClaudePluginProfileDir(m.compoundHome, m.profile())); !os.IsNotExist(err) {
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
	if !m.route(pluginArgs("post-tool-use")...) {
		t.Fatal("after turn-off a plugin call must do nothing")
	}
	if code, out, _ := m.run(t, initCmd, "--check"); code != 1 || !strings.Contains(out, "Claude Code: turned off; the Compound plugin's calls record nothing (it last started a chat ") {
		t.Fatalf("init --check must say Compound is off (exit %d):\n%s", code, out)
	}
	if code, out, _ := m.run(t, uninstallCmd); code != 0 || strings.Contains(out, "nothing to remove") {
		t.Fatalf("a second turn-off still names the plugin (exit %d):\n%s", code, out)
	}
	code, out, _ = m.run(t, initCmd)
	if code != 0 || !strings.Contains(out, "Claude Code plugin: on again") || !strings.Contains(out, "connected through the Compound plugin") {
		t.Fatalf("init must turn the plugin on again (exit %d):\n%s", code, out)
	}
	if m.route(pluginArgs("post-tool-use")...) {
		t.Fatal("after init a plugin call must run again")
	}
}

func TestTurnOffAndOnSayWhenTheyCannotSaveTheOffState(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes any folder")
	}
	m := newSetupMachine(t)
	m.withClaude(t)
	if code, _, _ := m.run(t, initCmd, "--plugin"); code != 0 {
		t.Fatal("init failed")
	}
	dir := hookplan.ClaudePluginProfileDir(m.compoundHome, m.profile())
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	for _, args := range [][]string{nil, {"--json"}} {
		code, _, errOut := m.run(t, uninstallCmd, args...)
		if code == 0 || !strings.Contains(errOut, "could not be turned off") {
			t.Fatalf("hook uninstall %v must fail and say so when it cannot save off: %d %q", args, code, errOut)
		}
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := m.run(t, uninstallCmd); code != 0 {
		t.Fatal("turn-off failed")
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := m.run(t, initCmd); code == 0 || !strings.Contains(errOut, "could not be turned on again") {
		t.Fatalf("init must fail and say so when it cannot clear off: %d %q", code, errOut)
	}
}

func TestPluginStateBelongsToOneClaudeProfile(t *testing.T) {
	m := newSetupMachine(t)
	m.withClaude(t)
	profileA := filepath.Join(m.userHome, "profile-a")
	if err := os.MkdirAll(profileA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := home.Init(m.compoundHome, home.HomeKindGlobal, time.Now()); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", profileA)
	seePlugin(t, m, time.Now().Add(-time.Hour))
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	settings := filepath.Join(m.userHome, ".claude", "settings.json")
	if code, out, _ := m.run(t, initCmd); code != 0 || !strings.Contains(out, "Claude Code: wired") || !hookplan.ClaudeCodeDirectConnectionPresent(settings) {
		t.Fatalf("profile B's init must write its direct connection although the plugin started a chat in A (exit %d):\n%s", code, out)
	}
	report, err := hookplan.InstallHooks(m.userHome, m.binary, "", []string{"claude-code"}, true)
	if err != nil || report.Entries[0].Action != "ok" {
		t.Fatalf("profile B's doctor row must be its own direct connection: %+v %v", report.Entries, err)
	}
	if code, out, errOut := m.run(t, uninstallCmd, "--harness", "claude-code", "--config-dir", profileA); code != 0 || !strings.Contains(out, "Claude Code plugin: turned off") {
		t.Fatalf("uninstall --config-dir A must silence A's plugin calls (exit %d):\n%s%s", code, out, errOut)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", profileA)
	if !m.route(pluginArgs("post-tool-use")...) {
		t.Fatal("profile A's plugin calls must be silent after its turn-off")
	}
	if !hookplan.ClaudeCodeDirectConnectionPresent(settings) || hookplan.LoadClaudePluginState(m.compoundHome, filepath.Join(m.userHome, ".claude")).Off {
		t.Fatal("turning profile A off must leave profile B alone")
	}
}

func TestClaudeRecordsOverruleLastSeenInInitCheck(t *testing.T) {
	for name, tc := range map[string]struct {
		settings, installed string
		connected           bool
	}{
		"enabled":          {`{"enabledPlugins":{"compound@compound":true}}`, `{"version":2,"plugins":{"compound@compound":[{}]}}`, true},
		"switched off":     {`{"enabledPlugins":{"compound@compound":false}}`, `{"version":2,"plugins":{"compound@compound":[{}]}}`, false},
		"removed":          {`{"enabledPlugins":{}}`, `{"version":2,"plugins":{}}`, false},
		"files absent":     {"", "", true},
		"files unreadable": {`{"enabledPlugins":`, `{`, true},
	} {
		t.Run(name, func(t *testing.T) {
			m := newSetupMachine(t)
			m.withClaude(t)
			if code, _, _ := m.run(t, initCmd); code != 0 {
				t.Fatal("init failed")
			}
			if code, _, _ := m.run(t, uninstallCmd); code != 0 {
				t.Fatal("uninstall failed")
			}
			if err := hookplan.ClearClaudePluginOff(m.compoundHome, m.profile()); err != nil {
				t.Fatal(err)
			}
			seePlugin(t, m, time.Now().Add(-time.Hour))
			if tc.settings != "" {
				writeSettings(t, filepath.Join(m.userHome, ".claude", "settings.json"), tc.settings)
			} else {
				os.Remove(filepath.Join(m.userHome, ".claude", "settings.json"))
			}
			if tc.installed != "" {
				writeSettings(t, filepath.Join(m.userHome, ".claude", "plugins", "installed_plugins.json"), tc.installed)
			}
			code, out, errOut := m.run(t, initCmd, "--check")
			if errOut != "" {
				t.Fatalf("init --check must show no error for Claude Code's records: %q", errOut)
			}
			says := strings.Contains(out, "connected through the Compound plugin (it last started a chat ")
			if says != tc.connected || (tc.connected && code != 0) {
				t.Fatalf("connected=%v, want %v (exit %d):\n%s", says, tc.connected, code, out)
			}
			if !tc.connected && (!strings.Contains(out, "Claude Code's own records say the Compound plugin is ") || !strings.Contains(out, "it last started a chat ") || !strings.Contains(out, "to connect directly: compound init --harness claude-code")) {
				t.Fatalf("a denial must name the records, the last chat and the direct way:\n%s", out)
			}
		})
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
	if code, _, _ := m.run(t, initCmd); code != 0 {
		t.Fatal("init failed")
	}
	if code, _, _ := m.run(t, uninstallCmd); code != 0 {
		t.Fatal("uninstall failed")
	}
	if err := hookplan.ClearClaudePluginOff(m.compoundHome, m.profile()); err != nil {
		t.Fatal(err)
	}
	actionFor := func() string {
		report, err := hookplan.InstallHooks(m.userHome, m.binary, "", []string{"claude-code"}, true)
		if err != nil {
			t.Fatal(err)
		}
		return report.Entries[0].Action
	}
	if got, hint := actionFor(), hookplan.ClaudePluginDoctorHint(m.userHome); got != "absent" || hint != "" {
		t.Fatalf("before any plugin chat the doctor sees no connection: %q %q", got, hint)
	}
	seePlugin(t, m, time.Now().Add(-time.Hour))
	if got := actionFor(); got != hookplan.ClaudePluginAction || hookplan.GuardStatus(got) != "plugin" {
		t.Fatalf("after a plugin chat the doctor must see the plugin connection: %q", got)
	}
	if hint := hookplan.ClaudePluginDoctorHint(m.userHome); !strings.Contains(hint, "it last started a chat ") || !strings.Contains(hint, "compound init --harness claude-code") {
		t.Fatalf("the doctor's hint names the last chat and the direct way: %q", hint)
	}
	writeSettings(t, filepath.Join(m.userHome, ".claude", "settings.json"), `{"enabledPlugins":{"compound@compound":false}}`)
	if got := actionFor(); got != "absent" {
		t.Fatalf("a plugin switched off in Claude Code is no connection: %q", got)
	}
	if code, _, _ := m.run(t, initCmd, "--harness", "claude-code"); code != 0 {
		t.Fatal("init failed")
	}
	if got := actionFor(); got != "ok" {
		t.Fatalf("with both the doctor reports the direct connection: %q", got)
	}
	seePlugin(t, m, time.Now().Add(-time.Minute))
	writeSettings(t, filepath.Join(m.userHome, ".claude", "settings.json"), `{"enabledPlugins":{"compound@compound":true},`+directAllFour[1:])
	if !hookplan.ClaudePluginConnectionFor(m.compoundHome, m.profile(), time.Now()).Connected {
		t.Fatal("the plugin must count as connected here, or the next check proves nothing")
	}
	if hint := hookplan.ClaudePluginDoctorHint(m.userHome); hint != "" {
		t.Fatalf("with a direct connection the doctor must not offer to connect directly: %q", hint)
	}
}

func TestSetupSkillAsksFirstChecksEachStepAndMatchesTheProgram(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "plugins", "compound", "skills", "compound-setup", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	skill := string(data)
	for _, want := range []string{
		"Never install, update, turn off or delete anything without a clear yes for\nthat step.",
		"stop, say in plain\nwords what happened, and do not try a workaround",
		"On a Mac also run `sw_vers -productVersion`: it must be 15 or higher.",
		"run `command -v compound`: if it prints a path, a Compound\n   program is already installed there.",
		"You will read\n  it and tell them what it does before you run it, and it runs with their own permissions.",
		"run a step only if the\none before it succeeded",
		"deletes these step records after " + strconv.Itoa(RecordsDefaultKeepDays) + " days",
		"can itself contain private\n  words",
		"so they reach the assistant's company with the rest of the chat",
		"`command -v curl`. If it prints nothing",
		"`mktemp -d` makes a private folder and prints its path",
		"`curl -fsSL -o \"<that folder>/get.sh\" https://raw.githubusercontent.com/umutkeltek/compound/main/scripts/get.sh`",
		"Read `<that folder>/get.sh`, and tell the user in two sentences what it will do.",
		"`GOBIN= COMPOUND_NO_INIT=1 sh \"<that folder>/get.sh\"`",
		"Then `rm -r \"<that folder>\"`, and nothing else.",
		"For a first setup only: `\"$HOME/.local/bin/compound\" init --plugin`",
		"After an\n   update, skip this step",
		"a Compound that was turned off stays off",
		"connects no other assistant",
		"never as part of this yes",
		"say that Compound is set up",
		"Say that it\n   records only after you have seen a record",
		"\"Turn Compound off\" means everywhere on this computer",
		"`\"$HOME/.local/bin/compound\" hook uninstall`\n",
		"`\"$HOME/.local/bin/compound\" hook uninstall --harness claude-code`. Other Claude profiles and\n  other assistants stay as they are.",
		"Tell the user which of the two you ran.",
		"only after a yes that names the folder, and while the program is still there",
		`rm "$HOME/.local/bin/compound" "$HOME/.local/bin/compound-breadth-engine"`,
		`rm -r "$HOME/.local/bin/.compound-install-state"`,
	} {
		if !strings.Contains(skill, want) {
			t.Fatalf("the setup skill must say %q", want)
		}
	}
	if strings.Index(skill, "3. The data folder") > strings.Index(skill, "4. The program files") || strings.Index(skill, "3. The data folder") < 0 {
		t.Fatal("the data folder is asked about before the program files are removed, because showing it needs the program")
	}
	if strings.Contains(skill, "signature") {
		t.Fatal("the skill makes no claim about what the installer does before the assistant has read it")
	}
	if strings.Contains(skill, "| sh") || strings.Contains(skill, "|sh") {
		t.Fatal("no pipe from a download into a shell anywhere in the plugin's text")
	}
	m := newSetupMachine(t)
	m.withClaude(t)
	if code, out, _ := m.run(t, initCmd, "--plugin"); code != 0 || !strings.Contains(out, "Claude Code: left to the Compound plugin") {
		t.Fatalf("the skill's setup step must work: %d\n%s", code, out)
	}
	if code, out, _ := m.run(t, initCmd, "--check"); code != 0 || !strings.Contains(out, "Claude Code: connected through the Compound plugin") {
		t.Fatalf("the skill's check must show the line it waits for: %d\n%s", code, out)
	}
	if code, out, _ := m.run(t, uninstallCmd, "--harness", "claude-code"); code != 0 || !strings.Contains(out, "Claude Code plugin: turned off") {
		t.Fatalf("the skill's turn-off command must turn the plugin off: %d\n%s", code, out)
	}
}

func TestInitPluginConnectsNoOtherAssistant(t *testing.T) {
	m := newSetupMachine(t)
	m.withClaude(t)
	for _, dir := range [][]string{{".codex"}, {".config", "opencode"}, {".omp"}} {
		if err := os.MkdirAll(filepath.Join(append([]string{m.userHome}, dir...)...), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	before := snapshotTree(t, m.userHome)
	code, out, errOut := m.run(t, initCmd, "--plugin")
	if code != 0 || !strings.Contains(out, "Other assistants found here: Codex, OpenCode, oh-my-pi. `compound init --plugin` connected none of them; `compound init` connects them.") || strings.Contains(out, ": wired") {
		t.Fatalf("init --plugin must connect nothing and name what it found (exit %d):\n%s%s", code, out, errOut)
	}
	after := snapshotTree(t, m.userHome)
	for path, body := range after {
		if before[path] != body && !strings.HasPrefix(path, filepath.Join(m.userHome, ".compound")) {
			t.Fatalf("init --plugin wrote outside the data folder: %s", path)
		}
	}
	if code, _, errOut := m.run(t, initCmd, "--plugin", "--harness", "codex"); code != 2 || !strings.Contains(errOut, "Pick one") {
		t.Fatalf("--plugin with any --harness must be refused: %d %s", code, errOut)
	}
}

func TestDoctorAndCheckHonourThePluginRightAfterInitPlugin(t *testing.T) {
	m := newSetupMachine(t)
	m.withClaude(t)
	if code, _, _ := m.run(t, initCmd, "--plugin"); code != 0 {
		t.Fatal("init --plugin failed")
	}
	report, err := hookplan.InstallHooks(m.userHome, m.binary, "", []string{"claude-code"}, true)
	if err != nil || report.Entries[0].Action != hookplan.ClaudePluginAction {
		t.Fatalf("the doctor must see the plugin connection before any chat: %+v %v", report.Entries, err)
	}
	if hint := hookplan.ClaudePluginDoctorHint(m.userHome); !strings.Contains(hint, "chosen with `compound init --plugin`") {
		t.Fatalf("doctor hint: %q", hint)
	}
	if code, _, _ := m.run(t, uninstallCmd); code != 0 {
		t.Fatal("uninstall failed")
	}
	report, _ = hookplan.InstallHooks(m.userHome, m.binary, "", []string{"claude-code"}, true)
	if report.Entries[0].Action != "absent" || hookplan.ClaudePluginDoctorHint(m.userHome) != "" {
		t.Fatalf("after turn-off the doctor must not call the plugin connected: %+v", report.Entries)
	}
}

func TestTurnOffReachesThePluginWhenTheSettingsFileCannotBeHandled(t *testing.T) {
	m := newSetupMachine(t)
	m.withClaude(t)
	if code, _, _ := m.run(t, initCmd, "--plugin"); code != 0 {
		t.Fatal("init failed")
	}
	settings := filepath.Join(m.userHome, ".claude", "settings.json")
	real := filepath.Join(m.userHome, "dotfiles-settings.json")
	if err := os.WriteFile(real, []byte("\xef\xbb\xbf"+`{"theme":"dark","hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"/usr/local/bin/my-own-guard --live"}]}]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(settings); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, settings); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := m.run(t, uninstallCmd, "--harness", "claude-code")
	if code != 0 || !strings.Contains(out, "Claude Code plugin: turned off") || !strings.Contains(errOut, "holds no Compound connection, so Compound is off for Claude Code") {
		t.Fatalf("a symlinked settings file without Compound lines must not stop the turn-off (exit %d):\n%s%s", code, out, errOut)
	}
	if !m.route(pluginArgs("post-tool-use")...) {
		t.Fatal("the plugin must be off")
	}
	if code, _, _ := m.run(t, initCmd, "--plugin"); code != 0 {
		t.Fatal("init failed")
	}
	if err := os.WriteFile(real, []byte(directAllFour), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = m.run(t, uninstallCmd, "--harness", "claude-code")
	if code == 0 || !strings.Contains(out, "Claude Code plugin: turned off") || !strings.Contains(errOut, "nothing was removed") {
		t.Fatalf("a direct connection that could not be removed must fail, after the plugin is off (exit %d):\n%s%s", code, out, errOut)
	}
	if !m.route(pluginArgs("post-tool-use")...) {
		t.Fatal("the plugin must be off even though the settings step failed")
	}
}

func TestTurnedOffProfileIsNamedInInitCheckEvenWithoutAPluginSeen(t *testing.T) {
	m := newSetupMachine(t)
	m.withClaude(t)
	if code, _, _ := m.run(t, initCmd); code != 0 {
		t.Fatal("init failed")
	}
	if code, _, _ := m.run(t, uninstallCmd); code != 0 {
		t.Fatal("uninstall failed")
	}
	code, out, _ := m.run(t, initCmd, "--check")
	if code != 1 || !strings.Contains(out, "Claude Code: not wired") || !strings.Contains(out, "Compound is turned off for this Claude profile, the Compound plugin included; `compound init` turns it on.") {
		t.Fatalf("an off marker must be named in init --check (exit %d):\n%s", code, out)
	}
}

func TestHarnessCheckDoesNotClaimADirectConnectionThatIsNotThere(t *testing.T) {
	m := newSetupMachine(t)
	m.withClaude(t)
	if code, _, _ := m.run(t, initCmd, "--plugin"); code != 0 {
		t.Fatal("init failed")
	}
	_, out, _ := m.run(t, initCmd, "--harness", "claude-code", "--check")
	if strings.Contains(out, "stays quiet for every event this direct connection covers") || !strings.Contains(out, "once the direct connection is written") {
		t.Fatalf("without a direct connection the check must not say one exists:\n%s", out)
	}
}

func TestPluginCallSeesADirectConnectionBehindAByteOrderMark(t *testing.T) {
	m := newPluginMachine(t, true)
	writeSettings(t, filepath.Join(m.userHome, ".claude", "settings.json"), "\xef\xbb\xbf"+directAllFour)
	if _, silent, _ := m.route(pluginArgs("post-tool-use")...); !silent {
		t.Fatal("a byte-order mark must not hide the direct connection")
	}
}

func TestDoctorDoesNotCallHalfADirectConnectionThePlugin(t *testing.T) {
	m := newSetupMachine(t)
	m.withClaude(t)
	if code, _, _ := m.run(t, initCmd, "--plugin"); code != 0 {
		t.Fatal("init failed")
	}
	writeSettings(t, filepath.Join(m.userHome, ".claude", "settings.json"), directOnlyStart)
	report, err := hookplan.InstallHooks(m.userHome, m.binary, "", []string{"claude-code"}, true)
	if err != nil || report.Entries[0].Action == hookplan.ClaudePluginAction || hookplan.ClaudePluginDoctorHint(m.userHome) != "" {
		t.Fatalf("with any direct line left the doctor must report the direct connection, not the plugin: %+v %v", report.Entries, err)
	}
}

func TestTurningCompoundOffEverywhereSilencesThePluginInEveryProfile(t *testing.T) {
	m := newSetupMachine(t)
	m.withClaude(t)
	if code, _, _ := m.run(t, initCmd, "--plugin"); code != 0 {
		t.Fatal("init failed")
	}
	other := filepath.Join(m.userHome, "other-profile")
	t.Setenv("CLAUDE_CONFIG_DIR", other)
	seePlugin(t, m, time.Now().Add(-time.Hour))
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	code, out, _ := m.run(t, uninstallCmd)
	if code != 0 || !strings.Contains(out, "- Claude Code plugin: turned off") || !strings.Contains(out, "- Claude Code plugin in "+other+": turned off") {
		t.Fatalf("turning Compound off with no assistant named must silence the plugin in every profile (exit %d):\n%s", code, out)
	}
	for _, profile := range []string{"", other} {
		t.Setenv("CLAUDE_CONFIG_DIR", profile)
		if !m.route(pluginArgs("post-tool-use")...) {
			t.Fatalf("profile %q must be silent after turning Compound off", profile)
		}
	}
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	if code, _, _ := m.run(t, initCmd, "--plugin"); code != 0 {
		t.Fatal("init failed")
	}
	if err := hookplan.ClearClaudePluginOff(m.compoundHome, other); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := m.run(t, uninstallCmd, "--harness", "claude-code"); code != 0 || strings.Contains(out, other) {
		t.Fatalf("--harness claude-code turns off only this profile (exit %d):\n%s", code, out)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", other)
	if m.route(pluginArgs("post-tool-use")...) {
		t.Fatal("another profile must stay on after --harness claude-code")
	}
}
