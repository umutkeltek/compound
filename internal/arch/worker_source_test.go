package arch

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestWorkerSourceScope(t *testing.T) {
	newGitAmbient(t)
	for _, state := range []string{"untracked", "staged", "deleted"} {
		t.Run(state, func(t *testing.T) {
			source, git := newDocLeakGitRepo(t)
			rel := "nested dir/probe.go"
			writeFixtureFile(t, filepath.Join(source, "base.txt"), "base", 0o644)
			git("add", "base.txt")
			git("-c", "user.name=Example", "-c", "user.email=test@example.invalid", "commit", "-qm", "base")
			writeFixtureFile(t, filepath.Join(source, "base.txt"), "edited", 0o644)
			writeFixtureFile(t, filepath.Join(source, rel), "package probe\n// path: /Us"+"ers/syntheticperson/secret.txt\n", 0o644)

			if state != "untracked" {
				git("add", "--", rel)
			}
			if state == "deleted" {
				if err := os.Remove(filepath.Join(source, rel)); err != nil {
					t.Fatal(err)
				}
			}
			archive := filepath.Join(t.TempDir(), "source.tar")
			cmd := exec.Command("python3", "-I", filepath.Join(repoRoot, "scripts/proof/export_source.py"), source, archive)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("export: %v\n%s", err, out)
			}
			dest, scratchGit := newDocLeakGitRepo(t)
			if out, err := exec.Command("tar", "-xf", archive, "-C", dest).CombinedOutput(); err != nil {
				t.Fatalf("extract: %v\n%s", err, out)
			}
			scratchGit("add", "-A", "-f")
			if body, err := os.ReadFile(filepath.Join(dest, "base.txt")); err != nil || string(body) != "edited" {
				t.Fatalf("working edit: %q, %v", body, err)
			}
			files, err := gitTrackedFiles(dest)
			if err != nil {
				t.Fatal(err)
			}
			want := state == "staged"
			if leaked := hasDocLeakFailContaining(checkDocLeak(dest, true), rel); leaked != want {
				t.Errorf("leak detected = %t, want %t", leaked, want)
			}
			if comments := takeCommentCensus(dest, files).counts[rel]; (comments > 0) != want {
				t.Errorf("comment count = %d, expected presence = %t", comments, want)
			}
		})
	}
}
