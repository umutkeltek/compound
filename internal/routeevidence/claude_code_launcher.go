package routeevidence

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

const ClaudeUnattendedLauncher = "claude-unattended"

type LaneLaunch struct {
	Command    string
	Executable string
}

func ResolveLaneLaunch(harness string, aliases []string) (LaneLaunch, error) {
	command, err := ResolveModelCapabilityExecutable(aliases)
	if err != nil {
		return LaneLaunch{}, err
	}
	if normalizeModelCapabilitySelector(harness) != "claude_code" {
		return LaneLaunch{Command: command}, nil
	}
	return ClaudeCodeLaunch(command)
}

func ClaudeCodeLaunch(command string) (LaneLaunch, error) {
	if filepath.Base(command) != "claude" {
		return LaneLaunch{Command: command}, nil
	}
	direct := command
	if !filepath.IsAbs(direct) {
		resolved, err := exec.LookPath(command)
		if err != nil {
			return LaneLaunch{}, fmt.Errorf("claude_code needs %s beside claude: claude %q is not on PATH", ClaudeUnattendedLauncher, command)
		}
		direct = resolved
	}
	if !filepath.IsAbs(direct) || !executableFile(direct) {
		return LaneLaunch{}, fmt.Errorf("claude_code needs %s beside claude: %q is not an executable claude", ClaudeUnattendedLauncher, direct)
	}
	launcher := filepath.Join(filepath.Dir(direct), ClaudeUnattendedLauncher)
	if !executableFile(launcher) {
		return LaneLaunch{}, fmt.Errorf("claude_code refuses to start without %s: %q is missing or not executable", ClaudeUnattendedLauncher, launcher)
	}
	return LaneLaunch{Command: launcher, Executable: direct}, nil
}

func executableFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}
