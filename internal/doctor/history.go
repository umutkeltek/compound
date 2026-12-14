package doctor

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

func WalkHistory[T any](base string, visit func(T)) {
	const batchSize = 256
	paths := make([]string, 0, batchSize)
	flush := func() {
		n := min(len(paths), runtime.GOMAXPROCS(0), 6)
		headers := make([]*T, len(paths))
		var wg sync.WaitGroup
		for start := range n {
			wg.Go(func() {
				for i := start; i < len(paths); i += n {
					data, err := os.ReadFile(paths[i])
					if err != nil {
						continue
					}
					var head T
					if json.Unmarshal(data, &head) == nil {
						headers[i] = &head
					}
				}
			})
		}
		wg.Wait()
		for _, head := range headers {
			if head != nil {
				visit(*head)
			}
		}
		paths = paths[:0]
	}
	_ = filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(d.Name(), ".json") {
			paths = append(paths, path)
			if len(paths) == batchSize {
				flush()
			}
		}
		return nil
	})
	flush()
}
