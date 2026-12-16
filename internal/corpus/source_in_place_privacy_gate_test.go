package corpus

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"compound/internal/mem"
	"compound/internal/sourceobs"
	"gopkg.in/yaml.v3"
)

func seedSourceInPlaceLaneForGate(t *testing.T, homePath, body, family string, itemPrivacy, lanePrivacy, embedderProvider, embedderBaseURL string, gateEnabled bool) (LaneConfig, *fakeEmbedder, string) {
	t.Helper()
	bodyPath := filepath.Join(t.TempDir(), "gate-source.md")
	if err := os.WriteFile(bodyPath, []byte(body), 0o644); err != nil {
		t.Fatalf("write gate source: %v", err)
	}
	manifest, err := sourceobs.BuildSourceManifest(family, []string{bodyPath}, time.Date(2026, 7, 26, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("build source manifest: %v", err)
	}
	manifest.Items[0].ID = "item_gate"
	manifest.Items[0].SourceKind = "synthetic_dialogue"
	manifest.Items[0].PageSlug = "Source In Place Gate Fixture"
	manifest.Items[0].CorpusGeneration = "gate-gen"
	manifest.Items[0].Privacy = itemPrivacy
	if _, err := sourceobs.RecordSourceManifest(homePath, manifest); err != nil {
		t.Fatalf("record source manifest: %v", err)
	}
	lane := LaneConfig{
		Lane:         "gate-" + family,
		SourceFamily: family,
		Generation:   "gate-gen",
		Privacy:      lanePrivacy,
		Embedder: EmbedderConfig{
			Provider: embedderProvider,
			Model:    "synthetic-embedder",
			Dims:     3,
			Bits:     "f32",
			BaseURL:  embedderBaseURL,
		},
		Chunk:                    ChunkConfig{Unit: "runes", Size: 256, Overlap: 16, Boundary: "structure"},
		SourceInPlacePrivacyGate: gateSetting(gateEnabled),
	}
	embedder := &fakeEmbedder{identity: lane.Embedder.Identity(), dim: lane.Embedder.Dims}
	return lane, embedder, bodyPath
}

func TestSourceInPlacePrivacyGateExplicitOffAllowsPrivateItemInPublicLane(t *testing.T) {
	homePath := t.TempDir()
	lane, embedder, _ := seedSourceInPlaceLaneForGate(t, homePath,
		"User: legacy public-lane private-source-in-place text.",
		"gate_default_off",
		"private",
		"public",
		"local",
		"",
		false,
	)
	if SourceInPlacePrivacyGateEnabled(lane) {
		t.Fatalf("explicit allowance ignored: SourceInPlacePrivacyGateEnabled = true")
	}
	if _, err := Index(context.Background(), homePath, lane, embedder, IndexOptions{Rebuild: true}); err != nil {
		t.Fatalf("default-off index refused: %v", err)
	}
	if embedder.embedded == 0 {
		t.Fatalf("default-off index embedded zero texts — gate is silently narrowing legacy behavior")
	}
}

func TestSourceInPlacePrivacyGateEnabledRefusesPrivateInPublicLane(t *testing.T) {
	homePath := t.TempDir()
	lane, embedder, _ := seedSourceInPlaceLaneForGate(t, homePath,
		"User: private source_in_place should refuse in public lane.",
		"gate_priv_pub",
		"private",
		"public",
		"local",
		"",
		true,
	)
	_, err := Index(context.Background(), homePath, lane, embedder, IndexOptions{Rebuild: true})
	if err == nil {
		t.Fatalf("indexing accepted privacy=private source_in_place in public lane — leak gate closed-circuit canary broken")
	}
	if !strings.Contains(err.Error(), "privacy=private refuses non-private lane") {
		t.Fatalf("refusal error = %q, want privacy=private refuses non-private lane", err.Error())
	}
	if embedder.embedded != 0 {
		t.Fatalf("embedder received %d texts despite refusal — private bytes leaked to rented embedder", embedder.embedded)
	}
}

func TestSourceInPlacePrivacyGateEnabledRefusesPrivateInPublicRemoteLane(t *testing.T) {
	homePath := t.TempDir()
	lane, embedder, _ := seedSourceInPlaceLaneForGate(t, homePath,
		"User: private source_in_place must not reach remote embedder even with public lane.",
		"gate_priv_pub_remote",
		"private",
		"public",
		"openai",
		"https://api.openai.example/v1",
		true,
	)
	_, err := Index(context.Background(), homePath, lane, embedder, IndexOptions{Rebuild: true})
	if err == nil {
		t.Fatalf("indexing accepted privacy=private source_in_place with remote embedder — gate ignored ProviderIsLocal")
	}
	if !strings.Contains(err.Error(), "privacy=private refuses non-private lane") {
		t.Fatalf("refusal error = %q, want privacy=private refuses non-private lane", err.Error())
	}
	if embedder.embedded != 0 {
		t.Fatalf("embedder received %d texts despite refusal — private bytes leaked to remote", embedder.embedded)
	}
}

func TestSourceInPlacePrivacyGateEnabledAllowsPrivateInPrivateLocalLane(t *testing.T) {
	homePath := t.TempDir()
	lane, embedder, _ := seedSourceInPlaceLaneForGate(t, homePath,
		"User: admitted private source_in_place local lane.",
		"gate_priv_local",
		"private",
		"private",
		"local",
		"",
		true,
	)
	report, err := Index(context.Background(), homePath, lane, embedder, IndexOptions{Rebuild: true})
	if err != nil {
		t.Fatalf("admitted posture refused: %v", err)
	}
	if report.Items != 1 || report.TotalChunks == 0 {
		t.Fatalf("admitted report = %+v, want 1 item with chunks", report)
	}
	if embedder.embedded == 0 {
		t.Fatalf("admitted embedder embedded zero texts — gate is too strict")
	}
}

func TestSourceInPlacePrivacyGateEnabledAllowsPublicItemInAnyLane(t *testing.T) {
	cases := []struct {
		name     string
		provider string
		baseURL  string
	}{
		{"public_item_local_embedder", "local", ""},
		{"public_item_remote_embedder", "openai", "https://api.openai.example/v1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			homePath := t.TempDir()
			lane, embedder, _ := seedSourceInPlaceLaneForGate(t, homePath,
				"User: public source_in_place may ride any lane.",
				"gate_pub_any",
				"public",
				"public",
				tc.provider,
				tc.baseURL,
				true,
			)
			if _, err := Index(context.Background(), homePath, lane, embedder, IndexOptions{Rebuild: true}); err != nil {
				t.Fatalf("public item refused in %s lane: %v", tc.name, err)
			}
			if embedder.embedded == 0 {
				t.Fatalf("public item embedded zero texts in %s lane", tc.name)
			}
		})
	}
}

