package hook

import (
	"bytes"
	"strings"
	"testing"
)

func uninstallCmd(args []string, out, errOut *bytes.Buffer) int {
	return RunUninstallCommand(args, out, errOut)
}

func TestHookUninstallWithoutHarnessTurnsEveryConnectedAssistantOff(t *testing.T) {
	m := newSetupMachine(t)
	m.withClaude(t)
	m.withFolder(t, ".codex")
	m.withFolder(t, ".config", "opencode")
	m.withFolder(t, ".omp")
	code, out, errOut := m.run(t, initCmd)
	if code != 0 || !strings.Contains(out, "Turn Compound off for every connected assistant: compound hook uninstall\n") {
		t.Fatalf("init = %d:\n%s%s", code, out, errOut)
	}
	code, out, errOut = m.run(t, uninstallCmd)
	if code != 0 {
		t.Fatalf("uninstall = %d:\n%s%s", code, out, errOut)
	}
	for _, want := range []string{"- Claude Code: removed -> ", "- Codex: removed -> ", "- OpenCode: removed -> ", "- oh-my-pi: removed -> ", "To connect again: compound init"} {
		if !strings.Contains(out, want) {
			t.Fatalf("uninstall without --harness must say %q:\n%s", want, out)
		}
	}
	code, out, _ = m.run(t, initCmd, "--check")
	for _, want := range []string{"Claude Code: not wired", "Codex: not wired", "OpenCode: not wired", "oh-my-pi: not wired"} {
		if code != 1 || !strings.Contains(out, want) {
			t.Fatalf("after turning everything off, init --check must say %q (exit %d):\n%s", want, code, out)
		}
	}
	if code, out, _ = m.run(t, initCmd); code != 0 || strings.Count(out, ": wired (") != 4 {
		t.Fatalf("init must connect all four again (exit %d):\n%s", code, out)
	}
}

func TestHookUninstallNamesOnlyTheAssistantsThatAreThere(t *testing.T) {
	m := newSetupMachine(t)
	m.withClaude(t)
	if code, out, errOut := m.run(t, initCmd); code != 0 {
		t.Fatalf("init = %d:\n%s%s", code, out, errOut)
	}
	code, out, errOut := m.run(t, uninstallCmd)
	if code != 0 || !strings.HasPrefix(out, "- Claude Code: removed -> ") || strings.Count(out, "\n") != 2 {
		t.Fatalf("uninstall on a computer with only Claude Code = %d, want one line for it and the way back:\n%s%s", code, out, errOut)
	}
	for _, absent := range []string{"Codex", "OpenCode", "oh-my-pi", "zai", "minimax", "qwen", "unattended", "provider", ".switchback"} {
		if strings.Contains(out, absent) {
			t.Fatalf("uninstall names %q, which is not on this computer:\n%s", absent, out)
		}
	}
	if code, out, _ = m.run(t, uninstallCmd); code != 0 || !strings.Contains(out, "- Claude Code: was not connected") {
		t.Fatalf("a second uninstall = %d:\n%s", code, out)
	}
}
