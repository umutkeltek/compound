package hook

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"compound/internal/home"
	"compound/internal/work"
)

var sessionTestNow = time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)

func sessionTestHome(t *testing.T) string {
	t.Helper()
	homePath := t.TempDir()
	if err := home.Init(homePath, "test", sessionTestNow); err != nil {
		t.Fatalf("init home: %v", err)
	}
	t.Setenv("COMPOUND_HOME", homePath)
	t.Setenv(LessonEveryCallEnv, "")
	return homePath
}

func sessionTestLesson(n int, apply string) Lesson {
	return Lesson{ID: fmt.Sprintf("claim_eeeeeeeeee%02d", n), Tools: []string{"Bash"}, Pattern: `widget\s+--force`, Apply: apply}
}

func writeSessionTestIndex(t *testing.T, homePath string, lessons ...Lesson) {
	t.Helper()
	index := LessonIndex{SchemaVersion: LessonIndexSchemaVersion, BuiltAt: "2026-11-20T09:00:00Z", LimitsVersion: LessonIndexLimitsVersion, Lessons: lessons}
	if err := WriteLessonIndex(LessonIndexPath(homePath), index); err != nil {
		t.Fatal(err)
	}
}

func sessionSpoolInput(sessionID, command string) []byte {
	return agentSpoolInput(sessionID, "", command)
}

func agentSpoolInput(sessionID, agentID, command string) []byte {
	fields := map[string]any{"hook_event_name": "PreToolUse", "cwd": "/repo", "tool_name": "Bash", "tool_input": map[string]any{"command": command}}
	if sessionID != "" {
		fields["session_id"] = sessionID
	}
	if agentID != "" {
		fields["agent_id"] = agentID
		fields["agent_type"] = "general-purpose"
	}
	encoded, _ := json.Marshal(fields)
	return encoded
}

func runSessionSpool(t *testing.T, sessionID, command string, now time.Time) string {
	t.Helper()
	return runAgentSpool(t, sessionID, "", command, now)
}

func runAgentSpool(t *testing.T, sessionID, agentID, command string, now time.Time) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	served := ""
	code := RunSpoolCommand("claude_code", "pre-tool-use", bytes.NewReader(agentSpoolInput(sessionID, agentID, command)), &stdout, &stderr, now,
		func(lessons string) any { served = lessons; return map[string]string{} })
	if code != 0 {
		t.Fatalf("spool exit = %d: %s", code, &stderr)
	}
	return served
}

func lastSessionSpoolLine(t *testing.T, homePath string) SpoolLine {
	t.Helper()
	paths, _ := filepath.Glob(filepath.Join(SpoolDir(homePath), "*.ndjson"))
	var last SpoolLine
	found := false
	for _, path := range paths {
		if filepath.Base(path) == spoolRejectedName {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, raw := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
			if len(raw) == 0 {
				continue
			}
			last = SpoolLine{}
			if err := json.Unmarshal(raw, &last); err != nil {
				t.Fatalf("spool line %q: %v", raw, err)
			}
			found = true
		}
	}
	if !found {
		t.Fatal("no spool line written")
	}
	return last
}

func lessonSessionDirExists(homePath string) bool {
	_, err := os.Stat(filepath.Join(homePath, filepath.FromSlash(lessonSessionDir)))
	return err == nil
}