func TestSourceInPlacePrivacyGateEnabledRefusesMalformedPrivacy(t *testing.T) {
	for _, privacy := range []string{"", "internal", "PRIVATEr"} {
		t.Run("privacy="+privacy, func(t *testing.T) {
			homePath := t.TempDir()
			lane, embedder, _ := seedSourceInPlaceLaneForGate(t, homePath,
				"User: malformed privacy should fail closed.",
				"gate_malformed_"+strings.ReplaceAll(strings.TrimSpace(privacy), " ", "_"),
				privacy,
				"public",
				"local",
				"",
				true,
			)
			_, err := Index(context.Background(), homePath, lane, embedder, IndexOptions{Rebuild: true})
			if err == nil {
				t.Fatalf("indexing accepted malformed privacy %q — gate widened instead of fail-closing", privacy)
			}
			if !strings.Contains(err.Error(), "malformed privacy field") {
				t.Fatalf("refusal error = %q, want malformed privacy field", err.Error())
			}
			if embedder.embedded != 0 {
				t.Fatalf("embedder received %d texts on malformed privacy — gate ran after body read", embedder.embedded)
			}
		})
	}
}

func TestSourceInPlacePrivacyGateEnabledBodyReaderNotInvokedForRefused(t *testing.T) {
	homePath := t.TempDir()
	lane, embedder, bodyPath := seedSourceInPlaceLaneForGate(t, homePath,
		"User: gate must run before body read.",
		"gate_body_read_canary",
		"private",
		"public",
		"local",
		"",
		true,
	)
	if err := os.Remove(bodyPath); err != nil {
		t.Fatalf("remove body to prove gate runs first: %v", err)
	}
	_, err := Index(context.Background(), homePath, lane, embedder, IndexOptions{Rebuild: true})
	if err == nil {
		t.Fatalf("indexing succeeded with body missing — gate cannot be ahead of body read")
	}
	if strings.Contains(err.Error(), "source_unavailable") || strings.Contains(err.Error(), "manifest item") {
		t.Fatalf("gate ran AFTER body read: %v", err)
	}
	if !strings.Contains(err.Error(), "privacy=private refuses non-private lane") {
		t.Fatalf("expected gate refusal error, got %v", err)
	}
	if embedder.embedded != 0 {
		t.Fatalf("embedder received %d texts despite gate refusal", embedder.embedded)
	}
}

func TestSourceInPlacePrivacyGateEnabledEmbedderNotCalledForRefused(t *testing.T) {
	homePath := t.TempDir()
	lane, embedder, _ := seedSourceInPlaceLaneForGate(t, homePath,
		"User: embedder must never see these bytes.",
		"gate_embedder_canary",
		"private",
		"public",
		"local",
		"",
		true,
	)
	_, err := Index(context.Background(), homePath, lane, embedder, IndexOptions{Rebuild: true})
	if err == nil {
		t.Fatalf("indexing accepted private source_in_place in public lane — gate missing entirely")
	}
	if embedder.calls != 0 || embedder.embedded != 0 {
		t.Fatalf("embedder invoked despite refusal: calls=%d embedded=%d", embedder.calls, embedder.embedded)
	}
}

