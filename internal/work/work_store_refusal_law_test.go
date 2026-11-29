package work

import (
	"path/filepath"
	"testing"
	"time"
)

func TestLaw_Advance_RefusalChangesNoByte(t *testing.T) {
	now := time.Date(2026, 3, 4, 5, 0, 0, 0, time.UTC)
	home := t.TempDir()
	store, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	created, err := store.Create(CreateInput{Owner: "codex", SuccessPredicate: "law minimal refusal"}, now)
	if err != nil {
		t.Fatal(err)
	}
	before := lawTreeBytes(t, home)
	if _, err := store.Advance(created.ID, AdvanceInput{To: created.State, Actor: "operator:law", LaneRef: "law-unknown-lane"}, now.Add(time.Minute)); err == nil {
		t.Fatalf("advance with an unresolvable --lane was accepted")
	}
	if diff := lawNonAppendChanges(before, lawTreeBytes(t, home), string(filepath.Separator)+"\x00"); len(diff) > 0 {
		t.Fatalf("advance refused for an unresolvable --lane changed stored state: %v", diff)
	}
	lawRunAdvance(t, lawStart(t), true)
}
