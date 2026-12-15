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

func retirementReflogOnlyCommit(t *testing.T, fixture retirementGitFixture) string {
	t.Helper()
	b := retirementGitOutput(t, fixture.repo, "-c", "user.name=t", "-c", "user.email=t@example.invalid",
		"commit-tree", fixture.candidateTip+"^{tree}", "-p", fixture.candidateTip, "-m", "reflog only")
	retirementRunGit(t, fixture.repo, "update-ref", "-m", "writer moves to B", fixture.candidateRef, b, fixture.candidateTip)
	retirementRunGit(t, fixture.repo, "update-ref", "-m", "writer moves back to A", fixture.candidateRef, fixture.candidateTip, b)
	return b
}

func retirementCandidateReflogFile(t *testing.T, fixture retirementGitFixture) string {
	t.Helper()
	common := retirementGitOutput(t, fixture.repo, "rev-parse", "--path-format=absolute", "--git-common-dir")
	return filepath.Join(common, "logs", filepath.FromSlash(fixture.candidateRef))
}

func retiredPinRefs(t *testing.T, repo string) string {
	t.Helper()
	return strings.TrimSpace(retirementGitOutput(t, repo, "for-each-ref", "--format=%(refname) %(objectname)", "refs/retired/"))
}

func withRetirementPreparedHook(t *testing.T, hook func(repo, ref string)) {
	t.Helper()
	previous := afterRetirementRefTransactionPrepared
	afterRetirementRefTransactionPrepared = hook
	t.Cleanup(func() { afterRetirementRefTransactionPrepared = previous })
}

func TestApplyWorktreeRetirementPinsReflogOnlyCommitBeforeRefDeletion(t *testing.T) {
	fixture := newRetirementGitFixture(t)
	home, paths, report := authorizedRetirementFixture(t, fixture)
	b := retirementReflogOnlyCommit(t, fixture)
	records := 0
	deps := successfulRetirementApplyDependencies(&hookedRetirementGit{delegate: ExecWorktreeRetirementGit{}}, &records)
	result, err := ApplyWorktreeRetirement(context.Background(), retirementApplyRequestForTest(home, paths, report, fixture.candidateTip), deps, time.Now())
	if err != nil || result.Status != "completed" || !result.RefDeleted {
		t.Fatalf("apply did not complete: result=%+v err=%v", result, err)
	}
	if retirementGitRefExists(fixture.repo, fixture.candidateRef) {
		t.Fatal("candidate ref still exists")
	}
	pin := retirementReflogPinRef(result.PlanID, b)
	if got := retirementGitOutput(t, fixture.repo, "rev-parse", "--verify", pin); got != b {
		t.Fatalf("pin %s = %q, want %s", pin, got, b)
	}
	if len(result.ReflogPins) != 1 || result.ReflogPins[0] != b {
		t.Fatalf("result does not name the pinned commit: %v", result.ReflogPins)
	}
	parts := strings.SplitN(result.ReflogBundleRef, ":", 3)
	if len(parts) != 3 || filepath.Dir(parts[2]) != retirementStoreDirForTest(t, home) {
		t.Fatalf("reflog bundle not in the recovery store: %q", result.ReflogBundleRef)
	}
	proof := WorktreeRetirementRecoveryProof{Reference: result.ReflogBundleRef, Kind: "sha256-file", Digest: "sha256:" + parts[1], Path: parts[2]}
	if err := verifyRetirementStoredCopy(context.Background(), proof); err != nil {
		t.Fatalf("stored reflog bundle not sealed: %v", err)
	}
	if err := restoreRetirementRecoveryBundle(context.Background(), proof.Path, "sha1", b); err != nil {
		t.Fatalf("store alone cannot restore %s: %v", b, err)
	}
	unreachable := retirementGitOutput(t, fixture.repo, "fsck", "--unreachable", "--no-reflogs", "--no-progress")
	if strings.Contains(unreachable, b) {
		t.Fatalf("reflog-only commit became unreachable: %s", unreachable)
	}
}

func TestApplyWorktreeRetirementRefTransactionLockBlocksConcurrentWriter(t *testing.T) {
	fixture := newRetirementGitFixture(t)
	home, paths, report := authorizedRetirementFixture(t, fixture)
	b := retirementGitOutput(t, fixture.repo, "-c", "user.name=t", "-c", "user.email=t@example.invalid",
		"commit-tree", fixture.candidateTip+"^{tree}", "-p", fixture.candidateTip, "-m", "late writer")
	fired := false
	var writerOut []byte
	var writerErr error
	withRetirementPreparedHook(t, func(repo, ref string) {
		if ref != fixture.candidateRef || fired {
			return
		}
		fired = true
		writerOut, writerErr = exec.Command("git", "-C", repo, "update-ref", ref, b, fixture.candidateTip).CombinedOutput()
	})
	records := 0
	deps := successfulRetirementApplyDependencies(ExecWorktreeRetirementGit{}, &records)
	result, err := ApplyWorktreeRetirement(context.Background(), retirementApplyRequestForTest(home, paths, report, fixture.candidateTip), deps, time.Now())
	if !fired {
		t.Fatal("prepared hook never ran")
	}
	if writerErr == nil {
		t.Fatalf("writer moved the branch while the transaction held its lock: %s", writerOut)
	}
	if !strings.Contains(string(writerOut), "lock") {
		t.Fatalf("writer failed for another reason: %s", writerOut)
	}
	if err != nil || result.Status != "completed" {
		t.Fatalf("apply did not complete: result=%+v err=%v", result, err)
	}
	if pins := retiredPinRefs(t, fixture.repo); pins != "" || len(result.ReflogPins) != 0 || result.ReflogBundleRef != "" {
		t.Fatalf("ancestor-only reflog produced pins: %q %+v", pins, result)
	}
}