func TestSourceInPlacePrivacyGateClosesLegacyIndexAtQuery(t *testing.T) {
	homePath := t.TempDir()
	lane, embedder, _ := seedSourceInPlaceLaneForGate(t, homePath, "private legacy body", "legacy_then_gated", "private", "public", "local", "", false)
	if _, err := Index(context.Background(), homePath, lane, embedder, IndexOptions{Rebuild: true}); err != nil {
		t.Fatalf("legacy index: %v", err)
	}
	embedder.calls = 0
	embedder.embedded = 0
	engineCalls := 0
	originalQuery := runCorpusEngineQuery
	runCorpusEngineQuery = func(_ *mem.ProtocolEngine, _ string, _ int) ([]mem.Hit, error) {
		engineCalls++
		return nil, nil
	}
	t.Cleanup(func() { runCorpusEngineQuery = originalQuery })
	sourceReads := 0
	originalRead := readSourceInPlaceBody
	readSourceInPlaceBody = func(path string) ([]byte, error) {
		sourceReads++
		return originalRead(path)
	}
	t.Cleanup(func() { readSourceInPlaceBody = originalRead })

	lane.SourceInPlacePrivacyGate = gateSetting(true)
	_, err := QueryWithOptions(context.Background(), homePath, lane, embedder, "private", 1, QueryOptions{IncludeText: true})
	if err == nil || !strings.Contains(err.Error(), "privacy=private refuses non-private lane") {
		t.Fatalf("gated query error = %v, want privacy refusal", err)
	}
	if engineCalls != 0 || embedder.calls != 0 {
		t.Fatalf("query calls: engine=%d embedder=%d, want zero/zero", engineCalls, embedder.calls)
	}
	if sourceReads != 0 {
		t.Fatalf("query read source_in_place body %d times, want zero", sourceReads)
	}

	indexed, err := readManifest(IndexDir(homePath, lane))
	if err != nil {
		t.Fatalf("read indexed manifest: %v", err)
	}
	_, err = ResolveChunkText(homePath, indexed, indexed.Items[0].ID+"#0", true, lane)
	if err == nil || !strings.Contains(err.Error(), "privacy=private refuses non-private lane") {
		t.Fatalf("IncludeText resolver error = %v, want privacy refusal", err)
	}
	if sourceReads != 0 {
		t.Fatalf("IncludeText resolver read source_in_place body %d times, want zero", sourceReads)
	}
}

func TestSourceInPlacePrivacyGateQueryUsesCurrentManifestPrivacy(t *testing.T) {
	for _, tc := range []struct {
		name    string
		privacy string
		want    string
	}{
		{name: "changed_to_private", privacy: "private", want: "privacy=private refuses non-private lane"},
		{name: "malformed_fails_closed", privacy: "restricted", want: "malformed privacy field"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			homePath := t.TempDir()
			lane, embedder, _ := seedSourceInPlaceLaneForGate(t, homePath, "current privacy body", "current_privacy_"+tc.name, "public", "public", "local", "", true)
			if _, err := Index(context.Background(), homePath, lane, embedder, IndexOptions{Rebuild: true}); err != nil {
				t.Fatalf("index public item: %v", err)
			}
			current, err := sourceobs.LoadSourceManifest(homePath, lane.SourceFamily)
			if err != nil {
				t.Fatalf("load current manifest: %v", err)
			}
			current.Items[0].Privacy = tc.privacy
			writeJSON(t, sourceobs.SourceManifestPath(homePath, lane.SourceFamily), current)

			embedder.calls = 0
			engineCalls := 0
			originalQuery := runCorpusEngineQuery
			runCorpusEngineQuery = func(_ *mem.ProtocolEngine, _ string, _ int) ([]mem.Hit, error) {
				engineCalls++
				return nil, nil
			}
			t.Cleanup(func() { runCorpusEngineQuery = originalQuery })
			sourceReads := 0
			originalRead := readSourceInPlaceBody
			readSourceInPlaceBody = func(path string) ([]byte, error) {
				sourceReads++
				return originalRead(path)
			}
			t.Cleanup(func() { readSourceInPlaceBody = originalRead })

			_, err = QueryWithOptions(context.Background(), homePath, lane, embedder, "current", 1, QueryOptions{IncludeText: true})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("query error = %v, want %q", err, tc.want)
			}
			if engineCalls != 0 || embedder.calls != 0 || sourceReads != 0 {
				t.Fatalf("refused query calls: engine=%d embedder=%d source_reads=%d, want zero/zero/zero", engineCalls, embedder.calls, sourceReads)
			}
		})
	}
}

func TestSourceInPlacePrivacyGateDefaultOffQueryCompatibility(t *testing.T) {
	homePath := t.TempDir()
	lane, embedder, _ := seedSourceInPlaceLaneForGate(t, homePath, "legacy readable body", "default_off_query", "private", "public", "local", "", false)
	if _, err := Index(context.Background(), homePath, lane, embedder, IndexOptions{Rebuild: true}); err != nil {
		t.Fatalf("legacy index: %v", err)
	}
	embedder.calls = 0
	report, err := QueryWithOptions(context.Background(), homePath, lane, embedder, "readable", 1, QueryOptions{IncludeText: true})
	if err != nil {
		t.Fatalf("default-off legacy query: %v", err)
	}
	if embedder.calls != 1 {
		t.Fatalf("default-off query embedder calls = %d, want 1", embedder.calls)
	}
	if len(report.Hits) != 1 || report.Hits[0].Text == "" {
		t.Fatalf("default-off IncludeText report = %+v, want readable hit", report.Hits)
	}
}

func TestSourceInPlacePrivacyGateYAMLRoundTrip(t *testing.T) {
	base := LaneConfig{Lane: "yaml-lane", SourceFamily: "yaml-family", Privacy: "public"}
	omitted, err := yaml.Marshal(base)
	if err != nil {
		t.Fatalf("marshal omitted gate: %v", err)
	}
	if strings.Contains(string(omitted), "source_in_place_privacy_gate") {
		t.Fatalf("false gate was not omitted from YAML:\n%s", omitted)
	}
	var decoded LaneConfig
	if err := yaml.Unmarshal(omitted, &decoded); err != nil {
		t.Fatalf("unmarshal omitted gate: %v", err)
	}
	if decoded.SourceInPlacePrivacyGate != nil {
		t.Fatal("omitted YAML gate decoded enabled")
	}

	base.SourceInPlacePrivacyGate = gateSetting(true)
	enabled, err := yaml.Marshal(base)
	if err != nil {
		t.Fatalf("marshal enabled gate: %v", err)
	}
	if !strings.Contains(string(enabled), "source_in_place_privacy_gate: true") {
		t.Fatalf("enabled gate absent from YAML:\n%s", enabled)
	}
	decoded = LaneConfig{}
	if err := yaml.Unmarshal(enabled, &decoded); err != nil {
		t.Fatalf("unmarshal enabled gate: %v", err)
	}
	if decoded.SourceInPlacePrivacyGate == nil || !*decoded.SourceInPlacePrivacyGate {
		t.Fatal("enabled YAML gate did not round-trip")
	}
}

