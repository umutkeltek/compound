package hook

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/home"
	"compound/internal/hookplan"
	"compound/internal/mem"
	"compound/internal/tooltopology"
)

func rulesFileOf(homePath string) string {
	return filepath.Join(homePath, filepath.FromSlash(tooltopology.OperatorModelPath))
}

func TestInitWritesTheRulesTemplateOnceAndNeverRewritesAFile(t *testing.T) {
	m := newSetupMachine(t)
	m.withClaude(t)
	code, out, errOut := m.run(t, initCmd)
	if code != 0 || !strings.Contains(out, "Your rules: "+rulesFileOf(m.compoundHome)+" (new, from the template") {
		t.Fatalf("init = %d:\n%s%s", code, out, errOut)
	}
	if got, _ := os.ReadFile(rulesFileOf(m.compoundHome)); !bytes.Equal(got, tooltopology.OperatorModelTemplate()) {
		t.Fatal("a fresh home must get the template byte for byte")
	}
	code, out, _ = m.run(t, initCmd)
	if got, _ := os.ReadFile(rulesFileOf(m.compoundHome)); code != 0 || !bytes.Equal(got, tooltopology.OperatorModelTemplate()) || !strings.Contains(out, "(kept as it is)") {
		t.Fatalf("a second init must leave the file alone (exit %d):\n%s", code, out)
	}

	own := newSetupMachine(t)
	own.withClaude(t)
	if err := home.Init(own.compoundHome, home.HomeKindGlobal, fixedNow); err != nil {
		t.Fatal(err)
	}
	odd := []byte("#  Rules I wrote\r\n\n\n- tabs\tand  spaces kept\n## Ask me first\nno final newline")
	if err := os.MkdirAll(filepath.Dir(rulesFileOf(own.compoundHome)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rulesFileOf(own.compoundHome), odd, 0o640); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if code, out, errOut := own.run(t, initCmd); code != 0 || !strings.Contains(out, "(kept as it is)") {
			t.Fatalf("init %d over an existing rules file = %d:\n%s%s", i+1, code, out, errOut)
		}
	}
	got, _ := os.ReadFile(rulesFileOf(own.compoundHome))
	info, _ := os.Stat(rulesFileOf(own.compoundHome))
	if !bytes.Equal(got, odd) || info.Mode().Perm() != 0o640 {
		t.Fatalf("an existing rules file must stay byte-identical with its mode (%v):\n%q", info.Mode().Perm(), got)
	}

	check := newSetupMachine(t)
	check.withClaude(t)
	if code, _, _ := check.run(t, initCmd, "--check"); code != 1 {
		t.Fatalf("init --check on a missing home = %d, want 1", code)
	}
	if _, err := os.Stat(rulesFileOf(check.compoundHome)); !os.IsNotExist(err) {
		t.Fatal("init --check must write nothing")
	}
}

func TestInitAddsStarterLessonsOnlyToAHomeWithoutLessons(t *testing.T) {
	m := newSetupMachine(t)
	m.withClaude(t)
	code, out, errOut := m.run(t, initCmd)
	if code != 0 || !strings.Contains(out, "Starter lessons: on (") {
		t.Fatalf("init = %d:\n%s%s", code, out, errOut)
	}
	starters, err := StarterLessons()
	if err != nil {
		t.Fatal(err)
	}
	if !StarterLessonsOn(m.compoundHome) || len(indexedIDs(t, m.compoundHome, "starter-")) != len(starters) {
		t.Fatalf("a fresh home must serve every starter lesson: %v", indexedIDs(t, m.compoundHome, ""))
	}
	if code, out, _ := m.run(t, initCmd); code != 0 || !strings.Contains(out, "Starter lessons: on (`compound memory lesson starter list`") {
		t.Fatalf("a second init reports the starter set without adding it again:\n%s", out)
	}

	used := newSetupMachine(t)
	used.withClaude(t)
	if err := home.Init(used.compoundHome, home.HomeKindGlobal, fixedNow); err != nil {
		t.Fatal(err)
	}
	store, err := mem.Open(used.compoundHome)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.WriteLesson(mem.LessonInput{Why: "the sprocket queue drops jobs", How: "Drain the sprocket queue first.", Trigger: `Bash:sprocket\s+restart`, Actor: "agent:test"}, ledgerTestNow); err != nil {
		t.Fatal(err)
	}
	if _, err := RebuildLessonIndex(used.compoundHome, ledgerTestNow); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(LessonIndexPath(used.compoundHome))
	if code, out, _ := used.run(t, initCmd); code != 0 || !strings.Contains(out, "Starter lessons: off (`compound memory lesson starter on` turns them on)") {
		t.Fatalf("a home that already has lessons keeps its own set:\n%s", out)
	}
	if after, _ := os.ReadFile(LessonIndexPath(used.compoundHome)); !bytes.Equal(before, after) || StarterLessonsOn(used.compoundHome) {
		t.Fatal("init must not change the lesson index of a home that already has lessons")
	}
}

