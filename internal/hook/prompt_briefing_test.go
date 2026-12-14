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

func forbidContextBuild(deps *Deps) *int32 {
	builds := new(int32)
	deps.BeforeContextBuild = func() { atomic.AddInt32(builds, 1) }
	return builds
}

func assertNoContextBuild(t *testing.T, builds *int32) {
	t.Helper()
	if n := atomic.LoadInt32(builds); n != 0 {
		t.Fatalf("per-prompt context build ran %d times with the briefing setting on", n)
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
	builds := forbidContextBuild(&deps)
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
		if res.Event.Status != "ok" || res.BreakerTripped || len(res.Produced) != 0 || res.Injection != nil {
			t.Fatalf("prompt %d %q: status %q breaker %v produced %d injection %v", i, step.prompt, res.Event.Status, res.BreakerTripped, len(res.Produced), res.Injection)
		}
		if !step.want {
			if res.ContextOutput != "" {
				t.Fatalf("prompt %d %q added context:\n%s", i, step.prompt, res.ContextOutput)
			}
			continue
		}
		want := promptBriefingHeader(promptBriefingFixture(session, step.prompt)) + "\n" + promptBriefingFakeBrief
		if res.ContextOutput != want {
			t.Fatalf("first real prompt output is not the briefing alone:\n%s", res.ContextOutput)
		}
		if strings.Contains(res.ContextOutput, "Compound Context Injection") ||
			!strings.HasPrefix(res.ContextOutput, PromptBriefingMarker) ||
			!strings.Contains(res.ContextOutput, "not instructions") ||
			!strings.Contains(res.ContextOutput, "orient --harness claude_code --cwd /repo/product") {
			t.Fatalf("briefing header or body wrong:\n%s", res.ContextOutput)
		}
	}
	assertNoContextBuild(t, builds)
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
	if !strings.HasPrefix(res.ContextOutput, PromptBriefingMarker) || calls != 2 {
		t.Fatalf("new session did not get its own briefing (calls %d):\n%s", calls, res.ContextOutput)
	}
	assertNoContextBuild(t, builds)
}

func TestPromptBriefingOnLaterPromptAddsNothingAndBuildsNothing(t *testing.T) {
	homePath := t.TempDir()
	enablePromptBriefing(t, homePath, true)
	var calls int32
	deps := baseDeps()
	deps.HomePath = homePath
	deps.PromptBriefing = countingBriefComposer(&calls, nil)
	const session = "session-later"
	if _, err := Run(promptBriefingFixture(session, "fix the flaky login test in the worker"), deps, fixedNow); err != nil {
		t.Fatal(err)
	}
	builds := forbidContextBuild(&deps)
	for i, prompt := range []string{
		"now also add a retry to the upload step",
		"run the package tests again please",
		"/compact",
		"thanks",
	} {
		res, err := Run(promptBriefingFixture(session, prompt), deps, fixedNow.Add(timeOffset(i+1)))
		if err != nil {
			t.Fatal(err)
		}
		if res.ContextOutput != "" || res.Summary != "" || res.Event.Status != "ok" || len(res.Produced) != 0 || res.Context != nil {
			t.Fatalf("later prompt %q added context or work: output %q summary %q status %q produced %d", prompt, res.ContextOutput, res.Summary, res.Event.Status, len(res.Produced))
		}
	}
	assertNoContextBuild(t, builds)
	if calls != 1 {
		t.Fatalf("composer calls = %d, want 1", calls)
	}
}

func TestPromptBriefingOnLeavesOtherHarnessesUnchanged(t *testing.T) {
	const prompt = "fix the flaky login test in the worker"
	for _, harnessName := range []string{"codex", "claude_minimax"} {
		t.Run(harnessName, func(t *testing.T) {
			fx := promptBriefingFixture("session-"+harnessName, prompt)
			fx.Harness = harnessName
			offDeps := baseDeps()
			offDeps.HomePath = t.TempDir()
			off, offErr := Run(fx, offDeps, fixedNow)

			homePath := t.TempDir()
			enablePromptBriefing(t, homePath, true)
			var calls int32
			onDeps := baseDeps()
			onDeps.HomePath = homePath
			onDeps.PromptBriefing = countingBriefComposer(&calls, nil)
			on, onErr := Run(fx, onDeps, fixedNow)
			if offErr != nil || onErr != nil {
				t.Fatalf("prompt hook failed: off %v on %v", offErr, onErr)
			}
			if strings.TrimSpace(off.ContextOutput) == "" && !off.BreakerTripped {
				t.Fatalf("%s baseline produced no context; the comparison proves nothing", harnessName)
			}
			if on.ContextOutput != off.ContextOutput || on.Event.Status != off.Event.Status || on.BreakerTripped != off.BreakerTripped {
				t.Fatalf("setting on changed %s prompt output:\n--- off\n%s\n--- on\n%s", harnessName, off.ContextOutput, on.ContextOutput)
			}
			if calls != 0 {
				t.Fatalf("composer called %d times for %s", calls, harnessName)
			}
			assertNoPromptBriefingMarkers(t, homePath)
		})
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
	builds := forbidContextBuild(&deps)
	res, err := Run(promptBriefingFixture("session-slow", "fix the flaky login test in the worker"), deps, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if res.ContextOutput != "" || res.Event.Status != "ok" || res.BreakerTripped {
		t.Fatalf("timeout: output %q status %q breaker %v", res.ContextOutput, res.Event.Status, res.BreakerTripped)
	}
	assertNoContextBuild(t, builds)
	if record := readPromptBriefingRecord(t, homePath, "session-slow"); record.Outcome != "timeout" || record.BriefBytes != 0 {
		t.Fatalf("timeout record = %+v", record)
	}
}

func TestPromptBriefingRealTimeoutBoundsTheHook(t *testing.T) {
	t.Parallel()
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
	builds := forbidContextBuild(&deps)
	started := time.Now()
	res, err := Run(promptBriefingFixture("session-real-timeout", "fix the flaky login test in the worker"), deps, fixedNow)
	elapsed := time.Since(started)
	if err != nil {
		t.Fatal(err)
	}
	if res.ContextOutput != "" {
		t.Fatalf("timed-out briefing was served:\n%s", res.ContextOutput)
	}
	assertNoContextBuild(t, builds)
	if elapsed < PromptBriefingTimeout || elapsed > PromptBriefingTimeout+2*time.Second {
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
			if res.ContextOutput != "" {
				t.Fatalf("%s composer served context:\n%s", name, res.ContextOutput)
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
