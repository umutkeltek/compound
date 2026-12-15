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

type proofCeremonyPlan struct {
	root        *os.Root
	files       []string
	directories []string
	links       map[string]string
	leftOut     []string
}

func openProofCeremonyRoot(sourceRoot, relativeRoot string) (*os.Root, string, error) {
	root, err := os.OpenRoot(sourceRoot)
	if err != nil {
		return nil, "", fmt.Errorf("open proof ceremony input %s: %w", relativeRoot, err)
	}
	opened, err := root.Stat(".")
	if err == nil {
		var named fs.FileInfo
		named, err = os.Lstat(sourceRoot)
		if err == nil && (named.Mode()&os.ModeSymlink != 0 || !named.IsDir() || !os.SameFile(opened, named)) {
			err = errors.New("top-level ceremony input is not a directory")
		}
	}
	resolvedRoot := ""
	if err == nil {
		resolvedRoot, err = filepath.EvalSymlinks(sourceRoot)
	}
	if err != nil {
		root.Close()
		return nil, "", fmt.Errorf("validate proof ceremony input %s: %w", relativeRoot, err)
	}
	return root, resolvedRoot, nil
}

func planProofCeremonySelection(
	ctx context.Context,
	sourceRoot string,
	relativeRoot string,
	selected func(string) bool,
) (*proofCeremonyPlan, error) {
	root, resolvedRoot, err := openProofCeremonyRoot(sourceRoot, relativeRoot)
	if err != nil {
		return nil, err
	}
	walker := proofCeremonySelection{
		ctx:          ctx,
		root:         root,
		sourceRoot:   sourceRoot,
		resolvedRoot: resolvedRoot,
		relativeRoot: relativeRoot,
		selected:     selected,
		files:        map[string]bool{},
		links:        map[string]string{},
	}
	if err := walker.walk(".", "."); err != nil {
		root.Close()
		return nil, fmt.Errorf("select proof ceremony input %s: %w", relativeRoot, err)
	}
	plan := &proofCeremonyPlan{root: root, links: map[string]string{}, leftOut: walker.leftOut}
	directories := map[string]bool{".": true}
	for file := range walker.files {
		plan.files = append(plan.files, file)
		for dir := path.Dir(file); dir != "."; dir = path.Dir(dir) {
			directories[dir] = true
		}
	}
	for changed := true; changed; {
		changed = false
		for link, target := range walker.links {
			if _, done := plan.links[link]; done {
				continue
			}
			resolved := path.Join(path.Dir(link), target)
			if walker.files[resolved] || directories[resolved] || plan.links[resolved] != "" {
				plan.links[link] = target
				for dir := path.Dir(link); dir != "."; dir = path.Dir(dir) {
					directories[dir] = true
				}
				changed = true
			}
		}
	}
	for dir := range directories {
		if dir != "." {
			plan.directories = append(plan.directories, dir)
		}
	}
	slices.Sort(plan.files)
	slices.Sort(plan.directories)
	return plan, nil
}

func (p *proofCeremonyPlan) open(file string) (*os.File, fs.FileInfo, error) {
	proofCeremonyBeforeOpen(file)
	source, err := p.root.OpenFile(file, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	info, err := source.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = fmt.Errorf("%s is not a regular file, directory, or rooted symlink", file)
	}
	if err != nil {
		source.Close()
		return nil, nil, err
	}
	return source, info, nil
}

func (p *proofCeremonyPlan) linkNames() []string {
	names := make([]string, 0, len(p.links))
	for link := range p.links {
		names = append(names, link)
	}
	slices.Sort(names)
	return names
}

func copyProofCeremonySelection(
	ctx context.Context,
	sourceRoot string,
	sealedRepo string,
	relativeRoot string,
	selected func(string) bool,
) ([]string, error) {
	plan, err := planProofCeremonySelection(ctx, sourceRoot, relativeRoot, selected)
	if err != nil {
		return nil, err
	}
	defer plan.root.Close()
	destinationRoot := filepath.Join(sealedRepo, filepath.FromSlash(relativeRoot))
	if err := os.MkdirAll(destinationRoot, 0o755); err != nil {
		return nil, fmt.Errorf("prepare proof ceremony input %s: %w", relativeRoot, err)
	}
	for _, file := range plan.files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := plan.copyFile(ctx, file, destinationRoot); err != nil {
			return nil, fmt.Errorf("copy proof ceremony input %s/%s: %w", relativeRoot, file, err)
		}
	}
	for _, dir := range plan.directories {
		if err := os.MkdirAll(filepath.Join(destinationRoot, filepath.FromSlash(dir)), 0o755); err != nil {
			return nil, fmt.Errorf("prepare proof ceremony input %s/%s: %w", relativeRoot, dir, err)
		}
	}
	for _, link := range plan.linkNames() {
		if err := os.Symlink(plan.links[link], filepath.Join(destinationRoot, filepath.FromSlash(link))); err != nil {
			return nil, fmt.Errorf("link proof ceremony input %s/%s: %w", relativeRoot, link, err)
		}
	}
	if err := refreshProofCeremonyInputAccess(ctx, destinationRoot); err != nil {
		return nil, fmt.Errorf("refresh copied proof ceremony input %s: %w", relativeRoot, err)
	}
	return plan.leftOut, nil
}

