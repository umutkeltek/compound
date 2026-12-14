package contract

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type treeFixture struct {
	home, notes string
}

func newTreeFixture(t *testing.T, treeYAML string) treeFixture {
	t.Helper()
	root := t.TempDir()
	f := treeFixture{home: filepath.Join(root, "home"), notes: filepath.Join(root, "notes")}
	for _, dir := range []string{filepath.Join(f.home, "config"), f.notes} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeTreeFile(t, filepath.Join(f.home, "config", "memory-notes.yaml"), "dirs:\n  - "+f.notes+"\n")
	if treeYAML != "" {
		writeTreeFile(t, filepath.Join(f.home, "config", "memory-tree.yaml"), treeYAML)
	}
	return f
}

func writeTreeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (f treeFixture) note(t *testing.T, file, description, extra string) {
	t.Helper()
	body := "---\nname: " + strings.TrimSuffix(file, ".md") + "\ndescription: " + description + "\n" + extra + "metadata:\n  type: project\n---\n\nBody of " + file + ".\n"
	writeTreeFile(t, filepath.Join(f.notes, file), body)
}

func (f treeFixture) read(t *testing.T, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.notes, rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

const treeTestConfig = `
root_bytes: 12000
newest: 3
skip_prefixes: ["index-"]
branches:
  - {name: Apps, slug: apps, about: "Each app."}
  - {name: Releases, slug: releases, about: "Sending builds."}
  - {name: Machine, slug: machine}
rules:
  - {place: "Apps/Alpha", words: ["alpha"]}
  - {place: "Releases/Sending", words: ["release*", "submit"]}
  - {place: "Machine/Disk", words: ["disk"]}
places:
  pinned-by-place.md: "Machine/Placed"
  wrong-branch.md: "Nowhere/Lost"
titles:
  disk-full-20261101.md: "Disk full 11-01"
pinned: [disk-full-20261101.md]
`

func TestMemoryTreePlacesNotesInOrderFrontMatterPlaceNameDescription(t *testing.T) {
	f := newTreeFixture(t, treeTestConfig)
	f.note(t, "release-alpha-20261102.md", "release notes", "branch: Apps/Front\n")
	f.note(t, "pinned-by-place.md", "mentions alpha and disk", "")
	f.note(t, "release-gotchas-20261103.md", "the alpha app release", "")
	f.note(t, "plain-words-20261104.md", "a disk filled up", "")
	f.note(t, "wrong-branch.md", "nothing", "")
	f.note(t, "nothing-matches.md", "no rule word here", "")
	f.note(t, "disk-full-20261101.md", "the disk was full", "")
	writeTreeFile(t, filepath.Join(f.notes, "index-old.md"), "# old hand index\n- [x](plain-words-20261104.md)\n")

	cfg, ok, err := LoadMemoryTreeConfig(f.home)
	if err != nil || !ok {
		t.Fatalf("config: ok=%v err=%v", ok, err)
	}
	notes, problems := ReadMemoryTreeNotes(f.notes, cfg)
	got := map[string]string{}
	for _, n := range notes {
		got[n.File] = n.Branch + "/" + n.Topic + " by " + n.PlacedBy
	}
	want := map[string]string{
		"release-alpha-20261102.md":   "Apps/Front by front matter",
		"pinned-by-place.md":          "Machine/Placed by place",
		"release-gotchas-20261103.md": "Releases/Sending by rule",
		"plain-words-20261104.md":     "Machine/Disk by rule",
		"wrong-branch.md":             "Unsorted/Unsorted by none",
		"nothing-matches.md":          "Unsorted/Unsorted by none",
		"disk-full-20261101.md":       "Machine/Disk by rule",
	}
	if len(got) != len(want) {
		t.Fatalf("notes read = %v, want %d (the old hand index is not a note)", got, len(want))
	}
	for file, w := range want {
		if got[file] != w {
			t.Errorf("%s placed %q, want %q", file, got[file], w)
		}
	}
	if !strings.Contains(strings.Join(problems, "\n"), `wrong-branch.md: branch "Nowhere" is not in the config`) {
		t.Errorf("an unknown branch must be reported, problems=%v", problems)
	}
}

func TestMemoryTreeBuildIsIdempotentAndCheckSeesDrift(t *testing.T) {
	f := newTreeFixture(t, treeTestConfig)
	f.note(t, "alpha-launch-20261105.md", "alpha launch day", "")
	f.note(t, "disk-full-20261101.md", "the disk was full", "")

	first, err := BuildMemoryTree(f.home, MemoryTreeOptions{Write: true})
	if err != nil {
		t.Fatal(err)
	}
	if first.Written == 0 || first.Notes != 2 || !first.Enabled {
		t.Fatalf("first build = %+v", first)
	}
	root := f.read(t, "MEMORY.md")
	page := f.read(t, "_tree/apps.md")

	second, err := BuildMemoryTree(f.home, MemoryTreeOptions{Write: true})
	if err != nil {
		t.Fatal(err)
	}
	if second.Written != 0 || second.Unchanged != len(second.Files) {
		t.Fatalf("second build wrote %d files (unchanged %d of %d); the same notes must give the same bytes", second.Written, second.Unchanged, len(second.Files))
	}
	if f.read(t, "MEMORY.md") != root || f.read(t, "_tree/apps.md") != page {
		t.Fatal("a rebuild changed bytes")
	}

	f.note(t, "release-day-20261106.md", "submit the build", "")
	check, err := BuildMemoryTree(f.home, MemoryTreeOptions{Write: false})
	if err != nil {
		t.Fatal(err)
	}
	changed := 0
	for _, file := range check.Files {
		if file.Changed {
			changed++
		}
	}
	if changed == 0 || check.Written != 0 {
		t.Fatalf("check after a new note: changed=%d written=%d; check must see drift and write nothing", changed, check.Written)
	}
	if f.read(t, "MEMORY.md") != root {
		t.Fatal("check wrote the root")
	}
}

func TestMemoryTreeRootStaysUnderItsByteCapAndKeepsEveryBranch(t *testing.T) {
	f := newTreeFixture(t, strings.Replace(treeTestConfig, "root_bytes: 12000", "root_bytes: 1600", 1))
	long := strings.Repeat("a long description that goes on ", 12)
	for i := 0; i < 300; i++ {
		word := []string{"alpha", "release", "disk"}[i%3]
		f.note(t, fmt.Sprintf("%s-note-%03d-202611%02d.md", word, i, 1+i%28), long, "")
	}
	report, err := BuildMemoryTree(f.home, MemoryTreeOptions{Write: true})
	if err != nil {
		t.Fatal(err)
	}
	root := f.read(t, "MEMORY.md")
	if len(root) > 1600 || report.RootBytes > 1600 {
		t.Fatalf("root is %d bytes, cap 1600", len(root))
	}
	for _, branch := range []string{"[Apps](_tree/apps.md)", "[Releases](_tree/releases.md)", "[Machine](_tree/machine.md)"} {
		if !strings.Contains(root, branch) {
			t.Errorf("root lost branch %s under the cap:\n%s", branch, root)
		}
	}
	if !strings.HasPrefix(root, memoryTreeMarker) {
		t.Error("root must start with the generated marker")
	}
}

func TestMemoryTreeSplitsABigTopicIntoItsOwnPage(t *testing.T) {
	f := newTreeFixture(t, treeTestConfig)
	for i := 0; i < memoryTreeTopicSplit+3; i++ {
		f.note(t, fmt.Sprintf("alpha-%02d-202611%02d.md", i, 1+i), "alpha note", "")
	}
	if _, err := BuildMemoryTree(f.home, MemoryTreeOptions{Write: true}); err != nil {
		t.Fatal(err)
	}
	branch := f.read(t, "_tree/apps.md")
	topic := f.read(t, "_tree/apps--alpha.md")
	if got := strings.Count(branch, "\n- ["); got != memoryTreeTopicNewest {
		t.Errorf("branch page lists %d notes of the big topic, want its %d newest", got, memoryTreeTopicNewest)
	}
	if !strings.Contains(branch, "(apps--alpha.md)") {
		t.Error("branch page must link the topic page")
	}
	if got := strings.Count(topic, "\n- ["); got != memoryTreeTopicSplit+3 {
		t.Errorf("topic page lists %d notes, want all %d", got, memoryTreeTopicSplit+3)
	}
}

func TestMemoryTreeNeverLosesAHandWrittenRoot(t *testing.T) {
	f := newTreeFixture(t, treeTestConfig)
	f.note(t, "disk-full-20261101.md", "the disk was full", "")
	hand := "# my index\n- [Disk full](disk-full-20261101.md) — a note that exists\n- `SomeRule` — a line with no note behind it\n- [Gone](gone.md) — points to a missing note\n"
	writeTreeFile(t, filepath.Join(f.notes, "MEMORY.md"), hand)

	report, err := BuildMemoryTree(f.home, MemoryTreeOptions{Write: true})
	if err != nil {
		t.Fatal(err)
	}
	if f.read(t, "MEMORY.md") != hand {
		t.Fatal("a hand-written root was replaced without --adopt")
	}
	if !strings.Contains(strings.Join(report.Problems, "\n"), "is hand-written") {
		t.Errorf("the refusal must be reported: %v", report.Problems)
	}

	if _, err := BuildMemoryTree(f.home, MemoryTreeOptions{Write: true, Adopt: true}); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(f.read(t, "MEMORY.md"), memoryTreeMarker) {
		t.Fatal("--adopt did not install the generated root")
	}
	before, _ := filepath.Glob(filepath.Join(f.notes, "_tree", "_before", "MEMORY-*.md"))
	if len(before) != 1 {
		t.Fatalf("kept copies = %v, want one", before)
	}
	if data, _ := os.ReadFile(before[0]); !bytes.Equal(data, []byte(hand)) {
		t.Fatal("the kept copy differs from the hand-written root")
	}
	kept := f.read(t, "_tree/_hand-lines.md")
	if !strings.Contains(kept, "- `SomeRule` — a line with no note behind it") || !strings.Contains(kept, "- [Gone](gone.md)") {
		t.Errorf("lines with no note behind them must be kept:\n%s", kept)
	}
	if strings.Contains(kept, "disk-full-20261101.md") {
		t.Errorf("a line whose note exists is carried by the tree, not kept:\n%s", kept)
	}

	root := f.read(t, "MEMORY.md")
	writeTreeFile(t, filepath.Join(f.notes, "MEMORY.md"), root+"- a fact an agent typed here\n")
	for i := 0; i < 2; i++ {
		if _, err := BuildMemoryTree(f.home, MemoryTreeOptions{Write: true}); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Count(f.read(t, "_tree/_hand-lines.md"), "- a fact an agent typed here"); got != 1 {
		t.Errorf("hand-added line kept %d times, want 1", got)
	}
}

func TestMemoryTreeLeavesAStalePageAndIsOffWithoutConfig(t *testing.T) {
	f := newTreeFixture(t, treeTestConfig)
	f.note(t, "disk-full-20261101.md", "the disk was full", "")
	stale := filepath.Join(f.notes, "_tree", "old-branch.md")
	if err := os.MkdirAll(filepath.Dir(stale), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTreeFile(t, stale, "# old\n")
	report, err := BuildMemoryTree(f.home, MemoryTreeOptions{Write: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); err != nil {
		t.Fatal("a page no longer built must stay")
	}
	if !strings.Contains(strings.Join(report.Problems, "\n"), "old-branch.md") {
		t.Errorf("the stale page must be reported: %v", report.Problems)
	}

	off := newTreeFixture(t, "")
	off.note(t, "disk-full-20261101.md", "the disk was full", "")
	r, err := BuildMemoryTree(off.home, MemoryTreeOptions{Write: true})
	if err != nil || r.Enabled || r.Written != 0 {
		t.Fatalf("without config: %+v err=%v", r, err)
	}
	if _, err := os.Stat(filepath.Join(off.notes, "MEMORY.md")); err == nil {
		t.Fatal("without config nothing may be written")
	}
}

func TestMemoryTreeFindSaysWhereANoteSits(t *testing.T) {
	f := newTreeFixture(t, treeTestConfig)
	f.note(t, "disk-full-20261101.md", "the disk was full on the home server", "")
	f.note(t, "alpha-launch-20261105.md", "alpha launch day", "")
	hits, _, err := FindMemoryTree(f.home, "home server disk", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) == 0 || hits[0].Title != "Disk full 11-01" || hits[0].Branch != "Machine" || hits[0].Topic != "Disk" {
		t.Fatalf("hits = %+v", hits)
	}
}

func TestMemoryTreeReadsEachNoteHeadIntoItsOwnNote(t *testing.T) {
	f := newTreeFixture(t, treeTestConfig)
	for i := 0; i < 3*noteHeadReaders+5; i++ {
		f.note(t, fmt.Sprintf("note-%03d.md", i), fmt.Sprintf("description number %03d", i), fmt.Sprintf("modified: 2026-11-%02d\n", 1+i%28))
	}
	writeTreeFile(t, filepath.Join(f.notes, "torn-20261105.md"), "---\nname: torn\ndescription: cut")
	writeTreeFile(t, filepath.Join(f.notes, "no-front-matter.md"), "just text\n")
	if err := os.Symlink(filepath.Join(f.notes, "missing-target.md"), filepath.Join(f.notes, "dangling-20261106.md")); err != nil {
		t.Fatal(err)
	}
	cfg, ok, err := LoadMemoryTreeConfig(f.home)
	if err != nil || !ok {
		t.Fatalf("config: ok=%v err=%v", ok, err)
	}
	notes, problems := ReadMemoryTreeNotes(f.notes, cfg)
	if len(problems) != 0 {
		t.Fatalf("problems: %v", problems)
	}
	if len(notes) != 3*noteHeadReaders+8 {
		t.Fatalf("got %d notes", len(notes))
	}
	for i, n := range notes {
		if i > 0 && notes[i-1].File >= n.File {
			t.Fatalf("notes out of order at %d: %s then %s", i, notes[i-1].File, n.File)
		}
		h := readNoteHead(filepath.Join(f.notes, n.File))
		if n.Line != oneLine(h.description) || n.body != h.body || n.Kind != h.kind {
			t.Fatalf("%s got the head of another note: line %q body %q", n.File, n.Line, n.body)
		}
		if strings.HasPrefix(n.File, "note-") && n.Line != "description number "+strings.TrimSuffix(strings.TrimPrefix(n.File, "note-"), ".md") {
			t.Fatalf("%s has line %q", n.File, n.Line)
		}
	}
	byFile := map[string]MemoryTreeNote{}
	for _, n := range notes {
		byFile[n.File] = n
	}
	if n := byFile["torn-20261105.md"]; n.Line != "cut" || n.Title != "Torn 20261105" || n.Date.Format("2006-01-02") != "2026-11-05" {
		t.Fatalf("torn note: %+v", n)
	}
	if n := byFile["dangling-20261106.md"]; n.Line != "" || n.Date.Format("2006-01-02") != "2026-11-06" {
		t.Fatalf("dangling note: %+v", n)
	}
	if n := byFile["no-front-matter.md"]; n.Line != "" || n.Date.IsZero() {
		t.Fatalf("note without front matter: %+v", n)
	}
}

func TestMemoryTreeCapKeepsTheFirstNotesAndReportsTheCapLast(t *testing.T) {
	f := newTreeFixture(t, treeTestConfig)
	for i := 0; i <= memoryNotesMaxFiles; i++ {
		writeTreeFile(t, filepath.Join(f.notes, fmt.Sprintf("n%05d.md", i)), "")
	}
	writeTreeFile(t, filepath.Join(f.notes, "a-lost.md"), "---\nname: a-lost\ndescription: x\nbranch: Nowhere/Lost\n---\n")
	cfg, _, err := LoadMemoryTreeConfig(f.home)
	if err != nil {
		t.Fatal(err)
	}
	notes, problems := ReadMemoryTreeNotes(f.notes, cfg)
	if len(notes) != memoryNotesMaxFiles {
		t.Fatalf("got %d notes, want %d", len(notes), memoryNotesMaxFiles)
	}
	if notes[0].File != "a-lost.md" || notes[len(notes)-1].File != fmt.Sprintf("n%05d.md", memoryNotesMaxFiles-2) {
		t.Fatalf("kept %s .. %s", notes[0].File, notes[len(notes)-1].File)
	}
	want := []string{
		`a-lost.md: branch "Nowhere" is not in the config; shown under Unsorted`,
		fmt.Sprintf("more than %d notes; the rest are left out", memoryNotesMaxFiles),
	}
	if strings.Join(problems, "\n") != strings.Join(want, "\n") {
		t.Fatalf("problems:\n%s", strings.Join(problems, "\n"))
	}
}

func BenchmarkReadMemoryTreeNotes(b *testing.B) {
	root := b.TempDir()
	for i := 0; i < 1200; i++ {
		body := fmt.Sprintf("---\nname: note-%04d\ndescription: a note about release %d and disk\nmodified: 2026-11-%02d\n---\n\nBody with [[note-%04d]] link.\n", i, i, 1+i%28, (i+1)%1200)
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("note-%04d.md", i)), []byte(body), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	cfg := MemoryTreeConfig{RootFile: "MEMORY.md", Dir: "_tree"}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if notes, _ := ReadMemoryTreeNotes(root, cfg); len(notes) != 1200 {
			b.Fatalf("got %d notes", len(notes))
		}
	}
}
