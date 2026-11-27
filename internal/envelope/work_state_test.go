package envelope

import "testing"

func TestTerminalWorkStateVocabulary(t *testing.T) {
	want := map[string]bool{"completed": true, "failed": true, "cancelled": true}
	for _, state := range append(append([]string{}, WorkStates...), "", "succeeded", "abandoned", "no_op", "closed", " completed ", "Completed") {
		if got := IsTerminalWorkState(state); got != want[state] {
			t.Errorf("IsTerminalWorkState(%q) = %t, want %t", state, got, want[state])
		}
	}
	if len(workCloseOutcomes) != len(want) {
		t.Fatalf("unexpected close outcomes: %v", workCloseOutcomes)
	}
}
