package hook

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"compound/internal/home"
	"compound/internal/hookplan"
)

const (
	PluginSourceFlag  = "--source"
	PluginSourceValue = "plugin"
	PluginCheckVerb   = "plugin-check"
	pluginStdinLimit  = 64 << 20
)

var pluginHookVerbs = []string{"session-start", "user-prompt-submit", "pre-tool-use", "post-tool-use", "stop", "session-end", "session-end-adapter"}

type pluginRoute struct {
	homePath string
	userHome string
	getenv   func(string) string
	now      time.Time
}

func RoutePluginCall(args []string) []string {
	homePath, _ := home.Resolve("")
	userHome, _ := os.UserHomeDir()
	rest, silent, err := pluginRoute{homePath: homePath, userHome: userHome, getenv: os.Getenv, now: time.Now()}.route(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(2)
	}
	if silent {
		_, _ = io.Copy(io.Discard, io.LimitReader(os.Stdin, pluginStdinLimit))
		os.Exit(0)
	}
	return rest
}

func (r pluginRoute) route(args []string) ([]string, bool, error) {
	if len(args) == 1 && args[0] == PluginCheckVerb {
		return nil, true, nil
	}
	if len(args) == 0 || !slices.Contains(pluginHookVerbs, args[0]) {
		return args, false, nil
	}
	at := slices.Index(args, PluginSourceFlag)
	if at < 0 {
		return args, false, nil
	}
	if at+1 >= len(args) || args[at+1] != PluginSourceValue {
		return nil, false, fmt.Errorf("%s takes one value: %s", PluginSourceFlag, PluginSourceValue)
	}
	rest := append(append([]string(nil), args[:at]...), args[at+2:]...)
	if slices.Contains(rest, PluginSourceFlag) {
		return nil, false, fmt.Errorf("pass %s once", PluginSourceFlag)
	}
	if harnessName := argAfter(rest, "--harness"); harnessName != "claude_code" && harnessName != "claude-code" {
		return nil, false, fmt.Errorf("%s %s is only for --harness claude_code", PluginSourceFlag, PluginSourceValue)
	}
	if !slices.Contains(rest, "--live") {
		return nil, false, fmt.Errorf("%s %s needs --live", PluginSourceFlag, PluginSourceValue)
	}
	homeReady := r.homePath != ""
	if homeReady {
		_, err := home.LoadManifest(r.homePath)
		homeReady = err == nil
	}
	state, stateErr := hookplan.LoadClaudePluginState(r.homePath)
	if homeReady && stateErr == nil && state.Off {
		return rest, true, nil
	}
	if homeReady && stateErr == nil && args[0] == "session-start" {
		state.LastSeen = r.now.UTC().Format(time.RFC3339)
		_ = hookplan.SaveClaudePluginState(r.homePath, state)
	}
	if hookplan.ClaudeCodeDirectConnectionPresent(hookplan.ClaudeCodeUserSettingsPath(r.userHome, r.getenv)) {
		return rest, true, nil
	}
	return rest, false, nil
}

func argAfter(args []string, flag string) string {
	at := slices.Index(args, flag)
	if at < 0 || at+1 >= len(args) {
		return ""
	}
	return strings.TrimSpace(args[at+1])
}

type initPluginView struct {
	leaveToPlugin bool
	needsInit     bool
	line          string
	alsoNote      string
}

func initClaudePlugin(o *setupOptions, homePath string, homeMissing, viaPlugin bool, only string, now time.Time, stdout io.Writer) initPluginView {
	var view initPluginView
	if o.scope != "global" || (only != "" && only != "claude-code") {
		return view
	}
	state := hookplan.ClaudePluginState{}
	if !homeMissing {
		if loaded, err := hookplan.LoadClaudePluginState(homePath); err == nil {
			state = loaded
		}
	}
	if !o.check && !homeMissing && state.Off {
		state.Off, state.OffSince = false, ""
		if err := hookplan.SaveClaudePluginState(homePath, state); err == nil && state.LastSeen != "" {
			fmt.Fprintln(stdout, "Claude Code plugin: on again (it was turned off with `compound hook uninstall`)")
		}
	}
	seen := state.SeenRecently(now)
	direct := hookplan.ClaudeCodeDirectConnectionPresent(filepath.Join(o.base, hookplan.ConfigRel("claude-code", "global")))
	switch {
	case (direct || only == "claude-code") && (seen || viaPlugin):
		view.alsoNote = "  The Compound plugin is also there; it stays quiet while this direct connection exists, so nothing is recorded twice."
	case direct, only == "claude-code":
	case o.check && state.Off && state.LastSeen != "":
		view.line = "Claude Code: turned off; the Compound plugin's calls record nothing (`compound init` turns it on)"
		view.needsInit = true
	case seen:
		last, _ := state.LastSeenTime()
		view.leaveToPlugin = true
		view.line = "Claude Code: connected through the Compound plugin (it last started a chat " + last.UTC().Format("2006-01-02 15:04 UTC") + "; no direct connection written)"
	case viaPlugin:
		view.leaveToPlugin = true
		view.line = "Claude Code: left to the Compound plugin (no direct connection written; the plugin connects it when a new chat starts)"
	}
	return view
}
