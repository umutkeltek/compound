package runattempt

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"compound/internal/home"
)

type launchEvidenceReader func(homePath, id, kind string) (launchEvidence, error)

var (
	launchListingMinimum    = 1024
	launchListingAfterNames = func() {}
	launchListingAfterRead  = func() {}
)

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

func (s *Store) readListed(ids []string) ([]RunAttempt, []error) {
	out := make([]RunAttempt, len(ids))
	readErrors := make([]error, len(ids))
	readEvidence := runattemptReadLaunchEvidence
	dir := pinLaunchDirectory(s.home)
	if dir != nil {
		defer dir.root.Close()
		readEvidence = dir.read
	}
	if dir == nil || len(ids) < launchListingMinimum {
		readAttemptRecords(attemptListReaders, len(ids), func(i int) { out[i], readErrors[i] = s.get(ids[i], readEvidence) })
		return out, readErrors
	}
	readAttemptRecords(attemptListReaders, len(ids), func(i int) { out[i], readErrors[i] = s.getRecord(ids[i]) })
	records := make([]RunAttempt, len(ids))
	copy(records, out)
	launchErrors := make([]error, len(ids))
	attach := func(read launchEvidenceReader) {
		readAttemptRecords(attemptListReaders, len(ids), func(i int) {
			if readErrors[i] == nil {
				out[i], launchErrors[i] = s.withLaunch(records[i], read)
			}
		})
	}
	present := dir.names()
	if present != nil {
		launchListingAfterNames()
	}
	if present == nil || !dir.stable(s.home) {
		attach(dir.read)
	} else {
		attach(dir.listedRead(present))
		launchListingAfterRead()
		if !dir.stable(s.home) {
			attach(dir.read)
		}
	}
	for i, err := range launchErrors {
		if err != nil {
			readErrors[i] = err
		}
	}
	return out, readErrors
}

func (d *pinnedLaunchDirectory) names() map[string]bool {
	listing, err := d.root.Open(".")
	if err != nil {
		return nil
	}
	defer listing.Close()
	names, err := listing.Readdirnames(-1)
	if err != nil {
		return nil
	}
	present := make(map[string]bool, len(names))
	for _, name := range names {
		for i := 0; i < len(name); i++ {
			if name[i] >= utf8.RuneSelf {
				return nil
			}
		}
		present[strings.ToLower(name)] = true
	}
	return present
}

func (d *pinnedLaunchDirectory) listedRead(present map[string]bool) launchEvidenceReader {
	return func(homePath, id, kind string) (launchEvidence, error) {
		listed := func(kind string) bool {
			return present[strings.ToLower(filepath.Base(launchEvidencePath(homePath, id, kind)))]
		}
		if listed(kind) || kind == launchEvidencePrepared && (listed(launchEvidenceCommitted) || listed(launchEvidenceStartError)) {
			return d.readWithinStableDirectory(homePath, id, kind)
		}
		return launchEvidence{}, os.ErrNotExist
	}
}

func (d *pinnedLaunchDirectory) stable(homePath string) bool {
	_, err := d.inspect(homePath)
	return err == nil
}

func (d *pinnedLaunchDirectory) readWithinStableDirectory(homePath, id, kind string) (launchEvidence, error) {
	body, err := d.readBody(homePath, launchEvidencePath(homePath, id, kind))
	if err != nil {
		return launchEvidence{}, err
	}
	return decodeLaunchEvidence(body, id, kind)
}
