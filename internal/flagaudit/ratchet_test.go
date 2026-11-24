package flagaudit

import (
	"strings"
	"testing"
)

func TestEnforceCeilingFailsOnGrowth(t *testing.T) {
	t.Parallel()

	pinned := []string{"alpha", "beta"}
	err := EnforceCeiling([]string{"alpha", "beta", "gamma-new"}, pinned)
	if err == nil {
		t.Fatal("census with unpinned path must fail the ceiling")
	}
	if !strings.Contains(err.Error(), "gamma-new") || !strings.Contains(err.Error(), "GREW") {
		t.Fatalf("growth failure must name the new path and the direction: %v", err)
	}
}

func TestEnforceCeilingFailsOnShrink(t *testing.T) {
	t.Parallel()

	err := EnforceCeiling([]string{"alpha"}, []string{"alpha", "beta"})
	if err == nil {
		t.Fatal("census smaller than the pin must fail the ceiling")
	}
	if !strings.Contains(err.Error(), "beta") || !strings.Contains(err.Error(), "SHRANK") {
		t.Fatalf("shrink failure must name the stale pin entry and the direction: %v", err)
	}
}

func TestEnforceCeilingPassesAtPinnedCensus(t *testing.T) {
	t.Parallel()

	pinned := []string{"alpha", "beta", "gamma"}
	if err := EnforceCeiling([]string{"gamma", "alpha", "beta"}, pinned); err != nil {
		t.Fatalf("census equal to the pin must hold: %v", err)
	}
}

func TestEnforceCeilingPassesOnExactEmptyPinnedSet(t *testing.T) {
	t.Parallel()

	if err := EnforceCeiling(nil, nil); err != nil {
		t.Fatalf("empty census with empty pin must hold: %v", err)
	}
}
