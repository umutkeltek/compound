package hookplan

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
)

// Tests from review rev-d2. Each one was RED on 4f1da5e3a and proves a defect that is fixed.

func revd2Kit() fstest.MapFS {
	return fstest.MapFS{
		"kit/alpha/SKILL.md":   {Data: []byte("---\nname: alpha\ndescription: a\n---\nv1\n")},
		"kit/alpha/sub/one.md": {Data: []byte("one\n")},
		"kit/alpha/sub/two.md": {Data: []byte("two\n")},
		"other/beta/SKILL.md":  {Data: []byte("---\nname: beta\ndescription: b\n---\nv1\n")},
		"other/beta/sub/b.md":  {Data: []byte("b\n")},
	}
}

func manifestForTest(t *testing.T, dir string) skillsManifest {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	manifest, err := loadSkillsManifest(skillsTarget{root: root, dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	return manifest
}

func ownsSkillForTest(manifest skillsManifest, bundle, skill string) bool {
	for _, entry := range manifest.Files {
		if entry.Bundle == bundle && entry.Skill == skill && !entry.Pending {
			return true
		}
	}
	return false
}

// R1: remove follows a symlinked subfolder and deletes files outside the skills folder.
func TestRevD2RemoveDeletesOutsideThroughSymlinkedSubfolder(t *testing.T) {
	set := skillsSetting{bundles: revd2Kit(), offered: []string{"kit", "other"}, userHome: t.TempDir()}
	dir := filepath.Join(t.TempDir(), "skills")
	if code, out, _ := runSkillsForTest(t, set, "install", "kit", "--dir", dir); code != 0 {
		t.Fatalf("install: %s", out)
	}
	outside := filepath.Join(t.TempDir(), "my-shared-folder")
	writeFileForTest(t, filepath.Join(outside, "one.md"), "one\n") // the user's own copy, same bytes
	if err := os.RemoveAll(filepath.Join(dir, "alpha", "sub")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "alpha", "sub")); err != nil {
		t.Fatal(err)
	}
	runSkillsForTest(t, set, "remove", "kit", "--dir", dir)
	if _, err := os.Stat(filepath.Join(outside, "one.md")); err != nil {
		t.Fatalf("remove deleted a file outside the skills folder: %v", err)
	}
}

// R2: install follows a symlinked subfolder and writes files outside the skills folder.
func TestRevD2InstallWritesOutsideThroughSymlinkedSubfolder(t *testing.T) {
	set := skillsSetting{bundles: revd2Kit(), offered: []string{"kit", "other"}, userHome: t.TempDir()}
	dir := filepath.Join(t.TempDir(), "skills")
	if code, out, _ := runSkillsForTest(t, set, "install", "kit", "--dir", dir); code != 0 {
		t.Fatalf("install: %s", out)
	}
	outside := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(dir, "alpha", "sub")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "alpha", "sub")); err != nil {
		t.Fatal(err)
	}
	runSkillsForTest(t, set, "install", "kit", "--dir", dir)
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("install wrote %d files outside the skills folder", len(entries))
	}
}

// R3: two installs at once: one bundle's manifest entries are lost, its files are stranded.
func TestRevD2ConcurrentInstallsKeepBothBundlesInTheManifest(t *testing.T) {
	for i := 0; i < 20; i++ {
		set := skillsSetting{bundles: revd2Kit(), offered: []string{"kit", "other"}, userHome: t.TempDir()}
		dir := filepath.Join(t.TempDir(), "skills")
		var wg sync.WaitGroup
		for _, b := range []string{"kit", "other"} {
			wg.Add(1)
			go func(b string) { defer wg.Done(); runSkillsForTest(t, set, "install", b, "--dir", dir) }(b)
		}
		wg.Wait()
		m := manifestForTest(t, dir)
		if !ownsSkillForTest(m, "kit", "alpha") || !ownsSkillForTest(m, "other", "beta") {
			t.Fatalf("run %d: a concurrent install lost the other bundle's manifest entries: %d entries", i, len(m.Files))
		}
	}
}

// R4: --dir= (empty, = form) silently falls back to the Claude Code folder.
func TestRevD2EmptyDirEqualsFormIsRefused(t *testing.T) {
	set := skillsSetting{bundles: revd2Kit(), offered: []string{"kit"}, userHome: t.TempDir()}
	code, _, _ := runSkillsForTest(t, set, "install", "kit", "--dir=")
	if code != 2 {
		t.Fatalf("--dir= exit %d, want 2", code)
	}
	if _, err := os.Stat(filepath.Join(set.userHome, ".claude")); err == nil {
		t.Fatal("--dir= wrote into the Claude Code folder")
	}
}

// R5 (as reviewed it deleted the whole manifest, which no interruption leaves now) is replaced by
// TestSkillsInstallStoppedAtEveryStepCanBeFinishedOrRemoved: the intent is saved before each write.

// R6: remove says "removed" for a skill whose SKILL.md it kept, so the agent still loads it.
func TestRevD2RemoveDoesNotCallAKeptSkillRemoved(t *testing.T) {
	set := skillsSetting{bundles: revd2Kit(), offered: []string{"kit"}, userHome: t.TempDir()}
	dir := filepath.Join(t.TempDir(), "skills")
	runSkillsForTest(t, set, "install", "kit", "--dir", dir)
	writeFileForTest(t, filepath.Join(dir, "alpha", "SKILL.md"), "my edit\n")
	_, out, _ := runSkillsForTest(t, set, "remove", "kit", "--dir", dir)
	if strings.Contains(out, "  removed    alpha") {
		t.Fatalf("remove reports alpha removed while its SKILL.md stays:\n%s", out)
	}
}
