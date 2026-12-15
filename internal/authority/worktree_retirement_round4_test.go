package authority

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func retirementStoreDirForTest(t *testing.T, home string) string {
	t.Helper()
	real, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	return WorktreeRetirementRecoveryStoreDir(real)
}

func retirementApplyRequestForTest(home string, paths WorktreeRetirementPlanPaths, report WorktreeRetirementReviewReport, tip string) WorktreeRetirementApplyRequest {
	return WorktreeRetirementApplyRequest{
		HomePath: home, PlanPath: paths.PlanPath, ReviewReportPath: report.ReviewPath,
		Actor: "codex:test", OwnerProof: validRetirementOwnerProof(), SourceProof: validRetirementSourceProof(tip),
	}
}

func detachedRetirementFixture(t *testing.T) (retirementGitFixture, string, string, WorktreeRetirementPlanPaths, WorktreeRetirementReviewReport) {
	t.Helper()
	fixture := newRetirementGitFixture(t)
	detached := filepath.Join(t.TempDir(), "detached")
	retirementRunGit(t, fixture.repo, "worktree", "add", "--detach", detached, fixture.candidateTip)
	detached, err := filepath.EvalSymlinks(detached)
	if err != nil {
		t.Fatal(err)
	}
	retirementRunGit(t, detached, "update-index", "-q", "--refresh")
	req := retirementPlanRequest(fixture)
	req.CandidateRef = ""
	req.WorktreePath = detached
	home, paths, report := authorizedRetirementRequestFixture(t, req)
	plan, err := LoadWorktreeRetirementPlan(paths.PlanPath)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.Eligible || plan.Worktree == nil || plan.Worktree.BranchRef != "" {
		t.Fatalf("detached fixture not an eligible detached plan: eligible=%v reasons=%v", plan.Eligible, plan.BlockReasons)
	}
	return fixture, detached, home, paths, report
}

func readOnlyStandsInForImmutableFlag(path string) (bool, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return false, err
	}
	return info.Mode().Perm()&0o222 == 0, nil
}

func useOnDiskRetirementSeal(t *testing.T) bool {
	t.Helper()
	previousSeal, previousCheck := sealRetirementStoredCopy, retirementStoredCopyIsImmutable
	sealRetirementStoredCopy, retirementStoredCopyIsImmutable = sealRetirementStoredCopyOnDisk, retirementStoredCopyImmutable
	t.Cleanup(func() { sealRetirementStoredCopy, retirementStoredCopyIsImmutable = previousSeal, previousCheck })
	probe := filepath.Join(t.TempDir(), "probe")
	if err := os.WriteFile(probe, []byte("probe"), 0o444); err != nil {
		t.Fatal(err)
	}
	immutable, err := sealRetirementStoredCopyOnDisk(probe)
	if immutable {
		t.Cleanup(func() { _ = unsealRetirementStoredCopyForTest(probe) })
	}
	return err == nil && immutable
}

