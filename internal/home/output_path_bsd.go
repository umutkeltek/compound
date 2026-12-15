//go:build unix && !linux && !darwin

package home

import "golang.org/x/sys/unix"

const (
	outputDirHoldFlag  = unix.O_RDONLY | unix.O_DIRECTORY
	outputSymlinkLimit = 32
)
