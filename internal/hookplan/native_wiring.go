package hookplan

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

func nativeClaudeHookDrift(userHome, settingsPath string) string {
	bindings, _, err := compiledManagedHookBindings("compound", "claude-code", "global", nil, CompoundHomeForBase(userHome))
	if err != nil {
		return "cannot determine required Claude hooks: " + err.Error()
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
		return err.Error()
	}
	var problems []string
	for _, binding := range bindings {
		want, ok := HookCommandWords(HookCommandForEvent("compound", "claude-code", binding.Event))
		if !ok || len(want) < 2 {
			return "cannot parse required " + binding.Event + " command"
		}
		count := 0
		for _, group := range settings.Hooks[binding.Event] {
			for _, hook := range group.Hooks {
				words, ok := HookCommandWords(hook.Command)
				if hook.Type == "command" && ok && len(words) >= len(want) && filepath.Base(words[0]) == "compound" && slices.Equal(words[1:len(want)], want[1:]) {
					count++
				}
			}
		}
		if count == 0 {
			problems = append(problems, "missing Compound "+binding.Event)
		} else if count > 1 {
			problems = append(problems, fmt.Sprintf("duplicate Compound %s (%d)", binding.Event, count))
		}
	}
	return strings.Join(problems, ", ")
}