func TestLessonServedOncePerSessionAndCountedAsSuppressed(t *testing.T) {
	homePath := sessionTestHome(t)
	lesson := sessionTestLesson(1, "Run widget --dry-run before --force.")
	writeSessionTestIndex(t, homePath, lesson)

	if got := runSessionSpool(t, "sess_a", "widget --dry-run", sessionTestNow); got != "" || lessonSessionDirExists(homePath) {
		t.Fatalf("a call with no match must serve nothing and read or write no session state: %q", got)
	}
	if got := runSessionSpool(t, "sess_a", "widget --force all", sessionTestNow); !strings.Contains(got, lesson.Apply) {
		t.Fatalf("first match must serve the lesson: %q", got)
	}
	if line := lastSessionSpoolLine(t, homePath); len(line.Lessons) != 1 || line.Lessons[0] != lesson.ID || len(line.Suppressed) != 0 {
		t.Fatalf("first spool line = %+v", line)
	}
	if got := runSessionSpool(t, "sess_a", "widget --force again", sessionTestNow.Add(time.Minute)); got != "" {
		t.Fatalf("second match in the same session must serve no lesson text: %q", got)
	}
	line := lastSessionSpoolLine(t, homePath)
	if len(line.Lessons) != 0 || len(line.Suppressed) != 1 || line.Suppressed[0] != lesson.ID {
		t.Fatalf("second spool line must name the lesson as suppressed: %+v", line)
	}
	entries, _ := os.ReadDir(filepath.Join(homePath, filepath.FromSlash(lessonSessionDir)))
	for _, entry := range entries {
		if strings.Contains(entry.Name(), "sess_a") {
			t.Fatalf("raw session id on disk: %s", entry.Name())
		}
	}
	data, err := os.ReadFile(filepath.Join(homePath, filepath.FromSlash(lessonSessionDir), hashStr("sess_a")+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var st lessonSessionState
	if err := json.Unmarshal(data, &st); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "sess_a") || st.SessionKey != hashStr("sess_a") {
		t.Fatalf("the state must hold only the hashed session key: %s", data)
	}
}

func TestLessonServedToAnotherSession(t *testing.T) {
	homePath := sessionTestHome(t)
	lesson := sessionTestLesson(1, "Run widget --dry-run before --force.")
	writeSessionTestIndex(t, homePath, lesson)
	runSessionSpool(t, "sess_a", "widget --force all", sessionTestNow)
	if got := runSessionSpool(t, "sess_b", "widget --force all", sessionTestNow); !strings.Contains(got, lesson.Apply) {
		t.Fatalf("another session must get the lesson: %q", got)
	}
}

func TestLessonServedAgainWhenItsTextChanges(t *testing.T) {
	homePath := sessionTestHome(t)
	writeSessionTestIndex(t, homePath, sessionTestLesson(1, "Run widget --dry-run before --force."))
	runSessionSpool(t, "sess_a", "widget --force all", sessionTestNow)
	changed := sessionTestLesson(1, "Ask the widget owner before --force.")
	writeSessionTestIndex(t, homePath, changed)
	if got := runSessionSpool(t, "sess_a", "widget --force all", sessionTestNow.Add(time.Minute)); !strings.Contains(got, changed.Apply) {
		t.Fatalf("changed apply text must be served again: %q", got)
	}
	if got := runSessionSpool(t, "sess_a", "widget --force all", sessionTestNow.Add(2*time.Minute)); got != "" {
		t.Fatalf("the changed text is served once too: %q", got)
	}
}

func TestLessonServedAgainAfterTheRepeatWindow(t *testing.T) {
	homePath := sessionTestHome(t)
	lesson := sessionTestLesson(1, "Run widget --dry-run before --force.")
	writeSessionTestIndex(t, homePath, lesson)
	runSessionSpool(t, "sess_a", "widget --force all", sessionTestNow)
	if got := runSessionSpool(t, "sess_a", "widget --force all", sessionTestNow.Add(LessonRepeatAfter-time.Minute)); got != "" {
		t.Fatalf("inside the repeat window the lesson stays suppressed: %q", got)
	}
	if got := runSessionSpool(t, "sess_a", "widget --force all", sessionTestNow.Add(LessonRepeatAfter)); !strings.Contains(got, lesson.Apply) {
		t.Fatalf("after LessonRepeatAfter the lesson must be served again: %q", got)
	}
}

func TestSuppressedLessonsLeaveTheirPlaceToTheNextMatch(t *testing.T) {
	homePath := sessionTestHome(t)
	first, second, third := sessionTestLesson(1, "First advice."), sessionTestLesson(2, "Second advice."), sessionTestLesson(3, "Third advice.")
	writeSessionTestIndex(t, homePath, first, second, third)
	got := runSessionSpool(t, "sess_a", "widget --force all", sessionTestNow)
	if !strings.Contains(got, first.Apply) || !strings.Contains(got, second.Apply) || strings.Contains(got, third.Apply) {
		t.Fatalf("first call serves the two best matches: %q", got)
	}
	got = runSessionSpool(t, "sess_a", "widget --force all", sessionTestNow.Add(time.Minute))
	if strings.Contains(got, first.Apply) || strings.Contains(got, second.Apply) || !strings.Contains(got, third.Apply) {
		t.Fatalf("second call must serve the third match in the freed place: %q", got)
	}
	line := lastSessionSpoolLine(t, homePath)
	if strings.Join(line.Lessons, ",") != third.ID || strings.Join(line.Suppressed, ",") != first.ID+","+second.ID {
		t.Fatalf("spool line = %+v", line)
	}
}

func TestLessonSessionFailsOpen(t *testing.T) {
	lesson := sessionTestLesson(1, "Run widget --dry-run before --force.")

	t.Run("corrupt state", func(t *testing.T) {
		homePath := sessionTestHome(t)
		writeSessionTestIndex(t, homePath, lesson)
		runSessionSpool(t, "sess_a", "widget --force all", sessionTestNow)
		statePath := filepath.Join(homePath, filepath.FromSlash(lessonSessionDir), hashStr("sess_a")+".json")
		if err := os.WriteFile(statePath, []byte("{not json"), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := runSessionSpool(t, "sess_a", "widget --force all", sessionTestNow.Add(time.Minute)); !strings.Contains(got, lesson.Apply) {
			t.Fatalf("corrupt state must serve as before: %q", got)
		}
	})

	t.Run("missing session id", func(t *testing.T) {
		homePath := sessionTestHome(t)
		writeSessionTestIndex(t, homePath, lesson)
		for i := 0; i < 2; i++ {
			if got := runSessionSpool(t, "", "widget --force all", sessionTestNow.Add(time.Duration(i)*time.Minute)); !strings.Contains(got, lesson.Apply) {
				t.Fatalf("call %d without a session id must serve as before: %q", i, got)
			}
		}
		if lessonSessionDirExists(homePath) {
			t.Fatal("no session id must write no session state")
		}
	})

	t.Run("home refuses mutation", func(t *testing.T) {
		homePath := sessionTestHome(t)
		writeSessionTestIndex(t, homePath, lesson)
		if err := os.Remove(filepath.Join(homePath, home.ManifestName)); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 2; i++ {
			if got := runSessionSpool(t, "sess_a", "widget --force all", sessionTestNow.Add(time.Duration(i)*time.Minute)); !strings.Contains(got, lesson.Apply) {
				t.Fatalf("call %d in a home that refuses mutation must serve as before: %q", i, got)
			}
		}
		if lessonSessionDirExists(homePath) {
			t.Fatal("a home that refuses mutation must get no session state")
		}
	})

	t.Run("lock held elsewhere", func(t *testing.T) {
		homePath := sessionTestHome(t)
		writeSessionTestIndex(t, homePath, lesson)
		runSessionSpool(t, "sess_a", "widget --force all", sessionTestNow)
		unlock, err := lockLessonSession(filepath.Join(homePath, filepath.FromSlash(lessonSessionDir), hashStr("sess_a")+".lock"), time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		defer unlock()
		start := time.Now()
		if got := runSessionSpool(t, "sess_a", "widget --force all", sessionTestNow.Add(time.Minute)); !strings.Contains(got, lesson.Apply) {
			t.Fatalf("a lock that cannot be taken must serve as before: %q", got)
		}
		if waited := time.Since(start); waited > 250*time.Millisecond {
			t.Fatalf("the hook waited %s for a held lock", waited)
		}
	})
}

func TestLessonEveryCallSwitchRestoresServingAndWritesNoState(t *testing.T) {
	homePath := sessionTestHome(t)
	lesson := sessionTestLesson(1, "Run widget --dry-run before --force.")
	writeSessionTestIndex(t, homePath, lesson)
	t.Setenv(LessonEveryCallEnv, "1")
	for i := 0; i < 3; i++ {
		if got := runSessionSpool(t, "sess_a", "widget --force all", sessionTestNow.Add(time.Duration(i)*time.Minute)); !strings.Contains(got, lesson.Apply) {
			t.Fatalf("call %d with the switch on must serve the lesson: %q", i, got)
		}
	}
	if lessonSessionDirExists(homePath) {
		t.Fatal("the switch must write no session state")
	}
	if line := lastSessionSpoolLine(t, homePath); len(line.Suppressed) != 0 {
		t.Fatalf("the switch suppresses nothing: %+v", line)
	}
}

func TestParallelCallsOfOneSessionServeALessonExactlyOnce(t *testing.T) {
	homePath := sessionTestHome(t)
	lesson := sessionTestLesson(1, "Run widget --dry-run before --force.")
	writeSessionTestIndex(t, homePath, lesson)
	wait, budget := lessonSessionLockWait, spoolLessonBudget
	lessonSessionLockWait, spoolLessonBudget = 10*time.Second, 10*time.Second
	defer func() { lessonSessionLockWait, spoolLessonBudget = wait, budget }()
	for round := 0; round < 10; round++ {
		session := fmt.Sprintf("sess_parallel_%d", round)
		var wg sync.WaitGroup
		var mu sync.Mutex
		servedCount := 0
		start := make(chan struct{})
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				var stdout, stderr bytes.Buffer
				served := ""
				RunSpoolCommand("claude_code", "pre-tool-use", bytes.NewReader(sessionSpoolInput(session, "widget --force all")), &stdout, &stderr, sessionTestNow,
					func(lessons string) any { served = lessons; return map[string]string{} })
				mu.Lock()
				if strings.Contains(served, lesson.Apply) {
					servedCount++
				}
				mu.Unlock()
			}()
		}
		close(start)
		wg.Wait()
		if servedCount != 1 {
			t.Fatalf("round %d: 8 parallel calls served the lesson %d times, want 1", round, servedCount)
		}
	}
}

func TestEachSubagentContextGetsTheLessonOnce(t *testing.T) {
	homePath := sessionTestHome(t)
	lesson := sessionTestLesson(1, "Run widget --dry-run before --force.")
	writeSessionTestIndex(t, homePath, lesson)
	at := func(minutes int) time.Time { return sessionTestNow.Add(time.Duration(minutes) * time.Minute) }

	if got := runAgentSpool(t, "sess_a", "", "widget --force all", at(0)); !strings.Contains(got, lesson.Apply) {
		t.Fatalf("main context, first match must serve: %q", got)
	}
	if got := runAgentSpool(t, "sess_a", "agent_one", "widget --force all", at(1)); !strings.Contains(got, lesson.Apply) {
		t.Fatalf("a subagent never saw the lesson the main context got; it must be served: %q", got)
	}
	if got := runAgentSpool(t, "sess_a", "agent_one", "widget --force all", at(2)); got != "" {
		t.Fatalf("second match in the same subagent must be suppressed: %q", got)
	}
	if got := runAgentSpool(t, "sess_a", "agent_two", "widget --force all", at(3)); !strings.Contains(got, lesson.Apply) {
		t.Fatalf("a second subagent must get the lesson: %q", got)
	}
	if got := runAgentSpool(t, "sess_a", "", "widget --force all", at(4)); got != "" {
		t.Fatalf("the main context must stay suppressed: %q", got)
	}
	dir := filepath.Join(homePath, filepath.FromSlash(lessonSessionDir))
	want := map[string]bool{
		hashStr("sess_a") + ".json":                              true,
		hashStr("sess_a") + "." + hashStr("agent_one") + ".json": true,
		hashStr("sess_a") + "." + hashStr("agent_two") + ".json": true,
	}
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if strings.Contains(entry.Name(), "sess_a") || strings.Contains(entry.Name(), "agent_") {
			t.Fatalf("raw id on disk: %s", entry.Name())
		}
		delete(want, entry.Name())
	}
	if len(want) != 0 {
		t.Fatalf("missing state files %v in %v", want, entries)
	}
}

