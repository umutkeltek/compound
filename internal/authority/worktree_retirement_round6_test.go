package authority

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"compound/internal/authority/gitrepository"
)

func TestApplyWorktreeRetirementLeavesCheckoutInQuarantineAndLateCommitSurvives(t *testing.T) {
	fixture, detached, home, paths, report := detachedRetirementFixture(t)
	runner := &hookedRetirementGit{delegate: ExecWorktreeRetirementGit{}}
	quarantine := ""
	runner.after = func(_ string, args []string) {
		if len(args) == 4 && args[0] == "worktree" && args[1] == "move" && args[2] == detached {
			quarantine = args[3]
		}
	}
	records := 0
	deps := successfulRetirementApplyDependencies(runner, &records)
	lateCommit := ""
	deps.AfterGitMutation = func(phase string) error {
		if phase != WorktreeRetirementPhaseWorktreeRemovalStarted || quarantine == "" {
			return nil
		}
		if err := os.WriteFile(filepath.Join(quarantine, "late.txt"), []byte("late work\n"), 0o644); err != nil {
			return err
		}
		retirementRunGit(t, quarantine, "add", "late.txt")
		retirementRunGit(t, quarantine, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "-m", "late work")
		lateCommit = retirementGitOutput(t, quarantine, "rev-parse", "HEAD")
		return nil
	}
	result, err := ApplyWorktreeRetirement(context.Background(), retirementApplyRequestForTest(home, paths, report, fixture.candidateTip), deps, time.Now())
	if err != nil || result.Status != "completed" || lateCommit == "" {
		t.Fatalf("apply did not complete with a late commit: result=%+v err=%v late=%q", result, err, lateCommit)
	}
	if result.WorktreeRemoved || result.CheckoutState != gitrepository.WorktreeRetirementCheckoutQuarantined || result.QuarantinePath != quarantine {
		t.Fatalf("result does not report the quarantined checkout: %+v", result)
	}
	if _, statErr := os.Lstat(detached); !os.IsNotExist(statErr) {
		t.Fatalf("original path still present: %v", statErr)
	}
	if got := retirementGitOutput(t, quarantine, "rev-parse", "HEAD"); got != lateCommit {
		t.Fatalf("late commit not at the quarantined HEAD: %s want %s", got, lateCommit)
	}
	if body, err := os.ReadFile(filepath.Join(quarantine, "late.txt")); err != nil || string(body) != "late work\n" {
		t.Fatalf("late file lost: %q %v", body, err)
	}
	retirementRunGit(t, fixture.repo, "cat-file", "-e", lateCommit+"^{commit}")
}

func fakeRetirementLsof(t *testing.T, body string) {
	t.Helper()
	script := filepath.Join(t.TempDir(), "lsof")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	previous := retirementLsofCandidates
	retirementLsofCandidates = []string{script}
	t.Cleanup(func() { retirementLsofCandidates = previous })
}

func TestRetirementQuarantineHoldersRefusesOnLsofTimeout(t *testing.T) {
	fixture, detached, home, paths, report := detachedRetirementFixture(t)
	fakeRetirementLsof(t, "exec sleep 30\n")
	previous := retirementHolderScanTimeout
	retirementHolderScanTimeout = 300 * time.Millisecond
	t.Cleanup(func() { retirementHolderScanTimeout = previous })
	records := 0
	deps := successfulRetirementApplyDependencies(ExecWorktreeRetirementGit{}, &records)
	deps.scanHolders = func(ctx context.Context, path string, others ...string) error {
		started := time.Now()
		err := retirementQuarantineHolders(ctx, path, others...)
		if elapsed := time.Since(started); elapsed > 10*time.Second {
			t.Fatalf("holder scan waited %s for a stuck lsof", elapsed)
		}
		return err
	}
	result, err := ApplyWorktreeRetirement(context.Background(), retirementApplyRequestForTest(home, paths, report, fixture.candidateTip), deps, time.Now())
	assertRetirementWorktreeKept(t, fixture, detached, result, err)
	if err == nil || !strings.Contains(err.Error(), "did not finish") {
		t.Fatalf("stuck lsof not refused: %v", err)
	}
}

