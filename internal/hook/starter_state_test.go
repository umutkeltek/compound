package hook

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"compound/internal/mem"
)

func starterServed(t *testing.T, homePath, command string) string {
	t.Helper()
	raw, _ := json.Marshal(map[string]string{"command": command})
	return LessonContext(MatchLessonsFile(LessonIndexPath(homePath), "Bash", raw))
}

func starterCommand(t *testing.T, homePath string, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := RunStarterLessonsCommand(homePath, args, &out, &errOut, ledgerTestNow)
	return code, out.String(), errOut.String()
}

func TestStarterSettingAndServingAgreeAfterAFailedStep(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("a read-only folder does not stop root")
	}
	for _, locked := range []string{filepath.Dir(LessonIndexRelPath), filepath.Dir(LessonSourcesRelPath)} {
		t.Run(locked, func(t *testing.T) {
			homePath, _ := ledgerTestHome(t)
			if seeded, err := SeedStarterLessons(homePath, ledgerTestNow); err != nil || !seeded {
				t.Fatalf("seed = %v %v", seeded, err)
			}
			dir := filepath.Join(homePath, filepath.FromSlash(locked))
			if err := os.Chmod(dir, 0o500); err != nil {
				t.Fatal(err)
			}
			code, _, _ := starterCommand(t, homePath, "off")
			if err := os.Chmod(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if code == 0 {
				t.Fatal("off must fail while the folder is read-only")
			}
			_, list, _ := starterCommand(t, homePath, "list")
			served := starterServed(t, homePath, "git push --force origin main")
			if strings.Contains(list, ": off (") != (served == "") {
				t.Fatalf("after a failed off the list says %q but the hook serves %q", strings.SplitN(list, "\n", 2)[0], served)
			}
		})
	}
}

func TestInitRepairsAStarterIndexThatDisagreesWithTheSetting(t *testing.T) {
	homePath, _ := ledgerTestHome(t)
	if seeded, err := SeedStarterLessons(homePath, ledgerTestNow); err != nil || !seeded {
		t.Fatalf("seed = %v %v", seeded, err)
	}
	if _, err := WriteLessonSources(homePath, LessonSources{SchemaVersion: LessonSourcesSchemaVersion}); err != nil {
		t.Fatal(err)
	}
	if starterServed(t, homePath, "git push --force origin main") == "" {
		t.Fatal("setup: the index still serves the starter set")
	}
	var out, errOut bytes.Buffer
	seedFirstRun(homePath, ledgerTestNow, &out, &errOut)
	if got := starterServed(t, homePath, "git push --force origin main"); got != "" || !strings.Contains(out.String(), "Starter lessons: off") {
		t.Fatalf("init must make the index follow the setting (off): served %q\n%s%s", got, out.String(), errOut.String())
	}
}

func TestAHomeWithLedgerLessonsButNoIndexIsNotNew(t *testing.T) {
	homePath, store := ledgerTestHome(t)
	if _, err := store.WriteLesson(mem.LessonInput{Why: "the sprocket queue drops jobs", How: "Drain the sprocket queue first.", Actor: "agent:test"}, ledgerTestNow); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(LessonIndexPath(homePath)); !os.IsNotExist(err) {
		t.Fatalf("setup: no index yet (%v)", err)
	}
	if seeded, err := SeedStarterLessons(homePath, ledgerTestNow); err != nil || seeded {
		t.Fatalf("seed on a home with ledger lessons = %v %v, want left alone", seeded, err)
	}
	if _, err := os.Stat(LessonSourcesPath(homePath)); !os.IsNotExist(err) {
		t.Fatal("seeding a used home must write nothing")
	}
}