func TestSourceInPlacePrivacyGateSuppressesBeforeBodyRead(t *testing.T) {
	homePath := t.TempDir()
	lane, embedder, _ := seedSourceInPlaceLaneForGate(t, homePath, "locally permitted private body", "suppress_before_read", "private", "private", "local", "", true)
	if _, err := Index(context.Background(), homePath, lane, embedder, IndexOptions{Rebuild: true}); err != nil {
		t.Fatalf("index private local item: %v", err)
	}
	indexed, err := readManifest(IndexDir(homePath, lane))
	if err != nil {
		t.Fatalf("read indexed manifest: %v", err)
	}
	sourceReads := 0
	originalRead := readSourceInPlaceBody
	readSourceInPlaceBody = func(path string) ([]byte, error) {
		sourceReads++
		return originalRead(path)
	}
	t.Cleanup(func() { readSourceInPlaceBody = originalRead })

	resolved, err := ResolveChunkText(homePath, indexed, indexed.Items[0].ID+"#0", false, lane)
	if err != nil {
		t.Fatalf("resolve suppressed text: %v", err)
	}
	if resolved.Status != ChunkTextSuppressedPrivate || resolved.Text != "" {
		t.Fatalf("resolved = %+v, want suppressed without text", resolved)
	}
	if sourceReads != 0 {
		t.Fatalf("suppression read source_in_place body %d times, want zero", sourceReads)
	}
}

func TestSourceInPlacePrivacyGateQueryPropagatesCurrentPrivacyToBodyResolution(t *testing.T) {
	homePath := t.TempDir()
	lane, embedder, _ := seedSourceInPlaceLaneForGate(t, homePath,
		"indexed-as-public body that is now private at the authority",
		"propagate_current_privacy",
		"public",
		"private",
		"local",
		"",
		true,
	)
	if _, err := Index(context.Background(), homePath, lane, embedder, IndexOptions{Rebuild: true}); err != nil {
		t.Fatalf("index public item: %v", err)
	}
	current, err := sourceobs.LoadSourceManifest(homePath, lane.SourceFamily)
	if err != nil {
		t.Fatalf("load current manifest: %v", err)
	}
	current.Items[0].Privacy = "private"
	writeJSON(t, sourceobs.SourceManifestPath(homePath, lane.SourceFamily), current)

	embedder.calls = 0
	embedder.embedded = 0
	sourceReads := 0
	originalRead := readSourceInPlaceBody
	readSourceInPlaceBody = func(path string) ([]byte, error) {
		sourceReads++
		return originalRead(path)
	}
	t.Cleanup(func() { readSourceInPlaceBody = originalRead })

	report, err := QueryWithOptions(context.Background(), homePath, lane, embedder, "current", 1, QueryOptions{IncludeText: false})
	if err != nil {
		t.Fatalf("propagated-privacy query error: %v", err)
	}
	if embedder.calls < 1 {
		t.Fatalf("query embedder calls = %d, want >=1 (the production-default query vector)", embedder.calls)
	}
	if len(report.Hits) != 1 {
		t.Fatalf("hits = %d, want 1", len(report.Hits))
	}
	hit := report.Hits[0]
	if hit.TextStatus != string(ChunkTextSuppressedPrivate) {
		t.Fatalf("hit text status = %q, want %q (current privacy=private must reach the resolver)", hit.TextStatus, ChunkTextSuppressedPrivate)
	}
	if hit.Text != "" {
		t.Fatalf("hit text = %q, want empty (current privacy=private must suppress body text)", hit.Text)
	}
	if sourceReads != 0 {
		t.Fatalf("query read source_in_place body %d times, want zero (current privacy=private must suppress before any read)", sourceReads)
	}
}

func TestSourceInPlacePrivacyGateDefaultOffQueryWithoutCurrentManifest(t *testing.T) {
	homePath := t.TempDir()
	lane, embedder, _ := seedSourceInPlaceLaneForGate(t, homePath,
		"legacy default-off body must still resolve with the current manifest absent",
		"default_off_no_current",
		"private",
		"public",
		"local",
		"",
		false,
	)
	if _, err := Index(context.Background(), homePath, lane, embedder, IndexOptions{Rebuild: true}); err != nil {
		t.Fatalf("legacy index: %v", err)
	}
	currentPath := sourceobs.SourceManifestPath(homePath, lane.SourceFamily)
	legacyPath := sourceobs.LegacySourceManifestPath(homePath, lane.SourceFamily)
	for _, p := range []string{currentPath, legacyPath} {
		if _, err := os.Stat(p); err == nil {
			if err := os.Remove(p); err != nil {
				t.Fatalf("remove %s: %v", p, err)
			}
		}
	}

	embedder.calls = 0
	embedder.embedded = 0
	sourceReads := 0
	originalRead := readSourceInPlaceBody
	readSourceInPlaceBody = func(path string) ([]byte, error) {
		sourceReads++
		return originalRead(path)
	}
	t.Cleanup(func() { readSourceInPlaceBody = originalRead })

	report, err := QueryWithOptions(context.Background(), homePath, lane, embedder, "readable", 1, QueryOptions{IncludeText: true})
	if err != nil {
		t.Fatalf("default-off query without current manifest: %v", err)
	}
	if embedder.calls != 1 {
		t.Fatalf("default-off query embedder calls = %d, want 1", embedder.calls)
	}
	if len(report.Hits) != 1 {
		t.Fatalf("default-off hits = %d, want 1", len(report.Hits))
	}
	if report.Hits[0].Text == "" {
		t.Fatalf("default-off hit text empty, want readable body")
	}
	if report.Hits[0].TextStatus != string(ChunkTextOK) {
		t.Fatalf("default-off hit text status = %q, want %q", report.Hits[0].TextStatus, ChunkTextOK)
	}
	if sourceReads != 1 {
		t.Fatalf("default-off source reads = %d, want 1 (legacy body-resolution path must still read)", sourceReads)
	}
}

