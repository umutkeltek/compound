package work

import (
	"errors"
	"testing"
)

func delegateThroughLauncher(t *testing.T, profile func(string) (string, error)) (DelegateResult, *fakeSessionRunner) {
	t.Helper()
	installTestDelegateExecutionProfileHarnessTupleWithRouteKind(t, "fixture/model", "auto/build", "", "switchback")
	originalReadiness := DelegateHarnessReadiness
	originalCapacity := LaneCapacityGuard
	originalProfile := DelegateLauncherProfile
	t.Cleanup(func() {
		DelegateHarnessReadiness = originalReadiness
		LaneCapacityGuard = originalCapacity
		DelegateLauncherProfile = originalProfile
	})
	DelegateHarnessReadiness = func(DelegateHarnessReadinessRequest) (DelegateHarnessReadinessResult, error) {
		return DelegateHarnessReadinessResult{Ready: true}, nil
	}
	LaneCapacityGuard = fakeGuard(false, false, "ready", "ok")
	DelegateLauncherProfile = profile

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
	if err != nil {
		t.Fatal(err)
	}
	return result, runner
}

func TestDelegateLauncherPinsPermissionTargetProfile(t *testing.T) {
	var askedHome string
	result, runner := delegateThroughLauncher(t, func(home string) (string, error) {
		askedHome = home
		return "/fixture/claude-profile", nil
	})
	if result.Status != "spawned" || len(runner.creates) != 1 {
		t.Fatalf("launcher delegate did not spawn: %+v creates=%d", result, len(runner.creates))
	}
	if askedHome == "" {
		t.Fatal("launcher profile authority was not asked for the store home")
	}
	if got := runner.creates[0].Environment["CLAUDE_SEAT_PROFILE"]; got != "/fixture/claude-profile" {
		t.Fatalf("CLAUDE_SEAT_PROFILE = %q, want the permission target profile", got)
	}
}

func TestDelegateLauncherRefusesWithoutProfileAuthority(t *testing.T) {
	for name, profile := range map[string]func(string) (string, error){
		"not installed": nil,
		"load failure":  func(string) (string, error) { return "", errors.New("authority unreadable") },
	} {
		t.Run(name, func(t *testing.T) {
			result, runner := delegateThroughLauncher(t, profile)
			if result.Refusal == nil || result.Refusal.Reason != "launcher_profile_unresolved" {
				t.Fatalf("refusal = %+v, want launcher_profile_unresolved", result.Refusal)
			}
			if len(runner.creates) != 0 || result.RunAttemptID != "" {
				t.Fatalf("launch started without the profile: creates=%d attempt=%q", len(runner.creates), result.RunAttemptID)
			}
		})
	}
}

func TestDelegatePlainClaudeNeedsNoLauncherProfile(t *testing.T) {
	if env, err := delegateLauncherEnvironment("/home", "/usr/local/bin/claude"); err != nil || env != nil {
		t.Fatalf("plain claude env=%v err=%v, want none", env, err)
	}
}
