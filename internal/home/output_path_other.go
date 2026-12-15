//go:build !unix

package home

import "os"

func openOutputFile(path string, flag int, perm os.FileMode, depth int) (*os.File, error) {
	if err := GuardOutputPath(path); err != nil {
		return nil, err
	}
	return os.OpenFile(path, flag, perm)
}
