package projection

import (
	"encoding/json"
	"testing"
	"time"
)

type osStatusKeyDisposition struct {
	Key         string
	Disposition string
	Reason      string
}

const (
	dispFolded                = "folded"
	dispExcludedLegacy        = "excluded_legacy"
	deferredCompoundAuthority = "deferred_compound_authority"
)

var osStatusSnapshotKeys = []osStatusKeyDisposition{
	{"workbench", dispFolded, "internal/work read model -> sections.workbench"},
	{"job_roster", dispFolded, "internal/authority job-roster authority -> sections.job_roster"},
	{"route_evidence", dispFolded, "internal/routeevidence authority -> sections.route_evidence"},
	{"product_authority", dispFolded, "product-feedback ledger counts -> sections.product_authority"},
	{"capability_authority", dispFolded, "capability-graph registry counts -> sections.capability_authority"},
	{"generated_at", dispFolded, "projection.generated_at"},
	{"verdict", dispFolded, "projection.verdict (fold-scoped, not the full os doctor verdict)"},

	{"ledger_24h", dispExcludedLegacy, "os.ts parses the OS provider-ledger jsonl directly; cost/route data is owned by route_evidence"},
	{"product_feedback", dispExcludedLegacy, "os.ts-self-computed subset alias of product_authority; no independent source"},
	{"memory_engine_doctor", dispExcludedLegacy, "gbrain-backed sidecar doctor; retires with gbrain (W5 R4)"},
	{"lines", dispExcludedLegacy, "free-text health-probe sink (daemons/switchback/gbrain/brain-git); no authority equivalent"},
	{"counts", dispExcludedLegacy, "os.ts derives fail/warn tallies from lines; not an authority fold"},
	{"doctor_inherited_verdict", dispExcludedLegacy, "derived from lines/os-doctor snapshot; not an authority fold"},

	{"event_trace_authority", deferredCompoundAuthority, "compound://events authority; fold in J8/follow-up"},
	{"tool_boundary_doctor", deferredCompoundAuthority, "capgraph doctor (import cycle projection->capgraph); fold via file read in J8"},
	{"external_repo_intake", deferredCompoundAuthority, "capgraph review authority; fold in J8/follow-up"},
	{"skill_source_doctor", deferredCompoundAuthority, "capgraph doctor; fold in J8/follow-up"},
	{"review_queue", deferredCompoundAuthority, "reviews authority; fold in J8/follow-up"},
	{"release_goal_holds", deferredCompoundAuthority, "policy authority; fold in J8/follow-up"},
	{"operator_state", deferredCompoundAuthority, "policy authority; fold in J8/follow-up"},
	{"placement_rules", deferredCompoundAuthority, "policy authority; fold in J8/follow-up"},
	{"standing_grants", deferredCompoundAuthority, "policy authority; fold in J8/follow-up"},
}

func TestSystemStatusOSFieldParity(t *testing.T) {
	seen := map[string]bool{}
	for _, k := range osStatusSnapshotKeys {
		if seen[k.Key] {
			t.Fatalf("duplicate os.ts key in parity fixture: %s", k.Key)
		}
		seen[k.Key] = true
		if k.Reason == "" {
			t.Errorf("os.ts key %q has no disposition reason (a silent drop is not honest)", k.Key)
		}
		switch k.Disposition {
		case dispFolded, dispExcludedLegacy, deferredCompoundAuthority:
		default:
			t.Errorf("os.ts key %q has unknown disposition %q", k.Key, k.Disposition)
		}
	}
	const wantOSKeys = 22
	if len(seen) != wantOSKeys {
		t.Fatalf("parity fixture accounts for %d os.ts keys, want %d (re-run the os.ts recon if the snapshot changed)", len(seen), wantOSKeys)
	}

	proj, err := BuildSystemStatus(t.TempDir(), time.Now())
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	raw, err := json.Marshal(proj)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal projection: %v", err)
	}
	var sections map[string]json.RawMessage
	if err := json.Unmarshal(doc["sections"], &sections); err != nil {
		t.Fatalf("unmarshal sections: %v", err)
	}
	present := func(key string) bool {
		if _, ok := doc[key]; ok {
			return true
		}
		_, ok := sections[key]
		return ok
	}

	folded := map[string]bool{}
	for _, k := range osStatusSnapshotKeys {
		if k.Disposition != dispFolded {
			continue
		}
		folded[k.Key] = true
		if !present(k.Key) {
			t.Errorf("os.ts field %q is marked folded but is MISSING from the system-status projection", k.Key)
		}
	}

	for key := range sections {
		if !folded[key] {
			t.Errorf("projection section %q is not documented as a folded os.ts key in the parity fixture", key)
		}
	}

	var excluded, deferred int
	for _, k := range osStatusSnapshotKeys {
		switch k.Disposition {
		case dispExcludedLegacy:
			excluded++
		case deferredCompoundAuthority:
			deferred++
		}
	}
	if excluded == 0 || deferred == 0 {
		t.Errorf("parity fixture must document excluded(%d) and deferred(%d) os.ts keys", excluded, deferred)
	}
}
