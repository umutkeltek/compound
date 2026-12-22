package authority

import (
	"context"
	"fmt"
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
		const stamp = 1_765_000_000
		line := fmt.Sprintf("%s %s t <t@example.invalid> %d +0000\tslipped in\n", fixture.candidateTip, b, stamp)
		line += fmt.Sprintf("%s %s t <t@example.invalid> %d +0000\tback\n", b, fixture.candidateTip, stamp+1)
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
		if len(call.args) > 1 && (call.args[0] == "bundle" || call.args[1] == "bundle") {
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

type refFormatFlipGit struct {
	delegate WorktreeRetirementGit
	flipped  bool
}

func (g *refFormatFlipGit) Run(ctx context.Context, repo string, args ...string) (string, error) {
	if g.flipped && len(args) == 2 && args[0] == "rev-parse" && args[1] == "--show-ref-format" {
		return "reftable", nil
	}
	return g.delegate.Run(ctx, repo, args...)
}

func reflogOnlyRetirementRepo(t *testing.T, initArgs ...string) (string, string, string) {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repo")
	retirementRunGit(t, t.TempDir(), append([]string{"init", "-q", "-b", "main"}, append(initArgs, repo)...)...)
	ident := []string{"-c", "user.name=t", "-c", "user.email=t@example.invalid"}
	retirementRunGit(t, repo, append(ident, "commit", "-q", "--allow-empty", "-m", "a")...)
	a := retirementGitOutput(t, repo, "rev-parse", "HEAD")
	retirementRunGit(t, repo, "branch", "candidate", a)
	b := retirementGitOutput(t, repo, append(ident, "commit-tree", a+"^{tree}", "-p", a, "-m", "b")...)
	retirementRunGit(t, repo, "update-ref", "-m", "to B", "refs/heads/candidate", b, a)
	retirementRunGit(t, repo, "update-ref", "-m", "back to A", "refs/heads/candidate", a, b)
	return repo, a, b
}

func reflogOnlyRetirementPlan(t *testing.T, repo, tip string) WorktreeRetirementPlan {
	t.Helper()
	bundle := filepath.Join(t.TempDir(), "sealed.bundle")
	retirementRunGit(t, repo, "bundle", "create", "--quiet", bundle, "refs/heads/candidate")
	return WorktreeRetirementPlan{ID: "wtr_reflogtest01", RepoRoot: repo, CandidateRef: "refs/heads/candidate", CandidateTip: tip,
		RecoveryProofs: []WorktreeRetirementRecoveryProof{{Kind: "sha256-file", Path: bundle}}}
}

type gitBeforeRefFormats struct {
	delegate WorktreeRetirementGit
	storage  string
	asked    int
}

func (g *gitBeforeRefFormats) Run(ctx context.Context, repo string, args ...string) (string, error) {
	if len(args) == 2 && args[0] == "rev-parse" && args[1] == "--show-ref-format" {
		g.asked++
		return "--show-ref-format\n", nil
	}
	if g.storage != "" && args[0] == "config" {
		return g.storage + "\n", nil
	}
	return g.delegate.Run(ctx, repo, args...)
}

func TestDeleteRetirementCandidateRefWithGitOlderThanRefFormats(t *testing.T) {
	for _, tc := range []struct {
		name, storage string
		deleted       bool
	}{{"files", "", true}, {"reftable", "reftable", false}} {
		t.Run(tc.name, func(t *testing.T) {
			repo, a, b := reflogOnlyRetirementRepo(t)
			runner := &gitBeforeRefFormats{delegate: ExecWorktreeRetirementGit{}, storage: tc.storage}
			plan := reflogOnlyRetirementPlan(t, repo, a)
			err := deleteRetirementCandidateRef(context.Background(), runner, t.TempDir(), plan, &WorktreeRetirementPending{}, func() error { return nil })
			if runner.asked == 0 {
				t.Fatal("ref storage format was never read")
			}
			exists := exec.Command("git", "-C", repo, "rev-parse", "-q", "--verify", plan.CandidateRef).Run() == nil
			if tc.deleted {
				if err != nil || exists {
					t.Fatalf("older git: candidate kept=%v err=%v", exists, err)
				}
				if got := retirementGitOutput(t, repo, "rev-parse", "--verify", retirementReflogPinRef(plan.ID, b)); got != b {
					t.Fatalf("pin for B lost: %s", got)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "reftable") || !exists {
				t.Fatalf("reftable under older git not refused: exists=%v err=%v", exists, err)
			}
		})
	}
}

func requireGitWithReftable(t *testing.T) {
	t.Helper()
	if out, err := exec.Command("git", "init", "-q", "--ref-format=reftable", filepath.Join(t.TempDir(), "probe")).CombinedOutput(); err != nil {
		t.Skipf("this git cannot create a reftable repository: %s", out)
	}
}

func TestDeleteRetirementCandidateRefRefusesReftableBehindWorktreeConfig(t *testing.T) {
	requireGitWithReftable(t)
	repo, a, b := reflogOnlyRetirementRepo(t, "--ref-format=reftable")
	retirementRunGit(t, repo, "config", "extensions.worktreeConfig", "true")
	retirementRunGit(t, repo, "config", "--worktree", "extensions.refStorage", "files")
	if got := retirementGitOutput(t, repo, "config", "--get", "extensions.refStorage"); got != "files" {
		t.Fatalf("setup: config says %q", got)
	}
	plan := reflogOnlyRetirementPlan(t, repo, a)
	pending := &WorktreeRetirementPending{}
	err := deleteRetirementCandidateRef(context.Background(), ExecWorktreeRetirementGit{}, t.TempDir(), plan, pending, func() error { return nil })
	if err == nil || !strings.Contains(err.Error(), "reftable") {
		t.Fatalf("reftable repo not refused: %v", err)
	}
	if got := retirementGitOutput(t, repo, "rev-parse", "--verify", plan.CandidateRef); got != a {
		t.Fatalf("candidate ref not kept: %s", got)
	}
	retirementRunGit(t, repo, "cat-file", "-e", b+"^{commit}")
}

func TestDeleteRetirementCandidateRefAbortsWhenFormatChangesBeforeCommit(t *testing.T) {
	repo, a, _ := reflogOnlyRetirementRepo(t)
	runner := &refFormatFlipGit{delegate: ExecWorktreeRetirementGit{}}
	withRetirementPreparedHook(t, func(_, _ string) { runner.flipped = true })
	plan := reflogOnlyRetirementPlan(t, repo, a)
	pending := &WorktreeRetirementPending{}
	err := deleteRetirementCandidateRef(context.Background(), runner, t.TempDir(), plan, pending, func() error { return nil })
	if err == nil || !strings.Contains(err.Error(), "reftable") {
		t.Fatalf("format change under the lock not refused: %v", err)
	}
	if got := retirementGitOutput(t, repo, "rev-parse", "--verify", plan.CandidateRef); got != a {
		t.Fatalf("candidate ref not kept: %s", got)
	}
}

func TestDeleteRetirementCandidateRefAbortsAfterRealMigrationToReftable(t *testing.T) {
	repo, a, b := reflogOnlyRetirementRepo(t)
	runner := &hookedRetirementGit{delegate: ExecWorktreeRetirementGit{}}
	migrated := false
	var migrateOut []byte
	runner.before = func(dir string, args []string) {
		if migrated || len(args) < 2 || args[0] != "update-ref" || args[1] != "-d" {
			return
		}
		migrated = true
		migrateOut, _ = exec.Command("git", "-C", dir, "refs", "migrate", "--ref-format=reftable").CombinedOutput()
	}
	plan := reflogOnlyRetirementPlan(t, repo, a)
	pending := &WorktreeRetirementPending{}
	err := deleteRetirementCandidateRef(context.Background(), runner, t.TempDir(), plan, pending, func() error { return nil })
	if format := retirementGitOutput(t, repo, "rev-parse", "--show-ref-format"); format != "reftable" {
		t.Skipf("this git cannot migrate this repo to reftable: %s", migrateOut)
	}
	if err == nil || !strings.Contains(err.Error(), "reftable") {
		t.Fatalf("migration between the first check and commit not refused: %v", err)
	}
	if got := retirementGitOutput(t, repo, "rev-parse", "--verify", plan.CandidateRef); got != a {
		t.Fatalf("candidate ref not kept: %s", got)
	}
	if got := retirementGitOutput(t, repo, "rev-parse", "--verify", retirementReflogPinRef(plan.ID, b)); got != b {
		t.Fatalf("pin for B lost: %s", got)
	}
}

func retirementUnrelatedCommit(t *testing.T, fixture retirementGitFixture) string {
	t.Helper()
	b := retirementGitOutput(t, fixture.repo, "-c", "user.name=t", "-c", "user.email=t@example.invalid",
		"commit-tree", fixture.candidateTip+"^{tree}", "-m", "reflog only, made to look sealed")
	retirementRunGit(t, fixture.repo, "update-ref", "-m", "writer moves to B", fixture.candidateRef, b, fixture.candidateTip)
	retirementRunGit(t, fixture.repo, "update-ref", "-m", "writer moves back to A", fixture.candidateRef, fixture.candidateTip, b)
	return b
}

func assertRetirementPinnedThroughHistorySurgery(t *testing.T, fixture retirementGitFixture, home string, paths WorktreeRetirementPlanPaths, report WorktreeRetirementReviewReport, b string, install, undo func()) {
	t.Helper()
	installed, undone, sawAncestor := false, false, false
	runner := &hookedRetirementGit{delegate: ExecWorktreeRetirementGit{}}
	runner.before = func(_ string, args []string) {
		if installed || len(args) != 2 || args[0] != "rev-parse" || args[1] != "--show-ref-format" {
			return
		}
		installed = true
		install()
		sawAncestor = exec.Command("git", "-C", fixture.repo, "merge-base", "--is-ancestor", b, fixture.candidateTip).Run() == nil
	}
	runner.after = func(_ string, args []string) {
		if installed && !undone && len(args) > 1 && args[0] == "update-ref" && args[1] == "-d" {
			undone = true
			undo()
		}
	}
	records := 0
	deps := successfulRetirementApplyDependencies(runner, &records)
	result, err := ApplyWorktreeRetirement(context.Background(), retirementApplyRequestForTest(home, paths, report, fixture.candidateTip), deps, time.Now())
	if !installed || !undone || !sawAncestor {
		t.Fatalf("setup: installed=%v undone=%v live repo saw B as ancestor=%v", installed, undone, sawAncestor)
	}
	if err != nil || result.Status != "completed" || !result.RefDeleted {
		t.Fatalf("apply did not complete: result=%+v err=%v", result, err)
	}
	if len(result.ReflogPins) != 1 || result.ReflogPins[0] != b {
		t.Fatalf("B not pinned although only the live repo calls it sealed: %v", result.ReflogPins)
	}
	if got := retirementGitOutput(t, fixture.repo, "rev-parse", "--verify", retirementReflogPinRef(result.PlanID, b)); got != b {
		t.Fatalf("pin lost: %s", got)
	}
	parts := strings.SplitN(result.ReflogBundleRef, ":", 3)
	if len(parts) != 3 {
		t.Fatalf("no reflog bundle: %q", result.ReflogBundleRef)
	}
	if err := restoreRetirementRecoveryBundle(context.Background(), parts[2], "sha1", b); err != nil {
		t.Fatalf("store alone cannot restore B: %v", err)
	}
}

func TestApplyWorktreeRetirementPinsReflogCommitHiddenByGraft(t *testing.T) {
	fixture := newRetirementGitFixture(t)
	home, paths, report := authorizedRetirementFixture(t, fixture)
	b := retirementUnrelatedCommit(t, fixture)
	retirementRunGit(t, fixture.repo, "config", "advice.graftFileDeprecated", "false")
	parents := strings.Fields(retirementGitOutput(t, fixture.repo, "rev-list", "--parents", "-n", "1", fixture.candidateTip))
	grafts := retirementGitOutput(t, fixture.repo, "rev-parse", "--path-format=absolute", "--git-path", "info/grafts")
	assertRetirementPinnedThroughHistorySurgery(t, fixture, home, paths, report, b, func() {
		if err := os.MkdirAll(filepath.Dir(grafts), 0o755); err != nil {
			t.Error(err)
		}
		if err := os.WriteFile(grafts, []byte(strings.Join(append(parents, b), " ")+"\n"), 0o644); err != nil {
			t.Error(err)
		}
	}, func() {
		if err := os.Remove(grafts); err != nil {
			t.Error(err)
		}
	})
}

func TestApplyWorktreeRetirementPinsReflogCommitHiddenByReplace(t *testing.T) {
	fixture := newRetirementGitFixture(t)
	home, paths, report := authorizedRetirementFixture(t, fixture)
	b := retirementUnrelatedCommit(t, fixture)
	parents := strings.Fields(retirementGitOutput(t, fixture.repo, "rev-list", "--parents", "-n", "1", fixture.candidateTip))
	assertRetirementPinnedThroughHistorySurgery(t, fixture, home, paths, report, b, func() {
		args := append([]string{"-C", fixture.repo, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "replace", "--graft"}, append(parents, b)...)
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Errorf("git replace: %v %s", err, out)
		}
	}, func() {
		if out, err := exec.Command("git", "-C", fixture.repo, "replace", "-d", fixture.candidateTip).CombinedOutput(); err != nil {
			t.Errorf("git replace -d: %v %s", err, out)
		}
	})
}
