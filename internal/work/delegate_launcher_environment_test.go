package work

import (
	"errors"
	"strings"
	"testing"
)

type launcherEnvironmentFunc func(homePath, launcher, executable string) (map[string]string, error)

func delegateThroughLauncher(t *testing.T, executable string, environment launcherEnvironmentFunc) (DelegateResult, *fakeSessionRunner) {
	t.Helper()
	return delegateThroughLauncherWithReadiness(t, executable, environment, func(DelegateHarnessReadinessRequest) (DelegateHarnessReadinessResult, error) {
		return DelegateHarnessReadinessResult{Ready: true}, nil
	})
}

func delegateThroughLauncherWithReadiness(t *testing.T, executable string, environment launcherEnvironmentFunc, readiness DelegateHarnessReadinessFunc) (DelegateResult, *fakeSessionRunner) {
	t.Helper()
	installTestDelegateExecutionProfileHarnessTupleWithRouteKind(t, "fixture/model", "auto/build", "", "switchback")
	fixtureResolver := DelegateHarnessResolver
	originalReadiness := DelegateHarnessReadiness
	originalCapacity := LaneCapacityGuard
	originalEnvironment := DelegateLauncherEnvironment
	t.Cleanup(func() {
		DelegateHarnessResolver = fixtureResolver
		DelegateHarnessReadiness = originalReadiness
		LaneCapacityGuard = originalCapacity
		DelegateLauncherEnvironment = originalEnvironment
	})
	DelegateHarnessResolver = func(req DelegateHarnessResolveRequest) (DelegateHarnessResolution, error) {
		resolution, err := fixtureResolver(req)
		resolution.LauncherExecutable = executable
		return resolution, err
	}
	DelegateHarnessReadiness = readiness
	LaneCapacityGuard = fakeGuard(false, false, "ready", "ok")
	DelegateLauncherEnvironment = environment

	store := newExperimentalDelegateStore(t)
	workID := prepareClaimedWork(t, store, "codex", "", "")
	runner := newFakeRunner()
	result, err := store.Delegate(DelegateOptions{
		WorkID:    workID,
		Harness:   "claude_code",
		Command:   "/opt/fixture/bin/" + delegateClaudeLauncher,
		Workspace: t.TempDir(),
		Now:       fixedNow,
	}, runner)
	if err != nil && !strings.Contains(err.Error(), "launcher environment") {
		t.Fatal(err)
	}
	return result, runner
}

func fixtureLauncherEnvironment(home, _, executable string) (map[string]string, error) {
	return map[string]string{
		"CLAUDE_SEAT_PROFILE":        "/fixture/.claude",
		"CLAUDE_SEAT_EXECUTABLE":     executable,
		"CLAUDE_UNATTENDED_GOVERNED": "1",
	}, nil
}

func TestDelegateLauncherBindsResolvedEnvironment(t *testing.T) {
	var askedHome, askedLauncher, askedExecutable string
	result, runner := delegateThroughLauncher(t, "/opt/fixture/bin/claude", func(home, launcher, executable string) (map[string]string, error) {
		askedHome, askedLauncher, askedExecutable = home, launcher, executable
		return fixtureLauncherEnvironment(home, launcher, executable)
	})
	if result.Status != "spawned" || len(runner.creates) != 1 {
		t.Fatalf("launcher delegate did not spawn: %+v creates=%d", result, len(runner.creates))
	}
	if askedHome == "" || askedLauncher != "/opt/fixture/bin/"+delegateClaudeLauncher || askedExecutable != "/opt/fixture/bin/claude" {
		t.Fatalf("launcher environment asked home=%q launcher=%q executable=%q", askedHome, askedLauncher, askedExecutable)
	}
	env := runner.creates[0].Environment
	for key, want := range map[string]string{
		"CLAUDE_SEAT_PROFILE":        "/fixture/.claude",
		"CLAUDE_SEAT_EXECUTABLE":     "/opt/fixture/bin/claude",
		"CLAUDE_UNATTENDED_GOVERNED": "1",
	} {
		if env[key] != want {
			t.Fatalf("%s = %q, want %q", key, env[key], want)
		}
	}
}

