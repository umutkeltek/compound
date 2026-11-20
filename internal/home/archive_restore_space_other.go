//go:build !darwin && !linux

package home

import "os"

func volumeFreeBytes(*os.File) (int64, bool, error) { return 0, false, nil }
