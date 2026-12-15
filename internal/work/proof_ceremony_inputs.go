package work

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"compound/internal/authority/gitrepository"
)

// ProofCeremonyOwnedIgnoredInputs are the gitignored paths a sealed proof checkout
// needs but a git clone cannot carry into it.
var ProofCeremonyOwnedIgnoredInputs = []string{
	"docs_private/leak-tokens.txt",
	"docs_private/source-leak-tokens.txt",
	"docs_private/plan",
	"console/node_modules",
	"docs_private/profiles",
}

// CopyProofCeremonyInputs snapshots each ceremony input from sourceRepo into
// sealedRepo. A fresh linked worktree carries no ignored files, so an input it
// lacks comes from the repository's main checkout; an input neither has is
// skipped. command builds each subprocess so the caller's execution barrier and
// cancellation bind it. Copied regular files get fresh access times so temporary
// cleanup does not mistake APFS clones with inherited timestamps for old inputs.
func CopyProofCeremonyInputs(
	ctx context.Context,
	sourceRepo string,
	sealedRepo string,
	command func(context.Context, string, ...string) *exec.Cmd,
) ([]string, error) {
	mainCheckout := proofMainCheckout(ctx, sourceRepo, command)
	var leftOut []string
	for _, relativePath := range ProofCeremonyOwnedIgnoredInputs {
		sourcePath := ""
		for _, root := range []string{sourceRepo, mainCheckout} {
			if root == "" {
				continue
			}
			candidate := filepath.Join(root, filepath.FromSlash(relativePath))
			if _, err := os.Lstat(candidate); err == nil {
				sourcePath = candidate
				break
			} else if !os.IsNotExist(err) {
				return nil, fmt.Errorf("inspect proof ceremony input %s: %w", relativePath, err)
			}
		}
		if sourcePath == "" {
			continue
		}
		if selector := proofCeremonySelectedInputs[relativePath]; selector != nil {
			left, err := copyProofCeremonySelection(ctx, sourcePath, sealedRepo, relativePath, selector())
			if err == nil {
				leftOut = append(leftOut, left...)
				continue
			}
			if !errors.Is(err, errProofCeremonyNeedsFullCopy) {
				return nil, err
			}
			left, err = copyWholeProofCeremonyInput(ctx, sourcePath, sealedRepo, relativePath, true, command)
			if err != nil {
				return nil, err
			}
			leftOut = append(leftOut, left...)
			continue
		}
		if _, err := copyWholeProofCeremonyInput(ctx, sourcePath, sealedRepo, relativePath, false, command); err != nil {
			return nil, err
		}
	}
	return leftOut, nil
}

func copyWholeProofCeremonyInput(
	ctx context.Context,
	sourcePath string,
	sealedRepo string,
	relativePath string,
	dropLeaving bool,
	command func(context.Context, string, ...string) *exec.Cmd,
) ([]string, error) {
	leaving, err := proofCeremonyLeavingLinks(sourcePath)
	if err != nil {
		return nil, fmt.Errorf("validate proof ceremony input %s: %w", relativePath, err)
	}
	if len(leaving) > 0 && !dropLeaving {
		return nil, proofCeremonyLeavingLinksRefusal(relativePath, leaving)
	}
	destinationPath := filepath.Join(sealedRepo, filepath.FromSlash(relativePath))
	if err := os.MkdirAll(filepath.Dir(destinationPath), 0o755); err != nil {
		return nil, fmt.Errorf("prepare proof ceremony input %s: %w", relativePath, err)
	}
	args := []string{"-R"}
	if runtime.GOOS == "darwin" {
		args = []string{"-Rc"}
	}
	args = append(args, sourcePath, destinationPath)
	if output, err := command(ctx, "cp", args...).CombinedOutput(); err != nil {
		return nil, fmt.Errorf(
			"copy proof ceremony input %s: %w: %s",
			relativePath,
			err,
			strings.TrimSpace(string(output)),
		)
	}
	leaving, err = proofCeremonyLeavingLinks(destinationPath)
	if err != nil {
		return nil, fmt.Errorf("validate copied proof ceremony input %s: %w", relativePath, err)
	}
	if len(leaving) > 0 && !dropLeaving {
		return nil, proofCeremonyLeavingLinksRefusal(relativePath, leaving)
	}
	var leftOut []string
	for _, link := range leaving {
		if err := removeSealedProofCeremonyLink(link.path); err != nil {
			return nil, fmt.Errorf("leave out proof ceremony input link %s: %w", link.path, err)
		}
		name, err := filepath.Rel(sealedRepo, link.path)
		if err != nil {
			return nil, fmt.Errorf("name left-out proof ceremony input link %s: %w", link.path, err)
		}
		leftOut = append(leftOut, fmt.Sprintf(
			"proof ceremony input link left out of the sealed copy: %s -> %s (%s)",
			filepath.ToSlash(name),
			link.target,
			link.reason,
		))
	}
	if leaving, err = proofCeremonyLeavingLinks(destinationPath); err != nil || len(leaving) > 0 {
		return nil, errors.Join(
			fmt.Errorf("validate copied proof ceremony input %s", relativePath),
			err,
			proofCeremonyLeavingLinksRefusal(relativePath, leaving),
		)
	}
	if err := refreshProofCeremonyInputAccess(ctx, destinationPath); err != nil {
		return nil, fmt.Errorf("refresh copied proof ceremony input %s: %w", relativePath, err)
	}
	return leftOut, nil
}

