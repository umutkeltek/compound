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

var proofCeremonySelectedInputs = map[string]func() proofCeremonySelector{
	"docs_private/plan": proofPlanInputSelector,
}

var proofCeremonyBeforeOpen = func(string) {}

var errProofCeremonyFolderLink = errors.New("the proof copy does not follow links to folders; replace the link with the folder it names")

type proofCeremonySelector struct {
	selected func(string) bool
	folders  []string
	packets  []string
	refusal  error
}

func proofPlanInputSelector() proofCeremonySelector {
	packets := []string{"packets"}
	var refusal error
	if dir := strings.TrimSpace(os.Getenv("COMPOUND_PACKET_DIR")); dir != "" && !filepath.IsAbs(dir) {
		cleaned := strings.ToLower(filepath.ToSlash(filepath.Clean(dir)))
		if relative, ok := strings.CutPrefix(cleaned, "docs_private/plan/"); ok {
			packets = append(packets, relative)
		} else if strings.HasPrefix(cleaned, "../") && strings.Contains(cleaned, "/docs_private/plan") {
			refusal = fmt.Errorf("COMPOUND_PACKET_DIR %q leaves the checkout and comes back into the plan; spell it from the checkout root, like docs_private/plan/packets", dir)
		}
	}
	return proofCeremonySelector{
		selected: func(relative string) bool { return proofPlanInputSelected(relative, packets) },
		folders:  append([]string{"tools"}, packets...),
		packets:  packets,
		refusal:  refusal,
	}
}

func proofPlanInputSelected(relative string, packets []string) bool {
	relative = strings.ToLower(relative)
	name := path.Base(relative)
	if !strings.HasSuffix(name, ".md") {
		return relative == "tools/publish-public-rules.tsv"
	}
	if !strings.Contains(relative, "/") || slices.Contains(packets, path.Dir(relative)) {
		return true
	}
	return strings.Contains(name, "goal") || strings.Contains(name, "prompt")
}

func (s proofCeremonySelector) leadsToFolder(logical string) bool {
	logical = strings.ToLower(logical)
	for _, folder := range s.folders {
		if folder == logical || strings.HasPrefix(folder, logical+"/") {
			return true
		}
	}
	return false
}

type proofCeremonyPlan struct {
	root        *os.Root
	files       []string
	sources     map[string]string
	directories []string
	leftOut     []string
}

func openProofCeremonyRoot(sourceRoot, relativeRoot string) (*os.Root, string, error) {
	checkoutPath, ok := strings.CutSuffix(sourceRoot, string(filepath.Separator)+filepath.FromSlash(relativeRoot))
	if !ok {
		return nil, "", fmt.Errorf("open proof ceremony input %s: %s is not inside a checkout", relativeRoot, sourceRoot)
	}
	checkout, err := os.OpenRoot(checkoutPath)
	if err != nil {
		return nil, "", fmt.Errorf("open proof ceremony input %s: %w", relativeRoot, err)
	}
	defer checkout.Close()
	root, err := checkout.OpenRoot(filepath.FromSlash(relativeRoot))
	if err != nil {
		return nil, "", fmt.Errorf("open proof ceremony input %s inside its checkout: %w", relativeRoot, err)
	}
	opened, err := root.Stat(".")
	if err == nil {
		var named fs.FileInfo
		named, err = checkout.Lstat(filepath.FromSlash(relativeRoot))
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
	selector proofCeremonySelector,
) (*proofCeremonyPlan, error) {
	if selector.refusal != nil {
		return nil, selector.refusal
	}
	root, resolvedRoot, err := openProofCeremonyRoot(sourceRoot, relativeRoot)
	if err != nil {
		return nil, err
	}
	walker := proofCeremonySelection{
		sources:      map[string]string{},
		ctx:          ctx,
		root:         root,
		sourceRoot:   sourceRoot,
		resolvedRoot: resolvedRoot,
		relativeRoot: relativeRoot,
		selector:     selector,
	}
	if err := walker.walk(".", nil); err != nil {
		root.Close()
		return nil, fmt.Errorf("select proof ceremony input %s: %w", relativeRoot, err)
	}
	plan := &proofCeremonyPlan{root: root, files: walker.files, sources: walker.sources, leftOut: walker.leftOut}
	directories := map[string]bool{}
	for _, name := range append(slices.Clone(plan.files), walker.folders...) {
		for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
			directories[dir] = true
		}
	}
	for _, folder := range walker.folders {
		directories[folder] = true
	}
	for dir := range directories {
		plan.directories = append(plan.directories, dir)
	}
	slices.Sort(plan.files)
	slices.Sort(plan.directories)
	spellings := map[string]string{}
	for _, name := range append(slices.Clone(plan.directories), plan.files...) {
		folded := strings.ToLower(name)
		if other, seen := spellings[folded]; seen {
			root.Close()
			return nil, fmt.Errorf("select proof ceremony input %s: %s and %s differ only in case, and the sealed copy may live on a volume that cannot hold both", relativeRoot, other, name)
		}
		spellings[folded] = name
	}
	return plan, nil
}