func TestApplyWorktreeRetirementStoredCopyCannotBeRemovedBeforeRefDeletion(t *testing.T) {
	sealable := useOnDiskRetirementSeal(t)
	fixture := newRetirementGitFixture(t)
	home, paths, report := authorizedRetirementFixture(t, fixture)
	original := resolveRetirementTestProof(t, fixture.recoveryRef)
	stored := filepath.Join(retirementStoreDirForTest(t, home), strings.TrimPrefix(original.Digest, "sha256:")+".bundle")
	t.Cleanup(func() { _ = unsealRetirementStoredCopyForTest(stored) })
	runner := &hookedRetirementGit{delegate: ExecWorktreeRetirementGit{}}
	var rmErr error
	fired := false
	runner.before = func(_ string, args []string) {
		if len(args) > 1 && args[0] == "update-ref" && args[1] == "-d" && !fired {
			fired = true
			rmErr = exec.Command("rm", "-f", stored).Run()
			if err := os.Remove(original.Path); err != nil {
				t.Errorf("remove original bundle: %v", err)
			}
			if err := os.WriteFile(original.Path, []byte("garbage"), 0o644); err != nil {
				t.Errorf("replace original bundle: %v", err)
			}
		}
	}
	records := 0
	result, err := ApplyWorktreeRetirement(context.Background(), retirementApplyRequestForTest(home, paths, report, fixture.candidateTip), successfulRetirementApplyDependencies(runner, &records), time.Now())
	if !sealable {
		if err == nil || !strings.Contains(err.Error(), "recovery_store_seal: unavailable") || result.RecoveryStoreSeal != RetirementRecoverySealUnavailable {
			t.Fatalf("apply without an immutable flag was not refused: result=%+v err=%v", result, err)
		}
		if fired || records != 0 {
			t.Fatalf("apply without an immutable flag changed something: refDelete=%v records=%d", fired, records)
		}
		if !retirementGitRefExists(fixture.repo, fixture.candidateRef) {
			t.Fatal("candidate ref deleted without an immutable stored copy")
		}
		if _, statErr := os.Stat(fixture.worktree); statErr != nil {
			t.Fatalf("worktree removed without an immutable stored copy: %v", statErr)
		}
		return
	}
	if !fired {
		t.Fatal("ref deletion never ran")
	}
	if rmErr == nil {
		t.Fatal("rm -f removed the sealed stored copy")
	}
	if err != nil || result.Status != "completed" || result.RecoveryStoreSeal != RetirementRecoverySealImmutable {
		t.Fatalf("apply result=%+v err=%v", result, err)
	}
	proof := resolveRetirementTestProof(t, "sha256-file:"+strings.TrimPrefix(original.Digest, "sha256:")+":"+stored)
	if err := verifyRetirementRecoveryBundles(context.Background(), ExecWorktreeRetirementGit{}, fixture.repo, []WorktreeRetirementRecoveryProof{proof}, fixture.candidateTip); err != nil {
		t.Fatalf("stored copy no longer restores the candidate: %v", err)
	}
}