func lessonSessionFiles(t *testing.T, homePath string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(homePath, filepath.FromSlash(lessonSessionDir)))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func TestCompactionForgetsTheMainContextOnly(t *testing.T) {
	homePath := sessionTestHome(t)
	lesson := sessionTestLesson(1, "Run widget --dry-run before --force.")
	writeSessionTestIndex(t, homePath, lesson)
	runAgentSpool(t, "sess_a", "", "widget --force all", sessionTestNow)
	runAgentSpool(t, "sess_a", "agent_one", "widget --force all", sessionTestNow)
	if _, _, err := LiveIngressSourcesForHome(homePath, "claude_code", "session-start", LiveInput{SessionID: "sess_a", Source: "resume"}, sessionTestNow); err != nil {
		t.Fatal(err)
	}
	if got := runAgentSpool(t, "sess_a", "", "widget --force all", sessionTestNow.Add(time.Minute)); got != "" {
		t.Fatalf("a session start that is not a compaction must keep the state: %q", got)
	}
	if _, _, err := LiveIngressSourcesForHome(homePath, "claude_code", "session-start", LiveInput{SessionID: "sess_a", Source: "compact"}, sessionTestNow); err != nil {
		t.Fatal(err)
	}
	if got := runAgentSpool(t, "sess_a", "", "widget --force all", sessionTestNow.Add(2*time.Minute)); !strings.Contains(got, lesson.Apply) {
		t.Fatalf("after a compaction the main context must get the lesson again: %q", got)
	}
	if got := runAgentSpool(t, "sess_a", "agent_one", "widget --force all", sessionTestNow.Add(3*time.Minute)); got != "" {
		t.Fatalf("a compaction of the main context must leave the subagent's state alone: %q", got)
	}
}

