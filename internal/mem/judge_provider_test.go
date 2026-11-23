package mem

import (
	"os"
	"path/filepath"
	"testing"
)

// One provider under two spellings counts once — the aliases that make the
// agent-promote rule's "different providers" mean something.
func TestJudgeProviderAliasesCollapseSpellings(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want string
	}{
		{"zai", "zai"},
		{"z.ai", "zai"},
		{"Z.AI", "zai"},
		{"zai-coding", "zai"},
		{"openai", "openai"},
		{"codex", "openai"},
		{"codex-relay", "openai"},
		{"anthropic", "anthropic"},
		{"claude", "anthropic"},
		{"deepseek", "deepseek"},
		{"moonshot", "moonshot"},
		{"kimi", "moonshot"},
		{"kimi-coding", "moonshot"},
		{"minimax", "minimax"},
		{"minimax-coding", "minimax"},
		{"alibaba", "alibaba"},
		{"qwen", "alibaba"},
		{"qwen-coding", "alibaba"},
		{"google", "google"},
		{"gemini", "google"},
		{"local", "local"},
		{"mac", "local"},
		{"fedora", "local"},
		{"lmstudio", "local"},
		// Unknown spellings stay canonical to themselves: the alias table
		// collapses spellings, it is not an allowlist.
		{"some-new-provider", "somenewprovider"},

		// Punctuation and spacing never make a second provider.

		{"z-ai", "zai"},

		{" Z_AI ", "zai"},

		{"Codex Relay", "openai"},

		{"some.new provider", "somenewprovider"},
	} {
		got, err := CanonicalJudgeProvider(t.TempDir(), tc.raw, "model/"+tc.raw)
		if err != nil {
			t.Fatalf("CanonicalJudgeProvider(%q): %v", tc.raw, err)
		}
		if got != tc.want {
			t.Fatalf("CanonicalJudgeProvider(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

// The model registry wins when it declares the model: a verdict naming a
// model the manifest serves resolves to the declared provider.
func TestJudgeProviderRegistryDeclaresProvider(t *testing.T) {
	home := t.TempDir()
	manifest := `version: 1
models:
  zai/glm-5.3:
    resolution:
      targets:
        - provider: ZAI
          model: glm-5.3
  auto/judge:
    resolution:
      targets:
        - provider: scout
          model: auto/judge
`
	if err := os.MkdirAll(filepath.Join(home, "registries"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "registries", "model-capabilities.yaml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		raw   string
		model string
		want  string
	}{
		{"declared route key", "z.ai", "zai/glm-5.3", "zai"},
		{"declared target model", "whatever", "glm-5.3", "zai"},
		{"auto route target", "scout", "auto/judge", "scout"},
		{"undeclared model falls to aliases", "z.ai", "other/model", "zai"},
	} {
		got, err := CanonicalJudgeProvider(home, tc.raw, tc.model)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got != tc.want {
			t.Fatalf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

// The content hash formula is shared with the nightly judge tool, which writes
// the verdict file: each of entity, predicate, object and claim type followed
// by a newline, the last one too. Pinning one value keeps a second writer from
// drifting (a join without the final newline made every real file mismatch).
func TestAgentPromoteContentHashPinned(t *testing.T) {
	c := Candidate{Entity: "product:demo", Predicate: "launch_window", Object: "product launches go out on mondays", ClaimType: "constraint"}
	const want = "e72073e427e7383753711d7f65bfac5664719e188fbf9b1b317f5618b89b52f0"
	if got := AgentPromoteContentHash(c); got != want {
		t.Fatalf("AgentPromoteContentHash = %s, want %s", got, want)
	}
}

// The verdict file validation pieces: content hash, contradiction
// normalisation and the relevant-decision match.
func TestAgentPromoteContentHashChangesWithContent(t *testing.T) {
	c := cand("entity", "predicate", "object", "architecture")
	if AgentPromoteContentHash(c) == AgentPromoteContentHash(cand("entity", "predicate", "other object", "architecture")) {
		t.Fatalf("different objects must hash differently")
	}
	if AgentPromoteContentHash(c) != AgentPromoteContentHash(cand("entity", "predicate", "object", "architecture")) {
		t.Fatalf("same content must hash the same")
	}
}

func TestNormalizeContradiction(t *testing.T) {
	for raw, want := range map[string]string{
		"":                              "",
		"none":                          "",
		"None":                          "",
		"no":                            "",
		"false":                         "",
		"null":                          "",
		"no-launch-limit-2026-11-17":    "no-launch-limit-2026-11-17",
		"  no-launch-limit-2026-11-17 ": "no-launch-limit-2026-11-17",
	} {
		if got := normalizeContradiction(raw); got != want {
			t.Fatalf("normalizeContradiction(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestAgentPromoteRelevantDecisionsSharesTwoWords(t *testing.T) {
	decision := Claim{ID: "claim_launch", Seq: 2, ClaimType: "decision", Object: "no launch limit for product launches"}
	other := Claim{ID: "claim_storage", Seq: 1, ClaimType: "decision", Object: "the NAS fills around twelve to twenty three percent"}
	status := Claim{ID: "claim_status", Seq: 3, ClaimType: "status", Object: "launch limit product demo"}
	c := cand("product:demo", "launch_limit", "two launches at a time", "constraint")
	got := agentPromoteRelevantDecisions([]Claim{other, status, decision}, c)
	if len(got) != 1 || got[0].ID != "claim_launch" {
		t.Fatalf("relevant decisions = %+v, want only claim_launch", got)
	}
	// No statement overlap: nothing is relevant.
	c2 := cand("unrelated", "unrelated", "unrelated words", "constraint")
	if got := agentPromoteRelevantDecisions([]Claim{decision}, c2); len(got) != 0 {
		t.Fatalf("unrelated candidate matched: %+v", got)
	}
}