func TestSourceInPlacePrivacyGateDefaultOffMixedPolicyDoesNotWidenIndexedPrivateItem(t *testing.T) {
	homePath := t.TempDir()
	sourceDir := t.TempDir()
	legacyPath := filepath.Join(sourceDir, "mixed-policy-private-canary.md")
	ownedPath := filepath.Join(sourceDir, "mixed-policy-owned.md")
	if err := os.WriteFile(legacyPath, []byte("legacy-private-canary body must remain suppressed"), 0o644); err != nil {
		t.Fatalf("write legacy source: %v", err)
	}
	if err := os.WriteFile(ownedPath, []byte("owned public body forces current-authority validation"), 0o644); err != nil {
		t.Fatalf("write owned source: %v", err)
	}

	const (
		family     = "mixed_policy_default_off"
		generation = "mixed-policy-gen"
		legacyID   = "item_mixed_policy_legacy"
		ownedID    = "item_mixed_policy_owned"
	)
	manifest, err := sourceobs.BuildOwnedSourceManifest(
		homePath,
		family,
		[]string{legacyPath, ownedPath},
		time.Date(2026, 7, 26, 12, 0, 0, 0, time.UTC),
	)
	if err != nil {
		t.Fatalf("build mixed-policy manifest: %v", err)
	}
	manifest.Items[0].ID = legacyID
	manifest.Items[0].SourceKind = "synthetic_dialogue"
	manifest.Items[0].PageSlug = ""
	manifest.Items[0].CorpusGeneration = generation
	manifest.Items[0].Privacy = "private"
	manifest.Items[0].BodyPolicy = "source_in_place"
	manifest.Items[0].BodyRef = ""
	manifest.Items[0].BodyBytes = 0
	manifest.Items[1].ID = ownedID
	manifest.Items[1].SourceKind = "synthetic_dialogue"
	manifest.Items[1].PageSlug = "Owned public item"
	manifest.Items[1].CorpusGeneration = generation
	manifest.Items[1].Privacy = "public"
	if _, err := sourceobs.RecordSourceManifest(homePath, manifest); err != nil {
		t.Fatalf("record mixed-policy manifest: %v", err)
	}

	lane := LaneConfig{
		Lane:         "mixed-policy-default-off",
		SourceFamily: family,
		Generation:   generation,
		Privacy:      "public",
		Embedder: EmbedderConfig{
			Provider: "local",
			Model:    "synthetic-embedder",
			Dims:     3,
			Bits:     "f32",
		},
		Chunk:                    ChunkConfig{Unit: "runes", Size: 256, Overlap: 16, Boundary: "structure"},
		SourceInPlacePrivacyGate: gateSetting(false),
	}
	embedder := &fakeEmbedder{identity: lane.Embedder.Identity(), dim: lane.Embedder.Dims}
	if _, err := Index(context.Background(), homePath, lane, embedder, IndexOptions{Rebuild: true}); err != nil {
		t.Fatalf("index mixed-policy lane: %v", err)
	}

	current, err := sourceobs.LoadSourceManifest(homePath, lane.SourceFamily)
	if err != nil {
		t.Fatalf("load current manifest: %v", err)
	}
	foundLegacy := false
	for i := range current.Items {
		if current.Items[i].ID == legacyID {
			current.Items[i].Privacy = ""
			foundLegacy = true
			break
		}
	}
	if !foundLegacy {
		t.Fatalf("current manifest missing legacy item %q", legacyID)
	}
	writeJSON(t, sourceobs.SourceManifestPath(homePath, lane.SourceFamily), current)

	sourceReads := 0
	originalRead := readSourceInPlaceBody
	readSourceInPlaceBody = func(path string) ([]byte, error) {
		sourceReads++
		return originalRead(path)
	}
	t.Cleanup(func() { readSourceInPlaceBody = originalRead })

	report, err := QueryWithOptions(
		context.Background(),
		homePath,
		lane,
		embedder,
		"legacy-private-canary",
		2,
		QueryOptions{IncludeText: false},
	)
	if err != nil {
		t.Fatalf("query mixed-policy lane: %v", err)
	}
	var legacyHit *QueryHit
	for i := range report.Hits {
		if report.Hits[i].ItemID == legacyID {
			legacyHit = &report.Hits[i]
			break
		}
	}
	if legacyHit == nil {
		t.Fatalf("query returned no hit for legacy item %q: %#v", legacyID, report.Hits)
	}
	if legacyHit.Text != "" {
		t.Fatalf("legacy private text leaked after malformed current privacy: %q", legacyHit.Text)
	}
	if legacyHit.TextStatus != string(ChunkTextSuppressedPrivate) {
		t.Fatalf("legacy private text status = %q, want %q", legacyHit.TextStatus, ChunkTextSuppressedPrivate)
	}
	if legacyHit.Title != privateChunkTitle {
		t.Fatalf("legacy private title = %q, want %q", legacyHit.Title, privateChunkTitle)
	}
	if strings.Contains(legacyHit.Title, filepath.Base(legacyPath)) || strings.Contains(legacyHit.Title, sourceDir) {
		t.Fatalf("legacy private title leaked source path: %q", legacyHit.Title)
	}
	if sourceReads != 1 {
		t.Fatalf("legacy default-off source reads = %d, want 1 (preserve legacy read-before-suppress ordering)", sourceReads)
	}
}

