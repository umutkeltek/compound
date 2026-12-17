package authority

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"compound/internal/authority/gitrepository"
)

type WorktreeRetirementIgnoredArchive = gitrepository.WorktreeRetirementIgnoredArchive

var retirementIgnoredArchiveLimit int64 = 200 << 20

var retirementRegenerableDirs = map[string]bool{
	".build": true, "DerivedData": true, "node_modules": true, "__pycache__": true,
}

var retirementRegenerableSuffixes = []string{".o", ".pyc"}

var retirementVenvStandardEntries = map[string]bool{
	"pyvenv.cfg": true, "bin": true, "lib": true, "lib64": true, "include": true, "share": true, "Scripts": true, "Lib": true,
}

func retirementPythonVenv(dir string) bool {
	info, err := os.Lstat(filepath.Join(dir, "pyvenv.cfg"))
	return err == nil && info.Mode().IsRegular()
}

type retirementIgnoredEntry struct {
	rel  string
	info fs.FileInfo
	link string
}

type retirementIgnoredInventory struct {
	keep             []retirementIgnoredEntry
	keepBytes        int64
	regenerable      int
	regenerableBytes int64
}

func retirementRegenerablePath(rel string, dir bool) bool {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	for i, part := range parts {
		if (i < len(parts)-1 || dir) && retirementRegenerableDirs[part] {
			return true
		}
	}
	if dir {
		return false
	}
	base := parts[len(parts)-1]
	if base == ".DS_Store" {
		return true
	}
	for _, suffix := range retirementRegenerableSuffixes {
		if strings.HasSuffix(base, suffix) {
			return true
		}
	}
	return false
}

func retirementTreeBytes(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, entry fs.DirEntry, err error) error {
		if err == nil && entry.Type().IsRegular() {
			if info, infoErr := entry.Info(); infoErr == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}

func inventoryRetirementIgnored(ctx context.Context, git WorktreeRetirementGit, root string) (retirementIgnoredInventory, error) {
	var inv retirementIgnoredInventory
	out, err := git.Run(ctx, root, "--no-optional-locks", "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory", "--no-empty-directory")
	if err != nil {
		return inv, fmt.Errorf("list ignored files in %s: %w", root, err)
	}
	for _, raw := range strings.Split(out, "\x00") {
		if raw == "" {
			continue
		}
		dir := strings.HasSuffix(raw, "/")
		rel := filepath.Clean(filepath.FromSlash(strings.TrimSuffix(raw, "/")))
		if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return inv, fmt.Errorf("ignored path %q leaves the checkout", raw)
		}
		full := filepath.Join(root, rel)
		info, err := os.Lstat(full)
		if err != nil {
			return inv, fmt.Errorf("observe ignored path %s: %w", full, err)
		}
		if dir != info.IsDir() {
			return inv, fmt.Errorf("ignored path %s changed type while listed", full)
		}
		if retirementRegenerablePath(rel, dir) {
			inv.regenerable++
			if dir {
				inv.regenerableBytes += retirementTreeBytes(full)
			} else {
				inv.regenerableBytes += info.Size()
			}
			continue
		}
		if !dir {
			if err := inv.add(root, rel, info); err != nil {
				return inv, err
			}
			continue
		}
		venvParts := map[string]bool{}
		err = filepath.WalkDir(full, func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			sub, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			if venvParts[path] {
				inv.regenerable++
				if entry.IsDir() {
					inv.regenerableBytes += retirementTreeBytes(path)
					return filepath.SkipDir
				}
				if info, err := entry.Info(); err == nil {
					inv.regenerableBytes += info.Size()
				}
				return nil
			}
			if entry.IsDir() && retirementPythonVenv(path) {
				for name := range retirementVenvStandardEntries {
					venvParts[filepath.Join(path, name)] = true
				}
			}
			if entry.IsDir() {
				if path != full && retirementRegenerablePath(sub, true) {
					inv.regenerable++
					inv.regenerableBytes += retirementTreeBytes(path)
					return filepath.SkipDir
				}
				return nil
			}
			if retirementRegenerablePath(sub, false) {
				inv.regenerable++
				if info, err := entry.Info(); err == nil {
					inv.regenerableBytes += info.Size()
				}
				return nil
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			return inv.add(root, sub, info)
		})
		if err != nil {
			return inv, fmt.Errorf("walk ignored folder %s: %w", full, err)
		}
	}
	sort.Slice(inv.keep, func(i, j int) bool { return inv.keep[i].rel < inv.keep[j].rel })
	return inv, nil
}