func crashedInQuarantineRetirement(t *testing.T) (retirementGitFixture, WorktreeRetirementApplyRequest, string, *int) {
	t.Helper()
	fixture := newRetirementGitFixture(t)
	home, paths, report := authorizedRetirementFixture(t, fixture)
	crash := errors.New("injected crash after quarantine")
	records := 0
	deps := successfulRetirementApplyDependencies(ExecWorktreeRetirementGit{}, &records)
	deps.AfterGitMutation = func(phase string) error {
		if phase == WorktreeRetirementPhaseWorktreeRemovalStarted {
			return crash
		}
		return nil
	}
	req := retirementApplyRequestForTest(home, paths, report, fixture.candidateTip)
	result, err := ApplyWorktreeRetirement(context.Background(), req, deps, time.Now())
	if !errors.Is(err, crash) || result.QuarantinePath == "" {
		t.Fatalf("crash did not leave the checkout in quarantine: result=%+v err=%v", result, err)
	}
	return fixture, req, result.QuarantinePath, &records
}

func assertRetirementResumeKeptDetachedCommit(t *testing.T, fixture retirementGitFixture, quarantine, late string, result WorktreeRetirementResult, err error, records int) {
	t.Helper()
	if err == nil || result.Status == "completed" || records != 0 {
		t.Fatalf("resume accepted a quarantined checkout with a new commit: result=%+v err=%v records=%d", result, err, records)
	}
	if got := retirementGitOutput(t, quarantine, "rev-parse", "HEAD"); got != late {
		t.Fatalf("detached commit displaced: HEAD %s want %s", got, late)
	}
	if _, statErr := os.Lstat(fixture.worktree); !os.IsNotExist(statErr) {
		t.Fatalf("checkout moved out of quarantine: %v", statErr)
	}
	if !retirementGitRefExists(fixture.repo, fixture.candidateRef) {
		t.Fatal("candidate ref deleted after a refused resume")
	}
}

func TestApplyWorktreeRetirementResumeContinuesFromQuarantineWithoutMovingHead(t *testing.T) {
	fixture, req, quarantine, records := crashedInQuarantineRetirement(t)
	runner := &recordingRetirementGit{delegate: ExecWorktreeRetirementGit{}}
	resumed, err := ApplyWorktreeRetirement(context.Background(), req, successfulRetirementApplyDependencies(runner, records), time.Now().Add(time.Minute))
	if err != nil || resumed.Status != "completed" || resumed.QuarantinePath != quarantine || resumed.QuarantineSnapshot == nil || *records != 1 {
		t.Fatalf("resume did not finish from quarantine: result=%+v err=%v records=%d", resumed, err, *records)
	}
	for _, call := range runner.calls {
		if len(call.args) > 0 && (call.args[0] == "symbolic-ref" && call.args[1] != "-q" || call.args[0] == "worktree" && len(call.args) > 1 && call.args[1] != "list") {
			t.Fatalf("resume changed the checkout: git %s", strings.Join(call.args, " "))
		}
	}
	if retirementGitRefExists(fixture.repo, fixture.candidateRef) {
		t.Fatal("candidate ref kept after a completed resume")
	}
	if got := retirementGitOutput(t, quarantine, "rev-parse", "HEAD"); got != fixture.candidateTip {
		t.Fatalf("quarantined HEAD moved: %s", got)
	}
}

func TestApplyWorktreeRetirementResumeRefusesDetachedCommitMadeBeforeResume(t *testing.T) {
	fixture, req, quarantine, records := crashedInQuarantineRetirement(t)
	retirementRunGit(t, quarantine, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "--allow-empty", "-m", "late")
	late := retirementGitOutput(t, quarantine, "rev-parse", "HEAD")
	result, err := ApplyWorktreeRetirement(context.Background(), req, successfulRetirementApplyDependencies(ExecWorktreeRetirementGit{}, records), time.Now().Add(time.Minute))
	assertRetirementResumeKeptDetachedCommit(t, fixture, quarantine, late, result, err, *records)
}

