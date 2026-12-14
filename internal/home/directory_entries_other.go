//go:build !darwin

package home

import (
	"errors"
	"io/fs"
)

func LstatDirectoryEntries(string) (map[string]fs.FileInfo, error) {
	return nil, errors.ErrUnsupported
}
