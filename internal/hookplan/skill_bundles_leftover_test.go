package hookplan

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestSkillsAHalfWrittenManifestTempNamesTheFileAndSaysDeletingItIsSafe(t *testing.T) {
	for _, verb := range []string{"install", "remove"} {
		set := kitSetting(t, revd2Kit())
		dir := filepath.Join(t.TempDir(), "skills")
		if verb == "remove" {
			if code, out, errOut := runSkillsForTest(t, set, "install", "kit", "--dir", dir); code != 0 {
				t.Fatalf("install exit %d %q:\n%s", code, errOut, out)
			}
		}
		leftover := filepath.Join(dir, skillsManifestTemp)
		writeFileForTest(t, leftover, `{"schema":"`+skillsManifestSchema[:len(skillsManifestSchema)/2])
		code, _, errOut := runSkillsForTest(t, set, verb, "kit", "--dir", dir)
		if code != 1 {
			t.Fatalf("%s exit %d, want 1; stderr %q", verb, code, errOut)
		}
		want := "Delete " + leftover + " (it is safe to delete: Compound only keeps a temporary copy of its list there), then run this again"
		if !strings.Contains(errOut, want) {
			t.Fatalf("%s refusal must name the file and say deleting it is safe:\n got %q\nwant it to contain %q", verb, errOut, want)
		}
	}
}
