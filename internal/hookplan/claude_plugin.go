package hookplan

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"compound/internal/home"
)

const (
	ClaudePluginStateRel     = "config/claude-code-plugin"
	ClaudePluginSeenWindow   = 7 * 24 * time.Hour
	ClaudePluginAction       = "plugin"
	ClaudeDirectConnect      = "compound init --harness claude-code"
	claudePluginLastSeenFile = "last-seen"
	claudePluginOffFile      = "off"
	claudePluginChosenFile   = "chosen"
	claudePluginProfileFile  = "profile"
	claudePluginIDPrefix     = "compound@"
)

func ClaudeCodeConfigDir(baseDir string, getenv func(string) string) string {
	if dir := strings.TrimSpace(getenv("CLAUDE_CONFIG_DIR")); dir != "" {
		return dir
	}
	return filepath.Join(baseDir, ".claude")
}

func ClaudeCodeUserSettingsPath(baseDir string, getenv func(string) string) string {
	return filepath.Join(ClaudeCodeConfigDir(baseDir, getenv), "settings.json")
}

func ClaudeProfileKey(configDir string) string {
	trimmed := strings.TrimRight(configDir, "/")
	if trimmed == "" {
		trimmed = configDir
	}
	key := strings.ReplaceAll(strings.ReplaceAll(trimmed, "%", "%25"), "/", "%2F")
	switch key {
	case ".":
		return "%2E"
	case "..":
		return "%2E%2E"
	}
	return key
}

func ClaudePluginProfiles(homePath string) []string {
	entries, err := os.ReadDir(filepath.Join(homePath, filepath.FromSlash(ClaudePluginStateRel)))
	if err != nil {
		return nil
	}
	var profiles []string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		key := entry.Name()
		switch key {
		case "%2E":
			key = "."
		case "%2E%2E":
			key = ".."
		default:
			key = strings.ReplaceAll(strings.ReplaceAll(key, "%2F", "/"), "%25", "%")
		}
		profiles = append(profiles, key)
	}
	return profiles
}

func ClaudePluginProfileDir(homePath, configDir string) string {
	return filepath.Join(homePath, filepath.FromSlash(ClaudePluginStateRel), ClaudeProfileKey(configDir))
}

type ClaudePluginState struct {
	LastSeen     time.Time
	HaveLastSeen bool
	Off          bool
	OffUnread    bool
	Chosen       bool
}

const claudeProfileKeyMaxBytes = 255

func LoadClaudePluginState(homePath, configDir string) ClaudePluginState {
	dir := ClaudePluginProfileDir(homePath, configDir)
	var state ClaudePluginState
	if len(ClaudeProfileKey(configDir)) > claudeProfileKeyMaxBytes {
		return ClaudePluginState{Off: true, OffUnread: true}
	}
	if _, err := os.Lstat(filepath.Join(dir, claudePluginOffFile)); err == nil {
		state.Off = true
	} else if !errors.Is(err, fs.ErrNotExist) {
		state.Off, state.OffUnread = true, true
	}
	if _, err := os.Lstat(filepath.Join(dir, claudePluginChosenFile)); err == nil {
		state.Chosen = true
	}
	if data, err := os.ReadFile(filepath.Join(dir, claudePluginLastSeenFile)); err == nil {
		if seen, err := time.Parse(time.RFC3339, strings.TrimSpace(string(data))); err == nil {
			state.LastSeen, state.HaveLastSeen = seen, true
		}
	}
	return state
}

func (s ClaudePluginState) SeenRecently(now time.Time) bool {
	if !s.HaveLastSeen {
		return false
	}
	age := now.Sub(s.LastSeen)
	return age < ClaudePluginSeenWindow && age > -time.Hour
}

func MarkClaudePluginSeen(homePath, configDir string, now time.Time) error {
	if err := writeClaudePluginFile(homePath, configDir, claudePluginLastSeenFile, now.UTC().Format(time.RFC3339)+"\n"); err != nil {
		return err
	}
	return writeClaudePluginFile(homePath, configDir, claudePluginProfileFile, configDir+"\n")
}

