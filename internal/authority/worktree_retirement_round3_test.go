package authority

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type hookedRetirementGit struct {
	delegate WorktreeRetirementGit
	mu       sync.Mutex
	before   func(repo string, args []string)
	after    func(repo string, args []string)
}

func (g *hookedRetirementGit) Run(ctx context.Context, repo string, args ...string) (string, error) {
	g.mu.Lock()
	before, after := g.before, g.after
	g.mu.Unlock()
	if before != nil {
		before(repo, args)
	}
	out, err := g.delegate.Run(ctx, repo, args...)
	if after != nil {
		after(repo, args)
	}
	return out, err
}

func resolveRetirementTestProof(t *testing.T, ref string) WorktreeRetirementRecoveryProof {
	t.Helper()
	proof, err := SHA256FileWorktreeRetirementRecoveryResolver{}.Resolve(context.Background(), ref)
	if err != nil {
		t.Fatal(err)
	}
	return proof
}

func splitRetirementBundle(t *testing.T, path string) ([]byte, []byte) {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cut := bytes.Index(body, []byte("\n\n"))
	if cut < 0 {
		t.Fatalf("bundle %s has no header end", path)
	}
	return body[:cut+2], body[cut+2:]
}

func TestRetirementRecoveryRestoreIgnoresInheritedAlternates(t *testing.T) {
	fixture := newRetirementGitFixture(t)
	dir := t.TempDir()
	candidateBundle := filepath.Join(dir, "candidate-full.bundle")
	retirementRunGit(t, fixture.repo, "bundle", "create", candidateBundle, fixture.candidateRef)
	tree := retirementGitOutput(t, fixture.repo, "mktree")
	other := retirementGitOutput(t, fixture.repo, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit-tree", tree, "-m", "unrelated")
	retirementRunGit(t, fixture.repo, "update-ref", "refs/test/unrelated", other)
	otherBundle := filepath.Join(dir, "other.bundle")
	retirementRunGit(t, fixture.repo, "bundle", "create", otherBundle, "refs/test/unrelated")
	header, _ := splitRetirementBundle(t, candidateBundle)
	_, pack := splitRetirementBundle(t, otherBundle)
	forged := append(append([]byte{}, header...), pack...)
	ref := writeRetirementRecoveryProof(t, filepath.Join(dir, "forged.bundle"), forged)
	proof := resolveRetirementTestProof(t, ref)

	objects := retirementGitOutput(t, fixture.repo, "rev-parse", "--path-format=absolute", "--git-common-dir")
	t.Setenv("GIT_ALTERNATE_OBJECT_DIRECTORIES", filepath.Join(objects, "objects"))
	err := verifyRetirementRecoveryBundles(context.Background(), ExecWorktreeRetirementGit{}, fixture.repo, []WorktreeRetirementRecoveryProof{proof}, fixture.candidateTip)
	if err == nil {
		t.Fatal("forged bundle passed by borrowing objects through GIT_ALTERNATE_OBJECT_DIRECTORIES")
	}
}

func TestRetirementRecoveryRestoreAcceptsSHA256Bundle(t *testing.T) {
	repo := t.TempDir()
	retirementRunGit(t, repo, "init", "--object-format=sha256", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("sha256 body\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	retirementRunGit(t, repo, "add", "a.txt")
	retirementRunGit(t, repo, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-m", "sha256")
	tip := retirementGitOutput(t, repo, "rev-parse", "HEAD")
	if len(tip) != 64 {
		t.Fatalf("fixture is not a sha256 repository: %s", tip)
	}
	ref := writeRetirementRecoveryBundle(t, repo, filepath.Join(t.TempDir(), "sha256.bundle"), "refs/heads/main")
	proof := resolveRetirementTestProof(t, ref)
	if err := verifyRetirementRecoveryBundles(context.Background(), ExecWorktreeRetirementGit{}, repo, []WorktreeRetirementRecoveryProof{proof}, tip); err != nil {
		t.Fatalf("full sha256 bundle refused: %v", err)
	}
}

func TestRetirementRecoveryResolverRefusesOversizeFileBeforeReading(t *testing.T) {
	path := filepath.Join(t.TempDir(), "huge.bundle")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(retirementRecoveryEvidenceLimit + 1); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	ref := "sha256-file:" + strings.Repeat("0", 64) + ":" + path
	_, err = SHA256FileWorktreeRetirementRecoveryResolver{}.Resolve(context.Background(), ref)
	if err == nil || !strings.Contains(err.Error(), "byte limit") {
		t.Fatalf("oversize recovery file not refused by size: %v", err)
	}
}

func TestApplyWorktreeRetirementDeletesAgainstStoredBundleCopy(t *testing.T) {
	fixture := newRetirementGitFixture(t)
	home, paths, report := authorizedRetirementFixture(t, fixture)
	original := resolveRetirementTestProof(t, fixture.recoveryRef)
	runner := &hookedRetirementGit{delegate: ExecWorktreeRetirementGit{}}
	swapped := false
	runner.before = func(_ string, args []string) {
		if len(args) > 1 && args[0] == "update-ref" && args[1] == "-d" && !swapped {
			swapped = true
			if err := os.Remove(original.Path); err != nil {
				t.Errorf("remove original bundle: %v", err)
			}
			if err := os.WriteFile(original.Path, []byte("garbage"), 0o644); err != nil {
				t.Errorf("swap original bundle: %v", err)
			}
		}
	}
	records := 0
	result, err := ApplyWorktreeRetirement(context.Background(), WorktreeRetirementApplyRequest{
		HomePath: home, PlanPath: paths.PlanPath, ReviewReportPath: report.ReviewPath,
		Actor: "codex:test", OwnerProof: validRetirementOwnerProof(), SourceProof: validRetirementSourceProof(fixture.candidateTip),
	}, successfulRetirementApplyDependencies(runner, &records), time.Now())
	if !swapped {
		t.Fatal("ref deletion never ran")
	}
	if err != nil || result.Status != "completed" {
		t.Fatalf("apply did not finish against the stored copy: status=%q err=%v", result.Status, err)
	}
	hexDigest := strings.TrimPrefix(original.Digest, "sha256:")
	stored := filepath.Join(WorktreeRetirementRecoveryStoreDir(home), hexDigest+".bundle")
	info, err := os.Stat(stored)
	if err != nil {
		t.Fatalf("stored copy missing: %v", err)
	}
	if info.Mode().Perm()&0o222 != 0 {
		t.Fatalf("stored copy is writable: %v", info.Mode())
	}
	wantRef := "sha256-file:" + hexDigest + ":" + stored
	if len(result.RecoveryStoreRefs) != 1 || result.RecoveryStoreRefs[0] != wantRef {
		t.Fatalf("result does not cite the stored copy: %v", result.RecoveryStoreRefs)
	}
	storedProof := resolveRetirementTestProof(t, wantRef)
	if err := verifyRetirementRecoveryBundles(context.Background(), ExecWorktreeRetirementGit{}, fixture.repo, []WorktreeRetirementRecoveryProof{storedProof}, fixture.candidateTip); err != nil {
		t.Fatalf("stored copy does not restore the candidate tip: %v", err)
	}
}

func TestApplyWorktreeRetirementRefusesDetachedWorktreeThatMovedBeforeRemoval(t *testing.T) {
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

	runner := &hookedRetirementGit{delegate: ExecWorktreeRetirementGit{}}
	armed, fired := false, false
	raceCommit := ""
	runner.after = func(_ string, args []string) {
		if !armed || fired || len(args) < 2 || args[0] != "worktree" || args[1] != "list" {
			return
		}
		fired = true
		if err := os.WriteFile(filepath.Join(detached, "race.txt"), []byte("late work\n"), 0o644); err != nil {
			t.Errorf("write race file: %v", err)
			return
		}
		retirementRunGit(t, detached, "add", "race.txt")
		retirementRunGit(t, detached, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "-m", "late work")
		raceCommit = retirementGitOutput(t, detached, "rev-parse", "HEAD")
	}
	records := 0
	deps := successfulRetirementApplyDependencies(runner, &records)
	deps.AfterPhase = func(phase string) error {
		if phase == WorktreeRetirementPhasePrepared {
			armed = true
		}
		return nil
	}
	result, err := ApplyWorktreeRetirement(context.Background(), WorktreeRetirementApplyRequest{
		HomePath: home, PlanPath: paths.PlanPath, ReviewReportPath: report.ReviewPath,
		Actor: "codex:test", OwnerProof: validRetirementOwnerProof(), SourceProof: validRetirementSourceProof(fixture.candidateTip),
	}, deps, time.Now())
	if !fired || raceCommit == "" {
		t.Fatal("race commit never happened")
	}
	if _, statErr := os.Stat(detached); statErr != nil {
		t.Fatalf("detached worktree with a new commit was removed: result=%+v err=%v", result, err)
	}
	if got := retirementGitOutput(t, detached, "rev-parse", "HEAD"); got != raceCommit {
		t.Fatalf("detached HEAD lost: got %s want %s", got, raceCommit)
	}
	if err == nil || result.Status == "completed" || result.WorktreeRemoved {
		t.Fatalf("apply accepted a moved detached worktree: result=%+v err=%v", result, err)
	}
}
