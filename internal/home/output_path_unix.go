//go:build unix

package home

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

type outputIdentity struct {
	dev  uint64
	ino  uint64
	root string
}

type outputStep struct {
	name   string
	create bool
}

type outputWalk struct {
	path      string
	fd        int
	phys      string
	links     int
	perm      uint32
	protected []outputIdentity
	names     []outputRootName
}

type outputRootName struct {
	name string
	root string
}

func protectedOutputIdentities() []outputIdentity {
	account := strings.TrimSpace(AccountHome())
	if account == "" {
		return nil
	}
	var out []outputIdentity
	for _, parts := range accountProfileRoots {
		root := filepath.Join(append([]string{account}, parts...)...)
		var st unix.Stat_t
		if unix.Stat(root, &st) == nil {
			out = append(out, outputIdentity{dev: uint64(st.Dev), ino: uint64(st.Ino), root: root})
		}
	}
	return out
}

func protectedOutputNames() []outputRootName {
	account := strings.TrimSpace(AccountHome())
	if account == "" {
		return nil
	}
	var out []outputRootName
	for _, parts := range accountProfileRoots {
		root := filepath.Join(append([]string{account}, parts...)...)
		out = append(out, outputRootName{name: root, root: root}, outputRootName{name: RealPath(root), root: root})
	}
	return out
}

func (w *outputWalk) refuse(root string) error {
	return outputRefusal(w.path, root)
}

func (w *outputWalk) checkName(phys string) error {
	for _, n := range w.names {
		if samePath(phys, n.name) || hasPathPrefix(phys, n.name) {
			return w.refuse(n.root)
		}
	}
	return nil
}

func (w *outputWalk) checkStat(st *unix.Stat_t) error {
	for _, id := range w.protected {
		if uint64(st.Dev) == id.dev && uint64(st.Ino) == id.ino {
			return w.refuse(id.root)
		}
	}
	return nil
}

func (w *outputWalk) checkFd(fd int) error {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return err
	}
	return w.checkStat(&st)
}

func (w *outputWalk) hold(fd int, phys string) error {
	if err := w.checkName(phys); err != nil {
		unix.Close(fd)
		return err
	}
	if err := w.checkFd(fd); err != nil {
		unix.Close(fd)
		return err
	}
	if w.fd >= 0 {
		unix.Close(w.fd)
	}
	w.fd, w.phys = fd, phys
	return nil
}

func (w *outputWalk) close() {
	if w.fd >= 0 {
		unix.Close(w.fd)
		w.fd = -1
	}
}

