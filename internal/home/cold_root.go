package home

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const ColdRootMarkerName = ".compound-cold-root"

const coldRootMarkerMaxBytes = 4096

type ColdRootMissingError struct {
	Root  string
	What  string
	Cause error
}

func (e *ColdRootMissingError) Error() string {
	return fmt.Sprintf("%s is kept on the cold root %s, which this home cannot use now (is its disk mounted? its marker %s must be a regular file that names this home): %v",
		e.What, e.Root, ColdRootMarkerName, e.Cause)
}

func IsColdRootMissing(err error) bool {
	var missing *ColdRootMissingError
	return errors.As(err, &missing)
}

func HomeColdRoot(homePath string) (string, error) {
	cfg, cfgPath, err := LoadHomeConfig(homePath)
	if err != nil {
		return "", err
	}
	root := strings.TrimSpace(cfg.ColdRoot)
	if root == "" {
		return "", nil
	}
	if !filepath.IsAbs(root) {
		return "", fmt.Errorf("%s: cold_root must be an absolute path, got %q", cfgPath, root)
	}
	root = filepath.Clean(root)
	home := filepath.Clean(homePath)
	if root == home || strings.HasPrefix(root, home+string(filepath.Separator)) || strings.HasPrefix(home, root+string(filepath.Separator)) {
		return "", fmt.Errorf("%s: cold_root %s must be outside the home and must not contain it", cfgPath, root)
	}
	return root, nil
}

func coldRootMarkerDevice(r *os.Root, homePath string) (uint64, error) {
	info, err := r.Lstat(ColdRootMarkerName)
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() {
		return 0, fmt.Errorf("%s is not a regular file", ColdRootMarkerName)
	}
	if info.Size() > coldRootMarkerMaxBytes {
		return 0, fmt.Errorf("%s holds %d bytes; it must hold only the home's path", ColdRootMarkerName, info.Size())
	}
	data, err := r.ReadFile(ColdRootMarkerName)
	if err != nil {
		return 0, err
	}
	named := strings.TrimSpace(string(data))
	if !sameHomePath(named, homePath) {
		return 0, fmt.Errorf("%s names the home %q, not %s; one cold root serves one home", ColdRootMarkerName, named, homePath)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, fmt.Errorf("%s has no device number", ColdRootMarkerName)
	}
	return uint64(st.Dev), nil
}

func sameHomePath(named, homePath string) bool {
	if named == "" || !filepath.IsAbs(named) {
		return false
	}
	if filepath.Clean(named) == filepath.Clean(homePath) {
		return true
	}
	a, errA := filepath.EvalSymlinks(named)
	b, errB := filepath.EvalSymlinks(homePath)
	return errA == nil && errB == nil && a == b
}

func coldRootReady(root, homePath string) (uint64, error) {
	r, err := os.OpenRoot(root)
	if err != nil {
		return 0, err
	}
	defer r.Close()
	return coldRootMarkerDevice(r, homePath)
}

func readyColdRoot(homePath, what string) (string, error) {
	root, err := HomeColdRoot(homePath)
	if err != nil || root == "" {
		return "", err
	}
	if _, err := coldRootReady(root, homePath); err != nil {
		return "", &ColdRootMissingError{Root: root, What: what, Cause: err}
	}
	return root, nil
}

type tarPlace struct {
	dir  string
	dev  uint64
	cold bool
}

func (p tarPlace) holds(f *os.File) error {
	if !p.cold {
		return nil
	}
	info, err := f.Stat()
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || uint64(st.Dev) != p.dev {
		return fmt.Errorf("%s is not on the cold root's disk (did the disk go away?); nothing published there", f.Name())
	}
	return nil
}

func prepareColdClassDir(homePath string, class PackClass, what string) (tarPlace, error) {
	root, err := HomeColdRoot(homePath)
	if err != nil {
		return tarPlace{}, err
	}
	if root == "" {
		return tarPlace{}, fmt.Errorf("no cold_root is set in %s", HomeConfigPath(homePath))
	}
	return prepareMarkedClassDir(homePath, class, what, root)
}

func prepareMarkedClassDir(homePath string, class PackClass, what, root string) (tarPlace, error) {
	r, err := os.OpenRoot(root)
	if err != nil {
		return tarPlace{}, &ColdRootMissingError{Root: root, What: what, Cause: err}
	}
	defer r.Close()
	dev, err := coldRootMarkerDevice(r, homePath)
	if err != nil {
		return tarPlace{}, &ColdRootMissingError{Root: root, What: what, Cause: err}
	}
	rel := filepath.Join(filepath.FromSlash(PackRootRel), class.ID)
	if err := mkdirAllSynced(r, rel); err != nil {
		return tarPlace{}, fmt.Errorf("make %s on the cold root %s: %w", rel, root, err)
	}
	if class.private {
		if err := r.Chmod(rel, 0o700); err != nil {
			return tarPlace{}, fmt.Errorf("close %s on the cold root %s: %w", rel, root, err)
		}
	}
	return tarPlace{dir: filepath.Join(root, rel), dev: dev, cold: true}, nil
}

