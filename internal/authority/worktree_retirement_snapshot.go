package authority

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"compound/internal/authority/gitrepository"
)

type WorktreeRetirementQuarantineSnapshot = gitrepository.WorktreeRetirementQuarantineSnapshot

func takeRetirementQuarantineSnapshot(ctx context.Context, git WorktreeRetirementGit, path string, now time.Time) (WorktreeRetirementQuarantineSnapshot, string, error) {
	var snapshot WorktreeRetirementQuarantineSnapshot
	head, err := git.Run(ctx, path, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return snapshot, "", fmt.Errorf("read quarantined checkout HEAD: %w", err)
	}
	indexPath, err := git.Run(ctx, path, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err != nil {
		return snapshot, "", fmt.Errorf("locate quarantined checkout index: %w", err)
	}
	logPath, err := git.Run(ctx, path, "rev-parse", "--path-format=absolute", "--git-path", "logs/HEAD")
	if err != nil {
		return snapshot, "", fmt.Errorf("locate quarantined checkout HEAD log: %w", err)
	}
	indexDigest, err := retirementOptionalFileDigest(indexPath)
	if err != nil {
		return snapshot, "", err
	}
	logDigest, err := retirementOptionalFileDigest(logPath)
	if err != nil {
		return snapshot, "", err
	}
	status, err := git.Run(ctx, path, "--no-optional-locks", "status", "--porcelain=v2", "--ignored=no", "--untracked-files=all")
	if err != nil {
		return snapshot, "", fmt.Errorf("read quarantined checkout status: %w", err)
	}
	pathsDigest, count, newest, err := retirementTreeDigest(path)
	if err != nil {
		return snapshot, "", err
	}
	statusSum := sha256.Sum256([]byte(status))
	snapshot = WorktreeRetirementQuarantineSnapshot{
		Head: head, IndexSHA256: indexDigest, StatusSHA256: hex.EncodeToString(statusSum[:]), HeadLogSHA256: logDigest,
		PathsSHA256: pathsDigest, PathCount: count, NewestModTime: newest.UTC().Format(time.RFC3339Nano),
		TakenAt: now.UTC().Format(time.RFC3339Nano),
	}
	return snapshot, status, nil
}

func retirementOptionalFileDigest(path string) (string, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return "absent", nil
	}
	if err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func retirementTreeDigest(root string) (string, int, time.Time, error) {
	var lines []string
	var newest time.Time
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if info.ModTime().After(newest) {
			newest = info.ModTime()
		}
		size := info.Size()
		if info.IsDir() {
			size = 0
		}
		lines = append(lines, fmt.Sprintf("%q %s %d %d", rel, info.Mode().Type(), size, info.ModTime().UnixNano()))
		return nil
	})
	if err != nil {
		return "", 0, time.Time{}, fmt.Errorf("list quarantined checkout %s: %w", root, err)
	}
	sort.Strings(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:]), len(lines), newest, nil
}

func retirementSnapshotDifferences(sealed, fresh WorktreeRetirementQuarantineSnapshot) []string {
	var changed []string
	if sealed.Head != fresh.Head {
		changed = append(changed, "HEAD")
	}
	if sealed.IndexSHA256 != fresh.IndexSHA256 {
		changed = append(changed, "index")
	}
	if sealed.StatusSHA256 != fresh.StatusSHA256 {
		changed = append(changed, "status")
	}
	if sealed.HeadLogSHA256 != fresh.HeadLogSHA256 {
		changed = append(changed, "HEAD log")
	}
	if sealed.PathsSHA256 != fresh.PathsSHA256 || sealed.PathCount != fresh.PathCount {
		changed = append(changed, "paths")
	}
	if sealed.NewestModTime != fresh.NewestModTime {
		changed = append(changed, "newest change time")
	}
	return changed
}

func verifyRetirementSnapshotMatchesPlan(ctx context.Context, git WorktreeRetirementGit, plan WorktreeRetirementPlan, path string, snapshot WorktreeRetirementQuarantineSnapshot, status string) error {
	if snapshot.Head != plan.Worktree.Head {
		return fmt.Errorf("quarantined checkout HEAD %s is not the sealed HEAD %s", snapshot.Head, plan.Worktree.Head)
	}
	if strings.TrimSpace(status) != "" {
		return fmt.Errorf("quarantined checkout %s is not clean", path)
	}
	hidden, err := retirementHiddenIndexEntries(ctx, git, path)
	if err != nil {
		return err
	}
	if hidden {
		return fmt.Errorf("quarantined checkout %s has assume-unchanged or skip-worktree index entries", path)
	}
	return nil
}
