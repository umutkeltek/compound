package routeevidence

import (
	"os"
	"path/filepath"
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
	for _, harness := range []string{"claude_code", "claude-code"} {
		got, err := ResolveLaneLaunch(harness, []string{"claude"})
		if err != nil || got != (LaneLaunch{Command: launcher, Executable: direct}) {
			t.Fatalf("ResolveLaneLaunch(%q) = %+v, %v; want launcher %q pinning %q", harness, got, err, launcher, direct)
		}
	}
	got, err := ResolveLaneLaunch("claude_minimax", []string{"claude"})
	if err != nil || got != (LaneLaunch{Command: direct}) {
		t.Fatalf("other harness = %+v, %v; want the claude alias", got, err)
	}
	got, err = ResolveLaneLaunch("claude_code", []string{"cl"})
	if err != nil || got != (LaneLaunch{Command: filepath.Join(dir, "cl")}) {
		t.Fatalf("claude_code with alias cl = %+v, %v; want cl", got, err)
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
	if _, err := ResolveLaneLaunch("claude_code", []string{direct}); err == nil {
		t.Fatal("ResolveLaneLaunch fell back to plain claude without the launcher")
	}
}
