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

	"compound/internal/authority/gitrepository"
	"compound/internal/envelope"
	"compound/internal/policy"
)

func quarantinedRetirementFixture(t *testing.T) (retirementGitFixture, string, string, WorktreeRetirementResult) {
	t.Helper()
	fixture, detached, home, paths, report := detachedRetirementFixture(t)
	records := 0
	result, err := ApplyWorktreeRetirement(context.Background(), retirementApplyRequestForTest(home, paths, report, fixture.candidateTip), successfulRetirementApplyDependencies(ExecWorktreeRetirementGit{}, &records), time.Now())
	if err != nil || result.Status != "completed" || result.CheckoutState != gitrepository.WorktreeRetirementCheckoutQuarantined || result.QuarantinePath == "" || result.QuarantineSnapshot == nil {
		t.Fatalf("apply did not quarantine the checkout: result=%+v err=%v", result, err)
	}
	return fixture, detached, home, result
}

func retirementSweepDependenciesForTest(records *int) WorktreeRetirementSweepDependencies {
	return WorktreeRetirementSweepDependencies{
		Git: ExecWorktreeRetirementGit{},
		Evaluate: func(action envelope.ActionIntent, now time.Time) (envelope.PolicyDecision, error) {
			return policy.Evaluate(action, policy.DefaultConfig(), now), nil
		},
		RecordOutcome: func(outcome WorktreeRetirementActionOutcome, _ time.Time) (WorktreeRetirementActionProof, error) {
			*records++
			return WorktreeRetirementActionProof{ActionIntentID: outcome.Action.ID, PolicyDecisionID: outcome.Decision.ID, ReceiptID: "rec_sweep"}, nil
		},
	}
}

func sweepRetirementForTest(t *testing.T, home string, records *int, at time.Time) WorktreeRetirementSweepEntry {
	t.Helper()
	report, err := SweepWorktreeRetirementQuarantines(context.Background(), WorktreeRetirementSweepRequest{
		HomePath: home, Actor: "codex:test", WorkID: validRetirementOwnerProof().WorkID, MinAge: WorktreeRetirementSweepDefaultMinAge,
	}, retirementSweepDependenciesForTest(records), at)
	if err != nil {
		t.Fatalf("sweep failed: %v report=%+v", err, report)
	}
	if len(report.Entries) != 1 {
		t.Fatalf("sweep saw %d quarantines, want 1: %+v", len(report.Entries), report)
	}
	return report.Entries[0]
}

func assertRetirementQuarantineKept(t *testing.T, entry WorktreeRetirementSweepEntry, quarantine, reason string, records int) {
	t.Helper()
	if entry.Outcome != WorktreeRetirementSweepKept || !strings.Contains(entry.Reason, reason) || records != 0 {
		t.Fatalf("sweep did not keep the quarantine for %q: entry=%+v records=%d", reason, entry, records)
	}
	if info, err := os.Stat(quarantine); err != nil || !info.IsDir() {
		t.Fatalf("quarantined checkout gone after a keep: %v", err)
	}
}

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
	sweepRecords := 0
	entry := sweepRetirementForTest(t, home, &sweepRecords, time.Now().Add(15*24*time.Hour))
	assertRetirementQuarantineKept(t, entry, quarantine, "HEAD", sweepRecords)
	retirementRunGit(t, fixture.repo, "cat-file", "-e", lateCommit+"^{commit}")
}

func TestSweepWorktreeRetirementRemovesUntouchedOldQuarantine(t *testing.T) {
	fixture, _, home, result := quarantinedRetirementFixture(t)
	records := 0
	young := sweepRetirementForTest(t, home, &records, time.Now().Add(time.Hour))
	if young.Outcome != WorktreeRetirementSweepWaiting || records != 0 {
		t.Fatalf("young quarantine not left waiting: %+v records=%d", young, records)
	}
	if _, err := os.Stat(result.QuarantinePath); err != nil {
		t.Fatalf("young quarantine removed: %v", err)
	}
	entry := sweepRetirementForTest(t, home, &records, time.Now().Add(15*24*time.Hour))
	if entry.Outcome != WorktreeRetirementSweepRemoved || entry.ReceiptID != "rec_sweep" || records != 1 {
		t.Fatalf("untouched old quarantine not removed: %+v records=%d", entry, records)
	}
	if _, err := os.Lstat(result.QuarantinePath); !os.IsNotExist(err) {
		t.Fatalf("quarantine still on disk: %v", err)
	}
	if list := retirementGitOutput(t, fixture.repo, "worktree", "list", "--porcelain"); strings.Contains(list, result.QuarantinePath) {
		t.Fatalf("quarantine still registered:\n%s", list)
	}
	again := sweepRetirementForTest(t, home, &records, time.Now().Add(16*24*time.Hour))
	if again.Outcome != WorktreeRetirementSweepAlreadyRemoved || records != 1 {
		t.Fatalf("second sweep did not see the earlier removal: %+v records=%d", again, records)
	}
}

