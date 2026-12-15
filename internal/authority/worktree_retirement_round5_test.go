package authority

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func assertRetirementWorktreeKept(t *testing.T, fixture retirementGitFixture, detached string, result WorktreeRetirementResult, err error) {
	t.Helper()
	if err == nil || result.Status == "completed" || result.CheckoutRetired() {
		t.Fatalf("apply was not refused: result=%+v err=%v", result, err)
	}
	if got := retirementGitOutput(t, detached, "rev-parse", "HEAD"); got != fixture.candidateTip {
		t.Fatalf("worktree HEAD changed: %s", got)
	}
	list := retirementGitOutput(t, fixture.repo, "worktree", "list", "--porcelain")
	if !strings.Contains(list, "worktree "+detached+"\n") || strings.Contains(list, "compound-retirement-quarantine") {
		t.Fatalf("worktree not back at its original path:\n%s", list)
	}
}

func TestApplyWorktreeRetirementRefusesWhileProcessUsesWorktree(t *testing.T) {
	fixture, detached, home, paths, report := detachedRetirementFixture(t)
	holder := exec.Command("sleep", "120")
	holder.Dir = detached
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = holder.Process.Kill()
		_ = holder.Wait()
	})
	runner := &hookedRetirementGit{delegate: ExecWorktreeRetirementGit{}}
	moved := false
	runner.after = func(_ string, args []string) {
		if len(args) == 4 && args[0] == "worktree" && args[1] == "move" && args[2] == detached {
			moved = true
		}
	}
	records := 0
	result, err := ApplyWorktreeRetirement(context.Background(), retirementApplyRequestForTest(home, paths, report, fixture.candidateTip), successfulRetirementApplyDependencies(runner, &records), time.Now())
	if !moved {
		t.Fatalf("worktree was never quarantined: result=%+v err=%v", result, err)
	}
	if err == nil || !strings.Contains(err.Error(), "process") {
		t.Fatalf("apply ignored a process inside the worktree: result=%+v err=%v", result, err)
	}
	assertRetirementWorktreeKept(t, fixture, detached, result, err)
}

func TestApplyWorktreeRetirementRefusesWithoutLsof(t *testing.T) {
	fixture, detached, home, paths, report := detachedRetirementFixture(t)
	previous := retirementLsofCandidates
	retirementLsofCandidates = []string{filepath.Join(t.TempDir(), "no-lsof")}
	t.Cleanup(func() { retirementLsofCandidates = previous })
	records := 0
	result, err := ApplyWorktreeRetirement(context.Background(), retirementApplyRequestForTest(home, paths, report, fixture.candidateTip), successfulRetirementApplyDependencies(ExecWorktreeRetirementGit{}, &records), time.Now())
	if err == nil || !strings.Contains(err.Error(), "lsof is not available") {
		t.Fatalf("apply without lsof was not refused for that reason: result=%+v err=%v", result, err)
	}
	assertRetirementWorktreeKept(t, fixture, detached, result, err)
}

func TestBuildWorktreeRetirementPlanBlocksHiddenIndexEntries(t *testing.T) {
	for _, flag := range []string{"--assume-unchanged", "--skip-worktree"} {
		t.Run(flag, func(t *testing.T) {
			fixture := newRetirementGitFixture(t)
			tracked := strings.Split(retirementGitOutput(t, fixture.worktree, "ls-files"), "\n")[0]
			retirementRunGit(t, fixture.worktree, "update-index", flag, tracked)
			if err := os.WriteFile(filepath.Join(fixture.worktree, tracked), []byte("hidden edit\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if status := retirementGitOutput(t, fixture.worktree, "status", "--porcelain=v1", "--untracked-files=all"); status != "" {
				t.Fatalf("fixture edit is visible to status, so it does not test the hidden case: %q", status)
			}
			plan, err := BuildWorktreeRetirementPlan(context.Background(), retirementPlanRequest(fixture), WorktreeRetirementDependencies{RecoveryInventoryPreflight: testRetirementRecoveryPreflight,
				Git: ExecWorktreeRetirementGit{}, Liveness: staticRetirementLiveness{state: WorktreeLivenessUnused},
			}, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if plan.Eligible || !strings.Contains(strings.Join(plan.BlockReasons, ","), "worktree_hidden_index_entries") {
				t.Fatalf("hidden index entry not blocked: eligible=%v reasons=%v", plan.Eligible, plan.BlockReasons)
			}
		})
	}
}

func TestApplyWorktreeRetirementRefusesHiddenIndexEntryAddedBeforeRemoval(t *testing.T) {
	fixture, detached, home, paths, report := detachedRetirementFixture(t)
	tracked := strings.Split(retirementGitOutput(t, detached, "ls-files"), "\n")[0]
	runner := &hookedRetirementGit{delegate: ExecWorktreeRetirementGit{}}
	fired := false
	runner.before = func(_ string, args []string) {
		if fired || len(args) != 4 || args[0] != "worktree" || args[1] != "move" || args[2] != detached {
			return
		}
		fired = true
		retirementRunGit(t, detached, "update-index", "--assume-unchanged", tracked)
		if err := os.WriteFile(filepath.Join(detached, tracked), []byte("hidden late edit\n"), 0o644); err != nil {
			t.Errorf("hidden edit: %v", err)
		}
	}
	records := 0
	result, err := ApplyWorktreeRetirement(context.Background(), retirementApplyRequestForTest(home, paths, report, fixture.candidateTip), successfulRetirementApplyDependencies(runner, &records), time.Now())
	if !fired {
		t.Fatal("hidden edit never happened")
	}
	if err == nil || !strings.Contains(err.Error(), "assume-unchanged") {
		t.Fatalf("apply ignored a hidden index entry: result=%+v err=%v", result, err)
	}
	assertRetirementWorktreeKept(t, fixture, detached, result, err)
	body, readErr := os.ReadFile(filepath.Join(detached, tracked))
	if readErr != nil || string(body) != "hidden late edit\n" {
		t.Fatalf("hidden edit lost: %q %v", body, readErr)
	}
}