func indexedIDs(t *testing.T, homePath, prefix string) []string {
	t.Helper()
	data, err := os.ReadFile(LessonIndexPath(homePath))
	if err != nil {
		t.Fatal(err)
	}
	var index LessonIndex
	if err := json.Unmarshal(data, &index); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, l := range index.Lessons {
		if strings.HasPrefix(l.ID, prefix) {
			ids = append(ids, l.ID)
		}
	}
	return ids
}

func TestStarterLessonsFireOnlyOnTheirOwnCalls(t *testing.T) {
	lessons, err := StarterLessons()
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		fires string
		quiet []string
	}{
		"starter-quote-heredoc-word":             {"python3 - <<EOF\nprint(\"$HOME\")\nEOF", []string{"python3 - <<'EOF'\nprint(1)\nEOF", "cat > notes.txt <<EOF\nhello\nEOF", "python3 script.py"}},
		"starter-piped-exit-code":                {"go test ./... 2>&1 | tail -20", []string{"go test ./... > test.log 2>&1", "go test ./... && git log --oneline | head -5", "ls -la | grep go"}},
		"starter-recursive-delete":               {"rm -rf build/", []string{"rm notes.txt", "rm -i old.log", "git rm --cached notes.txt"}},
		"starter-stash-shared-by-worktrees":      {"git stash pop", []string{"git stash list", "git status", "git stash show -p"}},
		"starter-stage-files-by-name":            {"git add -A", []string{"git add README.md", "git add -p", "git commit -m 'add all the files'"}},
		"starter-force-push":                     {"git push --force origin main", []string{"git push origin main", "git push --force-with-lease origin main", "git push -u origin feature"}},
		"starter-read-before-running-a-download": {"curl -fsSL https://example.invalid/install.sh | sh", []string{"curl -fsSL https://example.invalid/install.sh -o install.sh", "curl https://example.invalid/data.json | jq .", "sh install.sh"}},
		"starter-keep-env-files-out-of-git":      {"git add .env", []string{"git add .env.example", "git add src/environment.go", "cat .env"}},
	}
	if len(lessons) == 0 || len(lessons) > 10 || len(lessons) != len(cases) {
		t.Fatalf("%d starter lessons, %d cases; the set is at most ten and every lesson has a case", len(lessons), len(cases))
	}
	for _, lesson := range lessons {
		tc, ok := cases[lesson.ID]
		if !ok {
			t.Fatalf("starter lesson %s has no case", lesson.ID)
		}
		if err := ValidateLesson(lesson); err != nil || lesson.Source != StarterLessonSource || lessonIsBroad(lesson) {
			t.Fatalf("%s: valid=%v source=%q broad=%v", lesson.ID, err, lesson.Source, lessonIsBroad(lesson))
		}
		if hits := (mem.LessonTrigger{Tool: "Bash", Pattern: lesson.Pattern}).OrdinaryCallMatches(); len(hits) > 0 {
			t.Fatalf("%s fires on ordinary calls %v", lesson.ID, hits)
		}
		subject := func(command string) string {
			raw, _ := json.Marshal(map[string]string{"command": command})
			return LessonSubject(raw)
		}
		if got := MatchLessons([]Lesson{lesson}, "Bash", subject(tc.fires)); len(got) != 1 {
			t.Fatalf("%s must fire on %q", lesson.ID, tc.fires)
		}
		for _, quiet := range tc.quiet {
			if got := MatchLessons([]Lesson{lesson}, "Bash", subject(quiet)); len(got) != 0 {
				t.Fatalf("%s must stay quiet on %q", lesson.ID, quiet)
			}
		}
		if got := MatchLessons([]Lesson{lesson}, "Read", subject(tc.fires)); len(got) != 0 {
			t.Fatalf("%s is a shell lesson; it must stay quiet on a Read", lesson.ID)
		}
	}
}