func TestSessionEndRemovesEveryFileOfThatSessionOnly(t *testing.T) {
	homePath := sessionTestHome(t)
	lesson := sessionTestLesson(1, "Run widget --dry-run before --force.")
	writeSessionTestIndex(t, homePath, lesson)
	runAgentSpool(t, "sess_a", "", "widget --force all", sessionTestNow)
	runAgentSpool(t, "sess_a", "agent_one", "widget --force all", sessionTestNow)
	runAgentSpool(t, "sess_b", "", "widget --force all", sessionTestNow)
	runAgentSpool(t, "sess_b", "agent_one", "widget --force all", sessionTestNow)
	if n := len(lessonSessionFiles(t, homePath)); n != 8 {
		t.Fatalf("setup: want 8 state and lock files, got %v", lessonSessionFiles(t, homePath))
	}
	deps := baseDeps()
	deps.HomePath = homePath
	if _, err := Run(Fixture{Hook: "session-end", Harness: "claude_code", SessionID: "sess_a", Cwd: t.TempDir()}, deps, sessionTestNow); err != nil {
		t.Fatal(err)
	}
	left := lessonSessionFiles(t, homePath)
	for _, name := range left {
		if strings.HasPrefix(name, hashStr("sess_a")) {
			t.Fatalf("session end left %s of the ended session: %v", name, left)
		}
	}
	if len(left) != 4 {
		t.Fatalf("the other session's 4 files must stay: %v", left)
	}
	if got := runAgentSpool(t, "sess_b", "", "widget --force all", sessionTestNow.Add(time.Minute)); got != "" {
		t.Fatalf("the other session must keep its state: %q", got)
	}
}