func TestDelegateLauncherRefusesWithoutEnvironmentAuthority(t *testing.T) {
	cases := map[string]struct {
		executable  string
		environment launcherEnvironmentFunc
	}{
		"not installed": {"/opt/fixture/bin/claude", nil},
		"load failure": {"/opt/fixture/bin/claude", func(string, string, string) (map[string]string, error) {
			return nil, errors.New("authority unreadable")
		}},
		"no pinned executable": {"", fixtureLauncherEnvironment},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			result, runner := delegateThroughLauncher(t, tc.executable, tc.environment)
			if result.Refusal == nil || result.Refusal.Reason != "launcher_profile_unresolved" {
				t.Fatalf("refusal = %+v, want launcher_profile_unresolved", result.Refusal)
			}
			if len(runner.creates) != 0 || result.RunAttemptID != "" {
				t.Fatalf("launch started without the environment: creates=%d attempt=%q", len(runner.creates), result.RunAttemptID)
			}
		})
	}
}

func TestDelegateLauncherRefusesWhenEnvironmentChangesBeforeSpawn(t *testing.T) {
	calls := 0
	result, runner := delegateThroughLauncher(t, "/opt/fixture/bin/claude", func(home, launcher, executable string) (map[string]string, error) {
		calls++
		env, err := fixtureLauncherEnvironment(home, launcher, executable)
		if calls > 1 {
			env["CLAUDE_SEAT_PROFILE"] = "/fixture/other-profile"
		}
		return env, err
	})
	if calls < 2 {
		t.Fatalf("launcher environment was not revalidated before spawn (calls=%d)", calls)
	}
	if len(runner.creates) != 0 || result.Status == "spawned" {
		t.Fatalf("spawned after the launcher environment changed: %+v creates=%d", result, len(runner.creates))
	}
}

func TestDelegatePlainClaudeNeedsNoLauncherEnvironment(t *testing.T) {
	if env, err := delegateLauncherEnvironment("/home", "/usr/local/bin/claude", ""); err != nil || env != nil {
		t.Fatalf("plain claude env=%v err=%v, want none", env, err)
	}
}

func TestDelegateLauncherRechecksEnvironmentRightBeforeStart(t *testing.T) {
	calls := 0
	result, runner := delegateThroughLauncher(t, "/opt/fixture/bin/claude", func(home, launcher, executable string) (map[string]string, error) {
		calls++
		env, err := fixtureLauncherEnvironment(home, launcher, executable)
		if calls > 2 {
			env["CLAUDE_SEAT_PROFILE"] = "/fixture/swapped-after-mint"
		}
		return env, err
	})
	if calls < 3 {
		t.Fatalf("launcher environment was not rechecked at the start boundary (calls=%d)", calls)
	}
	if len(runner.creates) != 0 || result.Status == "spawned" {
		t.Fatalf("started after the launcher environment changed at the start boundary: %+v creates=%d", result, len(runner.creates))
	}
	if result.Refusal == nil || result.Refusal.Reason != "prestart_refused" {
		t.Fatalf("refusal = %+v, want prestart_refused", result.Refusal)
	}
}

func collectedStartEvidence(posture string) []DelegateHarnessReadinessEvidence {
	return collectedStartEvidenceWithPack(posture, "sha256:pack")
}