func TestVerifyRetirementStoredCopiesRefusesReplacedOrUnflaggedCopy(t *testing.T) {
	fixture := newRetirementGitFixture(t)
	home, paths, _ := authorizedRetirementFixture(t, fixture)
	plan, err := LoadWorktreeRetirementPlan(paths.PlanPath)
	if err != nil {
		t.Fatal(err)
	}
	checked, _, err := storeWorktreeRetirementRecoveryProofs(context.Background(), home, plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyRetirementStoredCopies(context.Background(), checked); err != nil {
		t.Fatalf("fresh stored copy refused: %v", err)
	}
	previousCheck := retirementStoredCopyIsImmutable
	retirementStoredCopyIsImmutable = retirementStoredCopyImmutable
	err = verifyRetirementStoredCopies(context.Background(), checked)
	retirementStoredCopyIsImmutable = previousCheck
	if err == nil || !strings.Contains(err.Error(), "immutable") {
		t.Fatalf("copy without the immutable flag passed: %v", err)
	}
	stored := checked.RecoveryProofs[0].Path
	_ = unsealRetirementStoredCopyForTest(stored)
	if err := os.Remove(stored); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stored, []byte("garbage"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := verifyRetirementStoredCopies(context.Background(), checked); err == nil {
		t.Fatal("replaced stored copy passed the pre-mutation check")
	}
}

func TestApplyWorktreeRetirementMovesDetachedWorktreeOutOfReachBeforeHeadCheck(t *testing.T) {
	fixture, detached, home, paths, report := detachedRetirementFixture(t)
	runner := &hookedRetirementGit{delegate: ExecWorktreeRetirementGit{}}
	moved, quarantine := false, ""
	var lateErr error
	runner.after = func(_ string, args []string) {
		if moved || len(args) != 4 || args[0] != "worktree" || args[1] != "move" || args[2] != detached {
			return
		}
		moved, quarantine = true, args[3]
		lateErr = exec.Command("git", "-C", detached, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "--allow-empty", "-m", "late").Run()
	}
	records := 0
	result, err := ApplyWorktreeRetirement(context.Background(), retirementApplyRequestForTest(home, paths, report, fixture.candidateTip), successfulRetirementApplyDependencies(runner, &records), time.Now())
	if !moved {
		t.Fatal("worktree was never moved into quarantine before removal")
	}
	if lateErr == nil {
		t.Fatal("a commit at the old worktree path succeeded after the quarantine move")
	}
	if err != nil || result.Status != "completed" {
		t.Fatalf("apply result=%+v err=%v", result, err)
	}
	if _, statErr := os.Lstat(detached); !os.IsNotExist(statErr) {
		t.Fatalf("%s still exists after retirement: %v", detached, statErr)
	}
	if result.QuarantinePath != quarantine || retirementGitOutput(t, quarantine, "rev-parse", "HEAD") != fixture.candidateTip {
		t.Fatalf("checkout not kept in quarantine at the sealed HEAD: %+v", result)
	}
}

func TestApplyWorktreeRetirementRestoresQuarantinedWorktreeThatMoved(t *testing.T) {
	fixture, detached, home, paths, report := detachedRetirementFixture(t)
	runner := &hookedRetirementGit{delegate: ExecWorktreeRetirementGit{}}
	quarantine, raceCommit := "", ""
	runner.after = func(_ string, args []string) {
		if quarantine != "" || len(args) != 4 || args[0] != "worktree" || args[1] != "move" || args[2] != detached {
			return
		}
		quarantine = args[3]
		if err := os.WriteFile(filepath.Join(quarantine, "race.txt"), []byte("late work\n"), 0o644); err != nil {
			t.Errorf("write race file: %v", err)
			return
		}
		retirementRunGit(t, quarantine, "add", "race.txt")
		retirementRunGit(t, quarantine, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "-m", "late work")
		raceCommit = retirementGitOutput(t, quarantine, "rev-parse", "HEAD")
	}
	records := 0
	result, err := ApplyWorktreeRetirement(context.Background(), retirementApplyRequestForTest(home, paths, report, fixture.candidateTip), successfulRetirementApplyDependencies(runner, &records), time.Now())
	if quarantine == "" || raceCommit == "" {
		t.Fatal("quarantine commit never happened")
	}
	if err == nil || result.Status == "completed" || result.CheckoutRetired() {
		t.Fatalf("apply accepted a worktree that moved in quarantine: result=%+v err=%v", result, err)
	}
	if got := retirementGitOutput(t, detached, "rev-parse", "HEAD"); got != raceCommit {
		t.Fatalf("worktree not restored with its new commit: got %s want %s", got, raceCommit)
	}
	if _, statErr := os.Lstat(quarantine); !os.IsNotExist(statErr) {
		t.Fatalf("quarantine path left behind: %v", statErr)
	}
}

type stuckQuarantineGit struct {
	delegate WorktreeRetirementGit
	worktree string
	err      error
}

func (g *stuckQuarantineGit) Run(ctx context.Context, repo string, args ...string) (string, error) {
	if len(args) >= 3 && args[0] == "update-ref" && args[1] == "--no-deref" && repo != g.worktree {
		return "", g.err
	}
	if len(args) == 4 && args[0] == "worktree" && args[1] == "move" && args[2] != g.worktree {
		return "", g.err
	}
	return g.delegate.Run(ctx, repo, args...)
}

func TestApplyWorktreeRetirementResumeReturnsStuckQuarantineBeforeRemoval(t *testing.T) {
	fixture := newRetirementGitFixture(t)
	home, paths, report := authorizedRetirementFixture(t, fixture)
	injected := errors.New("injected crash around quarantine")
	records := 0
	req := retirementApplyRequestForTest(home, paths, report, fixture.candidateTip)
	first, err := ApplyWorktreeRetirement(context.Background(), req, successfulRetirementApplyDependencies(&stuckQuarantineGit{delegate: ExecWorktreeRetirementGit{}, worktree: fixture.worktree, err: injected}, &records), time.Now())
	if !errors.Is(err, injected) || first.Status == "completed" || first.CheckoutRetired() {
		t.Fatalf("first attempt result=%+v err=%v", first, err)
	}
	if _, statErr := os.Lstat(fixture.worktree); !os.IsNotExist(statErr) {
		t.Fatalf("fixture did not leave the worktree in quarantine: %v", statErr)
	}
	if !retirementGitRefExists(fixture.repo, fixture.candidateRef) {
		t.Fatal("candidate ref deleted while the worktree sat in quarantine")
	}
	req.OwnerProof.WorkDigest = first.WorkDigest
	second, err := ApplyWorktreeRetirement(context.Background(), req, successfulRetirementApplyDependencies(ExecWorktreeRetirementGit{}, &records), time.Now().Add(time.Minute))
	if err != nil || second.Status != "completed" {
		t.Fatalf("resume result=%+v err=%v", second, err)
	}
	out := retirementGitOutput(t, fixture.repo, "worktree", "list", "--porcelain")
	if second.QuarantinePath == "" || !strings.Contains(out, second.QuarantinePath) || retirementGitRefExists(fixture.repo, fixture.candidateRef) {
		t.Fatalf("resume did not finish with the checkout in quarantine: %+v\n%s", second, out)
	}
}

func TestApplyWorktreeRetirementRefusesSymlinkedRecoveryStore(t *testing.T) {
	for _, component := range []string{"recovery", filepath.Join("recovery", "bundles"), filepath.Join("recovery", "bundles", "sha256")} {
		t.Run(strings.ReplaceAll(component, string(filepath.Separator), "_"), func(t *testing.T) {
			fixture := newRetirementGitFixture(t)
			home, paths, report := authorizedRetirementFixture(t, fixture)
			outside := t.TempDir()
			link := filepath.Join(home, component)
			if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, link); err != nil {
				t.Fatal(err)
			}
			runner := &recordingRetirementGit{delegate: ExecWorktreeRetirementGit{}}
			records := 0
			_, err := ApplyWorktreeRetirement(context.Background(), retirementApplyRequestForTest(home, paths, report, fixture.candidateTip), successfulRetirementApplyDependencies(runner, &records), time.Now())
			if err == nil || !strings.Contains(err.Error(), "not a real directory") {
				t.Fatalf("symlinked store component accepted: %v", err)
			}
			if runner.mutationCount() != 0 || !retirementGitRefExists(fixture.repo, fixture.candidateRef) {
				t.Fatalf("git mutated after a symlinked store: mutations=%d", runner.mutationCount())
			}
			entries, err := os.ReadDir(outside)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 0 {
				t.Fatalf("store wrote outside COMPOUND_HOME: %v", entries)
			}
		})
	}
}

func TestRetirementRecoveryStoreSyncsDirectoriesOnFreshAndExistingCopies(t *testing.T) {
	injected := errors.New("injected directory sync failure")
	failSync := func(t *testing.T) {
		previous := syncRetirementStoreDir
		syncRetirementStoreDir = func(string) error { return injected }
		t.Cleanup(func() { syncRetirementStoreDir = previous })
	}
	t.Run("fresh", func(t *testing.T) {
		fixture := newRetirementGitFixture(t)
		home, paths, report := authorizedRetirementFixture(t, fixture)
		failSync(t)
		runner := &recordingRetirementGit{delegate: ExecWorktreeRetirementGit{}}
		records := 0
		_, err := ApplyWorktreeRetirement(context.Background(), retirementApplyRequestForTest(home, paths, report, fixture.candidateTip), successfulRetirementApplyDependencies(runner, &records), time.Now())
		if !errors.Is(err, injected) {
			t.Fatalf("apply ignored a failed directory sync: %v", err)
		}
		if runner.mutationCount() != 0 || records != 0 {
			t.Fatalf("apply mutated after a failed sync: mutations=%d records=%d", runner.mutationCount(), records)
		}
	})
	t.Run("existing", func(t *testing.T) {
		fixture := newRetirementGitFixture(t)
		home, paths, _ := authorizedRetirementFixture(t, fixture)
		plan, err := LoadWorktreeRetirementPlan(paths.PlanPath)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := storeWorktreeRetirementRecoveryProofs(context.Background(), home, plan); err != nil {
			t.Fatal(err)
		}
		failSync(t)
		if _, _, err := storeWorktreeRetirementRecoveryProofs(context.Background(), home, plan); !errors.Is(err, injected) {
			t.Fatalf("existing stored copy skipped the directory sync: %v", err)
		}
	})
}

func TestRetirementRecoveryRestoreStopsAtTimeLimit(t *testing.T) {
	fixture := newRetirementGitFixture(t)
	proof := resolveRetirementTestProof(t, fixture.recoveryRef)
	previous := retirementRecoveryRestoreTimeout
	retirementRecoveryRestoreTimeout = time.Nanosecond
	t.Cleanup(func() { retirementRecoveryRestoreTimeout = previous })
	err := verifyRetirementRecoveryBundles(context.Background(), ExecWorktreeRetirementGit{}, fixture.repo, []WorktreeRetirementRecoveryProof{proof}, fixture.candidateTip)
	if err == nil {
		t.Fatal("restore finished although its time limit had passed")
	}
	retirementRecoveryRestoreTimeout = previous
	if err := verifyRetirementRecoveryBundles(context.Background(), ExecWorktreeRetirementGit{}, fixture.repo, []WorktreeRetirementRecoveryProof{proof}, fixture.candidateTip); err != nil {
		t.Fatalf("restore with the normal limit failed: %v", err)
	}
}
