package work

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const presubmitRemoteGoInputLimit = 4 << 20

func appendPresubmitRemoteGoInputs(ctx context.Context, repo, mainCheckout, tarPath string, inputs []string) (err error) {
	if len(inputs) == 0 {
		return nil
	}
	archive, err := os.OpenFile(tarPath, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, archive.Close()) }()
	var writer *tar.Writer
	remaining := int64(presubmitRemoteGoInputLimit)
	if err := visitPresubmitRemoteGoInputs(repo, mainCheckout, inputs, func(root, input string, source fs.FileInfo) error {
		if writer == nil {
			writer = tar.NewWriter(archive)
		}
		return writePresubmitRemoteGoInput(ctx, writer, root, input, source, &remaining)
	}); err != nil {
		return err
	}
	if writer != nil {
		return writer.Close()
	}
	return nil
}

func validatePresubmitRemoteGoInputs(ctx context.Context, repo, mainCheckout string, inputs []string) error {
	remaining := int64(presubmitRemoteGoInputLimit)
	return visitPresubmitRemoteGoInputs(repo, mainCheckout, inputs, func(root, input string, source fs.FileInfo) error {
		return writePresubmitRemoteGoInput(ctx, nil, root, input, source, &remaining)
	})
}

func visitPresubmitRemoteGoInputs(repo, mainCheckout string, inputs []string, visit func(string, string, fs.FileInfo) error) error {
	for _, input := range inputs {
		root := repo
		source, err := presubmitRemoteGoInputInfo(root, input)
		if errors.Is(err, os.ErrNotExist) && mainCheckout != "" && mainCheckout != repo {
			root = mainCheckout
			source, err = presubmitRemoteGoInputInfo(root, input)
		}
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("presubmit remote go inspect ignored input %q: %w", input, err)
		}
		if err := visit(root, input, source); err != nil {
			return fmt.Errorf("presubmit remote go archive ignored input %q: %w", input, err)
		}
	}
	return nil
}

func presubmitRemoteGoInputInfo(repo, input string) (fs.FileInfo, error) {
	parts := strings.Split(input, "/")
	for _, part := range parts[:len(parts)-1] {
		repo = filepath.Join(repo, part)
		info, err := os.Lstat(repo)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("ancestor is not a directory")
		}
	}
	return os.Lstat(filepath.Join(repo, parts[len(parts)-1]))
}

func writePresubmitRemoteGoInput(ctx context.Context, writer *tar.Writer, repo, input string, source fs.FileInfo, remaining *int64) error {
	directory, start := filepath.Join(repo, filepath.FromSlash(input)), "."
	if !source.IsDir() {
		directory, start = filepath.Split(directory)
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer root.Close()
	if !source.IsDir() {
		return writePresubmitRemoteGoEntry(ctx, writer, root, input, start, source, remaining)
	}
	return fs.WalkDir(root.FS(), start, func(relative string, _ fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := context.Cause(ctx); err != nil {
			return err
		}
		info, err := root.Lstat(relative)
		if err != nil {
			return err
		}
		return writePresubmitRemoteGoEntry(ctx, writer, root, path.Join(input, relative), relative, info, remaining)
	})
}

func writePresubmitRemoteGoEntry(ctx context.Context, writer *tar.Writer, root *os.Root, name, relative string, info fs.FileInfo, remaining *int64) error {
	var link string
	switch mode := info.Mode(); {
	case mode.IsRegular():
		if info.Size() > *remaining {
			return fmt.Errorf("ignored inputs exceed the 4 MiB limit")
		}
		*remaining -= info.Size()
	case mode.IsDir():
	case mode&os.ModeSymlink != 0:
		target, err := root.Readlink(relative)
		if err != nil {
			return err
		}
		destination := path.Dir(relative) + "/" + target
		clean := path.Clean(destination)
		if path.IsAbs(target) || clean == ".." || strings.HasPrefix(clean, "../") {
			return fmt.Errorf("symlink %q escapes its input root", name)
		}
		if _, err := root.Stat(destination); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("resolve symlink %q within its input root: %w", name, err)
		}
		link = target
	default:
		return fmt.Errorf("unsupported file type at %q", name)
	}
	if writer == nil {
		return nil
	}
	header, err := tar.FileInfoHeader(info, link)
	if err != nil {
		return err
	}
	header.Name = name
	if info.IsDir() {
		header.Name += "/"
	}
	header.Uid, header.Gid, header.Uname, header.Gname = 0, 0, "", ""
	header.ModTime = header.ModTime.Truncate(time.Second)
	header.AccessTime, header.ChangeTime = time.Time{}, time.Time{}
	if presubmitRemoteGoShortTarName(header.Name) && presubmitRemoteGoShortTarName(link) &&
		header.Size < 1<<33 && header.ModTime.Unix() >= 0 && header.ModTime.Unix() < 1<<33 {
		header.Format = tar.FormatUSTAR
	}
	if err := writer.WriteHeader(header); err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	file, err := root.OpenFile(relative, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	n, copyErr := copyProofContext(ctx, writer, file)
	if copyErr == nil && n != header.Size {
		copyErr = fmt.Errorf("ignored input %q changed size while archiving", name)
	}
	return errors.Join(copyErr, file.Close())
}

func presubmitRemoteGoShortTarName(name string) bool {
	return len(name) <= 100 && strings.IndexFunc(name, func(r rune) bool { return r == 0 || r > 127 }) == -1
}
