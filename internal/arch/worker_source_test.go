package arch

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkerSourceScope(t *testing.T) {
	newGitAmbient(t)
	for _, state := range []string{"untracked", "staged", "cleaned", "deleted", "committed"} {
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
			if state == "committed" {
				git("-c", "user.name=Example", "-c", "user.email=test@example.invalid", "commit", "-qm", "probe")
			}
			if state == "cleaned" || state == "committed" {
				writeFixtureFile(t, filepath.Join(source, rel), "package probe\n", 0o644)
			}
			if state == "deleted" {
				if err := os.Rename(filepath.Join(source, rel), filepath.Join(source, "aside")); err != nil {
					t.Fatal(err)
				}
			}
			want := state != "untracked"
			check := func(label, root string) {
				t.Helper()
				census, err := takeCommentCensus(root)
				if err != nil {
					t.Fatal(err)
				}
				leaked := hasDocLeakFailContaining(checkDocLeak(root, true), rel, "syntheticperson")
				comments := census.counts[rel]
				t.Logf("%s: leak detected = %t, comments = %d", label, leaked, comments)
				if leaked != want || (comments > 0) != want {
					t.Errorf("%s: expected leak and comment presence = %t", label, want)
				}
			}
			check("checkout", source)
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
			if body, err := os.ReadFile(filepath.Join(dest, "base.txt")); err != nil || string(body) != "base" {
				t.Fatalf("indexed base: %q, %v", body, err)
			}
			check("worker", dest)
		})
	}
}

func TestExportRefusesSymlinkLane(t *testing.T) {
	newGitAmbient(t)
	root, git := newDocLeakGitRepo(t)
	writeFixtureFile(t, filepath.Join(root, "file"), "data", 0o644)
	git("add", "file")
	lanes := t.TempDir()
	lane := filepath.Join(lanes, "label")
	if err := os.Symlink(root, lane); err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{{lane, filepath.Join(lanes, "source.tar")}, {root, filepath.Join(lane, "source.tar")}} {
		cmd := exec.Command("python3", "-I", filepath.Join(repoRoot, "scripts/proof/export_source.py"), pair[0], pair[1])
		if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "symlink") {
			t.Errorf("expected refusal for symlink lane: %v, %s", err, out)
		}
	}
}
