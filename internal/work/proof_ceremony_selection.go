package work

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
)

var proofCeremonySelectedInputs = map[string]func(string) bool{
	"docs_private/plan": proofPlanInputSelected,
}

func proofPlanInputSelected(relative string) bool {
	name := path.Base(relative)
	if !strings.HasSuffix(name, ".md") {
		return relative == "tools/publish-public-rules.tsv"
	}
	if !strings.Contains(relative, "/") || path.Dir(relative) == "packets" {
		return true
	}
	return strings.Contains(name, "goal") || strings.Contains(name, "prompt")
}

func copyProofCeremonySelection(
	ctx context.Context,
	sourceRoot string,
	sealedRepo string,
	relativeRoot string,
	selected func(string) bool,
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
	selection := proofCeremonySelection{
		ctx:             ctx,
		resolvedRoot:    resolvedRoot,
		destinationRoot: destinationRoot,
		relativeRoot:    relativeRoot,
		selected:        selected,
		open:            map[string]bool{resolvedRoot: true},
	}
	if err := selection.walk(sourceRoot, ""); err != nil {
		return nil, fmt.Errorf("copy proof ceremony input %s: %w", relativeRoot, err)
	}
	if err := refreshProofCeremonyInputAccess(ctx, destinationRoot); err != nil {
		return nil, fmt.Errorf("refresh copied proof ceremony input %s: %w", relativeRoot, err)
	}
	return selection.leftOut, nil
}

type proofCeremonySelection struct {
	ctx             context.Context
	resolvedRoot    string
	destinationRoot string
	relativeRoot    string
	selected        func(string) bool
	open            map[string]bool
	leftOut         []string
}

func (s *proofCeremonySelection) walk(sourceDir, relativeDir string) error {
	entries, err := os.ReadDir(sourceDir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := s.ctx.Err(); err != nil {
			return err
		}
		sourcePath := filepath.Join(sourceDir, entry.Name())
		relative := path.Join(relativeDir, entry.Name())
		switch {
		case entry.IsDir():
			if err := s.walk(sourcePath, relative); err != nil {
				return err
			}
		case entry.Type()&os.ModeSymlink != 0:
			if err := s.link(sourcePath, relative); err != nil {
				return err
			}
		case !s.selected(relative):
		case entry.Type().IsRegular():
			if err := s.copy(sourcePath, relative); err != nil {
				return err
			}
		default:
			return fmt.Errorf("%s is not a regular file, directory, or rooted symlink", sourcePath)
		}
	}
	return nil
}

func (s *proofCeremonySelection) link(sourcePath, relative string) error {
	target, err := os.Readlink(sourcePath)
	if err != nil {
		return err
	}
	if reason := proofCeremonyLinkLeaves(s.resolvedRoot, sourcePath, target); reason != "" {
		if s.selected(relative) {
			s.leftOut = append(s.leftOut, fmt.Sprintf(
				"proof ceremony input link left out of the sealed copy: %s/%s -> %s (%s)",
				s.relativeRoot,
				relative,
				target,
				reason,
			))
		}
		return nil
	}
	resolved, err := filepath.EvalSymlinks(sourcePath)
	if err != nil {
		return err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return err
	}
	switch {
	case info.IsDir():
		if s.open[resolved] {
			return nil
		}
		s.open[resolved] = true
		defer delete(s.open, resolved)
		return s.walk(resolved, relative)
	case !s.selected(relative):
		return nil
	case info.Mode().IsRegular():
		return s.copy(sourcePath, relative)
	default:
		return fmt.Errorf("%s is not a regular file, directory, or rooted symlink", sourcePath)
	}
}

func (s *proofCeremonySelection) copy(sourcePath, relative string) error {
	resolved, err := filepath.EvalSymlinks(sourcePath)
	if err != nil {
		return err
	}
	if !proofCeremonyPathInside(s.resolvedRoot, resolved) {
		return fmt.Errorf("%s resolves outside the input", sourcePath)
	}
	source, err := os.OpenFile(resolved, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer source.Close()
	info, err := source.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file, directory, or rooted symlink", sourcePath)
	}
	again, err := filepath.EvalSymlinks(sourcePath)
	if err != nil {
		return err
	}
	current, err := os.Stat(resolved)
	if err != nil {
		return err
	}
	if again != resolved || !os.SameFile(info, current) {
		return fmt.Errorf("%s changed while it was copied", sourcePath)
	}
	destinationPath := filepath.Join(s.destinationRoot, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(destinationPath), 0o755); err != nil {
		return err
	}
	destination, err := os.OpenFile(destinationPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(destination, source)
	if err := errors.Join(copyErr, destination.Close()); err != nil {
		return err
	}
	if err := os.Chmod(destinationPath, info.Mode().Perm()); err != nil {
		return err
	}
	return os.Chtimes(destinationPath, info.ModTime(), info.ModTime())
}
