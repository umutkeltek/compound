package hook

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func recallHome(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	home, words := filepath.Join(root, "home"), filepath.Join(root, "words")
	for _, dir := range []string{filepath.Join(home, "config"), words} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{
		filepath.Join(home, "config", "memory-notes.yaml"): "words_dirs:\n  - " + words + "\n",
		filepath.Join(words, "his-words-ads.md"):           "---\nname: his-words-ads\ndescription: ads\n---\n\n## In force now\n- Make the search ads earn more than they spend in every country.\n  - his words, 2026-08-10: \"handle the ads to make earn more than what we spent\"\n",
	}
	for path, body := range files {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

func TestLivePerMessageCheckIsLightAndNamesWhatHeSaidBefore(t *testing.T) {
	t.Setenv(SessionPackEnv, "")
	for _, harness := range []string{"claude_code", "codex"} {
		full := harness != "claude_code"
		deps := baseDeps()
		deps.HomePath = recallHome(t)
		res, err := Run(Fixture{Hook: "user-prompt-submit", Harness: harness, Cwd: "/repo/productX", RepoKind: "product", Live: true, SessionID: "s1",
			Prompt: "should the search ads in every country earn more than they spend"}, deps, fixedNow)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(res.ContextOutput, "He said this before (2026-08-10)") {
			t.Fatalf("%s: per-message check must name his earlier words, got %q", harness, res.ContextOutput)
		}
		if !full && (res.Context != nil || len(res.Produced) != 0) {
			t.Fatalf("%s: the light check must build no ContextPack and create no work: %+v", harness, res.Produced)
		}
		if full && (res.Context == nil || !strings.Contains(res.ContextOutput, "Compound Context Injection")) {
			t.Fatalf("%s: the full per-message pack must stay, with the check added: %q", harness, res.ContextOutput)
		}
	}
}

func TestPerMessageCheckFullModeKeepsTheOldPath(t *testing.T) {
	t.Setenv(SessionPackEnv, "full")
	fx := Fixture{Hook: "user-prompt-submit", Harness: "claude_code", Live: true}
	if userPromptIsOnDemand(fx) {
		t.Fatal("COMPOUND_SESSION_PACK=full must keep the full per-message path")
	}
	t.Setenv(SessionPackEnv, "")
	if !userPromptIsOnDemand(fx) {
		t.Fatal("the default interactive path must be the light check")
	}
	fx.Enforced = true
	if userPromptIsOnDemand(fx) {
		t.Fatal("an enforced (unattended) hook keeps the full path")
	}
}

func TestCodexKeepsItsFullPerMessagePath(t *testing.T) {
	t.Setenv(SessionPackEnv, "")
	if userPromptIsOnDemand(Fixture{Hook: "user-prompt-submit", Harness: "codex", Live: true}) {
		t.Fatal("codex must keep the full per-message pack it had before (only claude_code had none)")
	}
}
