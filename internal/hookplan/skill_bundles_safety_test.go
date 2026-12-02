package hookplan

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"
	"time"
)

func kitSetting(t *testing.T, bundles fstest.MapFS) skillsSetting {
	t.Helper()
	return skillsSetting{bundles: bundles, offered: []string{"kit", "other"}, userHome: t.TempDir()}
}

func treeForTest(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if rel == "." {
			return nil
		}
		kind := "file"
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			kind = "link"
		case d.IsDir():
			kind = "dir"
		}
		out = append(out, filepath.ToSlash(rel)+" "+kind)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

func TestSkillsLinkInAMiddleFolderStopsInstallAndRemove(t *testing.T) {
	set := kitSetting(t, revd2Kit())
	dir := filepath.Join(t.TempDir(), "skills")
	if code, out, _ := runSkillsForTest(t, set, "install", "kit", "--dir", dir); code != 0 {
		t.Fatalf("install: %s", out)
	}
	for _, place := range []string{"outside", "inside"} {
		var elsewhere string
		if place == "outside" {
			elsewhere = filepath.Join(t.TempDir(), "mine")
		} else {
			elsewhere = filepath.Join(dir, "my-own-folder")
		}
		writeFileForTest(t, filepath.Join(elsewhere, "one.md"), "one\n")
		link := filepath.Join(dir, "alpha", "sub")
		if err := os.RemoveAll(link); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(elsewhere, link); err != nil {
			t.Fatal(err)
		}
		before := treeForTest(t, elsewhere)

		code, out, _ := runSkillsForTest(t, set, "remove", "kit", "--dir", dir)
		if code != 0 || !strings.Contains(out, "  skipped    alpha: "+link+" is a link or a file you put there; Compound touched nothing in this skill\n") {
			t.Fatalf("%s: remove exit %d:\n%s", place, code, out)
		}
		if _, err := os.Lstat(link); err != nil {
			t.Fatalf("%s: remove deleted the person's link: %v", place, err)
		}
		if _, err := os.Stat(filepath.Join(dir, "alpha", "SKILL.md")); err != nil {
			t.Fatalf("%s: remove touched alpha although a link sits in it: %v", place, err)
		}
		code, out, _ = runSkillsForTest(t, set, "install", "kit", "--dir", dir)
		if code != 1 || !strings.Contains(out, "  skipped    alpha: "+link+" is a link or a file you put there") {
			t.Fatalf("%s: install exit %d:\n%s", place, code, out)
		}
		if got := treeForTest(t, elsewhere); strings.Join(got, ",") != strings.Join(before, ",") {
			t.Fatalf("%s: the folder behind the link changed: %v -> %v", place, before, got)
		}
		if readFileForTest(t, filepath.Join(elsewhere, "one.md")) != "one\n" {
			t.Fatalf("%s: a file behind the link changed", place)
		}
	}
}