func (p *proofCeremonyPlan) copyFile(ctx context.Context, file, destinationRoot string) error {
	source, info, err := p.open(file)
	if err != nil {
		return err
	}
	defer source.Close()
	destinationPath := filepath.Join(destinationRoot, filepath.FromSlash(file))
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
}

func remoteProofSelectedManifest(
	ctx context.Context,
	source string,
	relativeRoot string,
	selected func(string) bool,
) ([]RemoteProofInput, error) {
	plan, err := planProofCeremonySelection(ctx, source, relativeRoot, selected)
	if err != nil {
		return nil, err
	}
	defer plan.root.Close()
	entries := []RemoteProofInput{{Path: relativeRoot, Kind: "directory"}}
	for _, dir := range plan.directories {
		entries = append(entries, RemoteProofInput{Path: relativeRoot + "/" + dir, Kind: "directory"})
	}
	for _, link := range plan.linkNames() {
		entries = append(entries, RemoteProofInput{Path: relativeRoot + "/" + link, Kind: "symlink", Target: plan.links[link]})
	}
	for _, file := range plan.files {
		name := relativeRoot + "/" + file
		if strings.ContainsAny(name, "\\\x00  ") {
			return nil, fmt.Errorf("unsupported remote input path")
		}
		source, info, err := plan.open(file)
		if err != nil {
			return nil, err
		}
		h := sha256.New()
		_, copyErr := copyProofContext(ctx, h, source)
		if err := errors.Join(copyErr, source.Close()); err != nil {
			return nil, err
		}
		if info.Size() > 4<<30 {
			return nil, fmt.Errorf("remote input exceeds per-file bound")
		}
		executable := info.Mode()&0o111 != 0
		entries = append(entries, RemoteProofInput{Path: name, Kind: "file", SHA256: hex.EncodeToString(h.Sum(nil)), Executable: &executable})
	}
	if len(entries) > 200000 {
		return nil, fmt.Errorf("remote input manifest exceeds 200000 entries")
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
	open         []fs.FileInfo
	files        map[string]bool
	links        map[string]string
	leftOut      []string
}

func (s *proofCeremonySelection) walk(logicalDir, realDir string) error {
	dir, err := s.root.OpenFile(logicalDir, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_DIRECTORY, 0)
	if err != nil {
		return err
	}
	info, err := dir.Stat()
	if err == nil && !info.IsDir() {
		err = fmt.Errorf("%s is not a directory", logicalDir)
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
		logical := path.Join(logicalDir, entry.Name())
		realPath := path.Join(realDir, entry.Name())
		switch {
		case entry.IsDir():
			if err := s.walk(logical, realPath); err != nil {
				return err
			}
		case entry.Type()&os.ModeSymlink != 0:
			if err := s.link(logical, realPath); err != nil {
				return err
			}
		case !s.selected(logical):
		case entry.Type().IsRegular():
			s.files[realPath] = true
		default:
			return fmt.Errorf("%s is not a regular file, directory, or rooted symlink", logical)
		}
	}
	return nil
}

func (s *proofCeremonySelection) link(logical, realPath string) error {
	target, err := s.root.Readlink(logical)
	if err != nil {
		return err
	}
	sourcePath := filepath.Join(s.sourceRoot, filepath.FromSlash(logical))
	info, statErr := s.root.Stat(logical)
	if statErr != nil {
		reason := proofCeremonyLinkLeaves(s.resolvedRoot, sourcePath, target)
		if reason == "" {
			return statErr
		}
		if s.selected(logical) {
			s.leftOut = append(s.leftOut, fmt.Sprintf(
				"proof ceremony input link left out of the sealed copy: %s/%s -> %s (%s)",
				s.relativeRoot,
				logical,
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
	resolvedRelative, err := filepath.Rel(s.resolvedRoot, resolved)
	if err != nil || !proofCeremonyPathInside(s.resolvedRoot, resolved) {
		return fmt.Errorf("%s changed while it was selected", logical)
	}
	resolvedRelative = filepath.ToSlash(resolvedRelative)
	s.links[realPath] = filepath.ToSlash(target)
	switch {
	case info.IsDir():
		return s.walk(logical, resolvedRelative)
	case !s.selected(logical):
		return nil
	case info.Mode().IsRegular():
		s.files[resolvedRelative] = true
		return nil
	default:
		return fmt.Errorf("%s is not a regular file, directory, or rooted symlink", logical)
	}
}
