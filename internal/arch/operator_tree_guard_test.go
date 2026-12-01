package arch

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

const operatorTreeRoot = "operator"

var operatorTreeGuardedReaders = map[string]string{
	"internal/arch/comment-ratchet-baseline.tsv": "comment ceilings are keyed by tracked path and compareCommentRatchet skips a row whose file is not tracked (TestCommentRatchetCompare), so the public tree without operator/ still passes",
}

type operatorTreeReference struct {
	File string
	Line int
	Text string
}

func operatorTreeChildren(tracked []string) []string {
	seen := map[string]bool{}
	for _, rel := range tracked {
		rest, ok := strings.CutPrefix(filepath.ToSlash(rel), operatorTreeRoot+"/")
		if !ok || rest == "" {
			continue
		}
		child, _, _ := strings.Cut(rest, "/")
		seen[child] = true
	}
	children := make([]string, 0, len(seen))
	for child := range seen {
		children = append(children, child)
	}
	sort.Strings(children)
	return children
}

func operatorTreePattern(children []string) *regexp.Regexp {
	if len(children) == 0 {
		return nil
	}
	quoted := make([]string, len(children))
	for i, child := range children {
		quoted[i] = regexp.QuoteMeta(child)
	}
	alternatives := strings.Join(quoted, "|")
	return regexp.MustCompile(`(?:^|[^A-Za-z0-9_.-])` + operatorTreeRoot + `/(?:` + alternatives + `)(?:[^A-Za-z0-9_.-]|$)` +
		`|"` + operatorTreeRoot + `"\s*,\s*"(?:` + alternatives + `)"`)
}

func operatorTreeReferences(tracked []string, read func(string) ([]byte, error)) ([]operatorTreeReference, error) {
	pattern := operatorTreePattern(operatorTreeChildren(tracked))
	if pattern == nil {
		return nil, nil
	}
	var refs []operatorTreeReference
	for _, rel := range tracked {
		slashed := filepath.ToSlash(rel)
		if strings.HasPrefix(slashed, operatorTreeRoot+"/") {
			continue
		}
		if _, guarded := operatorTreeGuardedReaders[slashed]; guarded {
			continue
		}
		body, err := read(rel)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, fmt.Errorf("%s: %w", rel, err)
		}
		if bytes.IndexByte(body, 0) >= 0 {
			continue
		}
		for i, line := range strings.Split(string(body), "\n") {
			if pattern.MatchString(line) {
				refs = append(refs, operatorTreeReference{File: slashed, Line: i + 1, Text: strings.TrimSpace(line)})
			}
		}
	}
	return refs, nil
}

func TestPublicTreeDoesNotReachIntoOperatorTree(t *testing.T) {
	root := clockGuardRepoRoot(t)
	tracked, err := gitTrackedFiles(root)
	if err != nil {
		t.Skipf("operator tree guard needs a git checkout to enumerate tracked files: %v", err)
	}
	refs, err := operatorTreeReferences(tracked, func(rel string) ([]byte, error) {
		return os.ReadFile(filepath.Join(root, rel))
	})
	if err != nil {
		t.Fatal(err)
	}
	for rel := range operatorTreeGuardedReaders {
		found := false
		for _, file := range tracked {
			if filepath.ToSlash(file) == rel {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("guarded reader %s is not tracked any more; remove it from operatorTreeGuardedReaders", rel)
		}
	}
	if len(refs) == 0 {
		return
	}
	lines := make([]string, 0, len(refs))
	for _, ref := range refs {
		text := ref.Text
		if len(text) > 160 {
			text = text[:160] + "..."
		}
		lines = append(lines, fmt.Sprintf("%s:%d: %s", ref.File, ref.Line, text))
	}
	t.Fatalf("%d tracked line(s) outside operator/ name a path inside it. The public tree has no operator/, so this breaks there. Move the file into operator/ with what it needs, drop the reference, or, for a reader that already tolerates the folder being absent, add it to operatorTreeGuardedReaders with the reason:\n  %s", len(refs), strings.Join(lines, "\n  "))
}

func TestOperatorTreeReferenceScanner(t *testing.T) {
	files := map[string]string{
		"operator/samplekit/tool.sh":                 "echo operator/samplekit/tool.sh\n",
		"operator/samplenotes/history.md":            "history\n",
		"docs/public.md":                             "fine line\nsee operator/samplekit/tool.sh for details\n",
		"docs/relative.md":                           "[old](../operator/samplenotes/history.md)\n",
		"cmd/tool/main.go":                           "p := filepath.Join(root, \"operator\", \"samplekit\", \"tool.sh\")\n",
		"cmd/tool/import.go":                         "import _ \"compound/operator/samplekit\"\n",
		"internal/home/catalog.go":                   "operator/return-queue.jsonl and operator/agent and git@example.com:operator/example.git\n",
		"docs/word.md":                               "the operator/samplekit-like name operator/samplekitfoo stays legal\n",
		"internal/arch/comment-ratchet-baseline.tsv": "operator/samplekit/tool.sh\t1\n",
		"docs/binary.bin":                            "operator/samplekit/tool.sh\x00\n",
	}
	tracked := make([]string, 0, len(files))
	for rel := range files {
		tracked = append(tracked, rel)
	}
	sort.Strings(tracked)
	if got, want := strings.Join(operatorTreeChildren(tracked), ","), "samplekit,samplenotes"; got != want {
		t.Fatalf("children = %q, want %q", got, want)
	}
	refs, err := operatorTreeReferences(tracked, func(rel string) ([]byte, error) { return []byte(files[rel]), nil })
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, ref := range refs {
		got = append(got, fmt.Sprintf("%s:%d", ref.File, ref.Line))
	}
	want := []string{"cmd/tool/import.go:1", "cmd/tool/main.go:1", "docs/public.md:2", "docs/relative.md:1"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("references = %v, want %v", got, want)
	}
	none, err := operatorTreeReferences([]string{"docs/public.md"}, func(string) ([]byte, error) {
		return []byte("see operator/samplekit/tool.sh\n"), nil
	})
	if err != nil || len(none) != 0 {
		t.Fatalf("a tree without operator/ has nothing to guard, got %v, %v", none, err)
	}
}