func TestSweepWorktreeRetirementKeepsChangedQuarantine(t *testing.T) {
	cases := map[string]struct {
		change func(t *testing.T, quarantine string)
		reason string
	}{
		"untracked file": {func(t *testing.T, quarantine string) {
			if err := os.WriteFile(filepath.Join(quarantine, "notes.txt"), []byte("keep me\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "status"},
		"detached commit": {func(t *testing.T, quarantine string) {
			retirementRunGit(t, quarantine, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "--allow-empty", "-m", "late")
		}, "HEAD"},
		"skip-worktree edit": {func(t *testing.T, quarantine string) {
			tracked := strings.Split(retirementGitOutput(t, quarantine, "ls-files"), "\n")[0]
			retirementRunGit(t, quarantine, "update-index", "--skip-worktree", tracked)
			if err := os.WriteFile(filepath.Join(quarantine, tracked), []byte("hidden late edit\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "index"},
		"ignored file": {func(t *testing.T, quarantine string) {
			if err := os.WriteFile(filepath.Join(quarantine, ".git", "..", "build.out"), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "paths"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, _, home, result := quarantinedRetirementFixture(t)
			tc.change(t, result.QuarantinePath)
			records := 0
			entry := sweepRetirementForTest(t, home, &records, time.Now().Add(15*24*time.Hour))
			assertRetirementQuarantineKept(t, entry, result.QuarantinePath, tc.reason, records)
		})
	}
}

func TestSweepWorktreeRetirementKeepsQuarantineWithHolder(t *testing.T) {
	_, _, home, result := quarantinedRetirementFixture(t)
	holder := exec.Command("sleep", "120")
	holder.Dir = result.QuarantinePath
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = holder.Process.Kill()
		_ = holder.Wait()
	})
	records := 0
	entry := sweepRetirementForTest(t, home, &records, time.Now().Add(15*24*time.Hour))
	assertRetirementQuarantineKept(t, entry, result.QuarantinePath, "process", records)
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

func TestSweepWorktreeRetirementKeepsQuarantineOnLsofTimeout(t *testing.T) {
	_, _, home, result := quarantinedRetirementFixture(t)
	fakeRetirementLsof(t, "exec sleep 30\n")
	previous := retirementHolderScanTimeout
	retirementHolderScanTimeout = 300 * time.Millisecond
	t.Cleanup(func() { retirementHolderScanTimeout = previous })
	records := 0
	started := time.Now()
	entry := sweepRetirementForTest(t, home, &records, time.Now().Add(15*24*time.Hour))
	if elapsed := time.Since(started); elapsed > 10*time.Second {
		t.Fatalf("sweep waited %s for a stuck lsof", elapsed)
	}
	assertRetirementQuarantineKept(t, entry, result.QuarantinePath, "did not finish", records)
}

func TestSweepWorktreeRetirementKeepsQuarantineWithoutSeal(t *testing.T) {
	_, _, home, result := quarantinedRetirementFixture(t)
	paths, err := filepath.Glob(filepath.Join(retirementStoreDirForTest(t, home), "*.bundle"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no stored copy: %v", err)
	}
	if err := os.Chmod(paths[0], 0o644); err != nil {
		t.Fatal(err)
	}
	records := 0
	entry := sweepRetirementForTest(t, home, &records, time.Now().Add(15*24*time.Hour))
	assertRetirementQuarantineKept(t, entry, result.QuarantinePath, "seal missing", records)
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
		holder := exec.Command("sleep", "120")
		holder.Dir = dir
		if err := holder.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = holder.Process.Kill()
			_ = holder.Wait()
		})
		if err := retirementQuarantineHolders(context.Background(), dir); err == nil || !strings.Contains(err.Error(), "process") {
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
