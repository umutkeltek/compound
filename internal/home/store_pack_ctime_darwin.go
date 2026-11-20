//go:build darwin

package home

import (
	"syscall"
	"time"
)

// packStatChangeTime is the inode change time: a rename, chmod or new link
// moves it, so a file freshly moved into a store is not yet old.
func packStatChangeTime(st *syscall.Stat_t) time.Time {
	return time.Unix(st.Ctimespec.Sec, st.Ctimespec.Nsec)
}
