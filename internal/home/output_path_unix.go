//go:build unix

package home

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

func openOutputFile(path string, flag int, perm os.FileMode, depth int) (*os.File, error) {
	if err := GuardOutputPath(path); err != nil {
		return nil, err
	}
	dirPath, base := splitOutputPath(path)
	dirfd, err := unix.Open(dirPath, outputDirHoldFlag|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: dirPath, Err: err}
	}
	dir := os.NewFile(uintptr(dirfd), dirPath)
	defer dir.Close()
	if err := checkHeldOutputDir(dir, dirPath); err != nil {
		return nil, err
	}
	fd, err := unix.Openat(int(dir.Fd()), base, flag|unix.O_NOFOLLOW|unix.O_CLOEXEC, uint32(perm.Perm()))
	if errors.Is(err, unix.ELOOP) && flag&os.O_EXCL == 0 && depth < outputSymlinkLimit {
		link, readErr := readOutputLink(int(dir.Fd()), base)
		if readErr != nil {
			return nil, &os.PathError{Op: "readlink", Path: path, Err: readErr}
		}
		if !filepath.IsAbs(link) {
			link = strings.TrimSuffix(dirPath, "/") + "/" + link
		}
		return openOutputFile(link, flag, perm, depth+1)
	}
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(fd), path), nil
}

func readOutputLink(dirfd int, name string) (string, error) {
	for size := 256; size <= 1<<16; size *= 2 {
		buf := make([]byte, size)
		n, err := unix.Readlinkat(dirfd, name, buf)
		if err != nil {
			return "", err
		}
		if n < size {
			return string(buf[:n]), nil
		}
	}
	return "", unix.ENAMETOOLONG
}
