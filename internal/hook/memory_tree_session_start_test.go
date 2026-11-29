package hook

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func treeHome(t *testing.T, withTree bool) (home, notes string) {
	t.Helper()
	root := t.TempDir()
	home, notes = filepath.Join(root, "home"), filepath.Join(root, "notes")
	for _, dir := range []string{filepath.Join(home, "config"), notes} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{
		filepath.Join(home, "config", "memory-notes.yaml"): "dirs:\n  - " + notes + "\n",
		filepath.Join(notes, "disk-full-20261101.md"):      "---\nname: disk-full-20261101\ndescription: the disk was full\n---\nbody\n",
	}
	if withTree {
		files[filepath.Join(home, "config", "memory-tree.yaml")] = "branches:\n  - {name: Machine, slug: machine}\nrules:\n  - {place: Machine/Disk, words: [disk]}\n"
	}
	for path, body := range files {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return home, notes
}

func TestLiveSessionStartRebuildsTheMemoryTreeForEveryHarness(t *testing.T) {
	for _, harness := range []string{"claude_code", "codex"} {
		home, notes := treeHome(t, true)
		deps := baseDeps()
		deps.HomePath = home
		res, err := Run(Fixture{Hook: "session-start", Harness: harness, Cwd: "/repo/productX", RepoKind: "product", Live: true}, deps, fixedNow)
		if err != nil {
			t.Fatal(err)
		}
		root := filepath.Join(notes, "MEMORY.md")
		if !strings.Contains(res.ContextOutput, "Memory is one tree: `"+root+"`") {
			t.Fatalf("%s: session start must name the tree root, got %q", harness, res.ContextOutput)
		}
		data, err := os.ReadFile(root)
		if err != nil || !strings.Contains(string(data), "[Machine](_tree/machine.md)") {
			t.Fatalf("%s: session start must build the root: err=%v body=%q", harness, err, data)
		}
		if len(res.ContextOutput) > SessionStartMaxBytes {
			t.Fatalf("%s: start text is %d bytes, cap %d", harness, len(res.ContextOutput), SessionStartMaxBytes)
		}
	}
}

func TestLiveSessionStartWithoutTreeConfigWritesNothing(t *testing.T) {
	home, notes := treeHome(t, false)
	deps := baseDeps()
	deps.HomePath = home
	res, err := Run(Fixture{Hook: "session-start", Harness: "codex", Cwd: "/repo/productX", RepoKind: "product", Live: true}, deps, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.ContextOutput, "Memory is one tree") {
		t.Fatalf("no tree config must serve no tree line, got %q", res.ContextOutput)
	}
	if _, err := os.Stat(filepath.Join(notes, "MEMORY.md")); err == nil {
		t.Fatal("no tree config must write no root")
	}
}