func TestSourceInPlacePrivacyGateQueryTitleRespectsCurrentPrivacy(t *testing.T) {
	homePath := t.TempDir()
	const recognizedBasename = "basename-leak-canary.md"
	bodyPath := filepath.Join(t.TempDir(), recognizedBasename)
	basenameDir := filepath.Dir(bodyPath)
	if err := os.WriteFile(bodyPath, []byte("User: title-leak fixture body — must not leak basename."), 0o644); err != nil {
		t.Fatalf("write gate source: %v", err)
	}
	family := "gate_title_reclassify"
	manifest, err := sourceobs.BuildSourceManifest(family, []string{bodyPath}, time.Date(2026, 7, 26, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("build source manifest: %v", err)
	}
	manifest.Items[0].ID = "item_title_gate"
	manifest.Items[0].SourceKind = "synthetic_dialogue"
	manifest.Items[0].PageSlug = ""
	manifest.Items[0].CorpusGeneration = "gate-title-gen"
	manifest.Items[0].Privacy = "public"
	if _, err := sourceobs.RecordSourceManifest(homePath, manifest); err != nil {
		t.Fatalf("record source manifest: %v", err)
	}
	lane := LaneConfig{
		Lane:         "gate-title-" + family,
		SourceFamily: family,
		Generation:   "gate-title-gen",
		Privacy:      "private",
		Embedder: EmbedderConfig{
			Provider: "local",
			Model:    "synthetic-embedder",
			Dims:     3,
			Bits:     "f32",
		},
		Chunk:                    ChunkConfig{Unit: "runes", Size: 256, Overlap: 16, Boundary: "structure"},
		SourceInPlacePrivacyGate: gateSetting(true),
	}
	embedder := &fakeEmbedder{identity: lane.Embedder.Identity(), dim: lane.Embedder.Dims}
	if _, err := Index(context.Background(), homePath, lane, embedder, IndexOptions{Rebuild: true}); err != nil {
		t.Fatalf("index public item: %v", err)
	}
	current, err := sourceobs.LoadSourceManifest(homePath, lane.SourceFamily)
	if err != nil {
		t.Fatalf("load current manifest: %v", err)
	}
	current.Items[0].Privacy = "private"
	current.Items[0].PageSlug = ""
	writeJSON(t, sourceobs.SourceManifestPath(homePath, lane.SourceFamily), current)

	sourceReads := 0
	originalRead := readSourceInPlaceBody
	readSourceInPlaceBody = func(path string) ([]byte, error) {
		sourceReads++
		return originalRead(path)
	}
	t.Cleanup(func() { readSourceInPlaceBody = originalRead })

	report, err := QueryWithOptions(context.Background(), homePath, lane, embedder, "title", 1, QueryOptions{IncludeText: false})
	if err != nil {
		t.Fatalf("gated query under private/local lane: %v", err)
	}
	if len(report.Hits) != 1 {
		t.Fatalf("hits = %d, want 1", len(report.Hits))
	}
	hit := report.Hits[0]
	if hit.Text != "" {
		t.Fatalf("hit text = %q, want empty (current privacy=private must suppress body text)", hit.Text)
	}
	if hit.TextStatus != string(ChunkTextSuppressedPrivate) {
		t.Fatalf("hit text status = %q, want %q", hit.TextStatus, ChunkTextSuppressedPrivate)
	}
	if hit.Title != privateChunkTitle {
		t.Fatalf("hit title = %q, want %q (current privacy=private must reach chunkTitle)", hit.Title, privateChunkTitle)
	}
	if strings.Contains(hit.Title, recognizedBasename) {
		t.Fatalf("hit title leaked the indexed basename %q: %q", recognizedBasename, hit.Title)
	}
	if strings.Contains(hit.Title, basenameDir) {
		t.Fatalf("hit title leaked the indexed directory %q: %q", basenameDir, hit.Title)
	}
	if strings.Contains(hit.Title, "/") || strings.Contains(hit.Title, string(filepath.Separator)) {
		t.Fatalf("hit title carried a path separator: %q", hit.Title)
	}
	if sourceReads != 0 {
		t.Fatalf("query read source_in_place body %d times, want zero (current privacy=private must suppress before any read)", sourceReads)
	}
}

func TestSourceInPlacePrivacyGateMissingCurrentManifestZeroReads(t *testing.T) {
	homePath := t.TempDir()
	lane, embedder, _ := seedSourceInPlaceLaneForGate(t, homePath,
		"User: zero-side-effect failure body.",
		"gate_missing_current",
		"public",
		"private",
		"local",
		"",
		true,
	)
	if _, err := Index(context.Background(), homePath, lane, embedder, IndexOptions{Rebuild: true}); err != nil {
		t.Fatalf("index public item: %v", err)
	}
	if err := os.Remove(sourceobs.SourceManifestPath(homePath, lane.SourceFamily)); err != nil {
		t.Fatalf("remove current manifest: %v", err)
	}
	if _, err := os.Stat(sourceobs.LegacySourceManifestPath(homePath, lane.SourceFamily)); err == nil {
		if err := os.Remove(sourceobs.LegacySourceManifestPath(homePath, lane.SourceFamily)); err != nil {
			t.Fatalf("remove legacy manifest: %v", err)
		}
	} else if !os.IsNotExist(err) {
		t.Fatalf("stat legacy manifest: %v", err)
	}

	embedder.calls = 0
	embedder.embedded = 0
	engineCalls := 0
	originalQuery := runCorpusEngineQuery
	runCorpusEngineQuery = func(_ *mem.ProtocolEngine, _ string, _ int) ([]mem.Hit, error) {
		engineCalls++
		return nil, nil
	}
	t.Cleanup(func() { runCorpusEngineQuery = originalQuery })
	sourceReads := 0
	originalRead := readSourceInPlaceBody
	readSourceInPlaceBody = func(path string) ([]byte, error) {
		sourceReads++
		return originalRead(path)
	}
	t.Cleanup(func() { readSourceInPlaceBody = originalRead })

	_, err := QueryWithOptions(context.Background(), homePath, lane, embedder, "zero", 1, QueryOptions{IncludeText: false})
	if err == nil {
		t.Fatalf("gated query with missing current manifest succeeded — gate let absent authority through")
	}
	if !strings.Contains(err.Error(), "load current source manifest") {
		t.Fatalf("missing-current-manifest error = %q, want a load-current-source-manifest error", err.Error())
	}
	if engineCalls != 0 {
		t.Fatalf("engine ran %d times before missing-current-manifest refusal, want zero", engineCalls)
	}
	if embedder.calls != 0 || embedder.embedded != 0 {
		t.Fatalf("embedder calls=%d embedded=%d before missing-current-manifest refusal, want zero/zero", embedder.calls, embedder.embedded)
	}
	if sourceReads != 0 {
		t.Fatalf("source reads = %d before missing-current-manifest refusal, want zero", sourceReads)
	}
}

func gateSetting(enabled bool) *bool {
	return &enabled
}

func seedDefaultGateLane(t *testing.T, homePath, family, itemPrivacy, lanePrivacy, provider, baseURL string) (LaneConfig, *fakeEmbedder) {
	t.Helper()
	bodyPath := filepath.Join(t.TempDir(), "default-gate-source.md")
	if err := os.WriteFile(bodyPath, []byte("User: DEFAULT_GATE_PRIVATE_CANARY body text."), 0o644); err != nil {
		t.Fatalf("write source: %v", err)
	}
	manifest, err := sourceobs.BuildSourceManifest(family, []string{bodyPath}, time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("build source manifest: %v", err)
	}
	manifest.Items[0].ID = "item_default_gate"
	manifest.Items[0].SourceKind = "synthetic_dialogue"
	manifest.Items[0].PageSlug = "Default Gate Fixture"
	manifest.Items[0].CorpusGeneration = "default-gate-gen"
	if itemPrivacy != "" {
		manifest.Items[0].Privacy = itemPrivacy
	}
	if _, err := sourceobs.RecordSourceManifest(homePath, manifest); err != nil {
		t.Fatalf("record source manifest: %v", err)
	}
	lane := LaneConfig{
		Lane:         "default-gate-" + family,
		SourceFamily: family,
		Generation:   "default-gate-gen",
		Privacy:      lanePrivacy,
		Embedder:     EmbedderConfig{Provider: provider, Model: "synthetic-embedder", Dims: 3, Bits: "f32", BaseURL: baseURL},
		Chunk:        ChunkConfig{Unit: "runes", Size: 256, Overlap: 16, Boundary: "structure"},
	}
	return lane, &fakeEmbedder{identity: lane.Embedder.Identity(), dim: lane.Embedder.Dims}
}

func TestSourceInPlaceDefaultNeverSendsPrivateItemToPublicLaneEmbedder(t *testing.T) {
	for _, tc := range []struct {
		name     string
		provider string
		baseURL  string
	}{
		{"outside_embedder", "openai", "https://api.openai.example/v1"},
		{"local_embedder", "local", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			homePath := t.TempDir()
			lane, embedder := seedDefaultGateLane(t, homePath, "default_gate_"+tc.name, "", "public", tc.provider, tc.baseURL)
			_, err := Index(context.Background(), homePath, lane, embedder, IndexOptions{Rebuild: true})
			if embedder.calls != 0 || embedder.embedded != 0 {
				t.Fatalf("private source_in_place body reached the public-lane embedder by default: calls=%d embedded=%d", embedder.calls, embedder.embedded)
			}
			if err == nil || !strings.Contains(err.Error(), "privacy=private refuses non-private lane") {
				t.Fatalf("default index error = %v, want privacy refusal", err)
			}
		})
	}
}

