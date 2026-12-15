package work

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
)

var proofCeremonySelectedInputs = map[string]func(string) bool{
	"docs_private/plan": proofPlanInputSelected,
}

func proofPlanInputSelected(relative string) bool {
	if !strings.Contains(relative, "/") {
		return true
	}
	if relative == "tools/publish-public-rules.tsv" {
		return true
	}
	name := path.Base(relative)
	if path.Dir(relative) == "packets" && strings.HasSuffix(name, ".md") {
		return true
	}
	return strings.HasSuffix(name, ".md") && (strings.Contains(name, "goal") || strings.Contains(name, "prompt"))
}

func copyProofCeremonySelection(
	ctx context.Context,
	sourceRoot string,
	sealedRepo string,
	relativeRoot string,
	selected func(string) bool,
	command func(context.Context, string, ...string) *exec.Cmd,
) ([]string, error) {
	rootInfo, err := os.Lstat(sourceRoot)
	if err != nil {
		return nil, fmt.Errorf("inspect proof ceremony input %s: %w", relativeRoot, err)
	}
	if rootInfo.Mode()&os.ModeSymlink != 0 || !rootInfo.IsDir() {
		return nil, fmt.Errorf("validate proof ceremony input %s: top-level ceremony input is not a directory", relativeRoot)
	}
	resolvedRoot, err := filepath.EvalSymlinks(sourceRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve proof ceremony input %s: %w", relativeRoot, err)
	}
	destinationRoot := filepath.Join(sealedRepo, filepath.FromSlash(relativeRoot))
	if err := os.MkdirAll(destinationRoot, 0o755); err != nil {
		return nil, fmt.Errorf("prepare proof ceremony input %s: %w", relativeRoot, err)
	}
	var leftOut []string
	walkErr := filepath.WalkDir(sourceRoot, func(sourcePath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		relative, err := filepath.Rel(sourceRoot, sourcePath)
		if err != nil {
			return err
		}
		relative = filepath.ToSlash(relative)
		if !selected(relative) {
			return nil
		}
		name := relativeRoot + "/" + relative
		switch {
		case entry.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(sourcePath)
			if err != nil {
				return err
			}
			if reason := proofCeremonyLinkLeaves(resolvedRoot, sourcePath, target); reason != "" {
				leftOut = append(leftOut, fmt.Sprintf(
					"proof ceremony input link left out of the sealed copy: %s -> %s (%s)",
					name,
					target,
					reason,
				))
				return nil
			}
			info, err := os.Stat(sourcePath)
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return nil
			}
		case !entry.Type().IsRegular():
			return fmt.Errorf("%s is not a regular file, directory, or rooted symlink", sourcePath)
		}
		destinationPath := filepath.Join(destinationRoot, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(destinationPath), 0o755); err != nil {
			return err
		}
		args := []string{"-p"}
		if runtime.GOOS == "darwin" {
			args = []string{"-pc"}
		}
		args = append(args, sourcePath, destinationPath)
		if output, err := command(ctx, "cp", args...).CombinedOutput(); err != nil {
			return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(output)))
		}
		return nil
	})
	if walkErr != nil {
		return nil, fmt.Errorf("copy proof ceremony input %s: %w", relativeRoot, walkErr)
	}
	if err := refreshProofCeremonyInputAccess(ctx, destinationRoot); err != nil {
		return nil, fmt.Errorf("refresh copied proof ceremony input %s: %w", relativeRoot, err)
	}
	return leftOut, nil
}
