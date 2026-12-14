//go:build !darwin

package runattempt

import (
	"io/fs"

	"golang.org/x/sys/unix"
)

func listedStat(fs.FileInfo) (unix.Stat_t, bool) {
	return unix.Stat_t{}, false
}