func TestApplyWorktreeRetirementAbortsWhenReflogGainsCommitUnderLock(t *testing.T) {
	fixture := newRetirementGitFixture(t)
	home, paths, report := authorizedRetirementFixture(t, fixture)
	b := retirementGitOutput(t, fixture.repo, "-c", "user.name=t", "-c", "user.email=t@example.invalid",
		"commit-tree", fixture.candidateTip+"^{tree}", "-p", fixture.candidateTip, "-m", "slipped in")
	logFile := retirementCandidateReflogFile(t, fixture)
	withRetirementPreparedHook(t, func(_, ref string) {
		if ref != fixture.candidateRef {
			return
		}
		handle, err := os.OpenFile(logFile, os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			t.Error(err)
			return
		}
		defer handle.Close()
		line := fixture.candidateTip + " " + b + " t <t@example.invalid> 1765000000 +0000\tslipped in\n"
		line += b + " " + fixture.candidateTip + " t <t@example.invalid> 1765000001 +0000\tback\n"
		if _, err := handle.WriteString(line); err != nil {
			t.Error(err)
		}
	})
	records := 0
	deps := successfulRetirementApplyDependencies(ExecWorktreeRetirementGit{}, &records)
	result, err := ApplyWorktreeRetirement(context.Background(), retirementApplyRequestForTest(home, paths, report, fixture.candidateTip), deps, time.Now())
	if err == nil || result.Status == "completed" || result.RefDeleted {
		t.Fatalf("apply deleted the ref although the reflog gained an unpinned commit: result=%+v err=%v", result, err)
	}
	if !strings.Contains(err.Error(), b) {
		t.Fatalf("refusal does not name the commit: %v", err)
	}
	if got := retirementGitOutput(t, fixture.repo, "rev-parse", "--verify", fixture.candidateRef); got != fixture.candidateTip {
		t.Fatalf("candidate ref not kept at the sealed tip: %s", got)
	}
	if body, readErr := os.ReadFile(logFile); readErr != nil || !strings.Contains(string(body), b) {
		t.Fatalf("candidate reflog lost the entry: %v", readErr)
	}
}

func TestApplyWorktreeRetirementReflogFreeBranchIsUnchanged(t *testing.T) {
	fixture := newRetirementGitFixture(t)
	home, paths, report := authorizedRetirementFixture(t, fixture)
	if err := os.Remove(retirementCandidateReflogFile(t, fixture)); err != nil {
		t.Fatal(err)
	}
	runner := &recordingRetirementGit{delegate: ExecWorktreeRetirementGit{}}
	records := 0
	deps := successfulRetirementApplyDependencies(runner, &records)
	result, err := ApplyWorktreeRetirement(context.Background(), retirementApplyRequestForTest(home, paths, report, fixture.candidateTip), deps, time.Now())
	if err != nil || result.Status != "completed" || !result.RefDeleted {
		t.Fatalf("apply did not complete: result=%+v err=%v", result, err)
	}
	if pins := retiredPinRefs(t, fixture.repo); pins != "" || len(result.ReflogPins) != 0 || result.ReflogBundleRef != "" {
		t.Fatalf("reflog-free branch produced pins: %q %+v", pins, result)
	}
	for _, call := range runner.calls {
		if len(call.args) > 0 && call.args[0] == "bundle" {
			t.Fatalf("reflog-free branch built a bundle: %v", call.args)
		}
	}
}

func TestReadRetirementReflogCommitsRefusesMalformedLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	zero := strings.Repeat("0", 40)
	body := zero + " " + a + " t <t@x> 1 +0000\tcreate\n" + a + " " + b + " t <t@x> 2 +0000\tmove\n" + b + " " + a + " t <t@x> 3 +0000\tback\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	commits, err := readRetirementReflogCommits(path)
	if err != nil || strings.Join(commits, ",") != a+","+b {
		t.Fatalf("commits=%v err=%v", commits, err)
	}
	if err := os.WriteFile(path, []byte(body+"garbage\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readRetirementReflogCommits(path); err == nil {
		t.Fatal("malformed reflog line accepted")
	}
	if commits, err := readRetirementReflogCommits(filepath.Join(t.TempDir(), "absent")); err != nil || len(commits) != 0 {
		t.Fatalf("absent reflog: %v %v", commits, err)
	}
}
