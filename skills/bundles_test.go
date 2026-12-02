package skills

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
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

// diskFileList walks the bundle folder on disk on its own, so a file the embed pattern misses shows up.
func diskFileList(t *testing.T, bundle string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(bundle, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			files = append(files, filepath.ToSlash(path))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("cannot walk skills/%s on disk to compare it with the program's copy: %v", bundle, err)
	}
	sort.Strings(files)
	return files
}

func TestEmbeddedBundlesHoldEveryFileOnDisk(t *testing.T) {
	for _, bundle := range OfferedBundles() {
		onDisk := diskFileList(t, bundle)
		if len(onDisk) == 0 {
			t.Fatalf("skills/%s has no file on disk", bundle)
		}
		embedded := embeddedFileList(t, bundle)
		if !slices.Equal(embedded, onDisk) {
			t.Fatalf("the program's copy of skills/%s differs from the files on disk.\nembedded:\n  %s\non disk:\n  %s\nCheck the go:embed pattern in skills/bundles.go.",
				bundle, strings.Join(embedded, "\n  "), strings.Join(onDisk, "\n  "))
		}
	}
}

func TestEmbedPatternKeepsDotAndUnderscoreNames(t *testing.T) {
	source, err := os.ReadFile("bundles.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, bundle := range OfferedBundles() {
		if !strings.Contains(string(source), "all:"+bundle) {
			t.Fatalf("the go:embed pattern for %s lacks all:, so a file named .x or _x would be left out", bundle)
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

func TestExecutableFilesMatchTheModesOnDisk(t *testing.T) {
	var want []string
	for _, bundle := range OfferedBundles() {
		for _, path := range diskFileList(t, bundle) {
			info, err := os.Stat(filepath.FromSlash(path))
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm()&0o100 != 0 {
				want = append(want, path)
			}
			if Executable(path) != (info.Mode().Perm()&0o100 != 0) {
				t.Fatalf("Executable(%s) = %v, but its mode on disk is %v; update executableFiles in skills/bundles.go", path, Executable(path), info.Mode())
			}
		}
	}
	if len(want) != len(executableFiles) {
		t.Fatalf("executableFiles = %v, files with an execute bit on disk = %v", executableFiles, want)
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
