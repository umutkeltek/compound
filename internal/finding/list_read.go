package finding

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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

func ListRecorded(homePath string) ([]Finding, []string, error) {
	dir := filepath.Join(homePath, Subdir)
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasPrefix(entry.Name(), "find_") && strings.HasSuffix(entry.Name(), ".json") {
			names = append(names, entry.Name())
		}
	}
	var rows []Finding
	var warnings []string
	for i, row := range readFindingFiles(dir, names) {
		if row.err != nil {
			warnings = append(warnings, fmt.Sprintf("%s: %v", names[i], row.err))
			continue
		}
		if row.finding.ID == strings.TrimSuffix(names[i], ".json") {
			rows = append(rows, row.finding)
		} else {
			warnings = append(warnings, names[i]+": record ID does not match filename")
		}
	}
	return rows, warnings, nil
}
