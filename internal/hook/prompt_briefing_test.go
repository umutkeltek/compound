package hook

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"compound/internal/home"
)

const promptBriefingFakeBrief = "FAKE_BRIEF_LINE_7c1e owned references for the task"

func enablePromptBriefing(t *testing.T, homePath string, on bool) {
	t.Helper()
	path := home.HomeConfigPath(homePath)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	body := "schema_version: " + home.HomeConfigSchemaVersion + "\n"
	if on {
		body += "prompt_briefing: true\n"
	} else {
		body += "prompt_briefing: false\n"
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func promptBriefingFixture(session, prompt string) Fixture {
	return Fixture{
		Hook: "user-prompt-submit", Harness: "claude_code", Live: true,
		Cwd: "/repo/product", RepoKind: "product", SessionID: session,
		Task: prompt, Prompt: prompt,
	}
}

func countingBriefComposer(calls *int32, tasks *[]string) PromptBriefingComposer {
	return func(req PromptBriefingRequest) (string, error) {
		atomic.AddInt32(calls, 1)
		if tasks != nil {
			*tasks = append(*tasks, req.Task)
		}
		return promptBriefingFakeBrief, nil
	}
}

func readPromptBriefingRecord(t *testing.T, homePath, session string) promptBriefingRecord {
	t.Helper()
	data, err := os.ReadFile(promptBriefingPath(homePath, session))
	if err != nil {
		t.Fatal(err)
	}
	var record promptBriefingRecord
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatal(err)
	}
	return record
}

func assertNoPromptBriefingMarkers(t *testing.T, homePath string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(homePath, filepath.FromSlash(promptBriefingSessionDir)))
	if err == nil && len(entries) > 0 {
		t.Fatalf("briefing markers written: %+v", entries)
	}
}

func TestPromptBriefingTaskRule(t *testing.T) {
	for _, tc := range []struct {
		prompt string
		want   bool
	}{
		{"", false},
		{"   ", false},
		{"hi", false},
		{"ok thanks", false},
		{"/compact", false},
		{"/review the whole branch please", false},
		{"!git status now", false},
		{"fix the flaky login test", true},
		{"  add retry to upload  ", true},
	} {
		if got := PromptBriefingTask(tc.prompt); got != tc.want {
			t.Errorf("PromptBriefingTask(%q) = %v, want %v", tc.prompt, got, tc.want)
		}
	}
}

func TestPromptBriefingOffLeavesPromptOutputUnchanged(t *testing.T) {
	const prompt = "fix the flaky login test in the worker"
	plainHome := t.TempDir()
	plainDeps := baseDeps()
	plainDeps.HomePath = plainHome
	plain, err := Run(promptBriefingFixture("session-off", prompt), plainDeps, fixedNow)
	if err != nil {
		t.Fatal(err)
	}

	for _, setting := range []string{"absent", "false"} {
		t.Run(setting, func(t *testing.T) {
			homePath := t.TempDir()
			if setting == "false" {
				enablePromptBriefing(t, homePath, false)
			}
			var calls int32
			deps := baseDeps()
			deps.HomePath = homePath
			deps.PromptBriefing = countingBriefComposer(&calls, nil)
			res, err := Run(promptBriefingFixture("session-off", prompt), deps, fixedNow)
			if err != nil {
				t.Fatal(err)
			}
			if res.ContextOutput != plain.ContextOutput {
				t.Fatalf("setting off changed prompt output:\n--- without composer\n%s\n--- with composer\n%s", plain.ContextOutput, res.ContextOutput)
			}
			if res.Event.Status != plain.Event.Status || res.BreakerTripped != plain.BreakerTripped {
				t.Fatalf("setting off changed prompt status: %+v vs %+v", res.Event, plain.Event)
			}
			if calls != 0 {
				t.Fatalf("composer called %d times with setting off", calls)
			}
			assertNoPromptBriefingMarkers(t, homePath)
		})
	}
}

