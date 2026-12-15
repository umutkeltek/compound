package hookplan

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"compound/internal/home"
)

func installedRosterPath(compoundHome string) string {
	return filepath.Join(compoundHome, "config", "native-hook-rosters.json")
}

func loadInstalledRosters(compoundHome string) map[string][]string {
	data, err := os.ReadFile(installedRosterPath(compoundHome))
	if err != nil {
		return nil
	}
	var rosters map[string][]string
	if json.Unmarshal(data, &rosters) != nil {
		return nil
	}
	return rosters
}

func installedRosterFor(compoundHome, settingsPath string) ([]string, bool) {
	events, ok := loadInstalledRosters(compoundHome)[home.RealPath(settingsPath)]
	return events, ok
}

func recordInstalledRoster(compoundHome string, report HookInstallReport, allowedEvents map[string]bool) error {
	rosters := loadInstalledRosters(compoundHome)
	if rosters == nil {
		rosters = map[string][]string{}
	}
	var events []string
	for _, event := range slices.Sorted(maps.Keys(allowedEvents)) {
		if allowedEvents[event] {
			events = append(events, event)
		}
	}
	changed := false
	for _, entry := range report.Entries {
		if entry.Selector == ProviderLanesHarness {
			continue
		}
		key := home.RealPath(entry.ConfigPath)
		if allowedEvents == nil {
			if _, ok := rosters[key]; ok {
				delete(rosters, key)
				changed = true
			}
			continue
		}
		if !slices.Equal(rosters[key], events) {
			rosters[key] = events
			changed = true
		}
	}
	if !changed {
		return nil
	}
	if err := writePrivateJSONAtomic(installedRosterPath(compoundHome), rosters); err != nil {
		return fmt.Errorf("hooks installed, but recording the installed roster failed: %w", err)
	}
	return nil
}
