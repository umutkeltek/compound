package home

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
)

var ErrOutputInProfile = errors.New("output path is inside an AI tool profile")

func ExpandOutputPath(path string) string {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return path
	}
	return filepath.Join(home, strings.TrimPrefix(path, "~"))
}

func physicalPath(path string) string {
	abs := path
	if !filepath.IsAbs(abs) {
		wd, err := os.Getwd()
		if err != nil {
			return RealPath(path)
		}
		abs = wd + string(filepath.Separator) + path
	}
	volume := filepath.VolumeName(abs)
	cur := volume + string(filepath.Separator)
	missing := false
	for _, part := range strings.Split(filepath.ToSlash(abs[len(volume):]), "/") {
		switch part {
		case "", ".":
			continue
		case "..":
			cur = filepath.Dir(cur)
			continue
		}
		next := filepath.Join(cur, part)
		if !missing {
			if resolved, err := filepath.EvalSymlinks(next); err == nil {
				next = resolved
			} else {
				missing = true
			}
		}
		cur = next
	}
	return cur
}

func outputPathForms(path string) []string {
	forms := []string{path}
	if trimmed := strings.TrimSpace(path); trimmed != path {
		forms = append(forms, trimmed)
	}
	for _, form := range forms {
		if expanded := ExpandOutputPath(strings.TrimSpace(form)); expanded != strings.TrimSpace(form) {
			forms = append(forms, expanded)
			break
		}
	}
	out := make([]string, 0, 2*len(forms))
	for _, form := range forms {
		out = append(out, form, physicalPath(form))
	}
	return out
}

func outputRefusal(path, root string) error {
	return fmt.Errorf("%w: %s is inside %s; compound does not write command output into an AI tool's settings folder, so choose a path outside it", ErrOutputInProfile, path, root)
}

func GuardOutputPath(path string) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	for _, form := range outputPathForms(path) {
		if root, inside := AccountProfileLocation(form); inside {
			return outputRefusal(path, root)
		}
	}
	return nil
}

func CreateOutputDir(dir string, perm os.FileMode) error {
	if err := GuardOutputPath(dir); err != nil {
		return err
	}
	return createOutputDir(dir, perm)
}

func OpenOutputFile(path string, flag int, perm os.FileMode) (*os.File, error) {
	return openOutputFile(path, flag, perm)
}

func WriteOutputFile(path string, data []byte, perm os.FileMode) error {
	f, err := OpenOutputFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}

func WriteOutputFileWithParents(path string, data []byte, perm os.FileMode) error {
	if err := GuardOutputPath(path); err != nil {
		return err
	}
	dir, _ := splitOutputPath(path)
	if err := CreateOutputDir(dir, 0o755); err != nil {
		return err
	}
	return WriteOutputFile(path, data, perm)
}

func OpenOutputRoot(path string) (*os.Root, error) {
	if err := GuardOutputPath(path); err != nil {
		return nil, err
	}
	return openOutputRoot(path)
}

var outputTempCounter atomic.Uint64

func CreateOutputTemp(root *os.Root, leaf, purpose string, perm os.FileMode) (*os.File, string, error) {
	for attempt := 0; attempt < 100; attempt++ {
		name := fmt.Sprintf(".%s.%d.%d.%s.tmp", leaf, os.Getpid(), outputTempCounter.Add(1), purpose)
		file, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		return file, name, err
	}
	return nil, "", fmt.Errorf("could not allocate a unique temp file beside %s", leaf)
}

func splitOutputPath(path string) (string, string) {
	i := strings.LastIndex(path, "/")
	switch {
	case i < 0:
		return ".", path
	case i == 0:
		return "/", path[1:]
	}
	return path[:i], path[i+1:]
}