func TestSourceInPlaceDefaultKeepsPrivateItemUsableInPrivateLocalLane(t *testing.T) {
	homePath := t.TempDir()
	lane, embedder := seedDefaultGateLane(t, homePath, "default_gate_private_local", "", "private", "ollama", "http://localhost:11434/v1")
	report, err := Index(context.Background(), homePath, lane, embedder, IndexOptions{Rebuild: true})
	if err != nil {
		t.Fatalf("private local lane refused by default: %v", err)
	}
	if report.Items != 1 || embedder.embedded == 0 {
		t.Fatalf("private local lane report = %+v embedded=%d, want one embedded item", report, embedder.embedded)
	}
	if _, err := Query(context.Background(), homePath, lane, embedder, "canary", 1); err != nil {
		t.Fatalf("private local lane query: %v", err)
	}
}

func TestSourceInPlaceDefaultAllowsPublicItemToOutsideEmbedder(t *testing.T) {
	homePath := t.TempDir()
	lane, embedder := seedDefaultGateLane(t, homePath, "default_gate_public_item", "public", "public", "openai", "https://api.openai.example/v1")
	if _, err := Index(context.Background(), homePath, lane, embedder, IndexOptions{Rebuild: true}); err != nil {
		t.Fatalf("public item refused by default: %v", err)
	}
	if embedder.embedded == 0 {
		t.Fatal("public item embedded zero texts")
	}
}