func TestSkillsLinkedSkillFolderIsSkippedOnInstallAndRemove(t *testing.T) {
	set := kitSetting(t, revd2Kit())
	dir := filepath.Join(t.TempDir(), "skills")
	elsewhere := filepath.Join(t.TempDir(), "alpha-copy")
	writeFileForTest(t, filepath.Join(elsewhere, "SKILL.md"), "---\nname: alpha\ndescription: a\n---\nv1\n")
	writeFileForTest(t, filepath.Join(elsewhere, "sub", "one.md"), "one\n")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "alpha")
	if err := os.Symlink(elsewhere, link); err != nil {
		t.Fatal(err)
	}
	before := treeForTest(t, elsewhere)
	code, out, _ := runSkillsForTest(t, set, "install", "kit", "--dir", dir)
	if code != 1 || !strings.Contains(out, "  skipped    alpha: "+link+" is a link you made; Compound touched nothing behind it\n") {
		t.Fatalf("install exit %d:\n%s", code, out)
	}
	if got := treeForTest(t, elsewhere); strings.Join(got, ",") != strings.Join(before, ",") {
		t.Fatalf("install wrote behind a linked skill folder: %v", got)
	}

	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := runSkillsForTest(t, set, "install", "kit", "--dir", dir); code != 0 {
		t.Fatalf("install: %s", out)
	}
	if err := os.RemoveAll(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, link); err != nil {
		t.Fatal(err)
	}
	code, out, _ = runSkillsForTest(t, set, "remove", "kit", "--dir", dir)
	if code != 0 || !strings.Contains(out, "  skipped    alpha: "+link+" is a link you made; Compound touched nothing behind it\n") {
		t.Fatalf("remove exit %d:\n%s", code, out)
	}
	if got := treeForTest(t, elsewhere); strings.Join(got, ",") != strings.Join(before, ",") {
		t.Fatalf("remove deleted behind a linked skill folder: %v", got)
	}
	if _, err := os.Lstat(link); err != nil {
		t.Fatal("remove deleted the person's link")
	}
	code, out, _ = runSkillsForTest(t, set, "install", "kit", "--dir", dir)
	if code != 1 || !strings.Contains(out, "  skipped    alpha: "+link+" is a link you made") {
		t.Fatalf("install over an owned name that is now a link, exit %d:\n%s", code, out)
	}
	if got := treeForTest(t, elsewhere); strings.Join(got, ",") != strings.Join(before, ",") {
		t.Fatalf("install wrote behind a linked skill folder it once made: %v", got)
	}
}

func TestSkillsLinkedTargetFolderIsUsedAsTheRealFolder(t *testing.T) {
	set := kitSetting(t, revd2Kit())
	real := filepath.Join(t.TempDir(), "real-skills")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "skills")
	if err := os.Symlink(real, dir); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := runSkillsForTest(t, set, "install", "kit", "--dir", dir); code != 0 {
		t.Fatalf("install into a linked target folder: %s", out)
	}
	if readFileForTest(t, filepath.Join(real, "alpha", "sub", "one.md")) != "one\n" {
		t.Fatal("install did not write into the real folder")
	}
	if code, out, _ := runSkillsForTest(t, set, "remove", "kit", "--dir", dir); code != 0 || !strings.Contains(out, "  removed    alpha\n") {
		t.Fatalf("remove from a linked target folder exit %d:\n%s", code, out)
	}
	if got := treeForTest(t, real); len(got) != 0 {
		t.Fatalf("remove left %v", got)
	}
	if info, err := os.Lstat(dir); err != nil || info.Mode()&fs.ModeSymlink == 0 {
		t.Fatal("the person's linked target folder is gone")
	}
}

func TestSkillsManifestThatIsNotOursIsRefused(t *testing.T) {
	cases := map[string]string{
		"empty object":   `{}`,
		"null":           `null`,
		"array":          `[]`,
		"other schema":   `{"schema":"someone.else.v1","files":{}}`,
		"no schema":      `{"files":{"alpha/SKILL.md":{"bundle":"kit","skill":"alpha","sha256":"x"}}}`,
		"not json":       `my notes`,
		"string":         `"compound.skills_install.v1"`,
		"schema wrong t": `{"schema":1}`,
	}
	for name, body := range cases {
		for _, action := range []string{"install", "remove"} {
			set := kitSetting(t, revd2Kit())
			dir := filepath.Join(t.TempDir(), "skills")
			manifest := filepath.Join(dir, skillsManifestName)
			writeFileForTest(t, manifest, body)
			code, _, errOut := runSkillsForTest(t, set, action, "kit", "--dir", dir)
			if code != 1 || !strings.Contains(errOut, "is not Compound's list of installed skill files, so Compound changed nothing") {
				t.Fatalf("%s, %s: exit %d, stderr %q", name, action, code, errOut)
			}
			if readFileForTest(t, manifest) != body {
				t.Fatalf("%s, %s: the person's file at the manifest name changed", name, action)
			}
			if got := treeForTest(t, dir); strings.Join(got, ",") != skillsManifestName+" file" {
				t.Fatalf("%s, %s: the folder changed: %v", name, action, got)
			}
		}
	}
	for _, kind := range []string{"folder", "link"} {
		set := kitSetting(t, revd2Kit())
		dir := filepath.Join(t.TempDir(), "skills")
		manifest := filepath.Join(dir, skillsManifestName)
		if kind == "folder" {
			writeFileForTest(t, filepath.Join(manifest, "mine.md"), "mine")
		} else {
			real := filepath.Join(t.TempDir(), "real.json")
			writeFileForTest(t, real, `{"schema":"`+skillsManifestSchema+`","files":{}}`)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(real, manifest); err != nil {
				t.Fatal(err)
			}
		}
		before := treeForTest(t, dir)
		for _, action := range []string{"install", "remove"} {
			code, _, errOut := runSkillsForTest(t, set, action, "kit", "--dir", dir)
			if code != 1 || !strings.Contains(errOut, "is not Compound's list of installed skill files") {
				t.Fatalf("manifest is a %s, %s: exit %d, stderr %q", kind, action, code, errOut)
			}
			if got := treeForTest(t, dir); strings.Join(got, ",") != strings.Join(before, ",") {
				t.Fatalf("manifest is a %s, %s: the folder changed: %v", kind, action, got)
			}
		}
	}
}

