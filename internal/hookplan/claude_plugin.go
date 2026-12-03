package hookplan

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	ClaudePluginStateSchemaVersion = "compound.claude_plugin_state.v0.1"
	ClaudePluginStateRel           = "config/claude-code-plugin.json"
	ClaudePluginSeenWindow         = 7 * 24 * time.Hour
	ClaudePluginAction             = "plugin"
)

type ClaudePluginState struct {
	SchemaVersion string `json:"schema_version"`
	LastSeen      string `json:"last_seen,omitempty"`
	Off           bool   `json:"off,omitempty"`
	OffSince      string `json:"off_since,omitempty"`
}

func ClaudePluginStatePath(homePath string) string {
	return filepath.Join(homePath, filepath.FromSlash(ClaudePluginStateRel))
}

func LoadClaudePluginState(homePath string) (ClaudePluginState, error) {
	data, err := os.ReadFile(ClaudePluginStatePath(homePath))
	if errors.Is(err, fs.ErrNotExist) {
		return ClaudePluginState{SchemaVersion: ClaudePluginStateSchemaVersion}, nil
	}
	if err != nil {
		return ClaudePluginState{SchemaVersion: ClaudePluginStateSchemaVersion}, err
	}
	var state ClaudePluginState
	if err := json.Unmarshal(data, &state); err != nil || state.SchemaVersion != ClaudePluginStateSchemaVersion {
		return ClaudePluginState{SchemaVersion: ClaudePluginStateSchemaVersion}, fmt.Errorf("the plugin state %s is damaged; `compound init` writes it again", ClaudePluginStatePath(homePath))
	}
	return state, nil
}

func SaveClaudePluginState(homePath string, state ClaudePluginState) error {
	state.SchemaVersion = ClaudePluginStateSchemaVersion
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	path := ClaudePluginStatePath(homePath)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".claude-code-plugin-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func (s ClaudePluginState) LastSeenTime() (time.Time, bool) {
	t, err := time.Parse(time.RFC3339, s.LastSeen)
	return t, err == nil && s.LastSeen != ""
}

func (s ClaudePluginState) SeenRecently(now time.Time) bool {
	seen, ok := s.LastSeenTime()
	if !ok {
		return false
	}
	age := now.Sub(seen)
	return age < ClaudePluginSeenWindow && age > -time.Hour
}

func ClaudeCodeUserSettingsPath(baseDir string, getenv func(string) string) string {
	if dir := strings.TrimSpace(getenv("CLAUDE_CONFIG_DIR")); dir != "" {
		return filepath.Join(dir, "settings.json")
	}
	return filepath.Join(baseDir, ConfigRel("claude-code", "global"))
}

func ClaudeCodeDirectConnectionPresent(settingsPath string) bool {
	data, err := os.ReadFile(settingsPath)
	if err != nil {
		return false
	}
	var settings struct {
		Hooks map[string][]struct {
			Hooks []any `json:"hooks"`
		} `json:"hooks"`
	}
	if json.Unmarshal(data, &settings) != nil {
		return false
	}
	for event, groups := range settings.Hooks {
		for _, group := range groups {
			for _, hook := range group.Hooks {
				if hookIsCompoundEvent(hook, event) {
					return true
				}
			}
		}
	}
	return false
}

func CompoundHomeForBase(baseDir string) string {
	if dir := strings.TrimSpace(os.Getenv("COMPOUND_HOME")); dir != "" {
		if abs, err := filepath.Abs(dir); err == nil {
			return abs
		}
	}
	return filepath.Join(baseDir, ".compound")
}

var claudePluginClock = time.Now

func markClaudePluginConnection(baseDir string, report *HookInstallReport) {
	state, err := LoadClaudePluginState(CompoundHomeForBase(baseDir))
	if err != nil || state.Off || !state.SeenRecently(claudePluginClock()) {
		return
	}
	for i, entry := range report.Entries {
		if entry.Harness == "claude-code" && entry.Action == "absent" {
			report.Entries[i].Action = ClaudePluginAction
		}
	}
}