func collectedStartEvidenceWithPack(posture, pack string) []DelegateHarnessReadinessEvidence {
	return []DelegateHarnessReadinessEvidence{
		{Kind: "executable", Ref: "/opt/fixture/bin/claude", Revision: "sha256:executable"},
		{Kind: "activation_argv", Ref: "argv://claude_code", Revision: "sha256:argv"},
		{Kind: "permission_authority", Ref: "authority://claude_code", Revision: "sha256:authority"},
		{Kind: "permission_posture", Ref: "harness-posture://claude_code", Revision: posture},
		{Kind: "blocking_hook_plan", Ref: "hook-plan://claude_code", Revision: "sha256:plan"},
		{Kind: "blocking_hook_installation", Ref: "hook://claude_code", Revision: "sha256:hook"},
		{Kind: "instruction_pack", Ref: "pack://claude_code", Revision: pack},
	}
}

func TestDelegateLauncherRefusesSettingsSwapRightBeforeStart(t *testing.T) {
	calls := 0
	result, runner := delegateThroughLauncherWithReadiness(t, "/opt/fixture/bin/claude", fixtureLauncherEnvironment, func(DelegateHarnessReadinessRequest) (DelegateHarnessReadinessResult, error) {
		calls++
		posture := "sha256:settings-readiness-checked"
		if calls > 2 {
			posture = "sha256:settings-replaced-at-same-path"
		}
		return DelegateHarnessReadinessResult{Ready: true, Evidence: collectedStartEvidence(posture)}, nil
	})
	if calls < 3 {
		t.Fatalf("readiness evidence was not rechecked at the start boundary (calls=%d)", calls)
	}
	if len(runner.creates) != 0 || result.Status == "spawned" {
		t.Fatalf("started after settings changed at the same path: %+v creates=%d", result, len(runner.creates))
	}
	if result.Refusal == nil || result.Refusal.Reason != "prestart_refused" || !strings.Contains(result.Refusal.Message, "permission, blocking-hook or instruction-pack evidence changed") {
		t.Fatalf("refusal = %+v, want prestart_refused for changed permission evidence", result.Refusal)
	}
	if result.RunAttemptID == "" {
		t.Fatal("prestart refusal lost its run attempt id")
	}
}

func TestDelegateLauncherStartsWhenStartEvidenceIsUnchanged(t *testing.T) {
	calls := 0
	result, runner := delegateThroughLauncherWithReadiness(t, "/opt/fixture/bin/claude", fixtureLauncherEnvironment, func(DelegateHarnessReadinessRequest) (DelegateHarnessReadinessResult, error) {
		calls++
		return DelegateHarnessReadinessResult{Ready: true, Evidence: collectedStartEvidence("sha256:settings-readiness-checked")}, nil
	})
	if calls < 3 {
		t.Fatalf("readiness evidence was not rechecked at the start boundary (calls=%d)", calls)
	}
	if result.Status != "spawned" || len(runner.creates) != 1 {
		t.Fatalf("unchanged start evidence did not spawn: %+v refusal=%+v creates=%d", result, result.Refusal, len(runner.creates))
	}
}

func TestDelegateLauncherRefusesInstructionPackChangeRightBeforeStart(t *testing.T) {
	calls := 0
	result, runner := delegateThroughLauncherWithReadiness(t, "/opt/fixture/bin/claude", fixtureLauncherEnvironment, func(DelegateHarnessReadinessRequest) (DelegateHarnessReadinessResult, error) {
		calls++
		pack := "sha256:pack"
		if calls > 2 {
			pack = "sha256:pack-rewritten"
		}
		return DelegateHarnessReadinessResult{Ready: true, Evidence: collectedStartEvidenceWithPack("sha256:settings-readiness-checked", pack)}, nil
	})
	if len(runner.creates) != 0 || result.Status == "spawned" {
		t.Fatalf("started after the instruction pack changed: %+v creates=%d", result, len(runner.creates))
	}
	if result.Refusal == nil || result.Refusal.Reason != "prestart_refused" || !strings.Contains(result.Refusal.Message, "instruction-pack") {
		t.Fatalf("refusal = %+v, want prestart_refused naming the instruction pack", result.Refusal)
	}
}