func (p *proofCeremonyPlan) open(file string) (*os.File, fs.FileInfo, error) {
	proofCeremonyBeforeOpen(file)
	name := file
	if resolved, ok := p.sources[file]; ok {
		name = resolved
	}
	source, err := p.root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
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

func copyProofCeremonySelection(
	ctx context.Context,
	sourceRoot string,
	sealedRepo string,
	relativeRoot string,
	selector proofCeremonySelector,
) ([]string, error) {
	plan, err := planProofCeremonySelection(ctx, sourceRoot, relativeRoot, selector)
	if err != nil {
		return nil, err
	}
	defer plan.root.Close()
	destinationRoot := filepath.Join(sealedRepo, filepath.FromSlash(relativeRoot))
	if err := os.MkdirAll(destinationRoot, 0o755); err != nil {
		return nil, fmt.Errorf("prepare proof ceremony input %s: %w", relativeRoot, err)
	}
	for _, dir := range plan.directories {
		if err := os.MkdirAll(filepath.Join(destinationRoot, filepath.FromSlash(dir)), 0o755); err != nil {
			return nil, fmt.Errorf("prepare proof ceremony input %s/%s: %w", relativeRoot, dir, err)
		}
	}
	for _, file := range plan.files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := plan.copyFile(ctx, file, destinationRoot); err != nil {
			return nil, fmt.Errorf("copy proof ceremony input %s/%s: %w", relativeRoot, file, err)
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
	selector proofCeremonySelector,
) ([]RemoteProofInput, error) {
	plan, err := planProofCeremonySelection(ctx, source, relativeRoot, selector)
	if err != nil {
		return nil, err
	}
	defer plan.root.Close()
	entries := []RemoteProofInput{{Path: relativeRoot, Kind: "directory"}}
	for _, dir := range plan.directories {
		entries = append(entries, RemoteProofInput{Path: relativeRoot + "/" + dir, Kind: "directory"})
	}
	for _, file := range plan.files {
		name := relativeRoot + "/" + file
		if strings.ContainsAny(name, "\\\x00\u2028\u2029") {
			return nil, fmt.Errorf("unsupported remote input path")
		}
		source, info, err := plan.open(file)
		if err != nil {
			return nil, err
		}
		if info.Size() > 4<<30 {
			source.Close()
			return nil, fmt.Errorf("remote input exceeds per-file bound")
		}
		h := sha256.New()
		_, copyErr := copyProofContext(ctx, h, source)
		if err := errors.Join(copyErr, source.Close()); err != nil {
			return nil, err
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
	selector     proofCeremonySelector
	files        []string
	sources      map[string]string
	folders      []string
	leftOut      []string
}

func (s *proofCeremonySelection) walk(logicalDir string, expected fs.FileInfo) error {
	dir, err := s.root.OpenFile(logicalDir, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_DIRECTORY, 0)
	if err != nil {
		return err
	}
	info, err := dir.Stat()
	if err == nil && (!info.IsDir() || expected != nil && !os.SameFile(info, expected)) {
		err = fmt.Errorf("%s changed while it was selected", logicalDir)
	}
	var names []string
	if err == nil {
		names, err = dir.Readdirnames(-1)
	}
	if err := errors.Join(err, dir.Close()); err != nil {
		return err
	}
	slices.Sort(names)
	for _, name := range names {
		if err := s.ctx.Err(); err != nil {
			return err
		}
		logical := path.Join(logicalDir, name)
		info, err := s.root.Lstat(logical)
		if err != nil {
			return err
		}
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			if s.selector.leadsToFolder(logical) {
				return fmt.Errorf("%s is a link: %w", logical, errProofCeremonyFolderLink)
			}
			if s.selector.selected(logical) {
				if err := s.fileLink(logical); err != nil {
					return err
				}
			}
		case info.IsDir():
			if s.selector.leadsToFolder(logical) {
				s.folders = append(s.folders, logical)
			}
			if err := s.walk(logical, info); err != nil {
				return err
			}
		case !s.selector.selected(logical):
		case info.Mode().IsRegular():
			s.files = append(s.files, logical)
		default:
			return fmt.Errorf("%s is not a regular file, directory, or symlink", logical)
		}
	}
	return nil
}

func (s *proofCeremonySelection) fileLink(logical string) error {
	source := logical
	info, err := s.root.Stat(logical)
	if err != nil {
		target, readErr := s.root.Readlink(logical)
		if readErr != nil {
			return readErr
		}
		full := filepath.Join(s.sourceRoot, filepath.FromSlash(logical))
		reason := proofCeremonyLinkLeaves(s.resolvedRoot, full, target)
		if reason == "" {
			source, err = s.insideTarget(full)
			if err == nil {
				info, err = s.root.Lstat(source)
			}
			if err != nil {
				reason = err.Error()
			}
		}
		if reason != "" {
			s.leave(logical, target, reason)
			return nil
		}
	}
	switch {
	case info.Mode().IsRegular():
		s.files = append(s.files, logical)
		if source != logical {
			s.sources[logical] = source
		}
		return nil
	case info.IsDir() && slices.Contains(s.selector.packets, path.Dir(strings.ToLower(logical))):
		return fmt.Errorf("%s is a link to a folder: %w", logical, errProofCeremonyFolderLink)
	}
	target, err := s.root.Readlink(logical)
	if err != nil {
		return err
	}
	s.leave(logical, target, "does not lead to a regular file")
	return nil
}

func (s *proofCeremonySelection) insideTarget(full string) (string, error) {
	resolved, err := filepath.EvalSymlinks(full)
	if err != nil {
		return "", err
	}
	relative, err := filepath.Rel(s.resolvedRoot, resolved)
	if err != nil {
		return "", err
	}
	if relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", errors.New("target resolves outside the input")
	}
	return filepath.ToSlash(relative), nil
}

func (s *proofCeremonySelection) leave(logical, target, reason string) {
	s.leftOut = append(s.leftOut, fmt.Sprintf(
		"proof ceremony input link left out of the sealed copy: %s/%s -> %s (%s)",
		s.relativeRoot,
		logical,
		target,
		reason,
	))
}
