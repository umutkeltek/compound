package product

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/authority"
	"compound/internal/home"
)

var contentStalenessTestNow = time.Date(2026, 7, 24, 12, 30, 0, 0, time.UTC)

func writeContentStalenessModelCatalog(t *testing.T, homePath string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "source")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(dir, "provider-registry.json")
	body := `{
  "schema": "examplecorp/provider-registry@3",
  "models": [
    {
      "provider_id": "examplecorp",
      "model_id": "alpha-flash",
      "display_name": "Alpha Flash",
      "upstream_model_ids": ["alpha-flash-001"],
      "input_micros_per_mtok": 140000,
      "output_micros_per_mtok": 560000,
      "context_window": 128000,
      "tier": "standard",
      "source_url": "https://catalog.invalid/alpha-flash",
      "workload_kind": "chat"
    },
    {
      "provider_id": "examplecorp",
      "model_id": "legacy-model",
      "display_name": "Legacy Model",
      "upstream_model_ids": [],
      "input_micros_per_mtok": 50000,
      "output_micros_per_mtok": 150000,
      "context_window": 8000,
      "tier": "legacy",
      "source_url": "",
      "workload_kind": "chat"
    }
  ],
  "deprecated": [
    {
      "model": "legacy-model",
      "providers": ["examplecorp"],
      "status": "deprecated",
      "note": "superseded by alpha-flash"
    }
  ]
}
`
	if err := os.WriteFile(source, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := authority.ImportModelCatalog(homePath, source, contentStalenessTestNow); err != nil {
		t.Fatalf("import model catalog: %v", err)
	}
}

func TestContentStalenessGateFlagsSupersededModelName(t *testing.T) {
	homePath := t.TempDir()
	if err := home.Init(homePath, "test", contentStalenessTestNow); err != nil {
		t.Fatalf("home init: %v", err)
	}
	writeContentStalenessModelCatalog(t, homePath)

	supersededBody := "ship-day post for prod_synth_a — use legacy-model for the cheap draft"
	draft, err := RecordContentDraft(homePath, ContentDraftInput{
		ProductID:    "product:prod_synth_a",
		Platform:     "x",
		Body:         supersededBody,
		VoicePackRef: "voice:prod_synth_a_v1",
		EvidenceRefs: []string{"finding:synth_a"},
		ExpiresAt:    contentStalenessTestNow.Add(72 * time.Hour),
	}, contentStalenessTestNow)
	if err != nil {
		t.Fatalf("record draft: %v", err)
	}
	if len(draft.Warnings) == 0 {
		t.Fatal("expected the draft to carry a staleness warning naming legacy-model")
	}
	if !warningMentionsModel(draft.Warnings, "legacy-model") {
		t.Fatalf("draft warnings must name the superseded model, got %+v", draft.Warnings)
	}
	persisted, err := ReadContentDraft(homePath, draft.ID)
	if err != nil {
		t.Fatalf("re-read draft: %v", err)
	}
	if len(persisted.Warnings) == 0 {
		t.Fatal("persisted draft must carry the staleness warning, got none")
	}
	if !warningMentionsModel(persisted.Warnings, "legacy-model") {
		t.Fatalf("persisted warnings must name the superseded model, got %+v", persisted.Warnings)
	}

	plan, err := BuildContentQueuePlan(homePath, contentStalenessTestNow)
	if err != nil {
		t.Fatalf("build queue plan: %v", err)
	}
	if len(plan.Rows) != 1 {
		t.Fatalf("plan rows = %d, want 1, got %+v", len(plan.Rows), plan.Rows)
	}
	if len(plan.Rows[0].Warnings) == 0 {
		t.Fatal("queue plan row must carry the staleness warning for the superseded-model draft")
	}
	if !warningMentionsModel(plan.Rows[0].Warnings, "legacy-model") {
		t.Fatalf("queue plan row warnings must name the superseded model, got %+v", plan.Rows[0].Warnings)
	}
	if plan.Status != "review_required" {
		t.Fatalf("staleness gate must not refuse the plan; status = %q, want review_required", plan.Status)
	}
}

