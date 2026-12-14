package hookplan

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

var compoundHookVerbEvents = map[string]string{
	"session-start":       "SessionStart",
	"user-prompt-submit":  "UserPromptSubmit",
	"pre-tool-use":        "PreToolUse",
	"post-tool-use":       "PostToolUse",
	"session-end":         "SessionEnd",
	"session-end-adapter": "SessionEnd",
}

func compoundHookInvocation(command, runtimeHarness string) (event, program string, ok bool) {
	words, parsed := HookCommandWords(command)
	if !parsed {
		words = strings.Fields(command)
	}
	for i := 1; i+4 < len(words); i++ {
		if words[i] != "hook" || words[i+2] != "--live" || words[i+3] != "--harness" || words[i+4] != runtimeHarness {
			continue
		}
		if event, ok = compoundHookVerbEvents[words[i+1]]; ok {
			return event, words[i-1], true
		}
	}
	return "", "", false
}

func InstalledCompoundCandidates(userHome string) []string {
	var out []string
	if strings.TrimSpace(userHome) != "" {
		out = append(out, filepath.Join(userHome, ".local", "bin", "compound"))
	}
	if found, err := exec.LookPath("compound"); err == nil {
		out = append(out, found)
	}
	if gobin := strings.TrimSpace(os.Getenv("GOBIN")); gobin != "" {
		out = append(out, filepath.Join(gobin, "compound"))
	}
	return out
}

func IsInstalledCompound(program, userHome string) (installed, known bool) {
	target, targetErr := os.Stat(program)
	for _, candidate := range InstalledCompoundCandidates(userHome) {
		info, err := os.Stat(candidate)
		if err != nil || info.IsDir() {
			continue
		}
		known = true
		if targetErr == nil && os.SameFile(info, target) {
			return true, true
		}
	}
	return false, known
}

func requiredNativeHookEvents(userHome, harnessLabel string) ([]string, error) {
	homes := []string{filepath.Join(userHome, ".compound")}
	if env := strings.TrimSpace(os.Getenv("COMPOUND_HOME")); env != "" {
		if abs, err := filepath.Abs(env); err == nil && abs != homes[0] {
			homes = append(homes, abs)
		}
	}
	var events []string
	for _, homePath := range homes {
		bindings, _, err := compiledManagedHookBindings("compound", harnessLabel, "global", nil, homePath)
		if err != nil {
			return nil, err
		}
		for _, binding := range bindings {
			if !slices.Contains(events, binding.Event) {
				events = append(events, binding.Event)
			}
		}
	}
	return events, nil
}

func NativeHookDrift(userHome, harnessName, settingsPath string) string {
	label := strings.ReplaceAll(strings.TrimSpace(harnessName), "_", "-")
	runtime := runtimeHarnessName(label)
	events, err := requiredNativeHookEvents(userHome, label)
	if err != nil {
		return "cannot determine the required Compound hooks: " + err.Error()
	}
	data, err := readClaudeJSON(settingsPath)
	if err != nil {
		return err.Error()
	}
	var settings struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Type    string `json:"type"`
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &settings); err != nil {
		return filepath.Base(settingsPath) + " unreadable: " + err.Error()
	}
	counts := map[string]int{}
	var foreign []string
	for key, groups := range settings.Hooks {
		for _, group := range groups {
			for _, hook := range group.Hooks {
				event, program, ok := compoundHookInvocation(hook.Command, runtime)
				if hook.Type != "command" || !ok || event != key {
					continue
				}
				counts[key]++
				if installed, known := IsInstalledCompound(program, userHome); known && !installed && !slices.Contains(foreign, program) {
					foreign = append(foreign, program)
				}
			}
		}
	}
	var problems []string
	for _, event := range events {
		switch n := counts[event]; {
		case n == 0:
			problems = append(problems, "missing Compound "+event)
		case n > 1:
			problems = append(problems, fmt.Sprintf("duplicate Compound %s (%d)", event, n))
		}
	}
	slices.Sort(foreign)
	for _, program := range foreign {
		problems = append(problems, "Compound hook runs "+program+", not the installed compound")
	}
	return strings.Join(problems, ", ")
}
