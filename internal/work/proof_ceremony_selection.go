package work

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

var proofCeremonySelectedInputs = map[string]func() func(string) bool{
	"docs_private/plan": proofPlanInputSelector,
}

var proofCeremonyBeforeOpen = func(string) {}

func proofPlanInputSelector() func(string) bool {
	packets := []string{"packets"}
	if dir := strings.TrimSpace(os.Getenv("COMPOUND_PACKET_DIR")); dir != "" && !filepath.IsAbs(dir) {
		if relative, ok := strings.CutPrefix(filepath.ToSlash(filepath.Clean(dir)), "docs_private/plan/"); ok {
			packets = append(packets, relative)
		}
	}
	return func(relative string) bool {
		return proofPlanInputSelected(relative, packets)
	}
}

func proofPlanInputSelected(relative string, packets []string) bool {
	name := path.Base(relative)
	if !strings.HasSuffix(name, ".md") {
		return relative == "tools/publish-public-rules.tsv"
	}
	if !strings.Contains(relative, "/") || slices.Contains(packets, path.Dir(relative)) {
		return true
	}
	return strings.Contains(name, "goal") || strings.Contains(name, "prompt")
}

type proofCeremonyVisit func(relative string, source *os.File, info fs.FileInfo) error

func walkProofCeremonySelection(
	ctx context.Context,
	sourceRoot string,
	relativeRoot string,
	selected func(string) bool,
	visit proofCeremonyVisit,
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
	root, err := os.OpenRoot(sourceRoot)
	if err != nil {
		return nil, fmt.Errorf("open proof ceremony input %s: %w", relativeRoot, err)
	}
	defer root.Close()
	selection := proofCeremonySelection{
		ctx:          ctx,
		root:         root,
		sourceRoot:   sourceRoot,
		resolvedRoot: resolvedRoot,
		relativeRoot: relativeRoot,
		selected:     selected,
		visit:        visit,
	}
	if err := selection.walk("."); err != nil {
		return nil, fmt.Errorf("copy proof ceremony input %s: %w", relativeRoot, err)
	}
	return selection.leftOut, nil
}

func copyProofCeremonySelection(
	ctx context.Context,
	sourceRoot string,
	sealedRepo string,
	relativeRoot string,
	selected func(string) bool,
) ([]string, error) {
	destinationRoot := filepath.Join(sealedRepo, filepath.FromSlash(relativeRoot))
	if err := os.MkdirAll(destinationRoot, 0o755); err != nil {
		return nil, fmt.Errorf("prepare proof ceremony input %s: %w", relativeRoot, err)
	}
	leftOut, err := walkProofCeremonySelection(ctx, sourceRoot, relativeRoot, selected, func(relative string, source *os.File, info fs.FileInfo) error {
		destinationPath := filepath.Join(destinationRoot, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(destinationPath), 0o755); err != nil {
			return err
		}
		destination, err := os.OpenFile(destinationPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		_, copyErr := copyProofContext(ctx, destination, source)
		if err := errors.Join(copyErr, destination.Close()); err != nil {
			return err
		}
		if err := os.Chmod(destinationPath, info.Mode().Perm()); err != nil {
			return err
		}
		return os.Chtimes(destinationPath, info.ModTime(), info.ModTime())
	})
	if err != nil {
		return nil, err
	}
	if err := refreshProofCeremonyInputAccess(ctx, destinationRoot); err != nil {
		return nil, fmt.Errorf("refresh copied proof ceremony input %s: %w", relativeRoot, err)
	}
	return leftOut, nil
}

func remoteProofSelectedManifest(
	ctx context.Context,
	source string,
	relativeRoot string,
	selected func(string) bool,
) ([]RemoteProofInput, error) {
	entries := []RemoteProofInput{{Path: relativeRoot, Kind: "directory"}}
	directories := map[string]bool{}
	_, err := walkProofCeremonySelection(ctx, source, relativeRoot, selected, func(relative string, file *os.File, info fs.FileInfo) error {
		name := relativeRoot + "/" + relative
		if strings.ContainsAny(name, "\\\x00  ") {
			return fmt.Errorf("unsupported remote input path")
		}
		if info.Size() > 4<<30 {
			return fmt.Errorf("remote input exceeds per-file bound")
		}
		h := sha256.New()
		if _, err := copyProofContext(ctx, h, file); err != nil {
			return err
		}
		for dir := path.Dir(relative); dir != "."; dir = path.Dir(dir) {
			directories[dir] = true
		}
		executable := info.Mode()&0o111 != 0
		entries = append(entries, RemoteProofInput{Path: name, Kind: "file", SHA256: hex.EncodeToString(h.Sum(nil)), Executable: &executable})
		if len(entries)+len(directories) > 200000 {
			return fmt.Errorf("remote input manifest exceeds 200000 entries")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for dir := range directories {
		entries = append(entries, RemoteProofInput{Path: relativeRoot + "/" + dir, Kind: "directory"})
	}
	return entries, nil
}

type proofCeremonySelection struct {
	ctx          context.Context
	root         *os.Root
	sourceRoot   string
	resolvedRoot string
	relativeRoot string
	selected     func(string) bool
	visit        proofCeremonyVisit
	open         []fs.FileInfo
	leftOut      []string
}

func (s *proofCeremonySelection) walk(relativeDir string) error {
	dir, err := s.root.Open(relativeDir)
	if err != nil {
		return err
	}
	info, err := dir.Stat()
	if err == nil && !info.IsDir() {
		err = fmt.Errorf("%s is not a directory", relativeDir)
	}
	var entries []fs.DirEntry
	if err == nil {
		entries, err = dir.ReadDir(-1)
	}
	if err := errors.Join(err, dir.Close()); err != nil {
		return err
	}
	seen := 0
	for _, open := range s.open {
		if os.SameFile(open, info) {
			seen++
		}
	}
	if seen > 1 {
		return nil
	}
	s.open = append(s.open, info)
	defer func() { s.open = s.open[:len(s.open)-1] }()
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	for _, entry := range entries {
		if err := s.ctx.Err(); err != nil {
			return err
		}
		relative := path.Join(relativeDir, entry.Name())
		switch {
		case entry.IsDir():
			if err := s.walk(relative); err != nil {
				return err
			}
		case entry.Type()&os.ModeSymlink != 0:
			if err := s.link(relative); err != nil {
				return err
			}
		case !s.selected(relative):
		case entry.Type().IsRegular():
			if err := s.file(relative); err != nil {
				return err
			}
		default:
			return fmt.Errorf("%s is not a regular file, directory, or rooted symlink", relative)
		}
	}
	return nil
}

func (s *proofCeremonySelection) link(relative string) error {
	target, err := s.root.Readlink(relative)
	if err != nil {
		return err
	}
	info, statErr := s.root.Stat(relative)
	if statErr != nil {
		reason := proofCeremonyLinkLeaves(s.resolvedRoot, filepath.Join(s.sourceRoot, filepath.FromSlash(relative)), target)
		if reason == "" {
			return statErr
		}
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
	switch {
	case info.IsDir():
		return s.walk(relative)
	case !s.selected(relative):
		return nil
	case info.Mode().IsRegular():
		return s.file(relative)
	default:
		return fmt.Errorf("%s is not a regular file, directory, or rooted symlink", relative)
	}
}

func (s *proofCeremonySelection) file(relative string) error {
	proofCeremonyBeforeOpen(relative)
	source, err := s.root.OpenFile(relative, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer source.Close()
	info, err := source.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file, directory, or rooted symlink", relative)
	}
	return s.visit(relative, source, info)
}
