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
)

const ColdRootMarkerName = ".compound-cold-root"

type ColdRootMissingError struct {
	Root  string
	What  string
	Cause error
}

func (e *ColdRootMissingError) Error() string {
	return fmt.Sprintf("%s is kept on the cold root %s, which is not reachable now (is its disk mounted? the marker %s is missing): %v",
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

func coldRootReady(root string) error {
	info, err := os.Lstat(filepath.Join(root, ColdRootMarkerName))
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", filepath.Join(root, ColdRootMarkerName))
	}
	return nil
}

func readyColdRoot(homePath, what string) (string, error) {
	root, err := HomeColdRoot(homePath)
	if err != nil || root == "" {
		return "", err
	}
	if err := coldRootReady(root); err != nil {
		return "", &ColdRootMissingError{Root: root, What: what, Cause: err}
	}
	return root, nil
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
	if readyErr := coldRootReady(root); readyErr != nil {
		return nil, &ColdRootMissingError{Root: root, What: fmt.Sprintf("store %s bundle %s", class.ID, bundle), Cause: readyErr}
	}
	coldTar := filepath.Join(coldPackClassDir(root, class), bundle+packTarSuffix)
	f, err = os.Open(coldTar)
	if errors.Is(err, fs.ErrNotExist) {
		f, err = os.Open(homeTar)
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
	}
	return homeTar, nil
}

func copyFileVerified(src, dstDir, dstName, wantSHA string, wantSize int64, mode os.FileMode) error {
	final := filepath.Join(dstDir, dstName)
	if _, err := os.Lstat(final); err == nil {
		return fmt.Errorf("%s already exists; refusing to replace it", final)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(dstDir, "."+dstName+".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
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
	if err := syncDirectory(dstDir); err != nil {
		return err
	}
	got, size, err := fileSHA256(final)
	if err != nil {
		return err
	}
	if got != wantSHA || size != wantSize {
		return fmt.Errorf("published copy %s reads back as SHA-256 %s and %d bytes, want %s and %d", final, got, size, wantSHA, wantSize)
	}
	return nil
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
