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

func TestResolveLaneExecutableSwapsOnlyClaudeCode(t *testing.T) {
	dir := t.TempDir()
	writeExecutable(t, filepath.Join(dir, "claude"), 0o755)
	writeExecutable(t, filepath.Join(dir, ClaudeUnattendedLauncher), 0o755)
	writeExecutable(t, filepath.Join(dir, "cl"), 0o755)
	t.Setenv("PATH", dir)
	launcher := filepath.Join(dir, ClaudeUnattendedLauncher)
	for _, harness := range []string{"claude_code", "claude-code"} {
		got, err := ResolveLaneExecutable(harness, []string{"claude"})
		if err != nil || got != launcher {
			t.Fatalf("ResolveLaneExecutable(%q) = %q, %v; want %q", harness, got, err, launcher)
		}
	}
	got, err := ResolveLaneExecutable("claude_minimax", []string{"claude"})
	if err != nil || got != filepath.Join(dir, "claude") {
		t.Fatalf("other harness = %q, %v; want the claude alias", got, err)
	}
	got, err = ResolveLaneExecutable("claude_code", []string{"cl"})
	if err != nil || got != filepath.Join(dir, "cl") {
		t.Fatalf("claude_code with alias cl = %q, %v; want cl", got, err)
	}
}

func TestClaudeCodeLaunchCommandNeedsExecutableSibling(t *testing.T) {
	dir := t.TempDir()
	direct := filepath.Join(dir, "claude")
	writeExecutable(t, direct, 0o755)
	if got := ClaudeCodeLaunchCommand(direct); got != direct {
		t.Fatalf("without launcher = %q, want %q", got, direct)
	}
	writeExecutable(t, filepath.Join(dir, ClaudeUnattendedLauncher), 0o644)
	if got := ClaudeCodeLaunchCommand(direct); got != direct {
		t.Fatalf("non-executable launcher = %q, want %q", got, direct)
	}
}
