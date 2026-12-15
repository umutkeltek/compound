package routeevidence

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const ClaudeUnattendedLauncher = "claude-unattended"

type LaneLaunch struct {
	Command    string
	Executable string
}

type LaneRoute struct {
	Harness       string
	ProviderRoute string
	CostClass     string
}

func ResolveLaneLaunch(route LaneRoute, aliases []string) (LaneLaunch, error) {
	command, err := ResolveModelCapabilityExecutable(aliases)
	if err != nil {
		return LaneLaunch{}, err
	}
	if normalizeModelCapabilitySelector(route.Harness) != "claude_code" {
		return LaneLaunch{Command: command}, nil
	}
	switch claudeCodeCredentialRoute(route) {
	case claudeCodeNativeLogin:
		if filepath.Base(command) != "claude" {
			return LaneLaunch{}, fmt.Errorf("claude_code route %q signs in with the Claude subscription login, and alias %q would start without %s, so its seat choice and model could not be kept; register plain claude for this route", route.ProviderRoute, filepath.Base(command), ClaudeUnattendedLauncher)
		}
		return ClaudeCodeLaunch(command)
	case claudeCodeMeteredGateway:
		if filepath.Base(command) == "claude" {
			return ClaudeCodeLaunch(command)
		}
		return LaneLaunch{Command: command}, nil
	default:
		return LaneLaunch{}, fmt.Errorf("claude_code route %q has cost class %q, so Compound cannot tell whether it uses the Claude subscription login; refusing to start", route.ProviderRoute, route.CostClass)
	}
}

type claudeCodeCredential int

const (
	claudeCodeUnknownCredential claudeCodeCredential = iota
	claudeCodeNativeLogin
	claudeCodeMeteredGateway
)

func claudeCodeCredentialRoute(route LaneRoute) claudeCodeCredential {
	switch strings.TrimSpace(route.ProviderRoute) {
	case "anthropic-oauth", "claude":
		return claudeCodeNativeLogin
	}
	switch strings.TrimSpace(route.CostClass) {
	case "subscription-fixed":
		return claudeCodeNativeLogin
	case "api-metered", "api-paid", "api-marginal":
		return claudeCodeMeteredGateway
	}
	return claudeCodeUnknownCredential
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
