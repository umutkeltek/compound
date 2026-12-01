package home

import (
	"fmt"
	"strings"
	"testing"
)

func TestLaw_Habitat_MostSpecificOwnerControlsBackupAndCompaction(t *testing.T) {
	rng, trials := hmlawTrials(t, 80)
	type rule struct {
		prefix string
		class  HabitatClass
		backup bool
		purge  bool
	}
	required := []rule{
		{PublicFixtureSummaryName, HabitatClassExport, true, false},
		{"social-profiles", HabitatClassConfig, false, false},
		{"secrets", HabitatClassConfig, false, false},
		{"env", HabitatClassConfig, false, false},
		{"campaigns", HabitatClassOperational, true, false},
		{"delegate-workspaces", HabitatClassOperational, true, false},
		{"operator", HabitatClassOperational, true, false},
		{"scripts", HabitatClassConfig, true, false},
		{"evals", HabitatClassEvidence, true, false},
		{"lane-ledger", HabitatClassEvidence, true, false},
		{"proof-reports", HabitatClassEvidence, true, false},
		{"context/coordination-delivery", HabitatClassOperational, true, false},
		{"content-post-authorizations", HabitatClassOperational, true, false},
		{"actuator", HabitatClassOperational, true, false},
		{"profiles", HabitatClassConfig, true, false},
		{"recovery", HabitatClassEvidence, true, false},
		{"dispatch-close-plans", HabitatClassOperational, true, false},
		{"dispatch-closes", HabitatClassOperational, true, false},
		{"work/transactions", HabitatClassOperational, true, false},
		{"locks", HabitatClassOperational, true, false},
		{"transactions", HabitatClassOperational, true, false},
		{"observed/delegate-logs", HabitatClassTransient, false, true},
		{"lock", HabitatClassTransient, false, false},
		{"projections", HabitatClassRebuildable, false, true},
		{"projections/lane-aliases.json", HabitatClassConfig, true, false},
		{"tmp", HabitatClassTransient, false, true},
	}
	catalog := HabitatEntries()
	for i, want := range required {
		got, ok := HabitatForPath(want.prefix)
		if !ok || got.Prefix != want.prefix || got.Class != want.class || got.Backup != want.backup || got.Compact != want.purge {
			hmlawFail(t, i, "required habitat %q policy = %+v, want %+v", want.prefix, got, want)
		}
	}
	check := func(i int, path string) {
		t.Helper()
		var owner HabitatEntry
		for _, entry := range catalog {
			if (path == entry.Prefix || strings.HasPrefix(path, entry.Prefix+"/")) && len(entry.Prefix) > len(owner.Prefix) {
				owner = entry
			}
		}
		for _, spelling := range []string{path, "./" + path, " " + path + "/ "} {
			got, ok := HabitatForPath(spelling)
			if got != owner || ok != (owner.ID != "") {
				hmlawFail(t, i, "path %q owner = %q, want %q", spelling, got.ID, owner.ID)
			}
		}
		for _, directory := range []bool{false, true} {
			backup := owner.Backup
			if directory {
				for _, entry := range catalog {
					backup = backup || (entry.Backup && strings.HasPrefix(entry.Prefix, path+"/"))
				}
			}
			if got := habitatBackupIncluded(path, directory); got != backup {
				hmlawFail(t, i, "backup(%q, directory=%t) = %t, want %t", path, directory, got, backup)
			}
		}
		for _, rebuildable := range []bool{false, true} {
			compact := owner.Compact && (owner.Class == HabitatClassTransient || rebuildable && owner.Class == HabitatClassRebuildable)
			if got := habitatCompactable(path, rebuildable); got != compact {
				hmlawFail(t, i, "compact(%q, rebuildable=%t) = %t, want %t", path, rebuildable, got, compact)
			}
		}
	}
	for i, entry := range catalog {
		check(i, entry.Prefix)
		if !entry.TopLevelFile {
			check(i, entry.Prefix+"/fixture")
		}
	}
	for i := range trials {
		entry := catalog[rng.IntN(len(catalog))]
		check(i, fmt.Sprintf("%s-%d", entry.Prefix, rng.IntN(100)))
	}
	for _, path := range []string{"", " ", "/projections", "../projections", "PROJECTIONS"} {
		if got, ok := HabitatForPath(path); ok {
			t.Fatalf("unowned path %q acquired habitat %q", path, got.ID)
		}
	}
}