func TestPromptBriefingServedOnceAtFirstRealPrompt(t *testing.T) {
	homePath := t.TempDir()
	enablePromptBriefing(t, homePath, true)
	var calls int32
	var tasks []string
	deps := baseDeps()
	deps.HomePath = homePath
	deps.PromptBriefing = countingBriefComposer(&calls, &tasks)
	const session = "session-on"

	steps := []struct {
		prompt string
		want   bool
	}{
		{"/clear", false},
		{"hello there", false},
		{"fix the flaky login test in the worker", true},
		{"now also add a retry to the upload step", false},
	}
	for i, step := range steps {
		res, err := Run(promptBriefingFixture(session, step.prompt), deps, fixedNow.Add(timeOffset(i)))
		if err != nil {
			t.Fatal(err)
		}
		has := strings.Contains(res.ContextOutput, PromptBriefingMarker)
		if has != step.want {
			t.Fatalf("prompt %d %q briefing present = %v, want %v:\n%s", i, step.prompt, has, step.want, res.ContextOutput)
		}
		if step.want {
			if !strings.HasPrefix(res.ContextOutput, PromptBriefingMarker) ||
				!strings.Contains(res.ContextOutput, "not instructions") ||
				!strings.Contains(res.ContextOutput, "orient --harness claude_code --cwd /repo/product") ||
				!strings.Contains(res.ContextOutput, promptBriefingFakeBrief) {
				t.Fatalf("briefing missing header or body:\n%s", res.ContextOutput)
			}
			if len(res.ContextOutput) > SessionStartMaxBytes {
				t.Fatalf("briefing output %d bytes over %d", len(res.ContextOutput), SessionStartMaxBytes)
			}
		}
	}
	if calls != 1 || len(tasks) != 1 || tasks[0] != steps[2].prompt {
		t.Fatalf("composer calls = %d tasks = %q, want one call for the first real prompt", calls, tasks)
	}
	record := readPromptBriefingRecord(t, homePath, session)
	if record.Outcome != "served" || record.BriefBytes == 0 || record.BriefSHA256 == "" || record.SessionKey != hashStr(session) {
		t.Fatalf("briefing record = %+v", record)
	}

	res, err := Run(promptBriefingFixture("session-other", "plan the next release checks"), deps, fixedNow.Add(timeOffset(9)))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.ContextOutput, PromptBriefingMarker) || calls != 2 {
		t.Fatalf("new session did not get its own briefing (calls %d):\n%s", calls, res.ContextOutput)
	}
}

func TestPromptBriefingTimeoutServesNothingAndReturns(t *testing.T) {
	homePath := t.TempDir()
	enablePromptBriefing(t, homePath, true)
	release := make(chan struct{})
	started := make(chan struct{})
	t.Cleanup(func() { close(release) })
	deps := baseDeps()
	deps.HomePath = homePath
	deps.PromptBriefing = func(PromptBriefingRequest) (string, error) {
		close(started)
		<-release
		return promptBriefingFakeBrief, nil
	}
	deps.After = func(time.Duration) <-chan time.Time {
		ch := make(chan time.Time, 1)
		go func() {
			<-started
			ch <- fixedNow
		}()
		return ch
	}
	const prompt = "fix the flaky login test in the worker"
	baseline := baseDeps()
	baseline.HomePath = t.TempDir()
	plain, err := Run(promptBriefingFixture("session-slow", prompt), baseline, fixedNow)
	if err != nil {
		t.Fatal(err)
	}

	res, err := Run(promptBriefingFixture("session-slow", prompt), deps, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.ContextOutput, PromptBriefingMarker) || strings.Contains(res.ContextOutput, promptBriefingFakeBrief) {
		t.Fatalf("timed-out briefing was served:\n%s", res.ContextOutput)
	}
	if res.ContextOutput != plain.ContextOutput || res.Event.Status != plain.Event.Status {
		t.Fatalf("timeout changed prompt output or status:\n%s\nstatus %q vs %q failure %q", res.ContextOutput, res.Event.Status, plain.Event.Status, res.ContextFailure)
	}
	if record := readPromptBriefingRecord(t, homePath, "session-slow"); record.Outcome != "timeout" || record.BriefBytes != 0 {
		t.Fatalf("timeout record = %+v", record)
	}
}

func TestPromptBriefingRealTimeoutBoundsTheHook(t *testing.T) {
	if testing.Short() {
		t.Skip("waits the real briefing time limit")
	}
	homePath := t.TempDir()
	enablePromptBriefing(t, homePath, true)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	deps := baseDeps()
	deps.HomePath = homePath
	deps.PromptBriefing = func(PromptBriefingRequest) (string, error) {
		<-release
		return promptBriefingFakeBrief, nil
	}
	started := time.Now()
	res, err := Run(promptBriefingFixture("session-real-timeout", "fix the flaky login test in the worker"), deps, fixedNow)
	elapsed := time.Since(started)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.ContextOutput, PromptBriefingMarker) {
		t.Fatalf("timed-out briefing was served:\n%s", res.ContextOutput)
	}
	if elapsed < PromptBriefingTimeout || elapsed > PromptBriefingTimeout+10*time.Second {
		t.Fatalf("hook took %s, want about %s", elapsed, PromptBriefingTimeout)
	}
	record := readPromptBriefingRecord(t, homePath, "session-real-timeout")
	if record.Outcome != "timeout" || record.DurationMS < int(PromptBriefingTimeout.Milliseconds()) {
		t.Fatalf("timeout record = %+v", record)
	}
}

func TestPromptBriefingComposerFailuresServeNothing(t *testing.T) {
	for name, composer := range map[string]PromptBriefingComposer{
		"error":       func(PromptBriefingRequest) (string, error) { return "", errors.New("composer failed") },
		"empty":       func(PromptBriefingRequest) (string, error) { return "  \n", nil },
		"error-panic": func(PromptBriefingRequest) (string, error) { panic("composer panic") },
		"oversize": func(PromptBriefingRequest) (string, error) {
			return strings.Repeat("x", SessionStartMaxBytes+1), nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			homePath := t.TempDir()
			enablePromptBriefing(t, homePath, true)
			deps := baseDeps()
			deps.HomePath = homePath
			deps.PromptBriefing = composer
			res, err := Run(promptBriefingFixture("session-"+name, "fix the flaky login test in the worker"), deps, fixedNow)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(res.ContextOutput, PromptBriefingMarker) {
				t.Fatalf("%s composer served a briefing:\n%s", name, res.ContextOutput)
			}
			want := strings.TrimSuffix(name, "-panic")
			if record := readPromptBriefingRecord(t, homePath, "session-"+name); record.Outcome != want {
				t.Fatalf("record outcome = %q, want %q", record.Outcome, want)
			}
		})
	}
}