func TestApplyWorktreeRetirementResumeRefusesDetachedCommitMadeDuringResume(t *testing.T) {
	fixture, req, quarantine, records := crashedInQuarantineRetirement(t)
	runner := &hookedRetirementGit{delegate: ExecWorktreeRetirementGit{}}
	late := ""
	runner.after = func(repo string, args []string) {
		if late != "" || repo != quarantine || len(args) != 3 || args[0] != "symbolic-ref" || args[1] != "-q" {
			return
		}
		retirementRunGit(t, quarantine, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "--allow-empty", "-m", "late during resume")
		late = retirementGitOutput(t, quarantine, "rev-parse", "HEAD")
	}
	result, err := ApplyWorktreeRetirement(context.Background(), req, successfulRetirementApplyDependencies(runner, records), time.Now().Add(time.Minute))
	if late == "" {
		t.Fatal("resume never inspected the quarantined HEAD")
	}
	assertRetirementResumeKeptDetachedCommit(t, fixture, quarantine, late, result, err, *records)
}

func TestDecodeRetirementLsofName(t *testing.T) {
	if got := decodeRetirementLsofName(`/tmp/a\tb\\c\nd\x41e\q`); got != "/tmp/a\tb\\c\ndAe\\q" {
		t.Fatalf("decoded %q", got)
	}
	if got := decodeRetirementLsofName("/plain/path"); got != "/plain/path" {
		t.Fatalf("plain path changed: %q", got)
	}
}

func TestRetirementQuarantineHoldersFindsEscapedPath(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "odd\tname\\dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	escaped := strings.NewReplacer(`\`, `\\`, "\t", `\t`).Replace(dir)
	listing := filepath.Join(t.TempDir(), "listing")
	if err := os.WriteFile(listing, []byte("p4242\nfcwd\nn"+escaped+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Run("escaped lsof output", func(t *testing.T) {
		fakeRetirementLsof(t, "exec /bin/cat '"+listing+"'\n")
		if err := retirementQuarantineHolders(context.Background(), dir); err == nil || !strings.Contains(err.Error(), "pid 4242") {
			t.Fatalf("holder behind an escaped name missed: %v", err)
		}
	})
	t.Run("live process", func(t *testing.T) {
		previous := retirementHolderScanTimeout
		retirementHolderScanTimeout = 2 * time.Minute
		t.Cleanup(func() { retirementHolderScanTimeout = previous })
		holder := exec.Command("sleep", "300")
		holder.Dir = dir
		if err := holder.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = holder.Process.Kill()
			_ = holder.Wait()
		})
		if err := retirementQuarantineHolders(context.Background(), dir); err == nil || !strings.Contains(err.Error(), "pid "+strconv.Itoa(holder.Process.Pid)+" ") {
			t.Fatalf("live holder in a directory with a tab and a backslash missed: %v", err)
		}
	})
}

func TestApplyWorktreeRetirementSealErrorReportsUnavailable(t *testing.T) {
	fixture, detached, home, paths, report := detachedRetirementFixture(t)
	previousSeal, previousCheck := sealRetirementStoredCopy, retirementStoredCopyIsImmutable
	sealRetirementStoredCopy = func(string) (bool, error) { return false, errors.New("operation not permitted") }
	retirementStoredCopyIsImmutable = func(string) (bool, error) { return false, nil }
	t.Cleanup(func() { sealRetirementStoredCopy, retirementStoredCopyIsImmutable = previousSeal, previousCheck })
	records := 0
	result, err := ApplyWorktreeRetirement(context.Background(), retirementApplyRequestForTest(home, paths, report, fixture.candidateTip), successfulRetirementApplyDependencies(ExecWorktreeRetirementGit{}, &records), time.Now())
	if err == nil || !strings.Contains(err.Error(), "recovery_store_seal: unavailable") || !strings.Contains(err.Error(), "operation not permitted") {
		t.Fatalf("seal error not reported as unavailable: result=%+v err=%v", result, err)
	}
	if result.RecoveryStoreSeal != RetirementRecoverySealUnavailable || result.Status == "completed" || records != 0 {
		t.Fatalf("seal error result: %+v records=%d", result, records)
	}
	if got := retirementGitOutput(t, detached, "rev-parse", "HEAD"); got != fixture.candidateTip {
		t.Fatalf("worktree touched after a seal error: %s", got)
	}
}
