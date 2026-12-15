package authority

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type partialMoveRetirementGit struct {
	delegate WorktreeRetirementGit
	err      error
	moved    string
	done     bool
}

func (r *partialMoveRetirementGit) Run(ctx context.Context, repo string, args ...string) (string, error) {
	if !r.done && len(args) == 4 && args[0] == "worktree" && args[1] == "move" {
		r.done = true
		if err := os.MkdirAll(filepath.Dir(args[3]), 0o755); err != nil {
			return "", err
		}
		if err := os.Rename(args[2], args[3]); err != nil {
			return "", err
		}
		r.moved = args[3]
		return "", r.err
	}
	return r.delegate.Run(ctx, repo, args...)
}

func TestApplyWorktreeRetirementRealPartialWorktreeMoveLosesNothing(t *testing.T) {
	fixture := newRetirementGitFixture(t)
	home, paths, report := authorizedRetirementFixture(t, fixture)
	crash := errors.New("injected crash after the directory rename, before git updated its worktree record")
	runner := &partialMoveRetirementGit{delegate: ExecWorktreeRetirementGit{}, err: crash}
	records := 0
	req := WorktreeRetirementApplyRequest{
		HomePath: home, PlanPath: paths.PlanPath, ReviewReportPath: report.ReviewPath,
		Actor: "codex:test", OwnerProof: validRetirementOwnerProof(), SourceProof: validRetirementSourceProof(fixture.candidateTip),
	}
	first, err := ApplyWorktreeRetirement(context.Background(), req, successfulRetirementApplyDependencies(runner, &records), time.Now())
	if err == nil || first.Status == "completed" || first.RefDeleted {
		t.Fatalf("partial move first=%+v err=%v", first, err)
	}
	if runner.moved == "" {
		t.Fatal("setup: the directory was not renamed")
	}
	if _, err := os.Stat(fixture.worktree); !os.IsNotExist(err) {
		t.Fatalf("setup: old checkout path still present: %v", err)
	}
	if got := retirementGitOutput(t, fixture.repo, "worktree", "list", "--porcelain"); !retirementPorcelainHasPrunable(got, fixture.worktree) {
		t.Fatalf("setup: registration not stale:\n%s", got)
	}
	assertPartialMoveKeptEverything(t, fixture, runner.moved)
	t.Logf("apply refused: %v", err)

	if first.WorkDigest != "" {
		req.OwnerProof.WorkDigest = first.WorkDigest
	}
	resumeRunner := &recordingRetirementGit{delegate: ExecWorktreeRetirementGit{}}
	second, err := ApplyWorktreeRetirement(context.Background(), req, successfulRetirementApplyDependencies(resumeRunner, &records), time.Now().Add(time.Minute))
	if err == nil || second.Status == "completed" || second.RefDeleted {
		t.Fatalf("resume over a partial move did not refuse: result=%+v err=%v", second, err)
	}
	if resumeRunner.refDeleteCount() != 0 || resumeRunner.worktreeRemoveCount() != 0 {
		t.Fatalf("resume mutated git: calls=%+v", resumeRunner.calls)
	}
	assertPartialMoveKeptEverything(t, fixture, runner.moved)
	t.Logf("resume refused: %v", err)

	plan, err := BuildWorktreeRetirementPlan(context.Background(), retirementPlanRequest(fixture), WorktreeRetirementDependencies{RecoveryInventoryPreflight: testRetirementRecoveryPreflight,
		Git: ExecWorktreeRetirementGit{}, Liveness: staticRetirementLiveness{state: WorktreeLivenessUnused},
	}, time.Now().Add(2*time.Minute))
	if err == nil && (plan.Eligible || !retirementPlanBlockedBy(plan, "worktree_prunable_metadata_repair_required")) {
		t.Fatalf("fresh plan over a partial move not blocked: eligible=%v reasons=%v", plan.Eligible, plan.BlockReasons)
	}
	t.Logf("fresh plan: eligible=%v reasons=%v err=%v", plan.Eligible, plan.BlockReasons, err)
	assertPartialMoveKeptEverything(t, fixture, runner.moved)
}

func retirementPorcelainHasPrunable(porcelain, path string) bool {
	resolved, _ := filepath.EvalSymlinks(filepath.Dir(path))
	for _, block := range strings.Split(porcelain, "\n\n") {
		lines := strings.Split(block, "\n")
		at := slices.Contains(lines, "worktree "+path) || (resolved != "" && slices.Contains(lines, "worktree "+filepath.Join(resolved, filepath.Base(path))))
		if at && slices.ContainsFunc(lines, func(line string) bool { return strings.HasPrefix(line, "prunable") }) {
			return true
		}
	}
	return false
}

func assertPartialMoveKeptEverything(t *testing.T, fixture retirementGitFixture, moved string) {
	t.Helper()
	if got := retirementGitOutput(t, fixture.repo, "rev-parse", "--verify", fixture.candidateRef); got != fixture.candidateTip {
		t.Fatalf("candidate ref changed: %s want %s", got, fixture.candidateTip)
	}
	if got := retirementGitOutput(t, moved, "rev-parse", "HEAD"); got != fixture.candidateTip {
		t.Fatalf("moved checkout lost its commit: %s", got)
	}
	if got := retirementGitOutput(t, moved, "status", "--porcelain"); got != "" {
		t.Fatalf("moved checkout changed: %q", got)
	}
}
