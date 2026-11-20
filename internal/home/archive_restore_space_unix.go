//go:build darwin || linux

package home

import (
	"os"

	"golang.org/x/sys/unix"
)

func volumeFreeBytes(dir *os.File) (int64, bool, error) {
	var stat unix.Statfs_t
	if err := unix.Fstatfs(int(dir.Fd()), &stat); err != nil {
		return 0, false, err
	}
	return int64(stat.Bavail) * int64(stat.Bsize), true, nil
}