func TestSkillsManifestLinesThatDoNotNameABundleFileAreIgnored(t *testing.T) {
	set := kitSetting(t, revd2Kit())
	dir := filepath.Join(t.TempDir(), "skills")
	if code, out, _ := runSkillsForTest(t, set, "install", "kit", "--dir", dir); code != 0 {
		t.Fatalf("install: %s", out)
	}
	keep := map[string]string{
		filepath.Join(dir, "notes", "keep.md"):         "inside the folder, another skill\n",
		filepath.Join(filepath.Dir(dir), "outside.md"): "outside the folder\n",
		filepath.Join(dir, "personal", "notes.md"):     "a skill that is not in the bundle\n",
	}
	for p, body := range keep {
		writeFileForTest(t, p, body)
	}
	sum := func(p string) string { return sha256Hex([]byte(keep[p])) }
	manifest := manifestForTest(t, dir)
	forged := map[string]skillsManifestFile{
		"alpha/../notes/keep.md":                 {Bundle: "kit", Skill: "alpha", SHA256: sum(filepath.Join(dir, "notes", "keep.md"))},
		"alpha/../../outside.md":                 {Bundle: "kit", Skill: "alpha", SHA256: sum(filepath.Join(filepath.Dir(dir), "outside.md"))},
		filepath.Join(filepath.Dir(dir), "x.md"): {Bundle: "kit", Skill: "alpha", SHA256: sum(filepath.Join(filepath.Dir(dir), "outside.md"))},
		"personal/notes.md":                      {Bundle: "kit", Skill: "personal", SHA256: sum(filepath.Join(dir, "personal", "notes.md"))},
		skillsManifestName:                       {Bundle: "kit", Skill: "alpha", SHA256: "x"},
	}
	for rel, entry := range forged {
		manifest.Files[rel] = entry
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveSkillsManifest(skillsTarget{root: root, dir: dir}, manifest); err != nil {
		t.Fatal(err)
	}
	root.Close()
	code, out, errOut := runSkillsForTest(t, set, "remove", "kit", "--dir", dir)
	if code != 0 {
		t.Fatalf("remove exit %d %q:\n%s", code, errOut, out)
	}
	for rel := range forged {
		if !strings.Contains(out, "  ignored    "+rel+": this line of ") {
			t.Fatalf("remove did not report the line %q:\n%s", rel, out)
		}
	}
	for p, body := range keep {
		if readFileForTest(t, p) != body {
			t.Fatalf("remove acted on a manifest line that does not name a bundle file: %s", p)
		}
	}
	if !strings.Contains(out, "  removed    alpha\n") {
		t.Fatalf("the real files must still be removed:\n%s", out)
	}
}

func TestSkillsCleanupRemovesOnlyEmptyFoldersTheInstallMade(t *testing.T) {
	set := kitSetting(t, revd2Kit())
	dir := filepath.Join(t.TempDir(), "skills")
	if code, out, _ := runSkillsForTest(t, set, "install", "kit", "--dir", dir); code != 0 {
		t.Fatalf("install: %s", out)
	}
	mineEmpty := filepath.Join(dir, "alpha", "sub", "my-empty")
	if err := os.MkdirAll(mineEmpty, 0o755); err != nil {
		t.Fatal(err)
	}
	mineNamed := filepath.Join(dir, "alpha", "notes")
	if err := os.MkdirAll(mineNamed, 0o755); err != nil {
		t.Fatal(err)
	}
	dangling := filepath.Join(dir, "alpha", "gone")
	if err := os.Symlink(filepath.Join(t.TempDir(), "nowhere"), dangling); err != nil {
		t.Fatal(err)
	}
	manifest := manifestForTest(t, dir)
	manifest.Files["alpha/notes/missing.md"] = skillsManifestFile{Bundle: "kit", Skill: "alpha", SHA256: "x"}
	manifest.Files["alpha/gone/missing.md"] = skillsManifestFile{Bundle: "kit", Skill: "alpha", SHA256: "x"}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveSkillsManifest(skillsTarget{root: root, dir: dir}, manifest); err != nil {
		t.Fatal(err)
	}
	root.Close()
	code, out, _ := runSkillsForTest(t, set, "remove", "kit", "--dir", dir)
	if code != 0 || !strings.Contains(out, "  skipped    alpha: "+dangling+" is a link or a file you put there") {
		t.Fatalf("remove exit %d:\n%s", code, out)
	}
	if err := os.Remove(dangling); err != nil {
		t.Fatal(err)
	}
	code, out, _ = runSkillsForTest(t, set, "remove", "kit", "--dir", dir)
	if code != 0 || !strings.Contains(out, "  removed    alpha: the folder stays because it holds files Compound did not write\n") {
		t.Fatalf("remove exit %d:\n%s", code, out)
	}
	for _, mine := range []string{mineEmpty, mineNamed} {
		if info, err := os.Lstat(mine); err != nil || !info.IsDir() {
			t.Fatalf("remove deleted the person's empty folder %s", mine)
		}
	}
	if _, err := os.Lstat(filepath.Join(dir, "alpha", "sub", "one.md")); !os.IsNotExist(err) {
		t.Fatal("remove left an installed file")
	}
}

func TestSkillsInstallStoppedAtEveryStepCanBeFinishedOrRemoved(t *testing.T) {
	v1 := revd2Kit()
	v2 := revd2Kit()
	v2["kit/alpha/SKILL.md"] = &fstest.MapFile{Data: []byte("---\nname: alpha\ndescription: a\n---\nv2\n")}
	v2["kit/alpha/sub/two.md"] = &fstest.MapFile{Data: []byte("two v2\n")}
	v2["kit/alpha/deep/er/three.md"] = &fstest.MapFile{Data: []byte("three\n")}
	defer func() { skillsStopHook = nil }()
	for _, upgrade := range []bool{false, true} {
		final := v1
		if upgrade {
			final = v2
		}
		prepare := func(dir string) skillsSetting {
			set := kitSetting(t, v1)
			writeFileForTest(t, filepath.Join(dir, "mine.md"), "mine\n")
			if upgrade {
				if code, out, _ := runSkillsForTest(t, set, "install", "kit", "--dir", dir); code != 0 {
					t.Fatalf("v1 install: %s", out)
				}
				set.bundles = v2
			}
			return set
		}
		var steps []string
		dir := filepath.Join(t.TempDir(), "count")
		set := prepare(dir)
		skillsStopHook = func(step string) bool { steps = append(steps, step); return false }
		runSkillsForTest(t, set, "install", "kit", "--dir", dir)
		skillsStopHook = nil
		if len(steps) < 4 {
			t.Fatalf("upgrade=%v: only %d steps: %v", upgrade, len(steps), steps)
		}
		for stop := range steps {
			for _, next := range []string{"install", "remove"} {
				dir := filepath.Join(t.TempDir(), "skills")
				set := prepare(dir)
				n := 0
				skillsStopHook = func(string) bool { n++; return n == stop+1 }
				code, _, _ := runSkillsForTest(t, set, "install", "kit", "--dir", dir)
				skillsStopHook = nil
				if code != 1 {
					t.Fatalf("upgrade=%v stop after %s: the stopped install exit %d", upgrade, steps[stop], code)
				}
				if next == "install" {
					code, out, errOut := runSkillsForTest(t, set, "install", "kit", "--dir", dir)
					if code != 0 {
						t.Fatalf("upgrade=%v stop after %s: next install exit %d %q:\n%s", upgrade, steps[stop], code, errOut, out)
					}
					for name, file := range final {
						rel := strings.TrimPrefix(name, "kit/")
						if !strings.HasPrefix(name, "kit/") {
							continue
						}
						if readFileForTest(t, filepath.Join(dir, filepath.FromSlash(rel))) != string(file.Data) {
							t.Fatalf("upgrade=%v stop after %s: %s is not the bundle's after the next install", upgrade, steps[stop], rel)
						}
					}
					for rel, entry := range manifestForTest(t, dir).Files {
						if entry.Pending {
							t.Fatalf("upgrade=%v stop after %s: %s still pending", upgrade, steps[stop], rel)
						}
					}
				}
				code, out, errOut := runSkillsForTest(t, set, "remove", "kit", "--dir", dir)
				if code != 0 {
					t.Fatalf("upgrade=%v stop after %s, then %s: remove exit %d %q:\n%s", upgrade, steps[stop], next, code, errOut, out)
				}
				if got := treeForTest(t, dir); strings.Join(got, ",") != "mine.md file" {
					t.Fatalf("upgrade=%v stop after %s, then %s: remove left %v", upgrade, steps[stop], next, got)
				}
				if readFileForTest(t, filepath.Join(dir, "mine.md")) != "mine\n" {
					t.Fatal("the person's file changed")
				}
			}
		}
	}
}

func TestSkillsStoppedInstallNeverClaimsAFileThePersonWroteThere(t *testing.T) {
	defer func() { skillsStopHook = nil }()
	set := kitSetting(t, revd2Kit())
	dir := filepath.Join(t.TempDir(), "skills")
	skillsStopHook = func(step string) bool { return step == "intent alpha" }
	runSkillsForTest(t, set, "install", "kit", "--dir", dir)
	skillsStopHook = nil
	mine := filepath.Join(dir, "alpha", "sub", "one.md")
	writeFileForTest(t, mine, "the person's own text\n")
	code, out, _ := runSkillsForTest(t, set, "remove", "kit", "--dir", dir)
	if code != 0 || !strings.Contains(out, "  kept       alpha: you changed sub/one.md") {
		t.Fatalf("remove exit %d:\n%s", code, out)
	}
	if readFileForTest(t, mine) != "the person's own text\n" {
		t.Fatal("remove deleted a file the person wrote at a pending path")
	}
}

func TestSkillsSecondRunWaitsThenSaysAnotherRunIsInProgress(t *testing.T) {
	set := kitSetting(t, revd2Kit())
	set.lockWait = 200 * time.Millisecond
	dir := filepath.Join(t.TempDir(), "skills")
	writeFileForTest(t, filepath.Join(dir, skillsLockName), "")
	held, err := os.Open(filepath.Join(dir, skillsLockName))
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if err := syscall.Flock(int(held.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"install", "remove"} {
		start := time.Now()
		code, out, errOut := runSkillsForTest(t, set, action, "kit", "--dir", dir)
		if code != 1 || !strings.Contains(errOut, "another compound skills run is changing "+dir+" right now, so this one changed nothing") {
			t.Fatalf("%s while locked: exit %d %q %q", action, code, out, errOut)
		}
		if time.Since(start) < 150*time.Millisecond {
			t.Fatalf("%s did not wait before giving up", action)
		}
	}
	if got := treeForTest(t, dir); strings.Join(got, ",") != skillsLockName+" file" {
		t.Fatalf("a locked run changed the folder: %v", got)
	}
	_ = syscall.Flock(int(held.Fd()), syscall.LOCK_UN)
	if code, out, _ := runSkillsForTest(t, set, "install", "kit", "--dir", dir); code != 0 {
		t.Fatalf("install after the lock is free: %s", out)
	}
}

func TestSkillsEmptyValuesAreRefused(t *testing.T) {
	set := kitSetting(t, revd2Kit())
	for _, args := range [][]string{
		{"install", "kit", "--dir="}, {"remove", "kit", "--dir="}, {"install", "kit", "--dir= "},
		{"install", "kit", "--harness="}, {"remove", "kit", "--harness="}, {"install", "kit", "--dir", ""},
	} {
		code, _, errOut := runSkillsForTest(t, set, args...)
		if code != 2 || !strings.Contains(errOut, "needs a value") {
			t.Fatalf("%q exit %d, stderr %q", args, code, errOut)
		}
	}
	if entries, _ := os.ReadDir(set.userHome); len(entries) != 0 {
		t.Fatal("a refused command wrote files")
	}
}

func TestSkillsClaudeConfigDirIsUsedAsGiven(t *testing.T) {
	set := kitSetting(t, revd2Kit())
	base := t.TempDir()
	set.claudeConfigDir = filepath.Join(base, "profile ")
	if code, out, _ := runSkillsForTest(t, set, "install", "kit"); code != 0 {
		t.Fatalf("install: %s", out)
	}
	if _, err := os.Stat(filepath.Join(base, "profile ", "skills", "alpha", "SKILL.md")); err != nil {
		t.Fatalf("CLAUDE_CONFIG_DIR with a trailing space was not used as given: %v", err)
	}
	if _, err := os.Stat(filepath.Join(base, "profile")); !os.IsNotExist(err) {
		t.Fatal("the trimmed name was used")
	}
}

func TestSkillsOutputLinesAreTrue(t *testing.T) {
	one := fstest.MapFS{"kit/alpha/SKILL.md": {Data: []byte("---\nname: alpha\ndescription: a\n---\nv1\n")}}
	set := kitSetting(t, one)
	dir := filepath.Join(t.TempDir(), "My Skills")
	_, out, _ := runSkillsForTest(t, set, "install", "kit", "--dir", dir)
	if lastLine(out) != "Done: 1 skill in "+dir+". Next: point your agent at that folder, or copy the skill folders where its documentation says." {
		t.Fatalf("install --dir last line: %q", lastLine(out))
	}
	_, out, _ = runSkillsForTest(t, set, "install", "kit", "--dir", dir)
	if !strings.HasSuffix(lastLine(out), "To take it out: compound skills remove kit --dir '"+dir+"'") {
		t.Fatalf("the recovery command must quote a folder with spaces: %q", lastLine(out))
	}
	_, out, _ = runSkillsForTest(t, set, "remove", "kit", "--dir", dir)
	if lastLine(out) != "Done: removed 1 skill of kit from "+dir+"." {
		t.Fatalf("remove --dir must not give Claude Code advice: %q", lastLine(out))
	}
	_, out, _ = runSkillsForTest(t, set, "install", "kit")
	if !strings.Contains(lastLine(out), "Next: start a new Claude Code session") {
		t.Fatalf("install into Claude Code's folder: %q", lastLine(out))
	}
	claudeDir := filepath.Join(set.userHome, ".claude", "skills")
	_, out, _ = runSkillsForTest(t, set, "remove", "kit", "--dir", claudeDir)
	if !strings.Contains(lastLine(out), "Next: start a new Claude Code session so it stops loading them.") {
		t.Fatalf("--dir naming Claude Code's own folder is Claude Code's folder: %q", lastLine(out))
	}

	code, out, _ := runSkillsForTest(t, set, "remove", "kit", "--harness", "codex")
	if code != 2 || !strings.HasPrefix(lastLine(out), "Next: if you wrote the skills to a folder with --dir, take them out with: compound skills remove kit --dir <folder>") || strings.Contains(out, "write them") {
		t.Fatalf("remove for an unknown harness exit %d:\n%s", code, out)
	}

	blocked := filepath.Join(t.TempDir(), "a b")
	writeFileForTest(t, filepath.Join(blocked, "alpha", "SKILL.md"), "mine\n")
	_, out, _ = runSkillsForTest(t, set, "install", "kit", "--dir", blocked)
	if lastLine(out) != "Next: move or rename what was skipped, then run again: compound skills install kit --dir '"+blocked+"'" {
		t.Fatalf("skip recovery line: %q", lastLine(out))
	}
}

func TestSkillsFailedLookupIsReportedAsAnError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can look into a folder without search rights")
	}
	set := kitSetting(t, revd2Kit())
	dir := filepath.Join(t.TempDir(), "skills")
	if code, out, _ := runSkillsForTest(t, set, "install", "kit", "--dir", dir); code != 0 {
		t.Fatalf("install: %s", out)
	}
	locked := filepath.Join(dir, "alpha")
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(locked, 0o755)
	code, out, errOut := runSkillsForTest(t, set, "remove", "kit", "--dir", dir)
	if code != 1 || strings.Contains(out, "not there") || !strings.Contains(out+errOut, "could not look at") {
		t.Fatalf("remove with a folder it cannot search exit %d:\n%s%s", code, out, errOut)
	}
	_ = os.Chmod(locked, 0o755)
	if _, err := os.Stat(filepath.Join(locked, "SKILL.md")); err != nil {
		t.Fatal("a failed lookup deleted a file")
	}
}