func (inv *retirementIgnoredInventory) add(root, rel string, info fs.FileInfo) error {
	entry := retirementIgnoredEntry{rel: rel, info: info}
	switch {
	case info.Mode().IsRegular():
		file, err := os.Open(filepath.Join(root, rel))
		if err != nil {
			return fmt.Errorf("read ignored file %s: %w", rel, err)
		}
		file.Close()
		inv.keepBytes += info.Size()
	case info.Mode()&fs.ModeSymlink != 0:
		link, err := os.Readlink(filepath.Join(root, rel))
		if err != nil {
			return fmt.Errorf("read ignored link %s: %w", rel, err)
		}
		entry.link = link
	default:
		return fmt.Errorf("ignored path %s is neither a file nor a link, so it cannot be archived", rel)
	}
	inv.keep = append(inv.keep, entry)
	return nil
}

func retirementIgnoredOverCap(inv retirementIgnoredInventory) error {
	if inv.keepBytes > retirementIgnoredArchiveLimit {
		return fmt.Errorf("ignored files worth keeping hold %d bytes, over the %d byte archive cap; move or delete them first", inv.keepBytes, retirementIgnoredArchiveLimit)
	}
	return nil
}

func archiveRetirementIgnoredFiles(ctx context.Context, git WorktreeRetirementGit, homePath, root string) (*WorktreeRetirementIgnoredArchive, error) {
	inv, err := inventoryRetirementIgnored(ctx, git, root)
	if err != nil {
		return nil, err
	}
	if err := retirementIgnoredOverCap(inv); err != nil {
		return nil, err
	}
	record := &WorktreeRetirementIgnoredArchive{Files: len(inv.keep), Bytes: inv.keepBytes, RegenerableEntries: inv.regenerable, RegenerableBytes: inv.regenerableBytes}
	if len(inv.keep) == 0 {
		return record, nil
	}
	dir, err := ensureRetirementRecoveryStoreDir(homePath)
	if err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(dir, ".ignored.*.tmp")
	if err != nil {
		return nil, fmt.Errorf("start ignored-file archive: %w", err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	hash := sha256.New()
	manifest, err := writeRetirementIgnoredTar(ctx, io.MultiWriter(tmp, hash), root, inv.keep)
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, fmt.Errorf("write ignored-file archive: %w", err)
	}
	hexDigest := hex.EncodeToString(hash.Sum(nil))
	target := filepath.Join(dir, hexDigest+".ignored.tar")
	if err := os.Chmod(tmpPath, 0o444); err != nil {
		return nil, err
	}
	if _, statErr := os.Lstat(target); os.IsNotExist(statErr) {
		if err := os.Rename(tmpPath, target); err != nil {
			return nil, fmt.Errorf("store ignored-file archive: %w", err)
		}
	} else if statErr != nil {
		return nil, statErr
	}
	info, err := os.Lstat(target)
	if err != nil {
		return nil, err
	}
	if _, err := finishRetirementStoredCopy(target, info); err != nil {
		return nil, err
	}
	if err := syncRetirementStoreDir(dir); err != nil {
		return nil, err
	}
	if err := verifyRetirementIgnoredArchive(ctx, target, hexDigest, manifest); err != nil {
		return nil, err
	}
	live, err := inventoryRetirementIgnored(ctx, git, root)
	if err != nil {
		return nil, err
	}
	liveManifest, err := writeRetirementIgnoredTar(ctx, io.Discard, root, live.keep)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(liveManifest, manifest) {
		return nil, fmt.Errorf("ignored files in %s changed while they were archived", root)
	}
	manifestSum := sha256.Sum256(manifest)
	record.Reference = "sha256-file:" + hexDigest + ":" + target
	record.ManifestSHA256 = hex.EncodeToString(manifestSum[:])
	return record, nil
}

func writeRetirementIgnoredTar(ctx context.Context, sink io.Writer, root string, entries []retirementIgnoredEntry) ([]byte, error) {
	tw := tar.NewWriter(sink)
	var manifest bytes.Buffer
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := filepath.ToSlash(entry.rel)
		full := filepath.Join(root, entry.rel)
		if entry.link != "" {
			if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeSymlink, Name: name, Linkname: entry.link, Mode: 0o777, ModTime: entry.info.ModTime()}); err != nil {
				return nil, err
			}
			fmt.Fprintf(&manifest, "link %q %q\n", name, entry.link)
			continue
		}
		file, err := os.Open(full)
		if err != nil {
			return nil, fmt.Errorf("read ignored file %s: %w", full, err)
		}
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() {
			file.Close()
			return nil, fmt.Errorf("ignored file %s changed type while it was archived", full)
		}
		header := &tar.Header{Typeflag: tar.TypeReg, Name: name, Size: info.Size(), Mode: int64(info.Mode().Perm()), ModTime: info.ModTime()}
		if err := tw.WriteHeader(header); err != nil {
			file.Close()
			return nil, err
		}
		fileHash := sha256.New()
		copied, err := io.Copy(io.MultiWriter(tw, fileHash), io.LimitReader(contextReader{ctx: ctx, reader: file}, info.Size()+1))
		file.Close()
		if err != nil {
			return nil, fmt.Errorf("archive ignored file %s: %w", full, err)
		}
		if copied != info.Size() {
			return nil, fmt.Errorf("ignored file %s changed size while it was archived", full)
		}
		fmt.Fprintf(&manifest, "file %q %d %s\n", name, copied, hex.EncodeToString(fileHash.Sum(nil)))
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	return manifest.Bytes(), nil
}

