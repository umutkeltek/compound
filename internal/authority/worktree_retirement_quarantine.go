package authority

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
)

func retirementQuarantineCandidates(ctx context.Context, git WorktreeRetirementGit, plan WorktreeRetirementPlan) (string, []string, error) {
	if plan.Worktree == nil {
		return "", nil, fmt.Errorf("worktree quarantine without a sealed worktree")
	}
	common, err := git.Run(ctx, plan.RepoRoot, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", nil, err
	}
	admin := filepath.Join(filepath.Clean(common), "compound-retirement-quarantine", plan.ID)
	sibling := filepath.Join(filepath.Dir(plan.Worktree.Path), ".compound-retirement-quarantine-"+plan.ID)
	same, err := retirementSameDevice(filepath.Clean(common), filepath.Dir(plan.Worktree.Path))
	if err != nil {
		return "", nil, fmt.Errorf("observe worktree quarantine device: %w", err)
	}
	if same {
		return admin, []string{admin, sibling}, nil
	}
	return sibling, []string{admin, sibling}, nil
}

func quarantineRetirementWorktree(ctx context.Context, git WorktreeRetirementGit, plan WorktreeRetirementPlan) (string, error) {
	quarantine, _, err := retirementQuarantineCandidates(ctx, git, plan)
	if err != nil {
		return "", err
	}
	if _, err := os.Lstat(quarantine); err == nil || !os.IsNotExist(err) {
		return "", fmt.Errorf("worktree quarantine path %s already exists", quarantine)
	}
	if err := os.MkdirAll(filepath.Dir(quarantine), 0o700); err != nil {
		return "", fmt.Errorf("create worktree quarantine area: %w", err)
	}
	if _, err := git.Run(ctx, plan.RepoRoot, "worktree", "move", plan.Worktree.Path, quarantine); err != nil {
		return "", fmt.Errorf("move worktree into quarantine: %w", err)
	}
	return quarantine, nil
}

func restoreRetirementQuarantine(ctx context.Context, git WorktreeRetirementGit, plan WorktreeRetirementPlan, quarantine string) error {
	if _, err := os.Lstat(plan.Worktree.Path); err == nil || !os.IsNotExist(err) {
		return fmt.Errorf("worktree kept in quarantine at %s: original path %s is occupied", quarantine, plan.Worktree.Path)
	}
	if err := reattachRetirementQuarantineHead(ctx, git, plan, quarantine); err != nil {
		return fmt.Errorf("worktree kept in quarantine at %s: %w", quarantine, err)
	}
	if _, err := git.Run(ctx, plan.RepoRoot, "worktree", "move", quarantine, plan.Worktree.Path); err != nil {
		return fmt.Errorf("worktree kept in quarantine at %s: move back failed: %w", quarantine, err)
	}
	return nil
}

func reattachRetirementQuarantineHead(ctx context.Context, git WorktreeRetirementGit, plan WorktreeRetirementPlan, quarantine string) error {
	if plan.Worktree.BranchRef == "" {
		return nil
	}
	if _, err := git.Run(ctx, quarantine, "symbolic-ref", "-q", "HEAD"); err == nil {
		return nil
	}
	head, err := git.Run(ctx, quarantine, "rev-parse", "--verify", "HEAD")
	if err != nil || head != plan.Worktree.Head {
		return nil
	}
	branch, err := git.Run(ctx, quarantine, "rev-parse", "--verify", plan.Worktree.BranchRef+"^{commit}")
	if err != nil || branch != plan.Worktree.Head {
		return nil
	}
	if _, err := git.Run(ctx, quarantine, "symbolic-ref", "-m", "compound worktree-retire: restored", "HEAD", plan.Worktree.BranchRef); err != nil {
		return fmt.Errorf("re-attach HEAD to %s: %w", plan.Worktree.BranchRef, err)
	}
	return nil
}

func retirementQuarantineAbsent(ctx context.Context, git WorktreeRetirementGit, plan WorktreeRetirementPlan, records []retirementWorktreeRecord) error {
	_, candidates, err := retirementQuarantineCandidates(ctx, git, plan)
	if err != nil {
		return err
	}
	for _, candidate := range candidates {
		for _, record := range records {
			if sameRetirementPath(record.Path, candidate) {
				return fmt.Errorf("retired worktree remains registered in quarantine at %s", candidate)
			}
		}
		if _, err := os.Lstat(candidate); err == nil || !os.IsNotExist(err) {
			return fmt.Errorf("worktree quarantine path %s still exists", candidate)
		}
	}
	return nil
}