func TestSkillsInstalledFilesFollowTheUmaskAndKeepAnExecuteBit(t *testing.T) {
	kit := fstest.MapFS{
		"kit/alpha/SKILL.md": {Data: []byte("---\nname: alpha\ndescription: a\n---\nv1\n"), Mode: 0o644},
		"kit/alpha/run.sh":   {Data: []byte("#!/bin/sh\necho hi\n"), Mode: 0o755},
	}
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)
	set := kitSetting(t, kit)
	dir := filepath.Join(t.TempDir(), "skills")
	if code, out, _ := runSkillsForTest(t, set, "install", "kit", "--dir", dir); code != 0 {
		t.Fatalf("install: %s", out)
	}
	for name, want := range map[string]os.FileMode{"alpha/SKILL.md": 0o600, "alpha/run.sh": 0o700, "alpha": 0o700} {
		info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != want {
			t.Fatalf("%s mode %v, want %v", name, info.Mode().Perm(), want)
		}
	}
}

func TestSkillsSkipLineNamesTheSkillsThatLinkToTheSkippedOne(t *testing.T) {
	set := realSkillsSetting(t)
	target := filepath.Join(set.userHome, ".claude", "skills")
	writeFileForTest(t, filepath.Join(target, "my-rules", "SKILL.md"), "my own rules\n")
	_, out, _ := runSkillsForTest(t, set, "install", "working-methods")
	want := "already exists and Compound did not make it; left as it is. The other skills of this bundle that link to my-rules (judgment-rules, only-three-things-reach-me) will open your own my-rules folder instead\n"
	if !strings.Contains(out, want) {
		t.Fatalf("the skip line must warn about the skills that link to my-rules:\n%s", out)
	}
}

