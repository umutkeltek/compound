package routeevidence

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeExecutable(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), mode); err != nil {
		t.Fatal(err)
	}
}

func TestResolveLaneLaunchSwapsOnlyClaudeCode(t *testing.T) {
	dir := t.TempDir()
	writeExecutable(t, filepath.Join(dir, "claude"), 0o755)
	writeExecutable(t, filepath.Join(dir, ClaudeUnattendedLauncher), 0o755)
	writeExecutable(t, filepath.Join(dir, "cl"), 0o755)
	t.Setenv("PATH", dir)
	launcher := filepath.Join(dir, ClaudeUnattendedLauncher)
	direct := filepath.Join(dir, "claude")
	for _, route := range []LaneRoute{
		{Harness: "claude_code", ProviderRoute: "anthropic-oauth", CostClass: "subscription-fixed"},
		{Harness: "claude-code", ProviderRoute: "claude", CostClass: "subscription-fixed"},
		{Harness: "claude_code", ProviderRoute: "openai/gpt-5.6-sol", CostClass: "api-metered"},
	} {
		got, err := ResolveLaneLaunch(route, []string{"claude"})
		if err != nil || got != (LaneLaunch{Command: launcher, Executable: direct}) {
			t.Fatalf("ResolveLaneLaunch(%+v) = %+v, %v; want launcher %q pinning %q", route, got, err, launcher, direct)
		}
	}
	got, err := ResolveLaneLaunch(LaneRoute{Harness: "claude_minimax", ProviderRoute: "minimax", CostClass: "subscription-fixed"}, []string{"claude"})
	if err != nil || got != (LaneLaunch{Command: direct}) {
		t.Fatalf("other harness = %+v, %v; want the claude alias", got, err)
	}
}

func TestResolveLaneLaunchKeepsMeteredGatewayWrappers(t *testing.T) {
	dir := t.TempDir()
	writeExecutable(t, filepath.Join(dir, "gpt-5.6-sol"), 0o755)
	t.Setenv("PATH", dir)
	got, err := ResolveLaneLaunch(LaneRoute{Harness: "claude_code", ProviderRoute: "openai/gpt-5.6-sol", CostClass: "api-metered"}, []string{"gpt-5.6-sol"})
	if err != nil || got != (LaneLaunch{Command: filepath.Join(dir, "gpt-5.6-sol")}) {
		t.Fatalf("metered gateway wrapper = %+v, %v; want the wrapper itself", got, err)
	}
}

func TestResolveLaneLaunchRefusesNativeLoginAliasesThatSkipTheLauncher(t *testing.T) {
	dir := t.TempDir()
	writeExecutable(t, filepath.Join(dir, "claude-fable"), 0o755)
	writeExecutable(t, filepath.Join(dir, "cl"), 0o755)
	writeExecutable(t, filepath.Join(dir, ClaudeUnattendedLauncher), 0o755)
	t.Setenv("PATH", dir)
	for _, route := range []LaneRoute{
		{Harness: "claude_code", ProviderRoute: "anthropic-oauth", CostClass: "subscription-fixed"},
		{Harness: "claude_code", ProviderRoute: "claude", CostClass: ""},
		{Harness: "claude_code", ProviderRoute: "anthropic-sub", CostClass: "subscription-fixed"},
	} {
		for _, alias := range []string{"claude-fable", "cl"} {
			got, err := ResolveLaneLaunch(route, []string{alias})
			if err == nil || !strings.Contains(err.Error(), "subscription login") {
				t.Fatalf("native-login alias %q on %+v = %+v, %v; want a refusal", alias, route, got, err)
			}
		}
	}
	got, err := ResolveLaneLaunch(LaneRoute{Harness: "claude_code", ProviderRoute: "somewhere", CostClass: "unknown"}, []string{"cl"})
	if err == nil || !strings.Contains(err.Error(), "cannot tell") {
		t.Fatalf("unclassified route = %+v, %v; want a refusal", got, err)
	}
}

func TestClaudeCodeLaunchRefusesWithoutExecutableSibling(t *testing.T) {
	dir := t.TempDir()
	direct := filepath.Join(dir, "claude")
	writeExecutable(t, direct, 0o755)
	if got, err := ClaudeCodeLaunch(direct); err == nil {
		t.Fatalf("without launcher = %+v, want a refusal", got)
	}
	writeExecutable(t, filepath.Join(dir, ClaudeUnattendedLauncher), 0o644)
	if got, err := ClaudeCodeLaunch(direct); err == nil {
		t.Fatalf("non-executable launcher = %+v, want a refusal", got)
	}
	t.Setenv("PATH", t.TempDir())
	if got, err := ClaudeCodeLaunch("claude"); err == nil {
		t.Fatalf("claude missing from PATH = %+v, want a refusal", got)
	}
	if _, err := ResolveLaneLaunch(LaneRoute{Harness: "claude_code", ProviderRoute: "anthropic-oauth", CostClass: "subscription-fixed"}, []string{direct}); err == nil {
		t.Fatal("ResolveLaneLaunch fell back to plain claude without the launcher")
	}
}