func TestProviderIsLocalAcceptsOnlyLoopbackNamesAndUnixSockets(t *testing.T) {
	for _, tc := range []struct {
		baseURL string
		want    bool
	}{
		{"http://localhost:11434/v1", true},
		{"localhost:11434/v1", true},
		{"http://LOCALHOST:11434/v1", true},
		{"http://" + "127.0.0.1" + ":11434/v1", true},
		{"127.0.0.1:11434/v1", true},
		{"http://[::1]:11434/v1", true},
		{"unix:///var/run/ollama.sock", true},
		{"unix:/var/run/ollama.sock", true},
		{"/var/run/ollama.sock", true},
		{"unix://", false},
		{"unix:///", false},
		{"unix://evil.example/socket", false},
		{"unix://user@/socket", false},
		{"unix:relative", false},
		{"unix:relative/ollama.sock", false},
		{"//evil.example/path", false},
		{"unix:////evil.example/socket", false},
		{"unix:///../", false},
		{"/a/..", false},
		{"unix:///run/../tmp/ollama.sock", true},
		{"/run/../tmp/ollama.sock", true},
		{"/", false},
		{"http://0.0.0.0:11434/v1", false},
		{"0.0.0.0:11434/v1", false},
		{"http://127.0.0.2:11434/v1", false},
		{"http://127.1.2.3:11434/v1", false},
		{"http://[::]:11434/v1", false},
		{"http://192.168.1.5:11434/v1", false},
		{"http://localhost.example.com/v1", false},
		{"https://api.openai.example/v1", false},
	} {
		if got := ProviderIsLocal("ollama", tc.baseURL); got != tc.want {
			t.Errorf("ProviderIsLocal(%q) = %t, want %t", tc.baseURL, got, tc.want)
		}
	}
}

func TestSourceInPlaceDefaultPrivateItemByEmbedderAddress(t *testing.T) {
	local := []string{"http://localhost:11434/v1", "http://" + "127.0.0.1" + ":11434/v1", "http://[::1]:11434/v1", "unix:///var/run/ollama.sock", "/var/run/ollama.sock"}
	notLocal := []string{"http://0.0.0.0:11434/v1", "http://127.0.0.2:11434/v1", "http://192.168.1.5:11434/v1", "https://api.openai.example/v1"}
	for i, baseURL := range local {
		t.Run("private_lane_local_"+strconv.Itoa(i), func(t *testing.T) {
			homePath := t.TempDir()
			lane, embedder := seedDefaultGateLane(t, homePath, "addr_local_"+strconv.Itoa(i), "", "private", "ollama", baseURL)
			if _, err := Index(context.Background(), homePath, lane, embedder, IndexOptions{Rebuild: true}); err != nil {
				t.Fatalf("private lane with %s refused: %v", baseURL, err)
			}
			if embedder.embedded == 0 {
				t.Fatalf("private lane with %s embedded nothing", baseURL)
			}
		})
	}
	for i, baseURL := range notLocal {
		t.Run("not_local_"+strconv.Itoa(i), func(t *testing.T) {
			homePath := t.TempDir()
			lane, embedder := seedDefaultGateLane(t, homePath, "addr_private_"+strconv.Itoa(i), "", "private", "ollama", baseURL)
			_, err := Index(context.Background(), homePath, lane, embedder, IndexOptions{Rebuild: true})
			if err == nil || !strings.Contains(err.Error(), "refuses non-local embedder") {
				t.Fatalf("private lane with %s error = %v, want non-local refusal", baseURL, err)
			}
			if embedder.calls != 0 {
				t.Fatalf("private lane with %s called the embedder %d times", baseURL, embedder.calls)
			}

			homePath = t.TempDir()
			lane, embedder = seedDefaultGateLane(t, homePath, "addr_public_"+strconv.Itoa(i), "", "public", "ollama", baseURL)
			_, err = Index(context.Background(), homePath, lane, embedder, IndexOptions{Rebuild: true})
			if err == nil || !strings.Contains(err.Error(), "privacy=private refuses non-private lane") {
				t.Fatalf("public lane with %s error = %v, want privacy refusal", baseURL, err)
			}
			if embedder.calls != 0 {
				t.Fatalf("public lane with %s called the embedder %d times", baseURL, embedder.calls)
			}

			homePath = t.TempDir()
			lane, embedder = seedDefaultGateLane(t, homePath, "addr_optout_"+strconv.Itoa(i), "", "public", "ollama", baseURL)
			lane.SourceInPlacePrivacyGate = gateSetting(false)
			if _, err := Index(context.Background(), homePath, lane, embedder, IndexOptions{Rebuild: true}); err != nil {
				t.Fatalf("explicit per-lane allowance with %s refused: %v", baseURL, err)
			}
			if embedder.embedded == 0 {
				t.Fatalf("explicit per-lane allowance with %s embedded nothing", baseURL)
			}
		})
	}
}