func verifyRetirementIgnoredArchive(ctx context.Context, path, hexDigest string, manifest []byte) error {
	got, err := hashRetirementRecoveryFile(ctx, path)
	if err != nil {
		return err
	}
	if got != hexDigest {
		return fmt.Errorf("stored ignored-file archive %s does not match its digest", path)
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	tr := tar.NewReader(file)
	var readBack bytes.Buffer
	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("read back ignored-file archive %s: %w", path, err)
		}
		if header.Typeflag == tar.TypeSymlink {
			fmt.Fprintf(&readBack, "link %q %q\n", header.Name, header.Linkname)
			continue
		}
		fileHash := sha256.New()
		copied, err := io.Copy(fileHash, tr)
		if err != nil {
			return fmt.Errorf("read back ignored-file archive %s: %w", path, err)
		}
		fmt.Fprintf(&readBack, "file %q %d %s\n", header.Name, copied, hex.EncodeToString(fileHash.Sum(nil)))
	}
	if !bytes.Equal(readBack.Bytes(), manifest) {
		return fmt.Errorf("stored ignored-file archive %s does not read back as written", path)
	}
	return nil
}

func archiveRetirementQuarantineIgnored(ctx context.Context, git WorktreeRetirementGit, homePath, quarantine string, before WorktreeRetirementQuarantineSnapshot, now time.Time) (*WorktreeRetirementIgnoredArchive, error) {
	record, err := archiveRetirementIgnoredFiles(ctx, git, homePath, quarantine)
	if err != nil {
		return nil, err
	}
	after, _, err := takeRetirementQuarantineSnapshot(ctx, git, quarantine, now)
	if err != nil {
		return nil, err
	}
	if after.PathsSHA256 != before.PathsSHA256 || after.IndexSHA256 != before.IndexSHA256 || after.HeadLogSHA256 != before.HeadLogSHA256 || after.StatusSHA256 != before.StatusSHA256 || after.Head != before.Head {
		return nil, fmt.Errorf("quarantined checkout %s changed while its ignored files were archived", quarantine)
	}
	return record, nil
}
