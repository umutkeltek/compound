//go:build linux

package home

import (
	"os"

	"golang.org/x/sys/unix"
)

func restoreRenameNoReplace(parent *os.File, from, to string) error {
	return renameNoReplace(parent, from, parent, to)
}

func renameNoReplace(fromDir *os.File, from string, toDir *os.File, to string) error {
	return unix.Renameat2(int(fromDir.Fd()), from, int(toDir.Fd()), to, unix.RENAME_NOREPLACE)
}