func TestContentStalenessGateIsSilentOnCurrentModelName(t *testing.T) {
	homePath := t.TempDir()
	if err := home.Init(homePath, "test", contentStalenessTestNow); err != nil {
		t.Fatalf("home init: %v", err)
	}
	writeContentStalenessModelCatalog(t, homePath)

	currentBody := "ship-day post for prod_synth_a — use alpha-flash for the standard tier"
	draft, err := RecordContentDraft(homePath, ContentDraftInput{
		ProductID:    "product:prod_synth_a",
		Platform:     "x",
		Body:         currentBody,
		VoicePackRef: "voice:prod_synth_a_v1",
		EvidenceRefs: []string{"finding:synth_a"},
		ExpiresAt:    contentStalenessTestNow.Add(72 * time.Hour),
	}, contentStalenessTestNow)
	if err != nil {
		t.Fatalf("record draft: %v", err)
	}
	if len(draft.Warnings) != 0 {
		t.Fatalf("current-model draft must not carry staleness warnings, got %+v", draft.Warnings)
	}

	plan, err := BuildContentQueuePlan(homePath, contentStalenessTestNow)
	if err != nil {
		t.Fatalf("build queue plan: %v", err)
	}
	if len(plan.Rows) != 1 {
		t.Fatalf("plan rows = %d, want 1, got %+v", len(plan.Rows), plan.Rows)
	}
	if len(plan.Rows[0].Warnings) != 0 {
		t.Fatalf("queue plan row must not carry staleness warnings for current-model drafts, got %+v", plan.Rows[0].Warnings)
	}
}

func TestContentStalenessGateFlagsProviderPrefixMatch(t *testing.T) {
	homePath := t.TempDir()
	if err := home.Init(homePath, "test", contentStalenessTestNow); err != nil {
		t.Fatalf("home init: %v", err)
	}
	writeContentStalenessModelCatalog(t, homePath)

	body := "switching off examplecorp/legacy-model and trying alpha-flash instead"
	draft, err := RecordContentDraft(homePath, ContentDraftInput{
		ProductID:    "product:prod_synth_a",
		Platform:     "x",
		Body:         body,
		VoicePackRef: "voice:prod_synth_a_v1",
		EvidenceRefs: []string{"finding:synth_a"},
		ExpiresAt:    contentStalenessTestNow.Add(72 * time.Hour),
	}, contentStalenessTestNow)
	if err != nil {
		t.Fatalf("record draft: %v", err)
	}
	if !warningMentionsModel(draft.Warnings, "legacy-model") {
		t.Fatalf("provider-prefixed body must still flag the superseded model, got %+v", draft.Warnings)
	}
}

func TestContentStalenessGateIsSilentWhenNoCatalogInstalled(t *testing.T) {
	homePath := t.TempDir()
	if err := home.Init(homePath, "test", contentStalenessTestNow); err != nil {
		t.Fatalf("home init: %v", err)
	}
	body := "post about legacy-model and alpha-flash"
	draft, err := RecordContentDraft(homePath, ContentDraftInput{
		ProductID:    "product:prod_synth_a",
		Platform:     "x",
		Body:         body,
		VoicePackRef: "voice:prod_synth_a_v1",
		EvidenceRefs: []string{"finding:synth_a"},
		ExpiresAt:    contentStalenessTestNow.Add(72 * time.Hour),
	}, contentStalenessTestNow)
	if err != nil {
		t.Fatalf("record draft: %v", err)
	}
	if len(draft.Warnings) != 0 {
		t.Fatalf("no-catalog case must not flag, got %+v", draft.Warnings)
	}
}

func warningMentionsModel(warnings []string, modelID string) bool {
	for _, w := range warnings {
		if strings.Contains(w, modelID) {
			return true
		}
	}
	return false
}

var _ = context.Background
