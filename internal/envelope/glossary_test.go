package envelope

import (
	"sort"
	"strings"
	"testing"
)

func TestGlossaryMoveTypePlainCoversMoveTypes(t *testing.T) {
	covered := map[string]bool{}
	for _, k := range MoveTypes {
		plain, ok := MoveTypePlain[k]
		if !ok {
			t.Errorf("MoveTypePlain missing entry for MoveTypes value %q", k)
			continue
		}
		if strings.TrimSpace(plain) == "" {
			t.Errorf("MoveTypePlain[%q] is empty", k)
		}
		covered[k] = true
	}
	for k := range MoveTypePlain {
		if !covered[k] {
			t.Errorf("MoveTypePlain has extra key %q not in MoveTypes", k)
		}
	}
}

func TestGlossaryMoveTypeLabelCoversMoveTypes(t *testing.T) {
	covered := map[string]bool{}
	for _, k := range MoveTypes {
		label, ok := MoveTypeLabel[k]
		if !ok {
			t.Errorf("MoveTypeLabel missing entry for MoveTypes value %q", k)
			continue
		}
		if strings.TrimSpace(label) == "" {
			t.Errorf("MoveTypeLabel[%q] is empty", k)
		}
		covered[k] = true
	}
	for k := range MoveTypeLabel {
		if !covered[k] {
			t.Errorf("MoveTypeLabel has extra key %q not in MoveTypes", k)
		}
	}
}

func TestGlossaryPlainPlacesOrderedFive(t *testing.T) {
	want := []string{"door", "ledger", "edge", "gate", "receipt"}
	if len(PlainPlaces) != len(want) {
		t.Fatalf("PlainPlaces has %d entries, want %d", len(PlainPlaces), len(want))
	}
	for i, p := range PlainPlaces {
		if p.Name != want[i] {
			t.Errorf("PlainPlaces[%d].Name = %q, want %q", i, p.Name, want[i])
		}
		if strings.TrimSpace(p.Plain) == "" {
			t.Errorf("PlainPlaces[%d].Plain is empty", i)
		}
	}
}

func TestGlossaryPlainPlaceNamesMatchesSlice(t *testing.T) {
	fromSlice := make([]string, 0, len(PlainPlaces))
	for _, p := range PlainPlaces {
		fromSlice = append(fromSlice, p.Name)
	}
	fromHelper := PlainPlaceNames()
	if len(fromHelper) != len(fromSlice) {
		t.Fatalf("PlainPlaceNames length = %d, want %d", len(fromHelper), len(fromSlice))
	}
	for i := range fromSlice {
		if fromHelper[i] != fromSlice[i] {
			t.Errorf("PlainPlaceNames[%d] = %q, want %q", i, fromHelper[i], fromSlice[i])
		}
	}
}

func TestGlossarySortedMoveTypesIsSortedAndIsomorphic(t *testing.T) {
	got := SortedMoveTypes()
	if len(got) != len(MoveTypes) {
		t.Fatalf("SortedMoveTypes length = %d, want %d", len(got), len(MoveTypes))
	}
	if !sort.StringsAreSorted(got) {
		t.Errorf("SortedMoveTypes = %v, want sorted ascending", got)
	}
	seen := map[string]int{}
	for _, k := range got {
		seen[k]++
	}
	for _, k := range MoveTypes {
		seen[k]--
	}
	for k, n := range seen {
		if n != 0 {
			t.Errorf("SortedMoveTypes membership mismatch for key %q (delta %d)", k, n)
		}
	}
}

func TestGlossaryTermPlainHasEveryExpectedTerm(t *testing.T) {
	want := []string{"ContextPack", "WorkEnvelope", "ActionIntent", "PolicyDecision", "Receipt", "Transition"}
	for _, term := range want {
		plain, ok := TermPlain[term]
		if !ok {
			t.Errorf("TermPlain missing entry for term %q", term)
			continue
		}
		if strings.TrimSpace(plain) == "" {
			t.Errorf("TermPlain[%q] is empty", term)
		}
	}
}