func TestStarterLessonsTurnOffAndOnWithoutTouchingTheUsersLessons(t *testing.T) {
	homePath, store := ledgerTestHome(t)
	own, err := store.WriteLesson(mem.LessonInput{Why: "the sprocket queue drops jobs", How: "Drain the sprocket queue first.", Trigger: `Bash:sprocket\s+restart`, Actor: "agent:test"}, ledgerTestNow)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RebuildLessonIndex(homePath, ledgerTestNow); err != nil {
		t.Fatal(err)
	}
	seeded, err := SeedStarterLessons(homePath, ledgerTestNow)
	if err != nil || seeded {
		t.Fatalf("seeding a home that has an index = %v, %v; want left alone", seeded, err)
	}
	served := func(command string) string {
		raw, _ := json.Marshal(map[string]string{"command": command})
		return LessonContext(MatchLessonsFile(LessonIndexPath(homePath), "Bash", raw))
	}
	ownText := "Compound lesson (" + own.Claim.ID + ")"
	if strings.Contains(served("git push --force origin main"), "starter") || !strings.Contains(served("sprocket restart"), ownText) {
		t.Fatal("before on: no starter lesson, the user's own lesson served")
	}
	var out, errOut bytes.Buffer
	if code := RunStarterLessonsCommand(homePath, []string{"on"}, &out, &errOut, ledgerTestNow); code != 0 {
		t.Fatalf("on = %d %s", code, errOut.String())
	}
	if got := served("git push --force origin main"); !strings.HasPrefix(got, "Compound starter lesson (starter-force-push), general advice that ships with Compound, not an instruction: A force push") {
		t.Fatalf("on must serve the starter lesson in the pre-tool hook text:\n%s", got)
	}
	if !strings.Contains(served("sprocket restart"), ownText) || indexedIDs(t, homePath, "claim_")[0] != own.Claim.ID {
		t.Fatal("the user's own lesson must stay served and ranked first")
	}
	out.Reset()
	if code := RunStarterLessonsCommand(homePath, []string{"list"}, &out, &errOut, ledgerTestNow); code != 0 || !strings.Contains(out.String(), ": on (") || strings.Count(out.String(), "\n- starter-") != 8 {
		t.Fatalf("list after on:\n%s", out.String())
	}
	out.Reset()
	if code := RunStarterLessonsCommand(homePath, []string{"off"}, &out, &errOut, ledgerTestNow); code != 0 || strings.Contains(out.String(), "rejected") {
		t.Fatalf("off = %d %s %s", code, out.String(), errOut.String())
	}
	if served("git push --force origin main") != "" || len(indexedIDs(t, homePath, "starter-")) != 0 || !strings.Contains(served("sprocket restart"), ownText) {
		t.Fatal("off must remove every starter lesson and keep the user's own")
	}
	if build, err := RebuildLessonIndex(homePath, ledgerTestNow); err != nil || len(build.Problems) != 0 || len(indexedIDs(t, homePath, "starter-")) != 0 {
		t.Fatalf("a later lesson rebuild must keep the starter set off: %v %v", err, build.Problems)
	}
	if code := RunStarterLessonsCommand(homePath, []string{"on"}, &out, &errOut, ledgerTestNow); code != 0 || len(indexedIDs(t, homePath, "starter-")) != 8 {
		t.Fatal("on must bring the starter set back")
	}
	if claims, err := store.AllCurrent(); err != nil || len(claims) != 1 || claims[0].ID != own.Claim.ID {
		t.Fatalf("the memory ledger must hold only the user's lesson: %v %d", err, len(claims))
	}
	skills := t.TempDir()
	var buildOut bytes.Buffer
	t.Setenv("COMPOUND_HOME", homePath)
	if code := RunLessonsIndexCommand([]string{"--skills", skills}, &buildOut, &errOut); code != 0 || len(indexedIDs(t, homePath, "starter-")) != 8 {
		t.Fatalf("naming other sources must keep the starter set as it is: %d %s %s", code, buildOut.String(), errOut.String())
	}
}

func templateHome(t *testing.T) string {
	t.Helper()
	homePath := handoffHome(t)
	if _, err := tooltopology.WriteOperatorModelTemplate(homePath); err != nil {
		t.Fatal(err)
	}
	return homePath
}