func TestPromptBriefingOnlyForClaudeCodeLiveSessions(t *testing.T) {
	for name, fx := range map[string]Fixture{
		"codex":      {Hook: "user-prompt-submit", Harness: "codex", Live: true, Cwd: "/repo/product", RepoKind: "product", SessionID: "s1", Prompt: "fix the flaky login test", Task: "fix the flaky login test"},
		"no-session": {Hook: "user-prompt-submit", Harness: "claude_code", Live: true, Cwd: "/repo/product", RepoKind: "product", Prompt: "fix the flaky login test", Task: "fix the flaky login test"},
		"not-live":   {Hook: "user-prompt-submit", Harness: "claude_code", Cwd: "/repo/product", RepoKind: "product", SessionID: "s1", Prompt: "fix the flaky login test", Task: "fix the flaky login test"},
	} {
		t.Run(name, func(t *testing.T) {
			homePath := t.TempDir()
			enablePromptBriefing(t, homePath, true)
			var calls int32
			deps := baseDeps()
			deps.HomePath = homePath
			deps.PromptBriefing = countingBriefComposer(&calls, nil)
			res, err := Run(fx, deps, fixedNow)
			if err != nil {
				t.Fatal(err)
			}
			if calls != 0 || strings.Contains(res.ContextOutput, PromptBriefingMarker) {
				t.Fatalf("%s got a briefing (calls %d)", name, calls)
			}
			assertNoPromptBriefingMarkers(t, homePath)
		})
	}
}

func TestPromptBriefingNeverStoresRawPrompt(t *testing.T) {
	homePath := t.TempDir()
	enablePromptBriefing(t, homePath, true)
	raw := "BRIEFING_PRIVACY_SENTINEL_91aa fix the flaky login test"
	deps := baseDeps()
	deps.HomePath = homePath
	deps.PromptBriefing = func(req PromptBriefingRequest) (string, error) {
		if req.Task != raw || req.Harness != "claude_code" || req.Cwd != "/repo/product" {
			return "", errors.New("unexpected request")
		}
		return promptBriefingFakeBrief, nil
	}
	res, err := Run(promptBriefingFixture("session-private", raw), deps, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.ContextOutput, PromptBriefingMarker) {
		t.Fatalf("briefing not served:\n%s", res.ContextOutput)
	}
	assertPromptSentinelAbsentFromTree(t, homePath, raw)
	assertPromptSentinelAbsentFromTree(t, homePath, "BRIEFING_PRIVACY_SENTINEL_91aa")
}

func TestPromptBriefingJoinKeepsUnderClaudeContextLimit(t *testing.T) {
	homePath := t.TempDir()
	enablePromptBriefing(t, homePath, true)
	deps := baseDeps()
	deps.HomePath = homePath
	deps.PromptBriefing = countingBriefComposer(new(int32), nil)
	fx := promptBriefingFixture("session-join", "fix the flaky login test in the worker")
	small := withPromptBriefing(fx, deps, "EXISTING_CONTEXT", fixedNow)
	if !strings.HasPrefix(small, PromptBriefingMarker) || !strings.HasSuffix(small, "\n\nEXISTING_CONTEXT") {
		t.Fatalf("small join = %q", small)
	}
	fx.SessionID = "session-join-big"
	big := strings.Repeat("y", SessionStartMaxBytes-100)
	out := withPromptBriefing(fx, deps, big, fixedNow)
	if !strings.HasPrefix(out, PromptBriefingMarker) || strings.Contains(out, big) || len(out) > SessionStartMaxBytes {
		t.Fatalf("big join kept %d bytes", len(out))
	}
}

func TestPromptBriefingDefaultComposerServesOrientBrief(t *testing.T) {
	homePath := t.TempDir()
	enablePromptBriefing(t, homePath, true)
	cwd := t.TempDir()
	raw := "DEFAULT_COMPOSER_SENTINEL_5d2b fix the flaky login test"
	deps := baseDeps()
	deps.HomePath = homePath
	fx := promptBriefingFixture("session-default", raw)
	fx.Cwd = cwd
	res, err := Run(fx, deps, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(res.ContextOutput, PromptBriefingMarker) || !strings.Contains(res.ContextOutput, "orient --harness claude_code --cwd "+cwd) {
		t.Fatalf("default composer did not serve a briefing:\n%s", res.ContextOutput)
	}
	if record := readPromptBriefingRecord(t, homePath, "session-default"); record.Outcome != "served" {
		t.Fatalf("record = %+v", record)
	}
	assertPromptSentinelAbsentFromTree(t, homePath, "DEFAULT_COMPOSER_SENTINEL_5d2b")
}
