package profiles

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"compound/internal/home"
)

func TestSyncRefusesARoleFileThatReachesARealProfile(t *testing.T) {
	account := t.TempDir()
	scratch := filepath.Join(t.TempDir(), "compound")
	if err := os.WriteFile(scratch, []byte("scratch"), 0o755); err != nil {
		t.Fatal(err)
	}
	savedHome, savedExe := home.AccountHome, home.RunningExecutable
	t.Cleanup(func() { home.AccountHome, home.RunningExecutable = savedHome, savedExe })
	home.AccountHome = func() string { return account }
	home.RunningExecutable = func() (string, error) { return scratch, nil }

	agents := filepath.Join(account, ".claude", "agents")
	if err := os.MkdirAll(agents, 0o755); err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(agents, "r.md")
	original := "old " + GenMarker + "\n"
	if err := os.WriteFile(real, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(agents, "gone.md")
	if err := os.WriteFile(stale, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	role := Role{ID: "r", Family: "lane", Description: "d", CapabilityClass: "c", QualityTier: "t", Body: "body", Emit: []Harness{HarnessClaude}}
	for name, link := range map[string]string{"write": real, "prune": stale} {
		claudeDir, codexDir := t.TempDir(), t.TempDir()
		leaf := filepath.Base(link)
		if err := os.Symlink(link, filepath.Join(claudeDir, leaf)); err != nil {
			t.Fatal(err)
		}
		roles := []Role{role}
		if name == "prune" {
			roles = nil
		}
		_, err := Sync(roles, Targets{HarnessClaude: claudeDir, HarnessCodex: codexDir}, SyncOptions{})
		if err == nil || !strings.Contains(err.Error(), "not the installed compound") {
			t.Fatalf("%s: err %v, want a refusal", name, err)
		}
		if body, err := os.ReadFile(link); err != nil || string(body) != original {
			t.Fatalf("%s changed the real profile file: %q %v", name, body, err)
		}
		if _, err := os.Lstat(filepath.Join(claudeDir, leaf)); err != nil {
			t.Fatalf("%s removed the link: %v", name, err)
		}
	}
	entries, err := os.ReadDir(agents)
	if err != nil || len(entries) != 2 {
		t.Fatalf("the real agents folder changed: %v %v", entries, err)
	}
}
