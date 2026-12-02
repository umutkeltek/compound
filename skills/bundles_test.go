package skills

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func embeddedFileList(t *testing.T, bundle string) []string {
	t.Helper()
	var files []string
	err := fs.WalkDir(BundleFiles(), bundle, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(files)
	return files
}

func TestEmbeddedBundlesHoldEveryTrackedFile(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	for _, bundle := range OfferedBundles() {
		out, err := exec.Command("git", "ls-files", "--", bundle).Output()
		if err != nil {
			t.Skipf("not a git checkout: %v", err)
		}
		tracked := strings.Fields(string(out))
		sort.Strings(tracked)
		if len(tracked) == 0 {
			t.Fatalf("git tracks no file under skills/%s", bundle)
		}
		embedded := embeddedFileList(t, bundle)
		if strings.Join(embedded, "\n") != strings.Join(tracked, "\n") {
			t.Fatalf("the program's copy of skills/%s differs from the tracked files.\nembedded:\n  %s\ntracked:\n  %s\nA file whose name starts with . or _ is left out by go:embed; rename it or change the pattern in skills/bundles.go.",
				bundle, strings.Join(embedded, "\n  "), strings.Join(tracked, "\n  "))
		}
	}
}

func TestEmbeddedBundlesMatchTheFilesOnDisk(t *testing.T) {
	for _, bundle := range OfferedBundles() {
		for _, path := range embeddedFileList(t, bundle) {
			embedded, err := fs.ReadFile(BundleFiles(), path)
			if err != nil {
				t.Fatal(err)
			}
			onDisk, err := os.ReadFile(filepath.FromSlash(path))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(embedded, onDisk) {
				t.Fatalf("embedded %s differs from the file on disk", path)
			}
		}
	}
}

func TestOfferedBundlesAreTheTwoPublicBundlesOnly(t *testing.T) {
	got := strings.Join(OfferedBundles(), ",")
	if got != "working-methods,product-pipeline" {
		t.Fatalf("offered bundles = %s", got)
	}
	for _, ceremony := range []string{"compound-execute", "compound-land", "compound-verify", "extract-approach", "corpus-audit", "memory-injection-rules", "delete-comment"} {
		if _, err := fs.Stat(BundleFiles(), ceremony); err == nil {
			t.Fatalf("the build ceremony %s is embedded", ceremony)
		}
	}
}
