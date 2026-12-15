//go:build linux

package home

import "golang.org/x/sys/unix"

const (
	outputDirHoldFlag  = unix.O_PATH | unix.O_DIRECTORY
	outputSymlinkLimit = 40
)
