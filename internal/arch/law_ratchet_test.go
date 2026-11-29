package arch

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

const (
	lawRatchetBaseline  = "law-ratchet-baseline.tsv"
	lawRatchetUpdateEnv = "COMPOUND_LAW_RATCHET_UPDATE"
	lawRatchetUpdateCmd = "COMPOUND_LAW_RATCHET_UPDATE=1 go test ./internal/arch -run 'TestLawRatchet$'"
	lawRatchetRemoveEnv = "COMPOUND_LAW_RATCHET_REMOVE"
)

var lawDeclaration = regexp.MustCompile(`(?m)^func ((?:Test|Fuzz)Law_[A-Za-z0-9_]+)\(`)

func scanLawDeclarations(root string, trees ...string) ([]string, error) {
	var laws []string
	for _, tree := range trees {
		base := filepath.Join(root, tree)
		if _, err := os.Stat(base); err != nil {
			continue
		}
		err := filepath.WalkDir(base, func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() {
				if name := entry.Name(); name == "testdata" || name == "node_modules" || name == "vendor" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(entry.Name(), "_test.go") {
				return nil
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, filepath.Dir(path))
			if err != nil {
				return err
			}
			for _, match := range lawDeclaration.FindAllSubmatch(src, -1) {
				laws = append(laws, filepath.ToSlash(rel)+"\t"+string(match[1]))
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	sort.Strings(laws)
	return laws, nil
}

func readLawBaseline(path string) ([]string, error) {
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var laws []string
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(line) != "" {
			laws = append(laws, line)
		}
	}
	sort.Strings(laws)
	return laws, nil
}

func writeLawBaseline(path string, laws []string) error {
	body := ""
	if len(laws) > 0 {
		body = strings.Join(laws, "\n") + "\n"
	}
	return os.WriteFile(path, []byte(body), 0o644)
}

func compareLawRatchet(found, baseline []string) (removed, unprotected []string) {
	have := map[string]bool{}
	for _, law := range found {
		have[law] = true
	}
	kept := map[string]bool{}
	for _, law := range baseline {
		kept[law] = true
		if !have[law] {
			removed = append(removed, law)
		}
	}
	for _, law := range found {
		if !kept[law] {
			unprotected = append(unprotected, law)
		}
	}
	return removed, unprotected
}

func TestLawRatchet(t *testing.T) {
	root := clockGuardRepoRoot(t)
	found, err := scanLawDeclarations(root, "cmd", "internal")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "internal", "arch", lawRatchetBaseline)
	baseline, err := readLawBaseline(path)
	if err != nil {
		t.Fatalf("read law floor: %v", err)
	}
	removed, unprotected := compareLawRatchet(found, baseline)
	t.Logf("laws=%d protected=%d", len(found), len(baseline))
	if os.Getenv(lawRatchetUpdateEnv) == "1" {
		if len(removed) > 0 && os.Getenv(lawRatchetRemoveEnv) != "1" {
			t.Fatalf("refusing to update the law floor: %d law(s) disappeared. A law is removed only on purpose, with %s=1 and the reason in the commit message.\n  %s", len(removed), lawRatchetRemoveEnv, clipList(removed))
		}
		if err := writeLawBaseline(path, found); err != nil {
			t.Fatal(err)
		}
		return
	}
	var problems []string
	if len(removed) > 0 {
		problems = append(problems, fmt.Sprintf("%d law(s) DISAPPEARED. A law states what must hold for every input; fix the code, not the law.\n  %s", len(removed), clipList(removed)))
	}
	if len(unprotected) > 0 {
		problems = append(problems, fmt.Sprintf("%d new law(s) are not protected yet. Add them to the floor in the same commit: %s\n  %s", len(unprotected), lawRatchetUpdateCmd, clipList(unprotected)))
	}
	if len(problems) > 0 {
		t.Fatal(strings.Join(problems, "\n"))
	}
}

func TestLawRatchetCompare(t *testing.T) {
	baseline := []string{"internal/a\tTestLaw_Kept", "internal/a\tTestLaw_Gone"}
	found := []string{"internal/a\tTestLaw_Kept", "internal/b\tFuzzLaw_New"}
	removed, unprotected := compareLawRatchet(found, baseline)
	if got, want := strings.Join(removed, ","), "internal/a\tTestLaw_Gone"; got != want {
		t.Errorf("removed = %q, want %q", got, want)
	}
	if got, want := strings.Join(unprotected, ","), "internal/b\tFuzzLaw_New"; got != want {
		t.Errorf("unprotected = %q, want %q", got, want)
	}
}

func TestLawRatchetScanFindsOnlyTopLevelLawTests(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "internal", "sample")
	if err := os.MkdirAll(filepath.Join(dir, "testdata"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		filepath.Join(dir, "sample_law_test.go"):          "package sample\n\nfunc TestLaw_Subject_Property(t *testing.T) {}\n\nfunc FuzzLaw_Subject_Roundtrip(f *testing.F) {}\n\nfunc TestOrdinary(t *testing.T) {}\n\n\tfunc TestLaw_Indented(t *testing.T) {}\n",
		filepath.Join(dir, "sample.go"):                   "package sample\n\nfunc TestLaw_NotATestFile() {}\n",
		filepath.Join(dir, "testdata", "old_law_test.go"): "package sample\n\nfunc TestLaw_Fixture(t *testing.T) {}\n",
	}
	for path, body := range files {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	found, err := scanLawDeclarations(root, "cmd", "internal")
	if err != nil {
		t.Fatal(err)
	}
	want := "internal/sample\tFuzzLaw_Subject_Roundtrip,internal/sample\tTestLaw_Subject_Property"
	if got := strings.Join(found, ","); got != want {
		t.Errorf("found = %q, want %q", got, want)
	}
}

func TestLawRatchetBaselineRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), lawRatchetBaseline)
	missing, err := readLawBaseline(path)
	if err != nil || len(missing) != 0 {
		t.Fatalf("missing floor = %v, %v; want empty and no error", missing, err)
	}
	laws := []string{"internal/a\tTestLaw_One", "internal/b\tTestLaw_Two"}
	if err := writeLawBaseline(path, laws); err != nil {
		t.Fatal(err)
	}
	got, err := readLawBaseline(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != strings.Join(laws, ",") {
		t.Errorf("round trip = %q, want %q", got, laws)
	}
}
