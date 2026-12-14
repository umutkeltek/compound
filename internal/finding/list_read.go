package finding

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

const findingListReaders = 8

type decodedFinding struct {
	finding Finding
	err     error
}

func readFindingFiles(dir string, names []string) []decodedFinding {
	decoded := make([]decodedFinding, len(names))
	jobs := make(chan int)
	var readers sync.WaitGroup
	for range min(findingListReaders, len(names)) {
		readers.Go(func() {
			for i := range jobs {
				decoded[i] = readFindingFile(filepath.Join(dir, names[i]))
			}
		})
	}
	for i := range names {
		jobs <- i
	}
	close(jobs)
	readers.Wait()
	return decoded
}

func readFindingFile(path string) decodedFinding {
	b, err := os.ReadFile(path)
	if err != nil {
		return decodedFinding{err: err}
	}
	var f Finding
	if err := json.Unmarshal(b, &f); err != nil {
		return decodedFinding{err: err}
	}
	applyClassificationDefaults(&f)
	return decodedFinding{finding: f}
}
