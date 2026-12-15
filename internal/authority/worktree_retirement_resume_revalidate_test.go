package authority

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/policy"
)

func TestApplyWorktreeRetirementResumeRevalidatesRecoveryBeforeRefDeletion(t *testing.T) {
	fixture := newRetirementGitFixture(t)
	textRecovery := writeRetirementRecoveryProof(t, filepath.Join(t.TempDir(), "recovery.bundle"), []byte("candidate recovery body"))
	req := retirementPlanRequest(fixture)
	req.RecoveryRefs = []string{textRecovery}
	planned := time.Date(2026, 7, 15, 7, 0, 0, 0, time.UTC)
	plan, err := BuildWorktreeRetirementPlan(context.Background(), req, WorktreeRetirementDependencies{RecoveryInventoryPreflight: testRetirementRecoveryPreflight,
		Git: ExecWorktreeRetirementGit{}, Liveness: staticRetirementLiveness{state: WorktreeLivenessUnused},
	}, planned)
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, reason := range plan.BlockReasons {
		if !strings.HasPrefix(reason, "recovery_evidence_not_full_bundle_with_tip") {
			kept = append(kept, reason)
		}
	}
	if len(kept) != 0 || len(plan.BlockReasons) != 1 {
		t.Fatalf("fixture must be blocked only by the bundle rule: %v", plan.BlockReasons)
	}
	plan.BlockReasons = nil
	plan.Eligible = true
	plan.Status = "review_required"
	plan.ID = WorktreeRetirementPlanID(plan)
	plan.PlanDigest = WorktreeRetirementPlanDigest(plan)

	home := t.TempDir()
	paths, err := RecordWorktreeRetirementPlan(home, plan)
	if err != nil {
		t.Fatal(err)
	}
	review, err := LoadWorktreeRetirementReview(paths.ReviewYAMLPath)
	if err != nil {
		t.Fatal(err)
	}
	review.Decision = "authorize_retirement"
	review.Rationale = "retire exact redundant Git surfaces"
	review.ReviewedBy = "operator:test"
	review.ReviewedAt = "2026-07-15T07:01:00Z"
	report, err := RecordWorktreeRetirementReview(home, review, paths.ReviewYAMLPath, planned.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}

	started := planned.Add(2 * time.Minute)
	action := newWorktreeRetirementAction(plan, report, "codex:test", started)
	pending := WorktreeRetirementPending{
		SchemaVersion: WorktreeRetirementPendingSchemaVersion,
		PlanID:        plan.ID, PlanDigest: plan.PlanDigest, AuthorizationDigest: report.AuthorizationDigest,
		Actor: "codex:test", Phase: WorktreeRetirementPhaseWorktreeRemoved,
		Action: action, Decision: policy.Evaluate(action, policy.DefaultConfig(), started),
	}
	dir, err := worktreeRetirementArtifactDir(home, plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := persistWorktreeRetirementPending(filepath.Join(dir, plan.ID+".retirement.pending.json"), &pending, started); err != nil {
		t.Fatal(err)
	}
	retirementRunGit(t, fixture.repo, "worktree", "remove", fixture.worktree)

	runner := &recordingRetirementGit{delegate: ExecWorktreeRetirementGit{}}
	records := 0
	result, err := ApplyWorktreeRetirement(context.Background(), WorktreeRetirementApplyRequest{
		HomePath: home, PlanPath: paths.PlanPath, ReviewReportPath: report.ReviewPath,
		Actor: "codex:test", OwnerProof: validRetirementOwnerProof(), SourceProof: validRetirementSourceProof(fixture.candidateTip),
	}, successfulRetirementApplyDependencies(runner, &records), started.Add(time.Minute))
	if err == nil || result.RefDeleted || result.Status == "completed" {
		t.Fatalf("resume deleted the branch on a text recovery file: result=%+v err=%v", result, err)
	}
	if runner.refDeleteCount() != 0 || !retirementGitRefExists(fixture.repo, fixture.candidateRef) {
		t.Fatalf("candidate ref deleted on resume: calls=%+v", runner.calls)
	}
}

func TestBuildWorktreeRetirementPlanBlocksSymbolicCandidateRef(t *testing.T) {
	fixture := newRetirementGitFixture(t)
	retirementRunGit(t, fixture.repo, "update-ref", "refs/recovered/plan", fixture.candidateTip)
	retirementRunGit(t, fixture.repo, "symbolic-ref", "refs/heads/candidate-alias", "refs/recovered/plan")
	req := retirementPlanRequest(fixture)
	req.WorktreePath = ""
	req.CandidateRef = "refs/heads/candidate-alias"
	plan, err := BuildWorktreeRetirementPlan(context.Background(), req, WorktreeRetirementDependencies{RecoveryInventoryPreflight: testRetirementRecoveryPreflight,
		Git: ExecWorktreeRetirementGit{}, Liveness: staticRetirementLiveness{state: WorktreeLivenessUnused},
	}, time.Date(2026, 7, 15, 7, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if plan.Eligible || !retirementPlanBlockedBy(plan, "candidate_ref_symbolic") {
		t.Fatalf("symbolic candidate ref not blocked: eligible=%v reasons=%v", plan.Eligible, plan.BlockReasons)
	}
}

func TestApplyWorktreeRetirementResumeRefusesCandidateRefTurnedSymbolic(t *testing.T) {
	fixture := newRetirementGitFixture(t)
	home, paths, report := authorizedRetirementFixture(t, fixture)
	crash := errors.New("injected crash after durable worktree removal")
	runner := &recordingRetirementGit{delegate: ExecWorktreeRetirementGit{}}
	records := 0
	deps := successfulRetirementApplyDependencies(runner, &records)
	deps.AfterPhase = func(phase string) error {
		if phase == WorktreeRetirementPhaseWorktreeRemoved {
			return crash
		}
		return nil
	}
	req := WorktreeRetirementApplyRequest{
		HomePath: home, PlanPath: paths.PlanPath, ReviewReportPath: report.ReviewPath,
		Actor: "codex:test", OwnerProof: validRetirementOwnerProof(), SourceProof: validRetirementSourceProof(fixture.candidateTip),
	}
	if _, err := ApplyWorktreeRetirement(context.Background(), req, deps, time.Now()); !errors.Is(err, crash) {
		t.Fatalf("crash err=%v", err)
	}
	retirementRunGit(t, fixture.repo, "update-ref", "refs/recovered/plan", fixture.candidateTip)
	retirementRunGit(t, fixture.repo, "symbolic-ref", fixture.candidateRef, "refs/recovered/plan")

	deps.AfterPhase = nil
	result, err := ApplyWorktreeRetirement(context.Background(), req, deps, time.Now().Add(time.Minute))
	if !retirementGitRefExists(fixture.repo, "refs/recovered/plan") {
		t.Fatalf("resume deleted the recovery ref behind a symbolic candidate: result=%+v err=%v", result, err)
	}
	if err == nil || result.Status == "completed" || runner.refDeleteCount() != 0 {
		t.Fatalf("resume accepted a symbolic candidate ref: result=%+v err=%v calls=%+v", result, err, runner.calls)
	}
}
