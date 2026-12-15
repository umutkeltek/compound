package reviewartifact

import "testing"

func TestBandForStatusAdmitsEveryTerminalWord(t *testing.T) {
	for _, status := range []string{"ok", "applied", "resolved", "accepted", "recorded", "candidate_recorded", "completed"} {
		t.Run(status, func(t *testing.T) {
			if got := BandForStatus(status, ""); got != BandFiled {
				t.Fatalf("BandForStatus(%q, \"\") = %q, want %q: a terminal status must band filed even when no annotator set a readiness", status, got, BandFiled)
			}
		})
	}
}

func TestBandForStatusCompletedWithReadiness(t *testing.T) {
	if got := BandForStatus("completed", "no_action"); got != BandFiled {
		t.Fatalf("BandForStatus(completed, no_action) = %q, want %q", got, BandFiled)
	}
	if got := BandForStatus("held", ""); got != BandWatching {
		t.Fatalf("BandForStatus(held, \"\") = %q, want %q: non-terminal words keep their bands", got, BandWatching)
	}
}
