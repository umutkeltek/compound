//go:build darwin

package home

const (
	darwinOSearch      = 0x40100000
	outputDirHoldFlag  = darwinOSearch
	outputSymlinkLimit = 32
)
