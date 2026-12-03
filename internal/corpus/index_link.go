package corpus

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

var ErrIndexFolderUnreachable = errors.New("search index folder not reachable")

func checkIndexFolderReachable(dir string) error {
	laneDir := filepath.Dir(dir)
	info, err := os.Lstat(laneDir)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		return nil
	}
	target, _ := os.Readlink(laneDir)
	st, err := os.Stat(laneDir)
	if err != nil {
		return fmt.Errorf("%w: %s points to %s, which is not reachable now (is its disk mounted?): %v", ErrIndexFolderUnreachable, laneDir, target, err)
	}
	if !st.IsDir() {
		return fmt.Errorf("%w: %s points to %s, which is not a folder", ErrIndexFolderUnreachable, laneDir, target)
	}
	return nil
}
