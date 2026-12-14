package authority

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var worktreeExactPatchHunkHeader = regexp.MustCompile(`^@@ -[0-9]+(,[0-9]+)? \+[0-9]+(,[0-9]+)? @@`)

var worktreeExactPatchDiffArgs = []string{"--no-color", "--no-ext-diff", "--no-textconv", "--no-renames", "--binary", "--full-index", "--patch"}

func worktreeInexactLandedCount(ctx context.Context, git WorktreeRetirementGit, root, upstream, head string, commits []string) (int, error) {
	scratch, err := os.MkdirTemp("", "compound-exact-patch-")
	if err != nil {
		return 0, fmt.Errorf("create exact patch scratch: %w", err)
	}
	defer os.RemoveAll(scratch)
	inexact := 0
	for index, commit := range commits {
		exact, err := worktreeCommitHasExactUpstreamPatch(ctx, git, root, upstream, head, commit, filepath.Join(scratch, fmt.Sprintf("%d", index)))
		if err != nil {
			return 0, err
		}
		if !exact {
			inexact++
		}
	}
	return inexact, nil
}

func worktreeCommitHasExactUpstreamPatch(ctx context.Context, git WorktreeRetirementGit, root, upstream, head, commit, scratch string) (bool, error) {
	pathsOut, err := git.Run(ctx, root, "diff-tree", "--no-commit-id", "--root", "-r", "--no-renames", "--name-only", "-z", commit)
	if err != nil {
		return false, fmt.Errorf("read paths of commit %s: %w", commit, err)
	}
	var pathspecs []string
	for _, path := range strings.Split(pathsOut, "\x00") {
		if path != "" {
			pathspecs = append(pathspecs, ":(literal)"+path)
		}
	}
	if len(pathspecs) == 0 {
		return false, nil
	}
	candidatePath := scratch + "-candidate.patch"
	args := append([]string{"diff-tree", "--no-commit-id", "--root", "--output=" + candidatePath}, worktreeExactPatchDiffArgs...)
	if _, err := git.Run(ctx, root, append(args, commit)...); err != nil {
		return false, fmt.Errorf("read exact patch of commit %s: %w", commit, err)
	}
	candidateRaw, err := os.ReadFile(candidatePath)
	if err != nil {
		return false, fmt.Errorf("read exact patch of commit %s: %w", commit, err)
	}
	candidateDigest := worktreeExactPatchDigest(string(candidateRaw))
	upstreamPath := scratch + "-upstream.patch"
	args = append([]string{"log", "--no-merges", "--full-diff", "--no-show-signature", "--format=%x00%H", "--output=" + upstreamPath}, worktreeExactPatchDiffArgs...)
	args = append(args, head+".."+upstream, "--")
	if _, err := git.Run(ctx, root, append(args, pathspecs...)...); err != nil {
		return false, fmt.Errorf("read exact upstream patches for commit %s: %w", commit, err)
	}
	upstreamRaw, err := os.ReadFile(upstreamPath)
	if err != nil {
		return false, fmt.Errorf("read exact upstream patches for commit %s: %w", commit, err)
	}
	for _, entry := range strings.Split(string(upstreamRaw), "\x00")[1:] {
		newline := strings.IndexByte(entry, '\n')
		if newline < 0 {
			continue
		}
		if worktreeExactPatchDigest(entry[newline+1:]) == candidateDigest {
			return true, nil
		}
	}
	return false, nil
}

func worktreeExactPatchDigest(patch string) string {
	start := strings.Index(patch, "diff --git ")
	if start < 0 {
		start = len(patch)
	}
	var normalized strings.Builder
	for _, line := range strings.SplitAfter(patch[start:], "\n") {
		switch {
		case strings.HasPrefix(line, "index "):
		case worktreeExactPatchHunkHeader.MatchString(line):
			normalized.WriteString("@@\n")
		default:
			normalized.WriteString(line)
		}
	}
	sum := sha256.Sum256([]byte(normalized.String()))
	return hex.EncodeToString(sum[:])
}
