//go:build darwin

package home

import (
	"io/fs"
	"os"
	"unsafe"
)

func LstatDirectoryEntries(dir string) (map[string]fs.FileInfo, error) {
	opened, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer opened.Close()
	storage := make([]uint64, (128<<10)/8)
	buf := unsafe.Slice((*byte)(unsafe.Pointer(&storage[0])), len(storage)*8)
	entries := map[string]fs.FileInfo{}
	for {
		n, err := captureReadBulk(opened, buf)
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return entries, nil
		}
		decoded, err := decodeCaptureBulk(buf, n)
		if err != nil {
			return nil, err
		}
		for _, entry := range decoded {
			entries[entry.name] = entry.info
		}
	}
}