func TestLockWaitStaysInsideTheCallBudget(t *testing.T) {
	homePath := sessionTestHome(t)
	lesson := sessionTestLesson(1, "Run widget --dry-run before --force.")
	writeSessionTestIndex(t, homePath, lesson)
	runSessionSpool(t, "sess_a", "widget --force all", sessionTestNow)
	wait, budget := lessonSessionLockWait, spoolLessonBudget
	lessonSessionLockWait, spoolLessonBudget = 10*time.Second, 0
	defer func() { lessonSessionLockWait, spoolLessonBudget = wait, budget }()
	unlock, err := lockLessonSession(filepath.Join(homePath, filepath.FromSlash(lessonSessionDir), hashStr("sess_a")+".lock"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	start := time.Now()
	if got := runSessionSpool(t, "sess_a", "widget --force all", sessionTestNow.Add(time.Minute)); !strings.Contains(got, lesson.Apply) {
		t.Fatalf("a used-up budget with the lock held elsewhere must serve as before: %q", got)
	}
	if waited := time.Since(start); waited > time.Second {
		t.Fatalf("the call waited %s for the lock with no budget left", waited)
	}
}

func TestSessionEndScanRunsAfterTheCloseAndStopsAtItsDeadline(t *testing.T) {
	homePath, notes := noteOpensFixtureHome(t)
	store, err := work.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w, _ := store.Create(work.CreateInput{Owner: "o", SuccessPredicate: "p"}, fixedNow)
	store.Claim(w.ID, "claude_code", fixedNow)
	store.Advance(w.ID, work.AdvanceInput{To: "running", Actor: "claude_code"}, fixedNow)
	store.Advance(w.ID, work.AdvanceInput{To: "verifying", Actor: "claude_code"}, fixedNow)
	path := writeTranscript(t, t.TempDir(), claudeToolUse(t, "r1", "Read", map[string]any{"file_path": filepath.Join(notes, "shelf.md")})+"\n")

	clock, deadline := noteOpensClock, sessionEndScanDeadline
	defer func() { noteOpensClock, sessionEndScanDeadline = clock, deadline }()
	stateAtScan := ""
	noteOpensClock = func() time.Time {
		if stateAtScan == "" {
			current, _ := store.Get(w.ID)
			stateAtScan = string(current.State)
		}
		return fixedNow
	}
	sessionEndScanDeadline = func(Fixture) time.Time { return fixedNow.Add(-time.Second) }

	deps := baseDeps()
	deps.Store = store
	deps.HomePath = homePath
	res, err := Run(Fixture{Hook: "session-end", Harness: "claude_code", SessionID: "sess_close", WorkID: w.ID, MoveType: "outward_delta", Outcome: "completed", Summary: "done", Cwd: t.TempDir(), TranscriptPath: path}, deps, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if got := kinds(res.Produced); len(got) != 2 || got[0] != "receipt" || got[1] != "transition" {
		t.Fatalf("produced = %v, want the receipt and the close even with the scan deadline passed", got)
	}
	if stateAtScan != "completed" {
		t.Fatalf("the note scan ran while the work was %q; it must run after the close", stateAtScan)
	}
	recs := readNoteOpensLines(t, homePath)
	if len(recs) != 1 || !recs[0].Truncated || len(recs[0].Opened) != 0 {
		t.Fatalf("want one record marked truncated with nothing read, got %+v", recs)
	}
}
