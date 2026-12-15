//go:build unix

package home

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func openOutputFile(path string, flag int, perm os.FileMode, depth int) (*os.File, error) {
	if err := GuardOutputPath(path); err != nil {
		return nil, err
	}
	dirPath := filepath.Dir(path)
	dir, err := os.Open(dirPath)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	if err := checkHeldOutputDir(dir, dirPath); err != nil {
		return nil, err
	}
	fd, err := unix.Openat(int(dir.Fd()), filepath.Base(path), flag|unix.O_NOFOLLOW|unix.O_CLOEXEC, uint32(perm.Perm()))
	if errors.Is(err, unix.ELOOP) && flag&os.O_EXCL == 0 && depth < 8 {
		link, readErr := os.Readlink(path)
		if readErr != nil {
			return nil, readErr
		}
		if !filepath.IsAbs(link) {
			link = filepath.Join(dirPath, link)
		}
		return openOutputFile(link, flag, perm, depth+1)
	}
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(fd), path), nil
}
