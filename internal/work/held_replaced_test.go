package work

import (
	"testing"

	"compound/internal/envelope"
)

func TestMarkReplacedHoldsOnlyForAgentHoldsWithFinishedReplacement(t *testing.T) {
	works := []envelope.WorkEnvelope{
		{ID: "work_a", State: "held"},
		{ID: "work_a2", State: "completed", ReworkOfWorkID: "work_a"},
		{ID: "work_b", State: "held"},
		{ID: "work_b2", State: "held", ReworkOfWorkID: "work_b"},
		{ID: "work_b3", State: "completed", ReworkOfWorkID: "work_b2"},
		{ID: "work_c", State: "held"},
		{ID: "work_c_v2", State: "completed"},
		{ID: "work_d", State: "held"},
		{ID: "work_d2", State: "completed", ReworkOfWorkID: "work_d"},
		{ID: "work_e", State: "held"},
		{ID: "work_e2", State: "running"},
		{ID: "work_f", State: "held"},
		{ID: "work_g", State: "held"},
		{ID: "work_h", State: "claimed"},
		{ID: "work_h2", State: "completed", ReworkOfWorkID: "work_h"},
		{ID: "work_i", State: "held"},
		{ID: "work_i2", State: "completed", ReworkOfWorkID: "work_i"},
		{ID: "work_j", State: "held"},
		{ID: "work_x", State: "completed"},
		{ID: "work_k", State: "held"},
		{ID: "work_k2", State: "cancelled", ReworkOfWorkID: "work_k"},
	}
	hold := func(by, note string) []Event {
		return []Event{
			{From: "", To: "ready"},
			{From: "ready", To: "claimed", By: by},
			{From: "claimed", To: "held", By: by, Note: note},
		}
	}
	events := map[string][]Event{
		"work_a": hold("claude_code:lane", "held to resume"),
		"work_b": hold("codex", "superseded by work_b2"),
		"work_c": hold("claude_code", "superseded: same fix lands under work_c_v2"),
		"work_d": hold("operator:owner", "I hold this"),
		"work_e": hold("claude_code", "continues under work_e2"),
		"work_f": hold("claude_code", "see work_f for history"),
		"work_g": append(hold("claude_code:a", "waiting"), Event{From: "held", To: "held", By: "claude_code:b", Note: "settled: replaced by work_x"}),
		"work_h": {{From: "", To: "ready"}, {From: "ready", To: "claimed", By: "codex"}},
		"work_i": {{From: "", To: "held", By: ""}},
		"work_j": hold("claude_code", "lands under work_x_v2 later"),
		"work_k": hold("claude_code", "rework started"),
	}
	open := []WorkbenchItem{}
	for _, w := range works {
		if w.State == "held" || w.State == "claimed" {
			open = append(open, WorkbenchItem{WorkID: w.ID, State: w.State})
		}
	}
	events["work_i"] = []Event{{From: "ready", To: "held", By: ""}}

	markReplacedHolds(open, works, events)

	want := map[string]string{
		"work_a":  "work_a2",
		"work_b":  "work_b3",
		"work_b2": "work_b3",
		"work_c":  "work_c_v2",
		"work_g":  "work_x",
	}
	events["work_b2"] = hold("codex", "superseded by work_b3")
	got := map[string]string{}
	for _, item := range open {
		if item.ReplacedBy != "" {
			got[item.WorkID] = item.ReplacedBy
		}
	}
	if _, ok := got["work_b2"]; ok {
		t.Fatalf("work_b2 marked without a recorded hold: %v", got)
	}
	for i := range open {
		open[i].ReplacedBy = ""
	}
	markReplacedHolds(open, works, events)
	got = map[string]string{}
	for _, item := range open {
		if item.ReplacedBy != "" {
			got[item.WorkID] = item.ReplacedBy
		}
	}
	if len(got) != len(want) {
		t.Fatalf("replaced = %v, want %v", got, want)
	}
	for id, by := range want {
		if got[id] != by {
			t.Fatalf("replaced[%s] = %q, want %q (all %v)", id, got[id], by, got)
		}
	}
}

func TestHeldPlacementReadsTheMoveIntoHeldAndTheLatestNote(t *testing.T) {
	by, note, ok := heldPlacement([]Event{
		{From: "running", To: "held", By: "agent:a", Note: "first"},
		{From: "held", To: "held", By: "agent:b", Note: "second"},
	})
	if !ok || by != "agent:a" || note != "second" {
		t.Fatalf("placement = %q %q %v", by, note, ok)
	}
	if _, _, ok := heldPlacement([]Event{{From: "held", To: "ready"}}); ok {
		t.Fatal("a log that left held reported a placement")
	}
	if _, _, ok := heldPlacement(nil); ok {
		t.Fatal("empty log reported a placement")
	}
}
