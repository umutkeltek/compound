package routeevidence

import (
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
	return ClaudeCodeLaunch(command), nil
}

func ClaudeCodeLaunch(command string) LaneLaunch {
	direct := command
	if !filepath.IsAbs(direct) {
		resolved, err := exec.LookPath(command)
		if err != nil {
			return LaneLaunch{Command: command}
		}
		direct = resolved
	}
	if !filepath.IsAbs(direct) || filepath.Base(direct) != "claude" || !executableFile(direct) {
		return LaneLaunch{Command: command}
	}
	launcher := filepath.Join(filepath.Dir(direct), ClaudeUnattendedLauncher)
	if !executableFile(launcher) {
		return LaneLaunch{Command: command}
	}
	return LaneLaunch{Command: launcher, Executable: direct}
}

func executableFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}
