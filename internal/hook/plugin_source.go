package hook

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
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
	workDir  string
	getenv   func(string) string
	now      time.Time
}

func RoutePluginCall(args []string) []string {
	homePath, _ := home.Resolve("")
	userHome, _ := os.UserHomeDir()
	workDir, _ := os.Getwd()
	rest, silent, err := pluginRoute{homePath: homePath, userHome: userHome, workDir: workDir, getenv: os.Getenv, now: time.Now()}.route(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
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
	configDir := hookplan.ClaudeCodeConfigDir(r.userHome, r.getenv)
	if r.homePath != "" {
		if _, err := home.LoadManifest(r.homePath); err == nil {
			if hookplan.LoadClaudePluginState(r.homePath, configDir).Off {
				return rest, true, nil
			}
			if args[0] == "session-start" {
				_ = hookplan.MarkClaudePluginSeen(r.homePath, configDir, r.now)
			}
		}
	}
	event := hookplan.ClaudeHookVerbEvent(args[0])
	if hookplan.ClaudeCodeDirectEvents(filepath.Join(configDir, "settings.json"))[event] || hookplan.ClaudeCodeProjectDirectEvents(r.projectDir())[event] {
		return rest, true, nil
	}
	return rest, false, nil
}

func (r pluginRoute) projectDir() string {
	if dir := strings.TrimSpace(r.getenv("CLAUDE_PROJECT_DIR")); dir != "" {
		return dir
	}
	return r.workDir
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

func initClaudePlugin(o *setupOptions, homePath string, homeMissing, viaPlugin bool, only string, now time.Time, stdout io.Writer) (initPluginView, error) {
	var view initPluginView
	if o.scope != "global" || (only != "" && only != "claude-code") {
		return view, nil
	}
	configDir := hookplan.ClaudeCodeConfigDir(o.base, os.Getenv)
	if homeMissing {
		homePath = ""
	}
	if !o.check && homePath != "" {
		before := hookplan.LoadClaudePluginState(homePath, configDir)
		if before.Off {
			if err := hookplan.ClearClaudePluginOff(homePath, configDir); err != nil {
				return view, fmt.Errorf("the Compound plugin could not be turned on again, so its calls stay silent: %v", err)
			}
			if before.HaveLastSeen || before.Chosen {
				fmt.Fprintln(stdout, "Claude Code plugin: on again (it was turned off with `compound hook uninstall`)")
			}
		}
		if viaPlugin {
			if err := hookplan.SetClaudePluginChosen(homePath, configDir, now); err != nil {
				return view, fmt.Errorf("the choice of the Compound plugin could not be saved: %v", err)
			}
		}
	}
	conn := hookplan.ClaudePluginConnectionFor(homePath, configDir, now)
	settings := filepath.Join(o.base, hookplan.ConfigRel("claude-code", "global"))
	direct := hookplan.ClaudeCodeDirectConnectionPresent(settings)
	seen := "(" + conn.LastSeenPhrase()
	connectDirectly := "to connect directly: " + hookplan.ClaudeDirectConnect
	switch {
	case viaPlugin && direct:
		view.leaveToPlugin = true
		view.line = "Claude Code: left to the Compound plugin " + seen + "); a direct connection is also in " + settings + ", and the plugin stays quiet for every event it covers. To keep only the plugin: compound hook uninstall --harness claude-code, then compound init --plugin"
	case viaPlugin:
		view.leaveToPlugin = true
		view.line = "Claude Code: left to the Compound plugin " + seen + "; no direct connection written; " + connectDirectly + ")"
	case direct && conn.Connected:
		view.alsoNote = "  The Compound plugin is also there " + seen + "); it stays quiet for every event this direct connection covers, so nothing is recorded twice."
	case only == "claude-code" && conn.Connected:
		view.alsoNote = "  The Compound plugin is also there " + seen + "); once the direct connection is written, the plugin stays quiet for every event it covers."
	case direct, only == "claude-code":
	case o.check && conn.State.Off && (conn.State.HaveLastSeen || conn.State.Chosen):
		view.line = "Claude Code: turned off; the Compound plugin's calls record nothing " + seen + "; `compound init` turns it on)"
		view.needsInit = true
	case o.check && conn.State.Off:
		view.alsoNote = "  Compound is turned off for this Claude profile, the Compound plugin included; `compound init` turns it on."
	case conn.Connected:
		view.leaveToPlugin = true
		view.line = "Claude Code: connected through the Compound plugin " + seen + "; no direct connection written; " + connectDirectly + ")"
	}
	if conn.DeniedByClaude() && view.alsoNote == "" && !view.needsInit {
		view.alsoNote = "  Claude Code's own records say the Compound plugin is " + string(conn.Record) + " " + seen + "), so Compound does not count it as a connection; " + connectDirectly + "."
	}
	return view, nil
}

func turnOffClaudePlugin(o *setupOptions, harnessFlag, configDir string, now time.Time) (string, error) {
	if o.scope != "global" || (configDir == "" && harnessFlag != "" && harnessFlag != "all" && harnessFlag != "claude-code") {
		return "", nil
	}
	current := configDir
	if current == "" {
		current = hookplan.ClaudeCodeConfigDir(o.base, os.Getenv)
	}
	homePath := hookplan.CompoundHomeForBase(o.base)
	if _, err := home.LoadManifest(homePath); err != nil {
		return "", nil
	}
	profiles := []string{current}
	if configDir == "" && (harnessFlag == "" || harnessFlag == "all") {
		for _, profile := range hookplan.ClaudePluginProfiles(homePath) {
			if hookplan.ClaudeProfileKey(profile) != hookplan.ClaudeProfileKey(current) {
				profiles = append(profiles, profile)
			}
		}
	}
	var lines []string
	for _, profile := range profiles {
		label := "- Claude Code plugin"
		if profile != current {
			label += " in " + profile
		}
		state := hookplan.LoadClaudePluginState(homePath, profile)
		known := state.HaveLastSeen || state.Chosen
		offPath := hookplan.ClaudePluginOffPath(homePath, profile)
		if o.check {
			if known && !state.Off {
				lines = append(lines, label+": would turn off -> "+offPath)
			}
			continue
		}
		if !state.Off || state.OffUnread {
			if err := hookplan.SetClaudePluginOff(homePath, profile, now); err != nil {
				return strings.Join(lines, "\n"), fmt.Errorf("the Compound plugin for %s could not be turned off, so its calls may still record: %v", profile, err)
			}
		}
		if known {
			lines = append(lines, label+": turned off; its calls record nothing until `compound init` -> "+offPath)
		}
	}
	return strings.Join(lines, "\n"), nil
}

func claudeSettingsHoldNoDirectConnection(o *setupOptions, harnessFlag, configDir string) (string, bool) {
	if harnessFlag != "claude-code" || o.scope != "global" {
		return "", false
	}
	settings := filepath.Join(o.base, hookplan.ConfigRel("claude-code", "global"))
	if configDir != "" {
		settings = filepath.Join(configDir, "settings.json")
	}
	info, err := os.Stat(settings)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return settings, true
	case err != nil:
		return settings, false
	case info.IsDir():
		return settings, true
	}
	data, err := os.ReadFile(settings)
	if err != nil {
		return settings, false
	}
	var parsed any
	if json.Unmarshal(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), &parsed) == nil {
		return settings, !hookplan.ClaudeCodeDirectConnectionPresent(settings)
	}
	return settings, !bytes.Contains(data, []byte("--live --harness"))
}
