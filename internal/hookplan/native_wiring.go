package hookplan

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"compound/internal/harness"
)

func compoundHookInvocation(command string) (event, program, runtime string) {
	words, parsed := HookCommandWords(command)
	if !parsed {
		words = strings.Fields(command)
	}
	for i := 1; i+4 < len(words); i++ {
		if words[i] != "hook" || words[i+2] != "--live" || words[i+3] != "--harness" || words[i+4] == "" {
			continue
		}
		if event = ClaudeHookVerbEvent(words[i+1]); event != "" {
			return event, words[i-1], words[i+4]
		}
	}
	return "", "", ""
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

func requiredNativeHookEvents(userHome, runtime string) ([]string, error) {
	harnessLabel := strings.ReplaceAll(runtime, "_", "-")
	var events []string
	if runtime == "" || (!isIsolatedProfileLane(harnessLabel) && harness.DefaultRegistry().ProviderLaneName(runtime)) {
		for _, binding := range providerLaneBindings("compound", runtime) {
			events = append(events, binding.Event)
		}
		return events, nil
	}
	homes := []string{filepath.Join(userHome, ".compound")}
	if env := strings.TrimSpace(os.Getenv("COMPOUND_HOME")); env != "" {
		if abs, err := filepath.Abs(env); err == nil && abs != homes[0] {
			homes = append(homes, abs)
		}
	}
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

func NativeHookDrift(userHome, harnessName, settingsPath string) (failure, info string) {
	runtime := strings.ReplaceAll(strings.TrimSpace(harnessName), "-", "_")
	events, err := requiredNativeHookEvents(userHome, runtime)
	if err != nil {
		return "cannot determine the required Compound hooks: " + err.Error(), ""
	}
	data, err := readClaudeJSON(settingsPath)
	if err != nil {
		return err.Error(), ""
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
		return filepath.Base(settingsPath) + " unreadable: " + err.Error(), ""
	}
	counts := map[string]int{}
	present := map[string]bool{}
	var foreign []string
	for key, groups := range settings.Hooks {
		for _, group := range groups {
			for _, hook := range group.Hooks {
				event, program, target := compoundHookInvocation(hook.Command)
				if hook.Type != "command" || event == "" || event != key {
					continue
				}
				resolved := program
				if filepath.Base(program) == program {
					if path, err := exec.LookPath(program); err == nil {
						resolved = path
					}
				}
				installed, known := IsInstalledCompound(resolved, userHome)
				if base := filepath.Base(program); !installed && base != "compound" && !strings.HasPrefix(base, "compound-") {
					continue
				}
				counts[key]++
				if runtime == "" || target == runtime {
					present[key] = true
				}
				if known && !installed && !slices.Contains(foreign, program) {
					foreign = append(foreign, program)
				}
			}
		}
	}
	var problems, missing []string
	for _, event := range events {
		if !present[event] {
			if runtime == "" {
				missing = append(missing, event)
			} else {
				problems = append(problems, "missing Compound "+event)
			}
		}
	}
	for _, event := range slices.Sorted(maps.Keys(counts)) {
		if n := counts[event]; n > 1 {
			problems = append(problems, fmt.Sprintf("duplicate Compound %s (%d)", event, n))
		}
	}
	slices.Sort(foreign)
	for _, program := range foreign {
		problems = append(problems, "Compound hook runs "+program+", not the installed compound")
	}
	if len(problems) > 0 {
		return strings.Join(problems, ", "), ""
	}
	if runtime == "" && len(counts) == 0 {
		return "", "lane not enrolled in the hook plan"
	}
	if len(missing) > 0 {
		return "", "partial: missing " + strings.Join(missing, ", ") + " (lane not enrolled in the hook plan)"
	}
	return "", ""
}
