package routeevidence

import (
	"os"
	"os/exec"
	"path/filepath"
)

const ClaudeUnattendedLauncher = "claude-unattended"

func ResolveLaneExecutable(harness string, aliases []string) (string, error) {
	command, err := ResolveModelCapabilityExecutable(aliases)
	if err != nil {
		return "", err
	}
	if normalizeModelCapabilitySelector(harness) != "claude_code" {
		return command, nil
	}
	return ClaudeCodeLaunchCommand(command), nil
}

func ClaudeCodeLaunchCommand(command string) string {
	direct := command
	if !filepath.IsAbs(direct) {
		resolved, err := exec.LookPath(command)
		if err != nil {
			return command
		}
		direct = resolved
	}
	if filepath.Base(direct) != "claude" {
		return command
	}
	launcher := filepath.Join(filepath.Dir(direct), ClaudeUnattendedLauncher)
	info, err := os.Stat(launcher)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return command
	}
	return launcher
}