func removeSealedProofCeremonyLink(path string) error {
	parent := filepath.Dir(path)
	info, err := os.Lstat(parent)
	if err != nil {
		return err
	}
	mode := info.Mode().Perm()
	if mode&0o200 != 0 {
		return os.Remove(path)
	}
	if err := os.Chmod(parent, mode|0o200); err != nil {
		return err
	}
	return errors.Join(os.Remove(path), os.Chmod(parent, mode))
}

func refreshProofCeremonyInputAccess(ctx context.Context, root string) error {
	now := time.Now()
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		// WalkDir does not follow symlinks. Refresh only the copied regular files,
		// preserving their modification times and never touching link targets.
		if !entry.Type().IsRegular() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		return os.Chtimes(path, now, info.ModTime())
	})
}

// proofMainCheckout returns the main checkout of the repository sourceRepo belongs
// to, or "" when git cannot say or the repository is bare.
func proofMainCheckout(
	ctx context.Context,
	sourceRepo string,
	command func(context.Context, string, ...string) *exec.Cmd,
) string {
	cmd := command(ctx, "git", "-C", sourceRepo, "rev-parse", "--path-format=absolute", "--git-common-dir")
	output, err := gitrepository.CommandOutput(ctx, cmd, false)
	if err != nil {
		return ""
	}
	commonDir := strings.TrimSpace(string(output))
	if filepath.Base(commonDir) != ".git" {
		return ""
	}
	return filepath.Dir(commonDir)
}

type proofCeremonyLeavingLink struct {
	path   string
	target string
	reason string
}

func proofCeremonyLeavingLinksRefusal(relativePath string, leaving []proofCeremonyLeavingLink) error {
	if len(leaving) == 0 {
		return nil
	}
	lines := make([]string, 0, len(leaving))
	for _, link := range leaving {
		lines = append(lines, fmt.Sprintf("  %s -> %s (%s)", link.path, link.target, link.reason))
	}
	return fmt.Errorf(
		"proof ceremony input %s has %d symlinks that point outside it, and a sealed proof cannot follow them:\n%s\nfix: point each link at a relative path inside %s, or move the folder it belongs to out of %s",
		relativePath,
		len(leaving),
		strings.Join(lines, "\n"),
		relativePath,
		relativePath,
	)
}

func proofCeremonyLeavingLinks(root string) ([]proofCeremonyLeavingLink, error) {
	rootInfo, err := os.Lstat(root)
	if err != nil {
		return nil, err
	}
	if rootInfo.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("top-level ceremony input is a symlink")
	}
	if !rootInfo.IsDir() {
		if !rootInfo.Mode().IsRegular() {
			return nil, fmt.Errorf("top-level ceremony input is not a regular file or directory")
		}
		return nil, nil
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, fmt.Errorf("resolve ceremony input root: %w", err)
	}
	var leaving []proofCeremonyLeavingLink
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink == 0 {
			if info.IsDir() || info.Mode().IsRegular() {
				return nil
			}
			return fmt.Errorf("%s is not a regular file, directory, or rooted symlink", path)
		}
		target, err := os.Readlink(path)
		if err != nil {
			return err
		}
		if reason := proofCeremonyLinkLeaves(resolvedRoot, path, target); reason != "" {
			leaving = append(leaving, proofCeremonyLeavingLink{path: path, target: target, reason: reason})
		}
		return nil
	})
	return leaving, err
}

func proofCeremonyLinkLeaves(resolvedRoot, path, target string) string {
	if filepath.IsAbs(target) {
		return "absolute target"
	}
	resolvedTarget, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "target does not resolve"
	}
	if proofCeremonyPathInside(resolvedRoot, resolvedTarget) {
		return ""
	}
	if parent, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil &&
		proofCeremonyPathInside(resolvedRoot, filepath.Join(parent, target)) {
		return "resolves outside the input through another link"
	}
	return "relative target escapes the input"
}

func proofCeremonyPathInside(resolvedRoot, path string) bool {
	relative, err := filepath.Rel(resolvedRoot, path)
	return err == nil &&
		!filepath.IsAbs(relative) &&
		relative != ".." &&
		!strings.HasPrefix(relative, ".."+string(os.PathSeparator))
}
