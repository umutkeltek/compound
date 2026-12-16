//go:build !unix

package home

import "os"

func createOutputDir(dir string, perm os.FileMode) error {
	if err := os.MkdirAll(dir, perm); err != nil {
		return err
	}
	return GuardOutputPath(dir)
}

func openOutputFile(path string, flag int, perm os.FileMode) (*os.File, error) {
	if err := GuardOutputPath(path); err != nil {
		return nil, err
	}
	return os.OpenFile(path, flag, perm)
}

func openOutputRoot(path string) (*os.Root, error) {
	dir, _ := splitOutputPath(path)
	return os.OpenRoot(dir)
}
