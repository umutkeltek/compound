package home

import (
	"os"
	"path/filepath"
)

func RenameNoReplace(source, destination string) error {
	fromDir, err := os.Open(filepath.Dir(source))
	if err != nil {
		return err
	}
	defer fromDir.Close()
	toDir, err := os.Open(filepath.Dir(destination))
	if err != nil {
		return err
	}
	defer toDir.Close()
	return renameNoReplace(fromDir, filepath.Base(source), toDir, filepath.Base(destination))
}