func TestADamagedStarterSettingIsAnError(t *testing.T) {
	homePath, _ := ledgerTestHome(t)
	if err := os.MkdirAll(filepath.Dir(LessonSourcesPath(homePath)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(LessonSourcesPath(homePath), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := starterCommand(t, homePath, "list"); code == 0 || strings.Contains(out, ": off (") || !strings.Contains(errOut, "hook-lesson-sources.json") {
		t.Fatalf("list on a damaged setting = %d %q %q, want an error naming the file", code, out, errOut)
	}
	var out, errOut bytes.Buffer
	if code := RunLessonsIndexCommand([]string{"--skills", t.TempDir()}, &out, &errOut); code == 0 {
		t.Fatalf("an index build must not drop a setting it cannot read: %s", out.String())
	}
}

func TestAUsersOwnLessonIsServedBeforeTheStarterOnes(t *testing.T) {
	homePath, store := ledgerTestHome(t)
	same, err := store.WriteLesson(mem.LessonInput{Why: "a forced push dropped a colleague's commit", How: "MY OWN ADVICE: push to a new branch and open a review instead.", Trigger: `Bash:\bgit[ \t]+push\b[^\n;&|]*[ \t](--force|-f|\+[^ \t;&|]+)([ \t]|$|[;&|)])`, Actor: "agent:test"}, ledgerTestNow)
	if err != nil {
		t.Fatal(err)
	}
	broad, err := store.WriteLesson(mem.LessonInput{Why: "a scratch file went into a commit", How: "MY BROAD ADVICE: stage files by name.", Trigger: `*:git\s+add\s`, Actor: "agent:test"}, ledgerTestNow)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := SetStarterLessons(homePath, true, ledgerTestNow); err != nil {
		t.Fatal(err)
	}
	served := strings.Split(starterServed(t, homePath, "git push --force origin main"), "\n")
	if len(served) < 2 || !strings.Contains(served[0], same.Claim.ID) || !strings.Contains(served[0], "MY OWN ADVICE") || !strings.Contains(served[1], "starter-force-push") {
		t.Fatalf("same trigger: the user's advice must come first, then the starter's:\n%s", strings.Join(served, "\n"))
	}
	served = strings.Split(starterServed(t, homePath, "git add -A .env"), "\n")
	if !strings.Contains(served[0], broad.Claim.ID) {
		t.Fatalf("an any-tool lesson of the user's must be served before the starters:\n%s", strings.Join(served, "\n"))
	}
}

func TestLessonCountsKeepStarterLessonsApart(t *testing.T) {
	homePath, store := ledgerTestHome(t)
	if _, err := store.WriteLesson(mem.LessonInput{Why: "the sprocket queue drops jobs", How: "Drain the sprocket queue first.", Trigger: `Bash:sprocket\s+restart`, Actor: "agent:test"}, ledgerTestNow); err != nil {
		t.Fatal(err)
	}
	build, err := SetStarterLessons(homePath, true, ledgerTestNow)
	if err != nil {
		t.Fatal(err)
	}
	summary := LessonIndexSummary(build)
	if !strings.Contains(summary, "1 lesson of yours and 8 starter lessons indexed") || strings.Contains(summary, "9 lessons") {
		t.Fatalf("summary counts starters as the user's: %s", summary)
	}
	var out, errOut bytes.Buffer
	if code := RunLessonsIndexCommand(nil, &out, &errOut); code != 0 || !strings.Contains(out.String(), "1 lesson of yours and 8 starter lessons") {
		t.Fatalf("lessons-index = %d %s %s", code, out.String(), errOut.String())
	}
	out.Reset()
	if code := RunLessonsIndexCommand([]string{"--json"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), `"lessons": 1,`) || !strings.Contains(out.String(), `"starter_lessons": 8`) {
		t.Fatalf("lessons-index --json = %d %s %s", code, out.String(), errOut.String())
	}
}

func TestKeepPartSendsDecisionsToTheRulesFile(t *testing.T) {
	keep := keepForNextTimeLine("compound", "claude_code")
	if !strings.Contains(keep, "after their yes, add it to their rules: `compound rules add --section 4 \"<the decision>\"`") {
		t.Fatalf("the keep part must send a decision to the rules file after the user's yes:\n%s", keep)
	}
	for _, banned := range []string{"decisions record", "--reviewed-by", "operator:"} {
		if strings.Contains(keep, banned) {
			t.Fatalf("the keep part must not name %q:\n%s", banned, keep)
		}
	}
}
