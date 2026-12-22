package reviewartifact

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

type queueDirListing struct {
	mu   sync.Mutex
	dirs map[string]queueDirEntries
}

type queueDirEntries struct {
	entries []os.DirEntry
	err     error
}

func newQueueDirListing() *queueDirListing {
	return &queueDirListing{dirs: map[string]queueDirEntries{}}
}

func (l *queueDirListing) readDir(dir string) ([]os.DirEntry, error) {
	if l == nil {
		return os.ReadDir(dir)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if cached, ok := l.dirs[dir]; ok {
		return cached.entries, cached.err
	}
	entries, err := os.ReadDir(dir)
	l.dirs[dir] = queueDirEntries{entries: entries, err: err}
	return entries, err
}

func (l *queueDirListing) glob(pattern string) ([]string, error) {
	if l == nil {
		return filepath.Glob(pattern)
	}
	if _, err := filepath.Match(pattern, ""); err != nil {
		return nil, err
	}
	dir, file := filepath.Split(pattern)
	dir = cleanQueueGlobDir(dir)
	if runtime.GOOS == "windows" || !queueGlobHasMeta(pattern) || queueGlobHasMeta(dir) {
		return filepath.Glob(pattern)
	}
	entries, err := l.readDir(dir)
	if err != nil {
		return filepath.Glob(pattern)
	}
	var matches []string
	for _, entry := range entries {
		matched, err := filepath.Match(file, entry.Name())
		if err != nil {
			return matches, err
		}
		if matched {
			matches = append(matches, filepath.Join(dir, entry.Name()))
		}
	}
	return matches, nil
}

func cleanQueueGlobDir(dir string) string {
	switch dir {
	case "":
		return "."
	case string(filepath.Separator):
		return dir
	default:
		return dir[:len(dir)-1]
	}
}

func queueGlobHasMeta(path string) bool {
	return strings.ContainsAny(path, `*?[\`)
}
