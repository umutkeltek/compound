package arch

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPublicGoToolNameSpread(t *testing.T) {
	root := clockGuardRepoRoot(t)
	var files []string
	_, err := os.Lstat(filepath.Join(root, ".git"))
	switch {
	case err == nil:
		files, err = gitSourceFiles(root, "--cached", "--others", "--exclude-standard", "--", "*.go")
	case os.IsNotExist(err):
		files, err = leakScanUniverse(root)
	}
	if err != nil {
		t.Fatal(err)
	}
	ceilings := map[string]int{"switchback": 46, "gbrain": 13, "hermes": 20}
	matches := make(map[string][]string)
	for _, path := range files {
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.HasPrefix(path, "operator/") {
			continue
		}
		body, err := readLeakScanBody(root, path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		lower := bytes.ToLower(body)
		for name := range ceilings {
			if bytes.Contains(lower, []byte(name)) {
				matches[name] = append(matches[name], path)
			}
		}
	}
	for name, ceiling := range ceilings {
		count := len(matches[name])
		if count > ceiling {
			t.Errorf("%s appears in %d public non-test Go files (ceiling %d):\n%s", name, count, ceiling, strings.Join(matches[name], "\n"))
		}
		if count < ceiling {
			t.Errorf("%s now appears in %d files; lower its ceiling from %d to retain that reduction", name, count, ceiling)
		}
	}
}
