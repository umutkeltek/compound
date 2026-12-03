package hookplan

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/home"
)

var claudePluginTestNow = time.Date(2026, 6, 28, 12, 0, 0, 0, time.UTC)

func writeClaudeRecords(t *testing.T, configDir, settings, installed string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(configDir, "plugins"), 0o755); err != nil {
		t.Fatal(err)
	}
	if settings != "" {
		if err := os.WriteFile(filepath.Join(configDir, "settings.json"), []byte(settings), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if installed != "" {
		if err := os.WriteFile(filepath.Join(configDir, "plugins", "installed_plugins.json"), []byte(installed), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestClaudeRecordsDecideWhetherThePluginCountsAsAConnection(t *testing.T) {
	installedRecord := `{"version":2,"plugins":{"compound@compound":[{"scope":"user"}]}}`
	emptyRecord := `{"version":2,"plugins":{}}`
	for name, tc := range map[string]struct {
		settings, installed string
		record              ClaudePluginRecord
		connected           bool
	}{
		"enabled":                     {`{"enabledPlugins":{"compound@compound":true}}`, installedRecord, ClaudeRecordEnabled, true},
		"installed, never toggled":    {`{"theme":"dark"}`, installedRecord, ClaudeRecordEnabled, true},
		"enabled from another source": {`{"enabledPlugins":{"compound@synced":true}}`, "", ClaudeRecordEnabled, true},
		"switched off":                {`{"enabledPlugins":{"compound@compound":false}}`, installedRecord, ClaudeRecordSwitchedOff, false},
		"removed":                     {`{"enabledPlugins":{}}`, emptyRecord, ClaudeRecordNotInstalled, false},
		"files absent":                {"", "", ClaudeRecordUnknown, true},
		"files unreadable":            {`{"enabledPlugins":`, `not json`, ClaudeRecordUnknown, true},
		"other plugins only":          {`{"enabledPlugins":{"formatter@tools":true}}`, `{"version":2,"plugins":{"formatter@tools":[]}}`, ClaudeRecordNotInstalled, false},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			homePath, configDir := filepath.Join(root, "compound-home"), filepath.Join(root, "claude")
			if err := home.Init(homePath, home.HomeKindGlobal, claudePluginTestNow); err != nil {
				t.Fatal(err)
			}
			if err := MarkClaudePluginSeen(homePath, configDir, claudePluginTestNow.Add(-time.Hour)); err != nil {
				t.Fatal(err)
			}
			writeClaudeRecords(t, configDir, tc.settings, tc.installed)
			conn := ClaudePluginConnectionFor(homePath, configDir, claudePluginTestNow)
			if conn.Record != tc.record || conn.Connected != tc.connected {
				t.Fatalf("record %q connected %v, want %q %v", conn.Record, conn.Connected, tc.record, tc.connected)
			}
			if conn.DeniedByClaude() == tc.connected {
				t.Fatalf("a denial must be named exactly when the records say no: %v", conn.DeniedByClaude())
			}
			if conn.LastSeenPhrase() != "it last started a chat 2026-06-28 11:00 UTC" {
				t.Fatalf("every plugin message names the last chat: %q", conn.LastSeenPhrase())
			}
		})
	}
}

func TestClaudeRecordsAreReadNeverWritten(t *testing.T) {
	root := t.TempDir()
	configDir := filepath.Join(root, "claude")
	writeClaudeRecords(t, configDir, `{"enabledPlugins":{"compound@compound":false}}`, `{"version":2,"plugins":{}}`)
	before := map[string]string{}
	for _, name := range []string{"settings.json", filepath.Join("plugins", "installed_plugins.json")} {
		data, _ := os.ReadFile(filepath.Join(configDir, name))
		before[name] = string(data)
	}
	ClaudePluginConnectionFor(filepath.Join(root, "absent-home"), configDir, claudePluginTestNow)
	for name, want := range before {
		if data, _ := os.ReadFile(filepath.Join(configDir, name)); string(data) != want {
			t.Fatalf("%s changed", name)
		}
	}
	if entries, _ := os.ReadDir(configDir); len(entries) != 2 {
		t.Fatalf("nothing new may appear in Claude Code's folder: %v", entries)
	}
}

func TestDoctorGuardCellNamesThePlugin(t *testing.T) {
	for action, want := range map[string]string{"ok": "wired", "installed": "wired", "updated": "wired", "drift": "drift", "absent": "absent", ClaudePluginAction: "plugin", "foreign": "unknown"} {
		if got := GuardStatus(action); got != want {
			t.Fatalf("GuardStatus(%q) = %q, want %q", action, got, want)
		}
	}
}

func TestPluginStateFilesAreReplacedNotWrittenThroughALink(t *testing.T) {
	root := t.TempDir()
	homePath, configDir := filepath.Join(root, "compound-home"), filepath.Join(root, "claude")
	victim := filepath.Join(root, "unrelated.txt")
	if err := os.WriteFile(victim, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := ClaudePluginProfileDir(homePath, configDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"last-seen", "off", "chosen"} {
		if err := os.Symlink(victim, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := MarkClaudePluginSeen(homePath, configDir, claudePluginTestNow); err != nil {
		t.Fatal(err)
	}
	if err := SetClaudePluginOff(homePath, configDir, claudePluginTestNow); err != nil {
		t.Fatal(err)
	}
	if err := SetClaudePluginChosen(homePath, configDir, claudePluginTestNow); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(victim); string(data) != "keep me" {
		t.Fatalf("a state write followed a link: %q", data)
	}
	if err := ClearClaudePluginOff(homePath, configDir); err != nil || LoadClaudePluginState(homePath, configDir).Off {
		t.Fatalf("off must clear: %v", err)
	}
	if !LoadClaudePluginState(homePath, configDir).HaveLastSeen {
		t.Fatal("clearing off must leave last seen alone")
	}
}

func TestProfileKeysMatchTheLaunchersKeys(t *testing.T) {
	for in, want := range map[string]string{
		"/home/example/.claude": "%2Fhome%2Fexample%2F.claude",
		"/tmp/my profile/":      "%2Ftmp%2Fmy profile",
		"/a/b//":                "%2Fa%2Fb",
		"/x/100%/y":             "%2Fx%2F100%25%2Fy",
		"..":                    "%2E%2E",
	} {
		if got := ClaudeProfileKey(in); got != want {
			t.Fatalf("ClaudeProfileKey(%q) = %q, want %q", in, got, want)
		}
	}
	if ClaudeProfileKey("/p/a/b") == ClaudeProfileKey("/p/a-b") || ClaudeProfileKey("/p/a%2Fb") == ClaudeProfileKey("/p/a/b") {
		t.Fatal("two different Claude config folders must never share one plugin state")
	}
}

func TestAProfileKeyTooLongForAFileNameIsSilent(t *testing.T) {
	root := t.TempDir()
	long := "/" + strings.Repeat("a", 300)
	state := LoadClaudePluginState(filepath.Join(root, "home"), long)
	if !state.Off || !state.OffUnread {
		t.Fatalf("a state that cannot even be named must count as off: %+v", state)
	}
	if err := SetClaudePluginChosen(filepath.Join(root, "home"), long, claudePluginTestNow); err == nil {
		t.Fatal("saving under an impossible name must fail")
	}
}

func TestProjectDirectConnectionIsFoundInBothProjectSettingsFiles(t *testing.T) {
	direct := `{"hooks":{"PreToolUse":[{"matcher":"*","hooks":[{"type":"command","command":"'/x/compound' hook pre-tool-use --live --harness claude_code"}]}]}}`
	for _, name := range []string{claudeSettingsFile("global"), claudeSettingsFile("project")} {
		project := t.TempDir()
		if len(ClaudeCodeProjectDirectEvents(project)) != 0 {
			t.Fatal("an empty project has no direct connection")
		}
		if err := os.MkdirAll(filepath.Join(project, ".claude"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(project, ".claude", name), []byte(direct), 0o600); err != nil {
			t.Fatal(err)
		}
		if !ClaudeCodeProjectDirectEvents(project)["PreToolUse"] {
			t.Fatalf("a direct connection in .claude/%s must be found", name)
		}
	}
	if len(ClaudeCodeProjectDirectEvents("")) != 0 {
		t.Fatal("no folder, no connection")
	}
}

func TestTurnOffHoldsAgainstManyChatStartsAtOnce(t *testing.T) {
	for round := 0; round < 20; round++ {
		root := t.TempDir()
		homePath, configDir := filepath.Join(root, "compound-home"), filepath.Join(root, "claude")
		done := make(chan struct{})
		for i := 0; i < 8; i++ {
			go func() {
				MarkClaudePluginSeen(homePath, configDir, claudePluginTestNow)
				done <- struct{}{}
			}()
		}
		if err := SetClaudePluginOff(homePath, configDir, claudePluginTestNow); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 8; i++ {
			<-done
		}
		if !LoadClaudePluginState(homePath, configDir).Off {
			t.Fatalf("round %d: chat starts at the same time erased the turn-off", round)
		}
	}
}