func TestSkillsBundleWithAFolderWithoutSkillFileIsAnError(t *testing.T) {
	kit := fstest.MapFS{
		"kit/alpha/SKILL.md": {Data: []byte("---\nname: alpha\ndescription: a\n---\n")},
		"kit/beta/notes.md":  {Data: []byte("no SKILL.md here\n")},
	}
	set := kitSetting(t, kit)
	set.offered = []string{"kit"}
	for _, args := range [][]string{{"list"}, {"install", "kit", "--dir", t.TempDir()}} {
		code, _, errOut := runSkillsForTest(t, set, args...)
		if code != 1 || !strings.Contains(errOut, "the skill folder beta has no readable SKILL.md") {
			t.Fatalf("%v exit %d, stderr %q", args, code, errOut)
		}
	}
}

func TestSkillsInstalledProductPipelineHasNoDeadLinks(t *testing.T) {
	set := realSkillsSetting(t)
	dir := filepath.Join(t.TempDir(), "skills")
	if code, out, _ := runSkillsForTest(t, set, "install", "product-pipeline", "--dir", dir); code != 0 {
		t.Fatalf("install: %s", out)
	}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".md") {
			return err
		}
		for _, match := range markdownLinkForTest.FindAllStringSubmatch(readFileForTest(t, p), -1) {
			link := match[1]
			if strings.Contains(link, "://") || strings.HasPrefix(link, "#") || strings.HasPrefix(link, "mailto:") {
				continue
			}
			link, _, _ = strings.Cut(link, "#")
			if _, err := os.Stat(filepath.Join(filepath.Dir(p), filepath.FromSlash(link))); err != nil {
				t.Errorf("%s links to %s, which is not there after install", p, match[1])
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

var markdownLinkForTest = regexp.MustCompile(`\]\(([^)\s]+)\)`)

func TestSkillsSecondInstallDoesNotRewriteTheManifest(t *testing.T) {
	set := kitSetting(t, revd2Kit())
	dir := filepath.Join(t.TempDir(), "skills")
	runSkillsForTest(t, set, "install", "kit", "--dir", dir)
	manifest := filepath.Join(dir, skillsManifestName)
	before, err := os.Stat(manifest)
	if err != nil {
		t.Fatal(err)
	}
	body := readFileForTest(t, manifest)
	runSkillsForTest(t, set, "install", "kit", "--dir", dir)
	after, err := os.Stat(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) || !bytes.Equal([]byte(body), []byte(readFileForTest(t, manifest))) {
		t.Fatal("a second install that changed nothing rewrote the manifest")
	}
}

func TestSkillsCleanupNeverDeletesALinkAtAFolderTheInstallMade(t *testing.T) {
	set := kitSetting(t, revd2Kit())
	dir := filepath.Join(t.TempDir(), "skills")
	if code, out, _ := runSkillsForTest(t, set, "install", "kit", "--dir", dir); code != 0 {
		t.Fatalf("install: %s", out)
	}
	manifest := manifestForTest(t, dir)
	delete(manifest.Files, "alpha/sub/one.md")
	delete(manifest.Files, "alpha/sub/two.md")
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveSkillsManifest(skillsTarget{root: root, dir: dir}, manifest); err != nil {
		t.Fatal(err)
	}
	root.Close()
	empty := filepath.Join(t.TempDir(), "my-empty")
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "alpha", "sub")
	if err := os.RemoveAll(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(empty, link); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := runSkillsForTest(t, set, "remove", "kit", "--dir", dir); code != 0 {
		t.Fatalf("remove exit %d:\n%s", code, out)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&fs.ModeSymlink == 0 {
		t.Fatalf("remove deleted the person's link at a folder the install had made: %v", err)
	}
	if _, err := os.Stat(empty); err != nil {
		t.Fatal("remove deleted the folder behind the link")
	}
}

func TestSkillsAFileAtTheManifestTempNameThatIsNotOursIsKept(t *testing.T) {
	set := kitSetting(t, revd2Kit())
	dir := filepath.Join(t.TempDir(), "skills")
	mine := filepath.Join(dir, skillsManifestTemp)
	writeFileForTest(t, mine, "my notes\n")
	code, _, errOut := runSkillsForTest(t, set, "install", "kit", "--dir", dir)
	if code != 1 || !strings.Contains(errOut, mine+" is in the way and is not Compound's") {
		t.Fatalf("install exit %d, stderr %q", code, errOut)
	}
	if readFileForTest(t, mine) != "my notes\n" {
		t.Fatal("install changed the person's file at the manifest's temporary name")
	}
	if got := treeForTest(t, dir); strings.Join(got, ",") != skillsManifestTemp+" file" {
		t.Fatalf("install left %v", got)
	}
}
