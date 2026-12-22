package home

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
)

const archiveIndexScanWindow = 1 << 20

func operationalArchiveIndexLacks(homePath string, pattern []byte) (bool, error) {
	homePath, err := filepath.Abs(expandUser(homePath))
	if err != nil {
		return false, err
	}
	file, size, err := openRootedRegularFile(homePath, OperationalArchiveIndexPath(homePath), "operational archive index")
	if os.IsNotExist(err) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	defer file.Close()
	return archiveIndexFileLacks(file, size, pattern, archiveIndexScanWindow), nil
}

func archiveIndexFileLacks(file *os.File, size int64, pattern []byte, window int) bool {
	var undecided atomic.Bool
	length := min(size, int64(window+len(pattern)-1))
	buffers := sync.Pool{New: func() any {
		buffer := make([]byte, length)
		return &buffer
	}}
	ReadConcurrently(int((size+int64(window)-1)/int64(window)), func(i int) {
		if undecided.Load() {
			return
		}
		buffer := buffers.Get().(*[]byte)
		defer buffers.Put(buffer)
		start := int64(i) * int64(window)
		part := (*buffer)[:min(length, size-start)]
		n, _ := file.ReadAt(part, start)
		if n != len(part) || bytes.IndexByte(part, '\\') >= 0 || archiveIndexContains(part, pattern) {
			undecided.Store(true)
		}
	})
	return !undecided.Load()
}
