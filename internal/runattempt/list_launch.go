package runattempt

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"compound/internal/home"
)

type launchEvidenceReader func(homePath, id, kind string) (launchEvidence, error)

type pinnedLaunchDirectory struct {
	root   *os.Root
	parent os.FileInfo
	launch os.FileInfo
}

func pinLaunchDirectory(homePath string) *pinnedLaunchDirectory {
	launch, err := inspectLaunchEvidenceDirectory(homePath)
	if err != nil {
		return nil
	}
	base, err := os.OpenRoot(homePath)
	if err != nil {
		return nil
	}
	defer base.Close()
	parent, err := base.Lstat("run_attempts")
	if err != nil || !parent.IsDir() {
		return nil
	}
	root, err := base.OpenRoot(filepath.Join("run_attempts", "launch"))
	if err != nil {
		return nil
	}
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(launch, opened) {
		root.Close()
		return nil
	}
	return &pinnedLaunchDirectory{root: root, parent: parent, launch: launch}
}

func (d *pinnedLaunchDirectory) inspect(homePath string) (os.FileInfo, error) {
	if d.root == nil {
		return inspectLaunchEvidenceDirectory(homePath)
	}
	parent, err := os.Lstat(filepath.Join(homePath, "run_attempts"))
	if err != nil || !os.SameFile(parent, d.parent) {
		return nil, fmt.Errorf("runattempt launch evidence: parent identity changed while listing: %s", homePath)
	}
	path := launchEvidenceDirectory(homePath)
	info, err := os.Lstat(path)
	if err != nil || !os.SameFile(info, d.launch) {
		return nil, fmt.Errorf("runattempt launch evidence: directory identity changed while listing: %s", path)
	}
	return info, validateLaunchEvidenceDirectoryInfo(path, info)
}

func (d *pinnedLaunchDirectory) lstat(path string) (os.FileInfo, error) {
	if d.root == nil {
		return os.Lstat(path)
	}
	return d.root.Lstat(filepath.Base(path))
}

func (d *pinnedLaunchDirectory) readFile(homePath, path string, before os.FileInfo) ([]byte, error) {
	if d.root == nil {
		return home.ReadRootedRegularFile(homePath, path, "RunAttempt launch evidence")
	}
	file, err := d.root.Open(filepath.Base(path))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(before, opened) {
		return nil, fmt.Errorf("RunAttempt launch evidence file must be a stable regular file: %s", path)
	}
	if err := validateLaunchEvidenceFileInfo(path, opened); err != nil {
		return nil, err
	}
	return io.ReadAll(file)
}
