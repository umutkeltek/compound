package hookplan

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestInstallRendersSpoolOnlyForInteractiveWatchOnlyPreToolUse is the
// falsifier for the reinstall-reverts-to-the-slow-hook regression: the
// interactive Claude Code and Codex PreToolUse entries must render the
// zero-wait --spool command with the spool timeout, and every enforced lane
// must keep its synchronous --enforce gate with no --spool.
func TestInstallRendersSpoolOnlyForInteractiveWatchOnlyPreToolUse(t *testing.T) {
	base := t.TempDir()
	rep, err := InstallHooks(base, "/usr/local/bin/compound", "global", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, harnessName := range []string{"claude-code", "codex"} {
		entry := hookInstallEntryForHarness(t, rep, harnessName)
		cfg := readJSON(t, entry.ConfigPath)
		group, ok := findCompoundHookGroup(cfg, "PreToolUse")
		if !ok {
			t.Fatalf("%s: no Compound PreToolUse entry rendered", harnessName)
		}
		command := firstCommand(group)
		if !strings.HasSuffix(command, " hook pre-tool-use --live --harness "+runtimeHarnessName(harnessName)+" --spool") {
			t.Fatalf("%s PreToolUse command = %q, want the watch-only --spool form", harnessName, command)
		}
		if strings.Contains(command, "--enforce") {
			t.Fatalf("%s interactive PreToolUse must not enforce: %q", harnessName, command)
		}
		if timeout := commandTimeout(group); timeout != WatchOnlySpoolTimeoutSeconds {
			t.Fatalf("%s PreToolUse command timeout = %v, want %d: %+v", harnessName, timeout, WatchOnlySpoolTimeoutSeconds, group)
		}
		// Only PreToolUse moves to the spool: the other events keep their
		// synchronous commands (context injection needs the answer).
		for _, event := range []string{"SessionStart", "PostToolUse"} {
			if other, ok := findCompoundHookGroup(cfg, event); ok && strings.Contains(firstCommand(other), "--spool") {
				t.Fatalf("%s %s rendered --spool: %q", harnessName, event, firstCommand(other))
			}
		}
		// The install report carries the same command the config holds.
		for _, binding := range entry.Bindings {
			if binding.Event == "PreToolUse" && (binding.Command != command || binding.Blocking) {
				t.Fatalf("%s report binding = %+v, config command %q", harnessName, binding, command)
			}
		}
	}
	for _, harnessName := range []string{claudeZaiHarness, claudeMinimaxHarness} {
		entry := hookInstallEntryForHarness(t, rep, harnessName)
		group, ok := findCompoundHookGroup(readJSON(t, entry.ConfigPath), "PreToolUse")
		if !ok {
			t.Fatalf("%s: enforced lane lost its PreToolUse gate", harnessName)
		}
		command := firstCommand(group)
		if strings.Contains(command, "--spool") || !strings.HasSuffix(command, " --enforce") {
			t.Fatalf("%s enforced PreToolUse = %q, want the synchronous --enforce gate", harnessName, command)
		}
		if _, pinned := group["timeout"]; pinned || commandTimeout(group) != 0 {
			t.Fatalf("%s enforced gate got a spool timeout: %+v", harnessName, group)
		}
	}
}

func TestInstalledHookCommandForEventKeepsEnforcementSynchronous(t *testing.T) {
	cases := []struct {
		harness, event string
		blocking       bool
		wantSuffix     string
		wantTimeout    int
	}{
		{"claude-code", "PreToolUse", false, "--harness claude_code --spool", WatchOnlySpoolTimeoutSeconds},
		{"codex", "PreToolUse", false, "--harness codex --spool", WatchOnlySpoolTimeoutSeconds},
		{"claude-code", "PreToolUse", true, "--harness claude_code --enforce", 0},
		{"codex", "PreToolUse", true, "--harness codex --enforce", 0},
		{claudeZaiHarness, "PreToolUse", false, "--harness claude_zai", 0},
		{"claude-code", "PostToolUse", false, "post-tool-use --live --harness claude_code", 0},
	}
	for _, tc := range cases {
		command, timeout := InstalledHookCommandForEvent("/bin/compound", tc.harness, tc.event, tc.blocking)
		if !strings.HasSuffix(command, tc.wantSuffix) || timeout != tc.wantTimeout {
			t.Fatalf("%s/%s blocking=%t = %q timeout %d, want suffix %q timeout %d",
				tc.harness, tc.event, tc.blocking, command, timeout, tc.wantSuffix, tc.wantTimeout)
		}
	}
}

func TestInstalledHookCommandForEventPinsClaudeSessionEndTimeout(t *testing.T) {
	cases := []struct {
		harness     string
		wantVerb    string
		wantTimeout int
	}{
		{"claude-code", "hook session-end-adapter --live --harness claude_code", SessionEndAdapterTimeoutSeconds},
		{claudeZaiHarness, "hook session-end-adapter --live --harness claude_zai", SessionEndAdapterTimeoutSeconds},
		{claudeMinimaxHarness, "hook session-end-adapter --live --harness claude_minimax", SessionEndAdapterTimeoutSeconds},
		{"codex", "hook session-end --live --harness codex", 0},
	}
	for _, tc := range cases {
		command, timeout := InstalledHookCommandForEvent("/bin/compound", tc.harness, "SessionEnd", false)
		if !strings.HasSuffix(command, tc.wantVerb) || timeout != tc.wantTimeout {
			t.Fatalf("%s SessionEnd = %q timeout %d, want suffix %q timeout %d", tc.harness, command, timeout, tc.wantVerb, tc.wantTimeout)
		}
	}
	if SessionEndAdapterTimeoutSeconds*1000 <= 2000 {
		t.Fatalf("SessionEnd entry timeout %ds must exceed the adapter's own 2s worker limit", SessionEndAdapterTimeoutSeconds)
	}
}

func TestInstallWritesSessionEndTimeoutForClaudeCode(t *testing.T) {
	base := t.TempDir()
	rep, err := InstallHooks(base, "/usr/local/bin/compound", "global", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	entry := hookInstallEntryForHarness(t, rep, "claude-code")
	hooks, _ := readJSON(t, entry.ConfigPath)["hooks"].(map[string]any)
	groups, _ := hooks["SessionEnd"].([]any)
	var group map[string]any
	for _, raw := range groups {
		candidate, _ := raw.(map[string]any)
		if candidate != nil && strings.Contains(firstCommand(candidate), " hook session-end-adapter --live --harness claude_code") {
			group = candidate
		}
	}
	if group == nil {
		t.Fatalf("claude-code: no Compound session-end adapter entry rendered: %v", groups)
	}
	if timeout := commandTimeout(group); timeout != SessionEndAdapterTimeoutSeconds {
		t.Fatalf("claude-code SessionEnd command timeout = %v, want %d (without it Claude Code kills the hook at 1.5s): %+v", timeout, SessionEndAdapterTimeoutSeconds, group)
	}
	if _, onGroup := group["timeout"]; onGroup {
		t.Fatalf("claude-code SessionEnd timeout written on the group, where Claude Code does not read it: %+v", group)
	}
	again, err := InstallHooks(base, "/usr/local/bin/compound", "global", nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if got := hookInstallEntryForHarness(t, again, "claude-code"); got.Action != "ok" {
		t.Fatalf("check after install = %q, want ok", got.Action)
	}
}

func groupWithCommand(cfg map[string]any, event, part string) (map[string]any, bool) {
	hooks, _ := cfg["hooks"].(map[string]any)
	groups, _ := hooks[event].([]any)
	for _, raw := range groups {
		group, _ := raw.(map[string]any)
		if group != nil && strings.Contains(firstCommand(group), part) {
			return group, true
		}
	}
	return nil, false
}

func commandTimeout(group map[string]any) float64 {
	inner, _ := group["hooks"].([]any)
	for _, raw := range inner {
		hook, _ := raw.(map[string]any)
		if timeout, ok := hook["timeout"].(float64); ok {
			return timeout
		}
	}
	return 0
}

func TestReinstallMovesGroupTimeoutOntoTheCommandEntry(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, ".claude")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	legacy := `{"hooks":{"SessionEnd":[{"timeout":5,"hooks":[{"type":"command","command":"'/old/compound' hook session-end-adapter --live --harness claude_code"}]}]}}`
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	check, err := InstallHooks(base, "/old/compound", "global", []string{"claude-code"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if got := check.Entries[0].Action; got == "ok" {
		t.Fatalf("check accepts a group-level timeout Claude Code ignores: action %q", got)
	}
	if _, err := InstallHooks(base, "/old/compound", "global", []string{"claude-code"}, false); err != nil {
		t.Fatal(err)
	}
	group, ok := groupWithCommand(readJSON(t, path), "SessionEnd", " hook session-end-adapter --live")
	if !ok {
		t.Fatal("reinstall dropped the session-end entry")
	}
	if _, onGroup := group["timeout"]; onGroup || commandTimeout(group) != SessionEndAdapterTimeoutSeconds {
		t.Fatalf("session-end entry after reinstall = %+v, want timeout %d on the command only", group, SessionEndAdapterTimeoutSeconds)
	}
}

func TestReinstallKeepsHandSetCommandTimeout(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, ".claude")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	handSet := `{"hooks":{"PostToolUse":[{"matcher":"*","hooks":[{"type":"command","timeout":30,"command":"'/old/compound' hook post-tool-use --live --harness claude_code"}]}]}}`
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte(handSet), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallHooks(base, "/bin/compound", "global", []string{"claude-code"}, false); err != nil {
		t.Fatal(err)
	}
	group, ok := groupWithCommand(readJSON(t, path), "PostToolUse", " hook post-tool-use --live")
	if !ok || commandTimeout(group) != 30 {
		t.Fatalf("reinstall lost the hand-set command timeout: %+v", group)
	}
}