func mkdirAllSynced(r *os.Root, rel string) error {
	parent := "."
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		cur := filepath.Join(parent, part)
		info, err := r.Lstat(cur)
		switch {
		case err == nil && info.IsDir():
		case err == nil:
			return fmt.Errorf("%s is not a folder", cur)
		case errors.Is(err, fs.ErrNotExist):
			if err := r.Mkdir(cur, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
				return err
			}
			d, err := r.Open(parent)
			if err != nil {
				return err
			}
			err = d.Sync()
			if closeErr := d.Close(); err == nil {
				err = closeErr
			}
			if err != nil {
				return err
			}
		default:
			return err
		}
		parent = cur
	}
	return nil
}

func coldPackClassDir(coldRoot string, class PackClass) string {
	return filepath.Join(coldRoot, filepath.FromSlash(PackRootRel), class.ID)
}

func openPackBundle(homePath string, class PackClass, bundle string) (*os.File, error) {
	homeTar := filepath.Join(packClassDir(homePath, class), bundle+packTarSuffix)
	f, err := os.Open(homeTar)
	if err == nil || !errors.Is(err, fs.ErrNotExist) {
		return f, err
	}
	root, cfgErr := HomeColdRoot(homePath)
	if cfgErr != nil {
		return nil, fmt.Errorf("bundle %s is not in the home and the cold root setting is unusable: %v", bundle, cfgErr)
	}
	if root == "" {
		return nil, err
	}
	if _, readyErr := coldRootReady(root, homePath); readyErr != nil {
		return nil, &ColdRootMissingError{Root: root, What: fmt.Sprintf("store %s bundle %s", class.ID, bundle), Cause: readyErr}
	}
	coldTar := filepath.Join(coldPackClassDir(root, class), bundle+packTarSuffix)
	f, err = os.Open(coldTar)
	if errors.Is(err, fs.ErrNotExist) {
		path, nasErr := nasBundlePath(homePath, class, root, bundle)
		if nasErr != nil {
			return nil, nasErr
		}
		if path != "" {
			nf, err := openRegularNoFollow(path)
			if err != nil {
				return nil, &ColdRootMissingError{Root: filepath.Dir(path), What: "NAS bundle " + bundle, Cause: err}
			}
			return nf, nil
		}
		f, err = os.Open(homeTar)
		if errors.Is(err, fs.ErrNotExist) {
			f, err = os.Open(coldTar)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("bundle %s is in neither the home nor the cold root %s: %v", bundle, root, err)
	}
	return f, nil
}

func packBundlePath(homePath string, class PackClass, bundle string) (string, error) {
	homeTar := filepath.Join(packClassDir(homePath, class), bundle+packTarSuffix)
	if _, err := os.Lstat(homeTar); err == nil || !errors.Is(err, fs.ErrNotExist) {
		return homeTar, nil
	}
	root, err := readyColdRoot(homePath, fmt.Sprintf("store %s bundle %s", class.ID, bundle))
	if err != nil || root == "" {
		return homeTar, err
	}
	coldTar := filepath.Join(coldPackClassDir(root, class), bundle+packTarSuffix)
	if _, err := os.Lstat(coldTar); err == nil {
		return coldTar, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if path, err := nasBundlePath(homePath, class, root, bundle); err != nil || path != "" {
		return path, err
	}
	if _, err := os.Lstat(coldTar); err == nil {
		return coldTar, nil
	}
	return homeTar, nil
}

func openRegularNoFollow(p string) (*os.File, error) {
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		f.Close()
		return nil, fmt.Errorf("%s is not a regular file", p)
	}
	return f, nil
}

func copyFileVerified(src string, dst tarPlace, dstName, wantSHA string, wantSize int64, mode os.FileMode) error {
	final := filepath.Join(dst.dir, dstName)
	if _, err := os.Lstat(final); err == nil {
		return fmt.Errorf("%s already exists; refusing to replace it", final)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	in, err := openRegularNoFollow(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(dst.dir, "."+dstName+".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err := dst.holds(tmp); err != nil {
		tmp.Close()
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), in)
	if err == nil {
		err = tmp.Chmod(mode)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != wantSHA || n != wantSize {
		return fmt.Errorf("copy of %s has SHA-256 %s and %d bytes, want %s and %d; nothing replaced", src, got, n, wantSHA, wantSize)
	}
	if err := os.Link(tmpPath, final); err != nil {
		return err
	}
	if err := syncDirectory(dst.dir); err != nil {
		return err
	}
	return farCopyMatches(final, dst, wantSHA, wantSize)
}

func farCopyMatches(final string, dst tarPlace, wantSHA string, wantSize int64) error {
	f, err := openRegularNoFollow(final)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := dst.holds(f); err != nil {
		return err
	}
	h := sha256.New()
	size, err := io.Copy(h, f)
	if err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != wantSHA || size != wantSize {
		return fmt.Errorf("the copy %s reads back as SHA-256 %s and %d bytes, want %s and %d", final, got, size, wantSHA, wantSize)
	}
	if err := f.Sync(); err != nil {
		return err
	}
	opened, err := f.Stat()
	if err != nil {
		return err
	}
	current, err := os.Lstat(final)
	if err != nil {
		return err
	}
	if !os.SameFile(opened, current) {
		return fmt.Errorf("file changed during verification: %s", final)
	}
	return syncDirectory(dst.dir)
}

func fileSHA256(p string) (string, int64, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func packedSameWhileColdMissing(homePath, path, sha string, size int64, err error) bool {
	if !IsColdRootMissing(err) {
		return false
	}
	loc, packed, lookupErr := storePackedLocation(homePath, path)
	return lookupErr == nil && packed && loc.SHA256 == sha && loc.Size == size
}