func SetClaudePluginChosen(homePath, configDir string, now time.Time) error {
	if err := writeClaudePluginFile(homePath, configDir, claudePluginChosenFile, now.UTC().Format(time.RFC3339)+"\n"); err != nil {
		return err
	}
	return writeClaudePluginFile(homePath, configDir, claudePluginProfileFile, configDir+"\n")
}

func SetClaudePluginOff(homePath, configDir string, now time.Time) error {
	return writeClaudePluginFile(homePath, configDir, claudePluginOffFile, now.UTC().Format(time.RFC3339)+"\n")
}

func ClearClaudePluginOff(homePath, configDir string) error {
	path := ClaudePluginOffPath(homePath, configDir)
	if err := home.GuardProfileWrite(path); err != nil {
		return err
	}
	err := os.Remove(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func ClaudePluginOffPath(homePath, configDir string) string {
	return filepath.Join(ClaudePluginProfileDir(homePath, configDir), claudePluginOffFile)
}

func writeClaudePluginFile(homePath, configDir, name, content string) error {
	if len(ClaudeProfileKey(configDir)) > claudeProfileKeyMaxBytes {
		return fmt.Errorf("the Claude config folder's name is too long to keep plugin state for it")
	}
	dir := ClaudePluginProfileDir(homePath, configDir)
	if err := home.GuardProfileWrite(filepath.Join(dir, name)); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+name+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, name))
}

var claudeHookVerbEvents = map[string]string{
	"session-start":       "SessionStart",
	"user-prompt-submit":  "UserPromptSubmit",
	"pre-tool-use":        "PreToolUse",
	"post-tool-use":       "PostToolUse",
	"stop":                "Stop",
	"session-end":         "SessionEnd",
	"session-end-adapter": "SessionEnd",
}

func ClaudeHookVerbEvent(verb string) string {
	return claudeHookVerbEvents[verb]
}

func readClaudeJSON(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	return bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), err
}

func ClaudeCodeDirectEvents(settingsPath string) map[string]bool {
	events := map[string]bool{}
	data, err := readClaudeJSON(settingsPath)
	if err != nil {
		return events
	}
	var settings struct {
		Hooks map[string][]struct {
			Hooks []any `json:"hooks"`
		} `json:"hooks"`
	}
	if json.Unmarshal(data, &settings) != nil {
		return events
	}
	for event, groups := range settings.Hooks {
		for _, group := range groups {
			for _, hook := range group.Hooks {
				if hookIsCompoundEvent(hook, event) {
					events[event] = true
				}
			}
		}
	}
	return events
}

func ClaudeCodeDirectConnectionPresent(settingsPath string) bool {
	return len(ClaudeCodeDirectEvents(settingsPath)) > 0
}

func ClaudeCodeProjectDirectEvents(projectDir string) map[string]bool {
	events := map[string]bool{}
	if strings.TrimSpace(projectDir) == "" {
		return events
	}
	for _, name := range []string{claudeSettingsFile("global"), claudeSettingsFile("project")} {
		for event := range ClaudeCodeDirectEvents(filepath.Join(projectDir, ".claude", name)) {
			events[event] = true
		}
	}
	return events
}

type ClaudePluginRecord string

const (
	ClaudeRecordUnknown      ClaudePluginRecord = "unknown"
	ClaudeRecordEnabled      ClaudePluginRecord = "enabled"
	ClaudeRecordSwitchedOff  ClaudePluginRecord = "switched off"
	ClaudeRecordNotInstalled ClaudePluginRecord = "not installed"
)

func ReadClaudePluginRecord(configDir string) ClaudePluginRecord {
	enabled, haveSetting := claudePluginEnabledSetting(filepath.Join(configDir, "settings.json"))
	installed, haveInstalls := claudePluginInstalled(filepath.Join(configDir, "plugins", "installed_plugins.json"))
	switch {
	case haveSetting && enabled:
		return ClaudeRecordEnabled
	case haveSetting:
		return ClaudeRecordSwitchedOff
	case haveInstalls && installed:
		return ClaudeRecordEnabled
	case haveInstalls:
		return ClaudeRecordNotInstalled
	}
	return ClaudeRecordUnknown
}

