package harness

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/runattempt"
)

func TestClaudeAdapterStartsThroughUnattendedLauncherBesideClaude(t *testing.T) {
	directLog := filepath.Join(t.TempDir(), "direct.log")
	launcherLog := filepath.Join(t.TempDir(), "launcher.log")
	binDir := fakeBinaryPath(t, "claude", directLog, 0)
	launcher := filepath.Join(binDir, claudeUnattendedLauncher)
	script := "#!/bin/sh\necho \"$@\" >> " + launcherLog + "\nexit 0\n"
	if err := os.WriteFile(launcher, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake launcher: %v", err)
	}
	withPATH(t, binDir)

	home := t.TempDir()
	out, err := NewClaudeAdapter(runattempt.Open(home)).Run(context.Background(), RunInput{
		WorkID:    "work_claude_unattended",
		Workspace: home,
		Prompt:    "hello through the seat launcher",
		Now:       time.Date(2026, 12, 14, 21, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if out.RunAttempt.Status != runattempt.StatusSucceeded {
		t.Fatalf("status = %q, want succeeded", out.RunAttempt.Status)
	}
	if out.RunAttempt.Command != launcher {
		t.Fatalf("command = %q, want %q", out.RunAttempt.Command, launcher)
	}
	if _, err := os.Stat(directLog); !os.IsNotExist(err) {
		t.Fatalf("direct claude ran; want only the unattended launcher (stat err %v)", err)
	}
	argv, err := os.ReadFile(launcherLog)
	if err != nil {
		t.Fatalf("read launcher argv: %v", err)
	}
	got := strings.TrimSpace(string(argv))
	for _, want := range []string{"--print", "--permission-mode plan", "--session-id", "hello through the seat launcher"} {
		if !strings.Contains(got, want) {
			t.Fatalf("launcher argv %q missing %q", got, want)
		}
	}
}

func TestClaudeCodeCommandIgnoresNonExecutableLauncher(t *testing.T) {
	binDir := fakeBinaryPath(t, "claude", filepath.Join(t.TempDir(), "argv.log"), 0)
	if err := os.WriteFile(filepath.Join(binDir, claudeUnattendedLauncher), []byte("#!/bin/sh\n"), 0o644); err != nil {
		t.Fatalf("write launcher: %v", err)
	}
	withPATH(t, binDir)
	if got := claudeCodeCommand("claude"); got != "claude" {
		t.Fatalf("claudeCodeCommand = %q, want claude", got)
	}
}

func TestClaudeCodeCommandKeepsClaudeWithoutLauncher(t *testing.T) {
	binDir := fakeBinaryPath(t, "claude", filepath.Join(t.TempDir(), "argv.log"), 0)
	t.Setenv("PATH", binDir)
	if got := claudeCodeCommand("claude"); got != "claude" {
		t.Fatalf("claudeCodeCommand = %q, want claude", got)
	}
	if got := claudeCodeCommand("other"); got != "other" {
		t.Fatalf("claudeCodeCommand(other) = %q, want other", got)
	}
}

func claudeTupleLaneRun(t *testing.T, lane string) (string, string, string) {
	t.Helper()
	directLog := filepath.Join(t.TempDir(), "direct.log")
	launcherLog := filepath.Join(t.TempDir(), "launcher.log")
	binDir := fakeBinaryPath(t, "claude", directLog, 0)
	launcher := filepath.Join(binDir, claudeUnattendedLauncher)
	if err := os.WriteFile(launcher, []byte("#!/bin/sh\necho \"$@\" >> "+launcherLog+"\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("write fake launcher: %v", err)
	}
	withPATH(t, binDir)
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "registries"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `version: 1
purpose: fixture
capability_classes: [build-implement]
models:
  fixture-claude:
    lane: fixture claude lane
    harness: ` + lane + `
    provider_route: claude
    tier: premium
    packet_ceiling: repo-scoped
    aliases: [claude]
    capabilities:
      build-implement: {level: primary, evidence: fixture}
routing_defaults:
  build-implement: [fixture-claude]
`
	if err := os.WriteFile(filepath.Join(home, "registries", "model-capabilities.yaml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	adapter, ok := NewAdapterRegistry(runattempt.Open(home)).AdapterByName(lane)
	if !ok {
		t.Fatalf("%s adapter is not enrolled", lane)
	}
	out, err := adapter.Run(context.Background(), RunInput{
		WorkID:    "work_tuple_" + lane,
		Workspace: home,
		Prompt:    "execute the packet",
		Now:       time.Date(2026, 12, 14, 21, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if out.RunAttempt.Status != runattempt.StatusSucceeded {
		t.Fatalf("status = %q, want succeeded", out.RunAttempt.Status)
	}
	return out.RunAttempt.Command, directLog, launcherLog
}

func TestClaudeCodeTupleLaneStartsThroughUnattendedLauncher(t *testing.T) {
	command, directLog, launcherLog := claudeTupleLaneRun(t, "claude_code")
	if filepath.Base(command) != claudeUnattendedLauncher {
		t.Fatalf("command = %q, want the %s launcher", command, claudeUnattendedLauncher)
	}
	if _, err := os.Stat(directLog); !os.IsNotExist(err) {
		t.Fatalf("direct claude ran; want only the unattended launcher (stat err %v)", err)
	}
	if _, err := os.Stat(launcherLog); err != nil {
		t.Fatalf("launcher did not run: %v", err)
	}
}

func TestOtherClaudeTupleLaneKeepsItsAlias(t *testing.T) {
	command, directLog, launcherLog := claudeTupleLaneRun(t, "claude_minimax")
	if filepath.Base(command) != "claude" {
		t.Fatalf("command = %q, want the tuple alias claude", command)
	}
	if _, err := os.Stat(launcherLog); !os.IsNotExist(err) {
		t.Fatalf("launcher ran for a non claude_code lane (stat err %v)", err)
	}
	if _, err := os.Stat(directLog); err != nil {
		t.Fatalf("tuple alias did not run: %v", err)
	}
}
