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

type operatorTreeMatcher struct {
	children map[string]bool
	direct   *regexp.Regexp
	joined   *regexp.Regexp
}

const operatorTreeBoundary = `(?:^|[^A-Za-z0-9_.-])`

func operatorTreePattern(children []string) *operatorTreeMatcher {
	if len(children) == 0 {
		return nil
	}
	quoted := make([]string, len(children))
	known := make(map[string]bool, len(children))
	for i, child := range children {
		quoted[i] = regexp.QuoteMeta(child)
		known[child] = true
	}
	alternatives := strings.Join(quoted, "|")
	return &operatorTreeMatcher{
		children: known,
		direct: regexp.MustCompile(operatorTreeBoundary + operatorTreeRoot + `(?:/|\\+)(?:` + alternatives + `)(?:[^A-Za-z0-9_.-]|$)` +
			`|` + operatorTreeBoundary + operatorTreeRoot + `/(?:\.\.\.|\*)` +
			`|["']` + operatorTreeRoot + `["']\s*,\s*["'](?:` + alternatives + `)["']`),
		joined: regexp.MustCompile(`(?:[Jj]oin|resolve)\s*\(.*["']` + operatorTreeRoot + `["']\s*,\s*(?:["']([^"']*)["'])?`),
	}
}

func (m *operatorTreeMatcher) MatchString(line string) bool {
	if m.direct.MatchString(line) {
		return true
	}
	for _, match := range m.joined.FindAllStringSubmatchIndex(line, -1) {
		if match[2] < 0 {
			return true
		}
		if m.children[line[match[2]:match[3]]] {
			return true
		}
	}
	return false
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
	t.Fatalf("%d tracked line(s) outside operator/ name a path inside it. The public tree has no operator/, so this breaks there. Move the file into operator/ with what it needs, or drop the reference:\n  %s", len(refs), strings.Join(lines, "\n  "))
}

func TestOperatorTreeReferenceScanner(t *testing.T) {
	files := map[string]string{
		"operator/samplekit/tool.sh":                 "echo operator/samplekit/tool.sh\n",
		"operator/samplenotes/history.md":            "history\n",
		"docs/public.md":                             "fine line\nsee operator/samplekit/tool.sh for details\n",
		"docs/relative.md":                           "[old](../operator/samplenotes/history.md)\n",
		"cmd/tool/main.go":                           "p := filepath.Join(root, \"operator\", \"samplekit\", \"tool.sh\")\n",
		"cmd/tool/import.go":                         "import _ \"compound/operator/samplekit\"\n",
		"cmd/tool/joinvar.go":                        "p := filepath.Join(root, \"operator\", sub)\n",
		"cmd/tool/joinwrap.go":                       "p := filepath.Join(root, \"operator\",\n",
		"scripts/join.py":                            "p = os.path.join(ROOT, '" + operatorTreeRoot + "', name)\n",
		"scripts/parts.py":                           "parts = ['operator', 'samplenotes']\n",
		"scripts/vet.sh":                             "go vet " + operatorTreeRoot + "/...\n",
		"scripts/test.sh":                            "go test ./" + operatorTreeRoot + "/...\n",
		"scripts/copy.sh":                            "cp -R " + operatorTreeRoot + "/* dest\n",
		"docs/windows.md":                            "run C:\\repo\\operator\\samplekit\\tool.ps1\n",
		"internal/home/catalog.go":                   "operator/return-queue.jsonl and operator/agent and git@example.com:operator/example.git\n",
		"internal/notice/queue.go":                   "return filepath.Join(homePath, \"operator\", \"return-queue.jsonl\")\nreturn filepath.Join(home, 'operator', 'agent')\n",
		"internal/work/actor.go":                     "Actor: \"operator\",\nw := Input{Owner: \"operator\", Done: true}\nargs := []string{\"--by\", \"operator\", \"--json\"}\n",
		"docs/prose.md":                              "the folder `operator/`, which the public copy never receives\n",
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
	want := []string{
		"cmd/tool/import.go:1",
		"cmd/tool/joinvar.go:1",
		"cmd/tool/joinwrap.go:1",
		"cmd/tool/main.go:1",
		"docs/public.md:2",
		"docs/relative.md:1",
		"docs/windows.md:1",
		"internal/arch/comment-ratchet-baseline.tsv:1",
		"scripts/copy.sh:1",
		"scripts/join.py:1",
		"scripts/parts.py:1",
		"scripts/test.sh:1",
		"scripts/vet.sh:1",
	}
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
