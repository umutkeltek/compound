package hookplan

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"compound/skills"
)

var buildCeremonySkills = []string{"compound-execute", "compound-land", "compound-verify", "extract-approach", "corpus-audit", "memory-injection-rules", "delete-comment"}

func realSkillsSetting(t *testing.T) skillsSetting {
	t.Helper()
	return skillsSetting{bundles: skills.BundleFiles(), offered: skills.OfferedBundles(), userHome: t.TempDir()}
}

func runSkillsForTest(t *testing.T, set skillsSetting, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := runSkills(args, set, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func repoSkillsDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", "..", "skills"))
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func readFileForTest(t *testing.T, path string) string {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func writeFileForTest(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSkillsListNamesBothBundlesEachSkillAndNoBuildCeremony(t *testing.T) {
	set := realSkillsSetting(t)
	code, out, errOut := runSkillsForTest(t, set, "list")
	if code != 0 || errOut != "" {
		t.Fatalf("list exit %d, stderr %q", code, errOut)
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if !strings.HasPrefix(lines[len(lines)-1], "Next: ") {
		t.Fatalf("last line must say what to do next, got %q", lines[len(lines)-1])
	}
	for _, bundle := range []string{"working-methods", "product-pipeline"} {
		if !strings.Contains(out, "\n"+bundle+": ") && !strings.HasPrefix(out, bundle+": ") {
			t.Fatalf("list does not name bundle %s:\n%s", bundle, out)
		}
	}
	entries, err := os.ReadDir(filepath.Join(repoSkillsDir(t), "working-methods"))
	if err != nil {
		t.Fatal(err)
	}
	skillCount := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		skillCount++
		if !strings.Contains(out, "\n  "+entry.Name()+" ") {
			t.Fatalf("list does not give skill %s its own line:\n%s", entry.Name(), out)
		}
	}
	if skillCount != 8 {
		t.Fatalf("working-methods has %d skill folders on disk, want 8", skillCount)
	}
	if !strings.Contains(out, "\n  product-pipeline ") {
		t.Fatalf("list does not give the product-pipeline skill its own line:\n%s", out)
	}
	for _, ceremony := range buildCeremonySkills {
		if strings.Contains(out, ceremony) {
			t.Fatalf("list offers the build ceremony %s:\n%s", ceremony, out)
		}
		if code, _, _ := runSkillsForTest(t, set, "install", ceremony); code != 2 {
			t.Fatalf("install %s exit %d, want 2 (not offered)", ceremony, code)
		}
	}
	for _, line := range lines[:len(lines)-1] {
		if len([]rune(line)) > 140 {
			t.Fatalf("list line too long for one terminal line: %q", line)
		}
	}
}

func TestSkillsInstallWritesByteIdenticalFilesAndSecondRunChangesNothing(t *testing.T) {
	set := realSkillsSetting(t)
	code, out, errOut := runSkillsForTest(t, set, "install", "working-methods")
	if code != 0 || errOut != "" {
		t.Fatalf("install exit %d, stderr %q, out %q", code, errOut, out)
	}
	target := filepath.Join(set.userHome, ".claude", "skills")
	source := filepath.Join(repoSkillsDir(t), "working-methods")
	compared := 0
	err := filepath.WalkDir(source, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(source, path)
		if !strings.Contains(rel, string(filepath.Separator)) {
			return nil
		}
		if readFileForTest(t, filepath.Join(target, rel)) != readFileForTest(t, path) {
			t.Fatalf("installed %s differs from skills/working-methods/%s", rel, rel)
		}
		compared++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if compared != 14 {
		t.Fatalf("compared %d skill files, want 14 (eight SKILL.md and six extras)", compared)
	}
	if strings.Count(out, "  added ") != 8 || !strings.HasPrefix(lastLine(out), "Done: 8 skills in "+target) {
		t.Fatalf("first install output:\n%s", out)
	}
	manifest := filepath.Join(target, skillsManifestName)
	before := readFileForTest(t, manifest)
	code, out, errOut = runSkillsForTest(t, set, "install", "working-methods")
	if code != 0 || errOut != "" {
		t.Fatalf("second install exit %d, stderr %q", code, errOut)
	}
	if strings.Count(out, "  unchanged ") != 8 || !strings.HasPrefix(lastLine(out), "Nothing changed: working-methods is already installed") {
		t.Fatalf("second install must change nothing and say so:\n%s", out)
	}
	if readFileForTest(t, manifest) != before {
		t.Fatal("second install rewrote the manifest")
	}
}

func TestSkillsInstallNeverOverwritesAFileItDidNotWrite(t *testing.T) {
	set := realSkillsSetting(t)
	target := filepath.Join(set.userHome, ".claude", "skills")
	mine := filepath.Join(target, "my-rules", "SKILL.md")
	writeFileForTest(t, mine, "my own rules\n")
	code, out, _ := runSkillsForTest(t, set, "install", "working-methods")
	if code != 1 {
		t.Fatalf("install over a foreign folder exit %d, want 1:\n%s", code, out)
	}
	if !strings.Contains(out, "  skipped    my-rules: "+filepath.Join(target, "my-rules")+" already exists and Compound did not make it; left as it is") {
		t.Fatalf("install must name the skipped folder:\n%s", out)
	}
	if readFileForTest(t, mine) != "my own rules\n" {
		t.Fatal("install overwrote a file it did not write")
	}
	if _, err := os.Stat(filepath.Join(target, "my-rules", "template.md")); !os.IsNotExist(err) {
		t.Fatalf("install wrote into a folder it did not make: %v", err)
	}
	if strings.Count(out, "  added ") != 7 || !strings.HasPrefix(lastLine(out), "Next: move or rename what was skipped") {
		t.Fatalf("the other seven skills must still install:\n%s", out)
	}

	foreign := filepath.Join(target, "plain-writing", "notes.md")
	writeFileForTest(t, foreign, "x")
	if code, _, _ := runSkillsForTest(t, set, "install", "working-methods"); code != 1 {
		t.Fatalf("exit %d, want 1 while my-rules stays foreign", code)
	}
	if readFileForTest(t, foreign) != "x" {
		t.Fatal("a user's extra file in an installed folder changed")
	}

	planted := filepath.Join(target, "judgment-rules", "SKILL.md")
	if err := os.Remove(planted); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(set.userHome, "elsewhere.md")
	writeFileForTest(t, outside, "outside")
	if err := os.Symlink(outside, planted); err != nil {
		t.Fatal(err)
	}
	_, out, _ = runSkillsForTest(t, set, "install", "working-methods")
	if !strings.Contains(out, "  skipped    judgment-rules: "+planted+" was not written by Compound") {
		t.Fatalf("a link at an owned path must be treated as foreign:\n%s", out)
	}
	if readFileForTest(t, outside) != "outside" {
		t.Fatal("install wrote through a link")
	}
}

func TestSkillsRemoveDeletesOnlyItsOwnUnchangedFiles(t *testing.T) {
	set := realSkillsSetting(t)
	target := filepath.Join(set.userHome, ".claude", "skills")
	writeFileForTest(t, filepath.Join(target, "judgment-rules", "SKILL.md"), "my own judgment rules\n")
	writeFileForTest(t, filepath.Join(target, "unrelated", "SKILL.md"), "someone else's skill\n")
	if code, out, _ := runSkillsForTest(t, set, "install", "working-methods"); code != 1 {
		t.Fatalf("install exit %d, want 1 (judgment-rules is foreign):\n%s", code, out)
	}
	edited := filepath.Join(target, "plain-writing", "SKILL.md")
	writeFileForTest(t, edited, readFileForTest(t, edited)+"\nmy addition\n")
	extra := filepath.Join(target, "my-rules", "my-notes.md")
	writeFileForTest(t, extra, "notes")

	code, out, errOut := runSkillsForTest(t, set, "remove", "working-methods")
	if code != 0 || errOut != "" {
		t.Fatalf("remove exit %d, stderr %q:\n%s", code, errOut, out)
	}
	for _, want := range []string{
		"  skipped    judgment-rules: Compound did not install " + filepath.Join(target, "judgment-rules") + "; left as it is",
		"  kept       plain-writing: you changed SKILL.md after it was installed; left as it is",
		"  removed    my-rules: the folder stays because it holds files Compound did not write",
		"  removed    reserve-before-paying",
	} {
		if !strings.Contains(out, want+"\n") {
			t.Fatalf("remove output lacks %q:\n%s", want, out)
		}
	}
	if !strings.HasPrefix(lastLine(out), "Done: removed 6 skills of working-methods from "+target) {
		t.Fatalf("remove last line: %q", lastLine(out))
	}
	for path, body := range map[string]string{
		filepath.Join(target, "judgment-rules", "SKILL.md"): "my own judgment rules\n",
		filepath.Join(target, "unrelated", "SKILL.md"):      "someone else's skill\n",
		extra: "notes",
	} {
		if readFileForTest(t, path) != body {
			t.Fatalf("remove touched %s", path)
		}
	}
	if !strings.HasSuffix(readFileForTest(t, edited), "\nmy addition\n") {
		t.Fatal("remove deleted or changed a file the user edited")
	}
	for _, gone := range []string{"reserve-before-paying", "maker-critic-check", "when-to-add-a-second-agent"} {
		if _, err := os.Lstat(filepath.Join(target, gone)); !os.IsNotExist(err) {
			t.Fatalf("remove left the folder %s: %v", gone, err)
		}
	}
	if _, err := os.Stat(filepath.Join(target, "my-rules", "template.md")); !os.IsNotExist(err) {
		t.Fatal("remove left an unchanged installed file")
	}
	left := manifestForTest(t, target)
	for rel, entry := range left.Files {
		if rel != "plain-writing/SKILL.md" || entry.Skill != "plain-writing" {
			t.Fatalf("after remove the manifest still claims %s; only the kept plain-writing/SKILL.md may stay", rel)
		}
	}
	for rel := range left.Dirs {
		if rel != "plain-writing" && rel != "my-rules" {
			t.Fatalf("after remove the manifest still claims the folder %s", rel)
		}
	}
	_, out, _ = runSkillsForTest(t, set, "remove", "working-methods")
	if !strings.HasPrefix(lastLine(out), "Nothing removed") || !strings.Contains(out, "  kept       plain-writing: you changed SKILL.md after it was installed; left as it is\n") {
		t.Fatalf("second remove:\n%s", out)
	}
	if err := errors.Join(os.Remove(edited), os.Remove(extra)); err != nil {
		t.Fatal(err)
	}
	_, out, _ = runSkillsForTest(t, set, "remove", "working-methods")
	if _, err := os.Stat(filepath.Join(target, skillsManifestName)); !os.IsNotExist(err) {
		t.Fatalf("once nothing of the bundle is left the manifest must be deleted:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(target, skillsLockName)); !os.IsNotExist(err) {
		t.Fatal("the lock file must go with the manifest")
	}
}

func TestSkillsRemoveIgnoresAManifestPathOutsideTheSkill(t *testing.T) {
	set := realSkillsSetting(t)
	target := filepath.Join(set.userHome, ".claude", "skills")
	outside := filepath.Join(set.userHome, ".claude", "keep.md")
	writeFileForTest(t, outside, "keep")
	sum := sha256Hex([]byte("keep"))
	writeFileForTest(t, filepath.Join(target, skillsManifestName), `{"schema":"`+skillsManifestSchema+`","files":{"my-rules/../../keep.md":{"bundle":"working-methods","skill":"my-rules","sha256":"`+sum+`"}}}`)
	if code, out, errOut := runSkillsForTest(t, set, "remove", "working-methods"); code != 0 {
		t.Fatalf("remove exit %d %q:\n%s", code, errOut, out)
	}
	if readFileForTest(t, outside) != "keep" {
		t.Fatal("remove followed a manifest path out of the skills folder")
	}
}

func TestSkillsInstallUpdatesItsOwnUnchangedFileAndKeepsAnEditedOne(t *testing.T) {
	v1 := fstest.MapFS{
		"kit/alpha/SKILL.md": {Data: []byte("---\nname: alpha\ndescription: \"Use when testing. More.\"\n---\nv1\n")},
		"kit/alpha/extra.md": {Data: []byte("extra v1\n")},
		"kit/beta/SKILL.md":  {Data: []byte("---\nname: beta\ndescription: beta\n---\nv1\n")},
	}
	set := skillsSetting{bundles: v1, offered: []string{"kit"}, userHome: t.TempDir()}
	if code, out, _ := runSkillsForTest(t, set, "install", "kit"); code != 0 {
		t.Fatalf("v1 install:\n%s", out)
	}
	target := filepath.Join(set.userHome, ".claude", "skills")
	writeFileForTest(t, filepath.Join(target, "beta", "SKILL.md"), "edited by the user\n")
	v2 := fstest.MapFS{
		"kit/alpha/SKILL.md": {Data: []byte("---\nname: alpha\ndescription: \"Use when testing. More.\"\n---\nv2\n")},
		"kit/alpha/extra.md": {Data: []byte("extra v1\n")},
		"kit/beta/SKILL.md":  {Data: []byte("---\nname: beta\ndescription: beta\n---\nv2\n")},
	}
	set.bundles = v2
	code, out, _ := runSkillsForTest(t, set, "install", "kit")
	if code != 0 || !strings.Contains(out, "  updated    alpha\n") || !strings.Contains(out, "  kept       beta: you changed SKILL.md after it was installed; left as it is\n") {
		t.Fatalf("v2 install exit %d:\n%s", code, out)
	}
	if !strings.HasSuffix(readFileForTest(t, filepath.Join(target, "alpha", "SKILL.md")), "v2\n") {
		t.Fatal("own unchanged file was not updated")
	}
	if readFileForTest(t, filepath.Join(target, "beta", "SKILL.md")) != "edited by the user\n" {
		t.Fatal("install overwrote a file the user edited")
	}
}

func TestSkillsDirFlagUnknownHarnessAndClaudeConfigDir(t *testing.T) {
	set := realSkillsSetting(t)
	dir := filepath.Join(t.TempDir(), "plain")
	code, out, _ := runSkillsForTest(t, set, "install", "product-pipeline", "--dir", dir)
	if code != 0 || !strings.Contains(out, "  added      product-pipeline\n") {
		t.Fatalf("--dir install exit %d:\n%s", code, out)
	}
	if readFileForTest(t, filepath.Join(dir, "product-pipeline", "branches", "qa.md")) != readFileForTest(t, filepath.Join(repoSkillsDir(t), "product-pipeline", "branches", "qa.md")) {
		t.Fatal("--dir did not install the bundle's supporting files")
	}
	if _, err := os.Stat(filepath.Join(set.userHome, ".claude")); !os.IsNotExist(err) {
		t.Fatal("--dir must not touch the Claude Code folder")
	}

	code, out, _ = runSkillsForTest(t, set, "install", "working-methods", "--harness", "codex")
	if code != 2 || !strings.Contains(out, skillsPlainFilesURL+"working-methods") || !strings.HasPrefix(lastLine(out), "Next: ") {
		t.Fatalf("unknown harness exit %d:\n%s", code, out)
	}
	if entries, _ := os.ReadDir(set.userHome); len(entries) != 0 {
		t.Fatalf("unknown harness wrote %d entries into the home", len(entries))
	}

	set.claudeConfigDir = filepath.Join(t.TempDir(), "claude-profile")
	if code, out, _ := runSkillsForTest(t, set, "install", "working-methods"); code != 0 || !strings.Contains(lastLine(out), filepath.Join(set.claudeConfigDir, "skills")) {
		t.Fatalf("CLAUDE_CONFIG_DIR install exit %d:\n%s", code, out)
	}
	if _, err := os.Stat(filepath.Join(set.claudeConfigDir, "skills", "my-rules", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
}

func TestSkillsArgumentsRefuseWhatTheyDoNotKnow(t *testing.T) {
	set := realSkillsSetting(t)
	for _, args := range [][]string{{"install"}, {"install", "nope"}, {"install", "working-methods", "--force"}, {"list", "extra"}, {"frobnicate"}, {"install", "working-methods", "--dir"}} {
		if code, _, _ := runSkillsForTest(t, set, args...); code != 2 {
			t.Fatalf("%v exit %d, want 2", args, code)
		}
	}
	if code, out, _ := runSkillsForTest(t, set, "--help"); code != 0 || !strings.Contains(out, "compound skills list") {
		t.Fatalf("--help exit %d:\n%s", code, out)
	}
	if entries, _ := os.ReadDir(set.userHome); len(entries) != 0 {
		t.Fatal("a refused command wrote files")
	}
}

func lastLine(out string) string {
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	return lines[len(lines)-1]
}
