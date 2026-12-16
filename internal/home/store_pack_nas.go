package home

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const defaultNASMinDays = 30

const nasPointerSuffix = ".nas"

var separatePackDisks = func(a, b uint64) bool { return a != b }

func validNASMinDays(days int) bool {
	return days >= 2 && days <= defaultNASMinDays
}

func nasBundleOldEnough(bundle string, now time.Time, minDays int) bool {
	if !validNASMinDays(minDays) {
		return false
	}
	if len(bundle) < 14 || bundle[10] != '-' {
		return false
	}
	day, seq := bundle[:10], bundle[11:]
	if strings.Trim(seq, "0123456789") != "" {
		return false
	}
	date, err := time.Parse(time.DateOnly, day)
	return err == nil && date.Before(now.UTC().Truncate(24*time.Hour).AddDate(0, 0, -minDays))
}

func packNASPlace(homePath string, class PackClass, coldRoot string, prepare bool) (tarPlace, error) {
	cfg, path, err := LoadHomeConfig(homePath)
	if err != nil {
		return tarPlace{}, err
	}
	root := strings.TrimSpace(cfg.PackNASRoot)
	if !filepath.IsAbs(root) {
		return tarPlace{}, fmt.Errorf("%s: pack_nas_root must name an absolute mounted folder", path)
	}
	what := "NAS bundles of store " + class.ID
	root = filepath.Clean(root)
	for _, other := range []string{homePath, coldRoot} {
		real, err := filepath.EvalSymlinks(other)
		if err != nil {
			return tarPlace{}, err
		}
		if root == "/" || real == root || strings.HasPrefix(real, root+"/") || strings.HasPrefix(root, real+"/") {
			return tarPlace{}, fmt.Errorf("pack_nas_root %s must be separate from %s", root, other)
		}
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil || real != root {
		return tarPlace{}, &ColdRootMissingError{Root: root, What: what, Cause: fmt.Errorf("need a mounted folder without links: %v", err)}
	}
	if prepare {
		return prepareMarkedClassDir(homePath, class, what, root)
	}
	place, err := coldPlace(homePath, class, root)
	if err != nil {
		return tarPlace{}, err
	}
	if real, err := filepath.EvalSymlinks(place.dir); err == nil && real != place.dir {
		return tarPlace{}, fmt.Errorf("NAS class path %s contains a link", place.dir)
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return tarPlace{}, err
	}
	return place, nil
}

func nasPointer(index packIndex) []byte {
	return []byte(fmt.Sprintf("%s %d %s/%s.tar\n", index.BundleSHA256, index.BundleBytes, index.Class, index.Bundle))
}

func nasBundlePath(homePath string, class PackClass, coldRoot, bundle string) (string, error) {
	dir := packClassDir(homePath, class)
	pointer := filepath.Join(dir, bundle+nasPointerSuffix)
	if info, err := os.Lstat(pointer); errors.Is(err, fs.ErrNotExist) {
		return "", nil
	} else if err != nil {
		return "", err
	} else if !info.Mode().IsRegular() || info.Size() > 512 {
		return "", fmt.Errorf("invalid NAS pointer %s", pointer)
	}
	data, err := ReadRootedRegularFile(homePath, pointer, "NAS bundle pointer")
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	index, err := readPackIndex(dir, bundle)
	if err != nil {
		return "", err
	}
	if index.Class != class.ID || !bytes.Equal(data, nasPointer(index)) {
		return "", fmt.Errorf("NAS pointer %s does not match the bundle index", pointer)
	}
	place, err := packNASPlace(homePath, class, coldRoot, false)
	if err != nil {
		return "", err
	}
	path := filepath.Join(place.dir, bundle+packTarSuffix)
	info, err := os.Lstat(path)
	if err != nil {
		return "", &ColdRootMissingError{Root: place.dir, What: "NAS bundle " + bundle, Cause: err}
	}
	if !info.Mode().IsRegular() || info.Size() != index.BundleBytes {
		return "", fmt.Errorf("NAS bundle %s is not a regular file of the indexed size", path)
	}
	return path, nil
}

func checkNASRestore(src string, cold tarPlace, index packIndex) (err error) {
	if err := requireHomeRoom(cold.dir, index.BundleBytes); err != nil {
		return err
	}
	in, err := openRegularNoFollow(src)
	if err != nil {
		return err
	}
	defer in.Close()
	f, err := os.CreateTemp(cold.dir, "."+index.Bundle+".restore.tmp-*")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.Remove(f.Name())) }()
	if err = cold.holds(f); err == nil {
		var n int64
		n, err = io.Copy(f, io.LimitReader(in, index.BundleBytes+1))
		if err == nil && n != index.BundleBytes {
			err = fmt.Errorf("restored %d bytes, expected %d", n, index.BundleBytes)
		}
	}
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	sum, err := verifyBundleFile(f.Name(), index.Members)
	if err != nil {
		return err
	}
	if sum != index.BundleSHA256 {
		return fmt.Errorf("restored bundle %s failed SHA-256", index.Bundle)
	}
	return nil
}

func retireNASPointer(homePath string, class PackClass, index packIndex) error {
	pointer := filepath.Join(packClassDir(homePath, class), index.Bundle+nasPointerSuffix)
	return RemoveRootedRegularFileDurableValidated(homePath, pointer, "NAS bundle pointer", func(data []byte) error {
		if !bytes.Equal(data, nasPointer(index)) {
			return fmt.Errorf("NAS pointer changed for %s", index.Bundle)
		}
		return nil
	})
}

func publishNASPointer(homePath string, class PackClass, coldRoot, src string, srcInfo os.FileInfo, to tarPlace, index packIndex) error {
	pointer := filepath.Join(packClassDir(homePath, class), index.Bundle+nasPointerSuffix)
	if err := WriteRootedImmutableFileDurable(homePath, pointer, "NAS bundle pointer", nasPointer(index), 0600); err != nil {
		return err
	}
	path, err := nasBundlePath(homePath, class, coldRoot, index.Bundle)
	if err != nil {
		return err
	}
	if path != filepath.Join(to.dir, index.Bundle+packTarSuffix) {
		return fmt.Errorf("NAS pointer destination changed for %s", index.Bundle)
	}
	if err := farCopyMatches(path, to, index.BundleSHA256, index.BundleBytes); err != nil {
		return err
	}
	dest, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if os.SameFile(srcInfo, dest) {
		return fmt.Errorf("NAS bundle aliases source %s", src)
	}
	current, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if !os.SameFile(srcInfo, current) || current.Size() != index.BundleBytes || !current.ModTime().Equal(srcInfo.ModTime()) {
		return fmt.Errorf("bundle %s changed during NAS copy, keeping both files", index.Bundle)
	}
	return nil
}
