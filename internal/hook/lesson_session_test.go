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
	fields := map[string]any{"hook_event_name": "PreToolUse", "cwd": "/repo", "tool_name": "Bash", "tool_input": map[string]any{"command": command}}
	if sessionID != "" {
		fields["session_id"] = sessionID
	}
	encoded, _ := json.Marshal(fields)
	return encoded
}

func runSessionSpool(t *testing.T, sessionID, command string, now time.Time) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	served := ""
	code := RunSpoolCommand("claude_code", "pre-tool-use", bytes.NewReader(sessionSpoolInput(sessionID, command)), &stdout, &stderr, now,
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
		unlock, err := lockLessonSession(filepath.Join(homePath, filepath.FromSlash(lessonSessionDir), hashStr("sess_a")+".lock"))
		if err != nil {
			t.Fatal(err)
		}
		defer unlock()
		start := time.Now()
		if got := runSessionSpool(t, "sess_a", "widget --force all", sessionTestNow.Add(time.Minute)); !strings.Contains(got, lesson.Apply) {
			t.Fatalf("a lock that cannot be taken must serve as before: %q", got)
		}
		if waited := time.Since(start); waited > LessonMatchBudget+lessonSessionLockWait+time.Second {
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
	wait := lessonSessionLockWait
	lessonSessionLockWait = 10 * time.Second
	defer func() { lessonSessionLockWait = wait }()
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
