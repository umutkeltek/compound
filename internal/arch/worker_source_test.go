package arch

import (
	"archive/tar"
	"io"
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
			dest := extractIndex(t, source)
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

func requireIndexRefusal(t *testing.T, root, path, reason string) {
	t.Helper()
	matches := func(msg string) bool {
		return strings.Contains(msg, path) && strings.Contains(strings.ToLower(msg), reason)
	}
	for check, findings := range map[string][]Finding{
		"doc-leak":            checkDocLeak(root, true),
		"private-source-body": checkPrivateSourceBodyContract(root),
	} {
		found := false
		for _, f := range findings {
			if f.Check == check && f.Severity == Fail && matches(f.Message) {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: expected %s for %q, got %+v", check, reason, path, findings)
		}
	}
	if _, err := takeCommentCensus(root); err == nil || !matches(err.Error()) {
		t.Errorf("census: expected %s for %q, got %v", reason, path, err)
	}
	cmd := exec.Command("python3", "-I", filepath.Join(repoRoot, "scripts/proof/export_source.py"), root, filepath.Join(t.TempDir(), "source.tar"))
	if out, err := cmd.CombinedOutput(); err == nil || !matches(string(out)) {
		t.Errorf("export: expected %s for %q, got %v: %s", reason, path, err, out)
	}
}

func TestIndexRefusesIntentToAdd(t *testing.T) {
	newGitAmbient(t)
	root, git := newDocLeakGitRepo(t)
	path := "pending leak.go"
	writeFixtureFile(t, filepath.Join(root, path), "package probe\n// /Us"+"ers/syntheticperson/secret.txt\n", 0o644)
	git("add", "-N", "--", path)
	requireIndexRefusal(t, root, path, "intent-to-add")
	if err := os.Rename(filepath.Join(root, path), filepath.Join(root, "aside")); err != nil {
		t.Fatal(err)
	}
	requireIndexRefusal(t, root, path, "intent-to-add")
}

func TestIndexRefusesUnmergedAndSubmodule(t *testing.T) {
	newGitAmbient(t)
	t.Run("unmerged", func(t *testing.T) {
		root, _ := newDocLeakGitRepo(t)
		cmd := exec.Command("git", "-C", root, "update-index", "--index-info")
		cmd.Stdin = strings.NewReader("100644 " + strings.Repeat("1", 40) + " 1\tconflict.go\n")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("stage conflict: %v: %s", err, out)
		}
		requireIndexRefusal(t, root, "conflict.go", "unmerged")
	})
	t.Run("submodule", func(t *testing.T) {
		root, git := newDocLeakGitRepo(t)
		git("update-index", "--add", "--cacheinfo", "160000", strings.Repeat("2", 40), "module")
		requireIndexRefusal(t, root, "module", "submodule")
	})
}

func TestIndexIgnoresReplacementBlob(t *testing.T) {
	newGitAmbient(t)
	root, git := newDocLeakGitRepo(t)
	path := "probe.go"
	body := "package probe\n// /Us" + "ers/syntheticperson/brain/secret.txt\n"
	writeFixtureFile(t, filepath.Join(root, path), body, 0o644)
	writeFixtureFile(t, filepath.Join(root, "clean"), "package probe\n", 0o644)
	git("add", path, "clean")
	git("replace", ":"+path, ":clean")
	if !hasDocLeakFailContaining(checkDocLeak(root, true), path, "syntheticperson") {
		t.Error("replacement hid a leak")
	}
	if f := checkPrivateSourceBodyContract(root); len(f) != 1 || f[0].Severity != Fail || !strings.Contains(f[0].Message, path+":") {
		t.Errorf("replacement hid a private source: %+v", f)
	}
	if c, err := takeCommentCensus(root); err != nil || c.counts[path] != 1 {
		t.Errorf("replacement changed census: %v, %v", c, err)
	}
	dest := extractIndex(t, root)
	if got, err := os.ReadFile(filepath.Join(dest, path)); err != nil || string(got) != body {
		t.Errorf("exported %q, %v", got, err)
	}
}

func extractIndex(t *testing.T, root string) string {
	t.Helper()
	archive := filepath.Join(t.TempDir(), "source.tar")
	cmd := exec.Command("python3", "-I", filepath.Join(repoRoot, "scripts/proof/export_source.py"), root, archive)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("export: %v\n%s", err, out)
	}
	file, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	reader := tar.NewReader(file)
	for {
		h, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeSymlink && h.Mode != 0o777 {
			t.Errorf("symlink %q mode = %o", h.Name, h.Mode)
		}
	}
	dest, git := newDocLeakGitRepo(t)
	if out, err := exec.Command("tar", "-xf", archive, "-C", dest).CombinedOutput(); err != nil {
		t.Fatalf("extract: %v\n%s", err, out)
	}
	git("add", "-A", "-f")
	return dest
}

func TestExportIndexedTypes(t *testing.T) {
	newGitAmbient(t)
	root, git := newDocLeakGitRepo(t)
	writeFixtureFile(t, filepath.Join(root, "empty"), "", 0o644)
	writeFixtureFile(t, filepath.Join(root, "dir", "file"), "indexed", 0o644)
	if err := os.Symlink("dir/file", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	git("add", "-A")
	for _, name := range []string{"empty", "dir"} {
		if err := os.Rename(filepath.Join(root, name), filepath.Join(root, name+".aside")); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(root, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("empty", filepath.Join(root, "dir")); err != nil {
		t.Fatal(err)
	}
	dest := extractIndex(t, root)
	if target, err := os.Readlink(filepath.Join(dest, "link")); err != nil || target != "dir/file" {
		t.Fatalf("link: %q, %v", target, err)
	}
	for path, want := range map[string]string{"empty": "", "link": "indexed"} {
		if got, err := os.ReadFile(filepath.Join(dest, path)); err != nil || string(got) != want {
			t.Errorf("%s: %q, %v", path, got, err)
		}
	}
}

func TestIndexScanNamesDeadline(t *testing.T) {
	root, git := newDocLeakGitRepo(t)
	writeFixtureFile(t, filepath.Join(root, "file"), "data", 0o644)
	git("add", "file")
	err := walkIndexBlobsWithin(root, func(string, []byte) {}, 0)
	if err == nil || !strings.Contains(err.Error(), "exceeded 0s limit") {
		t.Fatalf("missing scan timeout: %v", err)
	}
}
