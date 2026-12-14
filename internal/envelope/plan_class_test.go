package envelope

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPlanClassEnumIsValidatedAndOptional(t *testing.T) {
	mk := func(planClass string) *WorkEnvelope {
		return &WorkEnvelope{
			Header:           hdr(SVWork, "work_plan_class_enum"),
			Owner:            "compound",
			State:            "ready",
			SuccessPredicate: "plan_class vocabulary is enforced",
			PlanClass:        planClass,
		}
	}
	for _, bad := range []string{
		"bogus",
		"Phased",
		"one-shot",
		"plan doc",
		"  phased ",
	} {
		err := mk(bad).Validate()
		if err == nil {
			t.Fatalf("plan_class=%q must be rejected: validator accepted a value outside PlanClasses", bad)
		}
		if !strings.Contains(err.Error(), "plan_class") {
			t.Fatalf("plan_class=%q rejection must name the field, got: %v", bad, err)
		}
	}
	for _, good := range append([]string{""}, PlanClasses...) {
		if err := mk(good).Validate(); err != nil {
			t.Fatalf("plan_class=%q must validate: %v", good, err)
		}
	}
}

func TestPlanClassRoundTripsAndLegacyMissingFieldLoads(t *testing.T) {
	w := WorkEnvelope{
		Header:           hdr(SVWork, "work_plan_class_roundtrip"),
		Owner:            "compound",
		State:            "ready",
		SuccessPredicate: "plan_class round-trips",
		PlanClass:        "phased",
	}
	if err := w.Validate(); err != nil {
		t.Fatalf("phased work should validate: %v", err)
	}
	if err := RoundTrip(&w); err != nil {
		t.Fatalf("plan_class work round-trip: %v", err)
	}

	legacyJSON := `{"schema_version":"compound.work.v0.1","id":"work_legacy_shape","created_at":"2026-06-28T00:00:00Z","producer":{"kind":"cli","name":"compound","version":""},"ids":{},"scope":{},"authority":{"source_class":"runtime","status":"current"},"privacy":"private","risk":"tier1","evidence_refs":[],"uncertainty":{"level":"known"},"owner":"compound","state":"ready","success_predicate":"legacy remains valid","non_goals":[],"run_ids":[],"artifact_ids":[],"verification_ids":[],"memory_candidate_ids":[]}`
	if strings.Contains(legacyJSON, "plan_class") {
		t.Fatal("legacy fixture unexpectedly contains a plan_class field; test setup error")
	}
	var legacy WorkEnvelope
	if err := json.Unmarshal([]byte(legacyJSON), &legacy); err != nil {
		t.Fatalf("decode legacy work: %v", err)
	}
	if legacy.PlanClass != "" {
		t.Fatalf("legacy plan_class = %q, want empty", legacy.PlanClass)
	}
	if err := legacy.Validate(); err != nil {
		t.Fatalf("legacy work without a plan_class must remain valid: %v", err)
	}
	remarshaled, err := json.Marshal(&legacy)
	if err != nil {
		t.Fatalf("re-marshal legacy work: %v", err)
	}
	if strings.Contains(string(remarshaled), "plan_class") {
		t.Fatalf("plan_class-less envelope must not emit a plan_class key, got %s", remarshaled)
	}
	if string(remarshaled) != legacyJSON {
		t.Fatalf("legacy envelope did not re-marshal byte-identically:\n got %s\nwant %s", remarshaled, legacyJSON)
	}
}
