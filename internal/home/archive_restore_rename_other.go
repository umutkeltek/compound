//go:build !darwin && !linux

package home

import (
	"fmt"
	"os"
	"runtime"
)

func restoreRenameNoReplace(parent *os.File, from, to string) error {
	return renameNoReplace(parent, from, parent, to)
}

func renameNoReplace(*os.File, string, *os.File, string) error {
	return fmt.Errorf("atomic no-replace publication is unsupported on %s", runtime.GOOS)
}