func claudePluginEnabledSetting(path string) (enabled, found bool) {
	data, err := readClaudeJSON(path)
	if err != nil {
		return false, false
	}
	var settings struct {
		EnabledPlugins map[string]any `json:"enabledPlugins"`
	}
	if json.Unmarshal(data, &settings) != nil {
		return false, false
	}
	for id, value := range settings.EnabledPlugins {
		on, ok := value.(bool)
		if !ok || !strings.HasPrefix(id, claudePluginIDPrefix) {
			continue
		}
		found = true
		enabled = enabled || on
	}
	return enabled, found
}

func claudePluginInstalled(path string) (installed, readable bool) {
	data, err := readClaudeJSON(path)
	if err != nil {
		return false, false
	}
	var record struct {
		Plugins map[string]json.RawMessage `json:"plugins"`
	}
	if json.Unmarshal(data, &record) != nil || record.Plugins == nil {
		return false, false
	}
	for id := range record.Plugins {
		if strings.HasPrefix(id, claudePluginIDPrefix) {
			return true, true
		}
	}
	return false, true
}

type ClaudePluginConnection struct {
	State     ClaudePluginState
	Record    ClaudePluginRecord
	Connected bool
}

func ClaudePluginConnectionFor(homePath, configDir string, now time.Time) ClaudePluginConnection {
	var state ClaudePluginState
	if homePath != "" {
		state = LoadClaudePluginState(homePath, configDir)
	}
	record := ReadClaudePluginRecord(configDir)
	denied := record == ClaudeRecordSwitchedOff || record == ClaudeRecordNotInstalled
	return ClaudePluginConnection{State: state, Record: record, Connected: !state.Off && !denied && (state.Chosen || state.SeenRecently(now))}
}

func (c ClaudePluginConnection) LastSeenPhrase() string {
	switch {
	case c.State.HaveLastSeen:
		return "it last started a chat " + c.State.LastSeen.UTC().Format("2006-01-02 15:04 UTC")
	case c.State.Chosen:
		return "chosen with `compound init --plugin`; it has not started a chat yet"
	}
	return "it has not started a chat yet"
}

func (c ClaudePluginConnection) DeniedByClaude() bool {
	known := c.State.HaveLastSeen || c.State.Chosen
	return known && (c.Record == ClaudeRecordSwitchedOff || c.Record == ClaudeRecordNotInstalled)
}

var claudePluginClock = time.Now

func CompoundHomeForBase(baseDir string) string {
	if dir := strings.TrimSpace(os.Getenv("COMPOUND_HOME")); dir != "" {
		if abs, err := filepath.Abs(dir); err == nil {
			return abs
		}
	}
	return filepath.Join(baseDir, ".compound")
}

func claudePluginConnectionForBase(baseDir string) ClaudePluginConnection {
	return ClaudePluginConnectionFor(CompoundHomeForBase(baseDir), ClaudeCodeConfigDir(baseDir, os.Getenv), claudePluginClock())
}

func ClaudePluginDoctorHint(baseDir string) string {
	if strings.TrimSpace(baseDir) == "" || ClaudeCodeDirectConnectionPresent(ClaudeCodeUserSettingsPath(baseDir, os.Getenv)) {
		return ""
	}
	c := claudePluginConnectionForBase(baseDir)
	switch {
	case c.Connected:
		return "Claude Code is connected through the Compound plugin (" + c.LastSeenPhrase() + "); to connect it directly: " + ClaudeDirectConnect
	case c.DeniedByClaude():
		return "the Compound plugin is " + string(c.Record) + " in Claude Code (" + c.LastSeenPhrase() + "); to connect Claude Code directly: " + ClaudeDirectConnect
	}
	return ""
}

func GuardStatus(action string) string {
	switch action {
	case "ok", "installed", "updated":
		return "wired"
	case "drift", "absent", ClaudePluginAction:
		return action
	default:
		return "unknown"
	}
}

func markClaudePluginConnection(baseDir string, report *HookInstallReport) {
	if ClaudeCodeDirectConnectionPresent(ClaudeCodeUserSettingsPath(baseDir, os.Getenv)) || !claudePluginConnectionForBase(baseDir).Connected {
		return
	}
	for i, entry := range report.Entries {
		if entry.Harness == "claude-code" && entry.Action == "absent" {
			report.Entries[i].Action = ClaudePluginAction
		}
	}
}