func (w *outputWalk) restartAtRoot() error {
	fd, err := unix.Open("/", outputDirHoldFlag|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	return w.hold(fd, "/")
}

func outputSteps(path string, create bool) []outputStep {
	var steps []outputStep
	for _, part := range strings.Split(path, "/") {
		if part != "" && part != "." {
			steps = append(steps, outputStep{name: part, create: create})
		}
	}
	return steps
}

func (w *outputWalk) follow(link string, rest []outputStep) ([]outputStep, error) {
	w.links++
	if w.links > outputSymlinkLimit {
		return nil, unix.ELOOP
	}
	if strings.HasPrefix(link, "/") {
		if err := w.restartAtRoot(); err != nil {
			return nil, err
		}
	}
	return append(outputSteps(link, false), rest...), nil
}

func isOutputLinkErr(err error) bool {
	return errors.Is(err, unix.ELOOP) || errors.Is(err, unix.EMLINK) || errors.Is(err, unix.ENOTDIR)
}

func (w *outputWalk) enter(name string) (int, error) {
	fd, err := unix.Openat(w.fd, name, outputDirHoldFlag|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		unix.Close(fd)
		return -1, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		unix.Close(fd)
		return -1, unix.ENOTDIR
	}
	return fd, nil
}

func (w *outputWalk) walk(steps []outputStep) error {
	for len(steps) > 0 {
		step := steps[0]
		steps = steps[1:]
		if step.name == ".." {
			fd, err := unix.Openat(w.fd, "..", outputDirHoldFlag|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
			if err != nil {
				return err
			}
			if err := w.hold(fd, filepath.Dir(w.phys)); err != nil {
				return err
			}
			continue
		}
		next := filepath.Join(w.phys, step.name)
		if err := w.checkName(next); err != nil {
			return err
		}
		var err error
		for attempt := 0; attempt < 3; attempt++ {
			var fd int
			fd, err = w.enter(step.name)
			if err == nil {
				err = w.hold(fd, next)
				break
			}
			if errors.Is(err, unix.ENOENT) && step.create {
				if mkErr := unix.Mkdirat(w.fd, step.name, w.perm); mkErr != nil && !errors.Is(mkErr, unix.EEXIST) {
					err = mkErr
					break
				}
				continue
			}
			if !isOutputLinkErr(err) {
				break
			}
			link, linkErr := readOutputLink(w.fd, step.name)
			if linkErr == nil {
				steps, err = w.follow(link, steps)
				break
			}
			if !errors.Is(linkErr, unix.EINVAL) {
				break
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func startOutputWalk(path string, perm os.FileMode) (*outputWalk, error) {
	w := &outputWalk{path: path, fd: -1, perm: uint32(perm.Perm()), protected: protectedOutputIdentities(), names: protectedOutputNames()}
	if strings.HasPrefix(path, "/") {
		if err := w.restartAtRoot(); err != nil {
			return nil, err
		}
		return w, nil
	}
	fd, err := unix.Open(".", outputDirHoldFlag|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	wd, err := unix.Getwd()
	if err != nil {
		unix.Close(fd)
		return nil, err
	}
	if err := w.hold(fd, wd); err != nil {
		return nil, err
	}
	return w, nil
}

func walkOutputDir(path string, create bool, perm os.FileMode) (*outputWalk, error) {
	w, err := startOutputWalk(path, perm)
	if err != nil {
		return nil, err
	}
	if err := w.walk(outputSteps(path, create)); err != nil {
		w.close()
		return nil, err
	}
	return w, nil
}

func outputPathError(op, path string, err error) error {
	if errors.Is(err, ErrOutputInProfile) {
		return err
	}
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		return err
	}
	return &os.PathError{Op: op, Path: path, Err: err}
}

func createOutputDir(dir string, perm os.FileMode) error {
	if dir == "" {
		return &os.PathError{Op: "mkdir", Path: dir, Err: unix.ENOENT}
	}
	w, err := walkOutputDir(dir, true, perm)
	if err != nil {
		return outputPathError("mkdir", dir, err)
	}
	w.close()
	return nil
}

func openOutputFile(path string, flag int, perm os.FileMode) (*os.File, error) {
	if err := GuardOutputPath(path); err != nil {
		return nil, err
	}
	dirPath, base := splitOutputPath(path)
	w, err := walkOutputDir(dirPath, false, perm)
	if err != nil {
		return nil, outputPathError("open", path, err)
	}
	defer w.close()
	createRetries := 0
	for {
		if err := w.checkName(filepath.Join(w.phys, base)); err != nil {
			return nil, err
		}
		var st unix.Stat_t
		if unix.Fstatat(w.fd, base, &st, unix.AT_SYMLINK_NOFOLLOW) == nil {
			if err := w.checkStat(&st); err != nil {
				return nil, err
			}
		}
		fd, err := unix.Openat(w.fd, base, flag|unix.O_NOFOLLOW|unix.O_CLOEXEC, uint32(perm.Perm()))
		if err == nil {
			return os.NewFile(uintptr(fd), path), nil
		}
		if errors.Is(err, unix.ENOENT) && flag&os.O_CREATE != 0 && createRetries < 5 {
			createRetries++
			continue
		}
		if flag&os.O_EXCL != 0 || !(errors.Is(err, unix.ELOOP) || errors.Is(err, unix.EMLINK)) {
			return nil, &os.PathError{Op: "open", Path: path, Err: err}
		}
		link, readErr := readOutputLink(w.fd, base)
		if readErr != nil {
			return nil, &os.PathError{Op: "readlink", Path: path, Err: readErr}
		}
		linkDir, linkBase := splitOutputPath(link)
		steps, err := w.follow(linkDir, nil)
		if err == nil {
			err = w.walk(steps)
		}
		if err != nil {
			return nil, outputPathError("open", path, err)
		}
		base = linkBase
	}
}

func openOutputRoot(path string) (*os.Root, error) {
	dir, base := splitOutputPath(path)
	w, err := walkOutputDir(dir, false, 0)
	if err != nil {
		return nil, outputPathError("open", path, err)
	}
	defer w.close()
	if err := w.checkName(filepath.Join(w.phys, base)); err != nil {
		return nil, err
	}
	var held unix.Stat_t
	if err := unix.Fstat(w.fd, &held); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	info, err := root.Stat(".")
	if err != nil {
		root.Close()
		return nil, err
	}
	opened, ok := info.Sys().(*syscall.Stat_t)
	if !ok || uint64(opened.Dev) != uint64(held.Dev) || uint64(opened.Ino) != uint64(held.Ino) {
		root.Close()
		return nil, &os.PathError{Op: "open", Path: dir, Err: errors.New("output folder changed while it was opened")}
	}
	return root, nil
}

func readOutputLink(dirfd int, name string) (string, error) {
	for size := 256; size <= 1<<16; size *= 2 {
		buf := make([]byte, size)
		n, err := unix.Readlinkat(dirfd, name, buf)
		if err != nil {
			return "", err
		}
		if n < size {
			return string(buf[:n]), nil
		}
	}
	return "", unix.ENAMETOOLONG
}
