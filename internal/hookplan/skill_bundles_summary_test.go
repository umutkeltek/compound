package hookplan

import (
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func filesUnderForTest(t *testing.T, dir string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			rel, _ := filepath.Rel(dir, path)
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return files
}

func TestSkillsRemoveSummarySaysWhatWasRemovedWhenOnlySkillMdWasChanged(t *testing.T) {
	set := realSkillsSetting(t)
	target := filepath.Join(set.userHome, ".claude", "skills")
	if code, out, errOut := runSkillsForTest(t, set, "install", "product-pipeline"); code != 0 {
		t.Fatalf("install exit %d %q:\n%s", code, errOut, out)
	}
	folder := filepath.Join(target, "product-pipeline")
	installed := filesUnderForTest(t, folder)
	if len(installed) < 3 {
		t.Fatalf("product-pipeline installed only %v", installed)
	}
	edited := filepath.Join(folder, "SKILL.md")
	writeFileForTest(t, edited, readFileForTest(t, edited)+"\nmy addition\n")

	code, out, errOut := runSkillsForTest(t, set, "remove", "product-pipeline")
	if code != 0 || errOut != "" {
		t.Fatalf("remove exit %d %q:\n%s", code, errOut, out)
	}
	if left := filesUnderForTest(t, folder); strings.Join(left, ",") != "SKILL.md" {
		t.Fatalf("remove left %v, want only the changed SKILL.md", left)
	}
	removed := len(installed) - 1
	if strings.Contains(out, "Nothing removed") {
		t.Fatalf("remove deleted %d files but says nothing was removed:\n%s", removed, out)
	}
	line := "  partly     product-pipeline: you changed SKILL.md after it was installed, so it stays; removed the other " + strconv.Itoa(removed) + " files Compound wrote there\n"
	if !strings.Contains(out, line) {
		t.Fatalf("remove output lacks %q:\n%s", line, out)
	}
	want := "Done: removed " + strconv.Itoa(removed) + " files of product-pipeline from " + target + ". Kept what you changed in product-pipeline."
	if lastLine(out) != want {
		t.Fatalf("remove last line:\n got %q\nwant %q", lastLine(out), want)
	}
}

func TestSkillsRemoveSaysWhyNothingWasRemovedWithoutAFalseReason(t *testing.T) {
	set := realSkillsSetting(t)
	target := filepath.Join(set.userHome, ".claude", "skills")
	if code, out, errOut := runSkillsForTest(t, set, "install", "product-pipeline"); code != 0 {
		t.Fatalf("install exit %d %q:\n%s", code, errOut, out)
	}
	branches := filepath.Join(target, "product-pipeline", "branches")
	if err := os.RemoveAll(branches); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), branches); err != nil {
		t.Fatal(err)
	}
	_, out, _ := runSkillsForTest(t, set, "remove", "product-pipeline")
	if want := "Nothing removed: no file of product-pipeline in " + target + " was taken out; the lines above say why."; lastLine(out) != want {
		t.Fatalf("remove last line:\n got %q\nwant %q", lastLine(out), want)
	}
}