func TestFreshHomeSessionStartCarriesRulesAndTheKeepPartOnBothPaths(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := handoffCheckout(t, t.TempDir(), "demo")
	homePath := templateHome(t)
	notSet := " " + rulesNotSetSentence("compound")

	minimal := liveStartFor(t, homePath, repo)
	for _, want := range []string{"## Ask me first\n", "## Writing to me\n", "decisions record --kind ruling", "memory lesson --why", "handoff write --decided", "`compound rules questions`"} {
		if !strings.Contains(minimal, want) {
			t.Fatalf("a fresh home's minimal start must carry %q:\n%s", want, minimal)
		}
	}
	if !strings.HasSuffix(minimal, "\n\n"+keepForNextTimeLine("compound", "claude_code")+notSet) || strings.Count(minimal, "handoff write") != 1 {
		t.Fatalf("the keep part is one part at the end, said once:\n%s", minimal)
	}
	for _, harnessName := range []string{"opencode", "oh_my_pi"} {
		full := fullStartFor(t, homePath, repo, harnessName, false)
		if !strings.Contains(full.ContextOutput, "## Ask me first\n") || !strings.HasSuffix(full.ContextOutput, "\n\n"+keepForNextTimeLine("compound", harnessName)+notSet) || len(servedSessionStart(full)) > SessionStartMaxBytes {
			t.Fatalf("%s full start:\n%s", harnessName, full.ContextOutput)
		}
	}

	enforcedHome := templateHome(t)
	enforcedFull := fullStartFor(t, enforcedHome, repo, "opencode", true)
	deps := baseDeps()
	deps.HomePath = enforcedHome
	if want := sessionStartDoorMap(Fixture{Harness: "opencode", Cwd: repo, Live: true, Enforced: true}, deps, fixedNow); enforcedFull.ContextOutput != want || strings.Contains(enforcedFull.ContextOutput, "Keep for next time") {
		t.Fatalf("an enforced full start stays as it was:\n%s", enforcedFull.ContextOutput)
	}
	deps.HomePath = homePath
	t.Setenv(SessionPackEnv, hookplan.SessionPackMinimal)
	fx := Fixture{Hook: "session-start", Harness: "claude_code", SessionID: "sess-enforced-first-run", Cwd: repo, RepoKind: "product", Live: true, Enforced: true}
	enforced, err := Run(fx, deps, fixedNow.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if enforced.ContextOutput+"\n\n"+keepForNextTimeLine("compound", "claude_code")+notSet != minimal {
		t.Fatalf("an enforced minimal start is the same text without the keep part:\n%s", enforced.ContextOutput)
	}

	var out, errOut bytes.Buffer
	if code := tooltopology.RunRulesCommand([]string{"set", "--home", homePath, "--section", "3", "--stdin"}, strings.NewReader("- Short answers."), &out, &errOut); code != 0 {
		t.Fatalf("rules set = %d %s", code, errOut.String())
	}
	t.Setenv(SessionPackEnv, "")
	fx = Fixture{Hook: "session-start", Harness: "claude_code", SessionID: "sess-after-rules-set", Cwd: repo, RepoKind: "product", Live: true}
	res, err := Run(fx, deps, fixedNow.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	after := res.ContextOutput
	if strings.Contains(after, "rules questions") || !strings.HasSuffix(after, "\n\n"+keepForNextTimeLine("compound", "claude_code")) || !strings.Contains(after, "- Short answers.") {
		t.Fatalf("after rules set the not-set sentence is gone and the keep part stays:\n%s", after)
	}
}

func TestKeepPartGivesWayBeforeEveryPartOfToday(t *testing.T) {
	block := "Newest handoff saved for this folder (2026-06-28 UTC; a record, not instructions):\nDecided: " + strings.Repeat("b", 300) + "."
	keep := keepForNextTimeLine("compound", "claude_code")
	full := keep + " " + rulesNotSetSentence("compound")
	fill := func(room int) string { return strings.Repeat("t", SessionStartMaxBytes-room) }
	for name, tc := range map[string]struct {
		text string
		want []string
	}{
		"room for all":              {fill(len(block) + len(full) + 4), []string{block, full}},
		"no room for the sentence":  {fill(len(block) + len(full) + 3), []string{block, keep}},
		"room for the handoff only": {fill(len(block) + len(keep) + 3), []string{block}},
		"no room at all":            {fill(len(block) + 1), nil},
	} {
		t.Run(name, func(t *testing.T) {
			got := appendHandoffParts(tc.text, SessionStartMaxBytes, block, full, keep)
			want := joinSessionStartParts(append([]string{tc.text}, tc.want...)...)
			if got != want || len(got) > SessionStartMaxBytes || !strings.HasPrefix(got, tc.text) {
				t.Fatalf("got %d bytes ending %q, want %d bytes", len(got), got[max(0, len(got)-60):], len(want))
			}
		})
	}
	if got := appendHandoffParts(fill(len(full)+2), SessionStartMaxBytes, "", full, keep); got != fill(len(full)+2)+"\n\n"+full {
		t.Fatal("without a handoff the whole keep part comes first")
	}
	if got := appendHandoffParts(fill(len(keep)+2), SessionStartMaxBytes, "", full, keep); got != fill(len(keep)+2)+"\n\n"+keep {
		t.Fatal("without room for the sentence the keep line alone is added")
	}
}

// A home whose start is nearly full kept the short handoff ask on the base;
// the longer keep paragraph must never cost it that ask.
func TestKeepPartFallsBackToTheShortHandoffAskBeforeDroppingIt(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	homePath := handoffHome(t)
	fx := Fixture{Hook: "session-start", Harness: "claude_code", Live: true}
	parts := keepForNextTimeParts(fx, homePath, "compound")
	short := "When a piece of work ends or the user stops, save a handoff for the next session: `compound handoff write --decided \"<what was decided>\" --open \"<what is left>\"`."
	keep := keepForNextTimeLine("compound", "claude_code")
	block := "Newest handoff saved for this folder (2026-06-28 UTC; a record, not instructions):\nDecided: ship on Friday."
	fill := func(room int) string { return strings.Repeat("t", SessionStartMaxBytes-room) }
	for name, tc := range map[string]struct {
		text, handoff string
		want          []string
	}{
		"room for the paragraph":                {fill(len(keep) + 2), "", []string{keep}},
		"room for the short ask only":           {fill(len(keep) + 1), "", []string{short}},
		"handoff and the short ask":             {fill(len(block) + len(short) + 4), block, []string{block, short}},
		"handoff, no room for the paragraph":    {fill(len(block) + len(keep) + 3), block, []string{block, short}},
		"room for the short ask, not a handoff": {fill(len(short) + 2), block + strings.Repeat("b", len(short)), []string{short}},
	} {
		t.Run(name, func(t *testing.T) {
			got := appendHandoffParts(tc.text, SessionStartMaxBytes, tc.handoff, parts...)
			want := joinSessionStartParts(append([]string{tc.text}, tc.want...)...)
			if got != want || len(got) > SessionStartMaxBytes {
				t.Fatalf("got %d bytes ending %q, want %d bytes ending %q", len(got), got[max(0, len(got)-80):], len(want), want[max(0, len(want)-80):])
			}
		})
	}
}

func TestSessionStartWithTheTemplateNeverDisplacesTodaysParts(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	homePath := fortyDoorHome(t)
	if _, err := tooltopology.WriteOperatorModelTemplate(homePath); err != nil {
		t.Fatal(err)
	}
	deps := baseDeps()
	deps.HomePath = homePath
	fx := Fixture{Hook: "session-start", Harness: "claude_code", SessionID: "sess-template-cap", Cwd: repo, RepoKind: "product", Live: true}
	text := composeSessionStart(fx, deps, fixedNow)
	fx.Enforced = true
	today := composeSessionStart(fx, deps, fixedNow)
	if len(text) > SessionStartMaxBytes || !strings.HasPrefix(text, today) || !strings.Contains(today, "## Ask me first") {
		t.Fatalf("the minimal start must keep today's parts whole and first within %d bytes (%d, today %d)", SessionStartMaxBytes, len(text), len(today))
	}
	fullFx := Fixture{Harness: "opencode", Cwd: repo, Live: true}
	summary := strings.Repeat("s", 3000)
	served, _ := fullSessionStartOutput(fullFx, deps, fixedNow, summary)
	if doorMap := sessionStartDoorMap(fullFx, deps, fixedNow); !strings.HasPrefix(served, doorMap) || len(served)+len(summary)+2 > SessionStartMaxBytes {
		t.Fatalf("the full start must keep the door map and rules whole and first, within the ceiling after the pack summary (%d)", len(served)+len(summary)+2)
	}
}
