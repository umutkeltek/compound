//go:build darwin

package runattempt

import (
	"io/fs"
	"syscall"

	"golang.org/x/sys/unix"
)

func listedStat(info fs.FileInfo) (unix.Stat_t, bool) {
	if info == nil {
		return unix.Stat_t{}, false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return unix.Stat_t{}, false
	}
	return unix.Stat_t{
		Dev: st.Dev, Mode: st.Mode, Ino: st.Ino, Uid: st.Uid, Size: st.Size,
		Mtim: unix.Timespec(st.Mtimespec), Ctim: unix.Timespec(st.Ctimespec),
	}, true
}
