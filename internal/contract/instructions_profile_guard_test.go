package contract

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	homepkg "compound/internal/home"
)

func TestMaterializeInstructionBlockRefusesARealProfileBeforeStaging(t *testing.T) {
	account := t.TempDir()
	scratch := filepath.Join(t.TempDir(), "compound")
	if err := os.WriteFile(scratch, []byte("scratch"), 0o755); err != nil {
		t.Fatal(err)
	}
	savedHome, savedExe := homepkg.AccountHome, homepkg.RunningExecutable
	t.Cleanup(func() { homepkg.AccountHome, homepkg.RunningExecutable = savedHome, savedExe })
	homepkg.AccountHome = func() string { return account }
	homepkg.RunningExecutable = func() (string, error) { return scratch, nil }

	dir := filepath.Join(account, ".codex")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "AGENTS.md")
	render, err := RenderInstructionBlock(instructionContractForTest("codex", "managed update"), dir)
	if err != nil {
		t.Fatal(err)
	}
	initial := "before\n\n" + strings.Replace(render.Content, "single authority", "old authority", 1) + "after\n"
	if err := os.WriteFile(target, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}
	render, err = RenderInstructionBlock(instructionContractForTest("codex", "managed update"), dir)
	if err != nil {
		t.Fatal(err)
	}
	if render.TargetPath != target {
		t.Fatalf("render target %s, want %s", render.TargetPath, target)
	}
	_, err = MaterializeInstructionBlock(render, InstructionMaterializationOptions{})
	if err == nil || !strings.Contains(err.Error(), "not the installed compound") {
		t.Fatalf("err %v, want a refusal", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "AGENTS.md" {
		t.Fatalf("a refused materialisation left files in the profile: %v %v", entries, err)
	}
	if body, err := os.ReadFile(target); err != nil || string(body) != initial {
		t.Fatalf("the target changed: %v", err)
	}
}
