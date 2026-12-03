package home

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

const (
	ArchiveFormatStreamedV4BlobsApart = "streamed-v4-blobs-apart"
	ArchiveStreamSchemaV4             = "compound.home_archive.v0.4"
	archiveStreamBlobsName            = "compound-home-archive-blobs.json"
	archiveStreamBlobListBytes        = 256 << 20
	archiveBlobDir                    = "artifacts/sha256"
)

type archiveBlobRef struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	Mode   uint32 `json:"mode"`
}

func archivePackTarRel(rel string) bool {
	dir, file := path.Split(rel)
	classID := path.Base(path.Clean(dir))
	if path.Clean(dir) != PackRootRel+"/"+classID {
		return false
	}
	if _, ok := PackClassByID(classID); !ok {
		return false
	}
	bundle, ok := strings.CutSuffix(file, packTarSuffix)
	if !ok || bundle == "" || strings.HasPrefix(bundle, ".") {
		return false
	}
	for _, c := range bundle {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func archiveSchemaHasLinks(schema string) bool {
	return schema == ArchiveStreamSchemaV3 || schema == ArchiveStreamSchemaV4
}

func archiveBlobName(rel string) (string, bool) {
	if path.Dir(rel) != archiveBlobDir {
		return "", false
	}
	name := path.Base(rel)
	if len(name) != 64 {
		return "", false
	}
	for _, c := range name {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return "", false
		}
	}
	return name, true
}

type hashOnlyEntryWriter struct{}

func (hashOnlyEntryWriter) Write(p []byte) (int, error) { return len(p), nil }
func (hashOnlyEntryWriter) WriteHeader(_ *tar.Header) error {
	return nil
}

func marshalArchiveBlobList(blobs []archiveBlobRef) ([]byte, error) {
	sort.Slice(blobs, func(i, j int) bool { return blobs[i].Path < blobs[j].Path })
	if blobs == nil {
		blobs = []archiveBlobRef{}
	}
	data, err := json.Marshal(blobs)
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > archiveStreamBlobListBytes {
		return nil, fmt.Errorf("archive blob list exceeds %d bytes", archiveStreamBlobListBytes)
	}
	return data, nil
}

func parseArchiveBlobList(data []byte, seen map[[sha256.Size]byte]bool) ([]archiveBlobRef, int64, error) {
	var blobs []archiveBlobRef
	if err := decodeStrictArchiveJSON(data, &blobs); err != nil {
		return nil, 0, fmt.Errorf("parse archive blob list: %w", err)
	}
	var total int64
	for i, blob := range blobs {
		name, ok := archiveBlobName(blob.Path)
		if !(ok && name == blob.SHA256) && !(archivePackTarRel(blob.Path) && isLowerHex64(blob.SHA256)) {
			return nil, 0, fmt.Errorf("archive blob list entry is not a content-addressed blob: %s", blob.Path)
		}
		if blob.Size < 0 || fs.FileMode(blob.Mode) != fs.FileMode(blob.Mode).Perm() {
			return nil, 0, fmt.Errorf("archive blob list entry has invalid size or mode: %s", blob.Path)
		}
		if i > 0 && blobs[i-1].Path >= blob.Path {
			return nil, 0, fmt.Errorf("archive blob list is not sorted and unique at %s", blob.Path)
		}
		if _, archived := seen[sha256.Sum256([]byte(blob.Path))]; archived {
			return nil, 0, fmt.Errorf("archive blob is both archived and kept apart: %s", blob.Path)
		}
		if total > (1<<62)-blob.Size {
			return nil, 0, fmt.Errorf("archive blob bytes overflow")
		}
		total += blob.Size
	}
	if blobs == nil {
		blobs = []archiveBlobRef{}
	}
	return blobs, total, nil
}

type archiveBlobStore struct {
	root *os.Root
	path string
}

func openArchiveBlobStore(dir string) (*archiveBlobStore, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, nil
	}
	abs, err := filepath.Abs(expandUser(dir))
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return nil, fmt.Errorf("blob store: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("blob store must be a real folder: %s", abs)
	}
	root, err := os.OpenRoot(abs)
	if err != nil {
		return nil, err
	}
	return &archiveBlobStore{root: root, path: abs}, nil
}

func (s *archiveBlobStore) Close() error {
	if s == nil || s.root == nil {
		return nil
	}
	return s.root.Close()
}

func (s *archiveBlobStore) copyBlob(blob archiveBlobRef, w io.Writer) error {
	name := blob.SHA256
	if !isLowerHex64(name) {
		return fmt.Errorf("blob list entry %s has no valid sha256", blob.Path)
	}
	before, err := s.root.Lstat(name)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("blob store %s is missing blob %s", s.path, name)
		}
		return fmt.Errorf("blob store %s: %w", s.path, err)
	}
	if !before.Mode().IsRegular() {
		return fmt.Errorf("blob store entry is not a regular file: %s", name)
	}
	f, err := s.root.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(before, opened) {
		return fmt.Errorf("blob store entry changed while opening: %s", name)
	}
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(sum, w), io.LimitReader(f, blob.Size+1))
	if err != nil {
		return err
	}
	if n != blob.Size || hex.EncodeToString(sum.Sum(nil)) != blob.SHA256 {
		return fmt.Errorf("blob store copy of %s does not match its sha256 or size (read %d bytes, want %d)", name, n, blob.Size)
	}
	return nil
}

func (s *archiveBlobStore) checkAll(blobs []archiveBlobRef) error {
	for _, blob := range blobs {
		if err := s.copyBlob(blob, io.Discard); err != nil {
			return err
		}
	}
	return nil
}

func restoreArchiveBlobs(restore *archiveRestoreTarget, store *archiveBlobStore, blobs []archiveBlobRef) error {
	if len(blobs) == 0 {
		return nil
	}
	if store == nil {
		return fmt.Errorf("archive keeps %d blobs apart; restore needs the blob store (--blob-store)", len(blobs))
	}
	for _, blob := range blobs {
		out, err := restore.createFile(blob.Path, fs.FileMode(blob.Mode))
		if err != nil {
			return err
		}
		if err := store.copyBlob(blob, out.file); err != nil {
			return out.abort(err)
		}
		if err := out.commit(); err != nil {
			return err
		}
	}
	return nil
}

func verifyStagedArchiveBlobs(staged *archiveRestoreTarget, blobs []archiveBlobRef) error {
	for _, blob := range blobs {
		info, err := staged.root.Lstat(filepath.FromSlash(blob.Path))
		if err != nil {
			return fmt.Errorf("restored blob missing: %s: %w", blob.Path, err)
		}
		if info.Mode().Perm() != fs.FileMode(blob.Mode) {
			return fmt.Errorf("restored blob mode changed: %s", blob.Path)
		}
		if err := verifyStreamedStagedFile(staged, ArchiveEntry{Path: blob.Path, Size: blob.Size, SHA256: blob.SHA256}); err != nil {
			return err
		}
	}
	return nil
}

func ArchiveBlobList(archivePath string) ([]byte, error) {
	archivePath, err := filepath.Abs(expandUser(archivePath))
	if err != nil {
		return nil, err
	}
	f, err := openArchiveNoFollow(archivePath, defaultArchiveReadLimits.MaxSourceBytes)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var blobs []archiveBlobRef
	report, err := readStreamedArchiveFull(archivePath, f, nil, nil, nil, archiveStreamTarLimits(), defaultArchiveStreamMetadataLimits, nil, &blobs)
	if err != nil {
		return nil, err
	}
	var coldRoot string
	var coldErr error
	coldLooked := false
	var out bytes.Buffer
	for _, blob := range blobs {
		if _, ok := archiveBlobName(blob.Path); ok {
			fmt.Fprintf(&out, "%s %d\n", blob.SHA256, blob.Size)
			continue
		}
		if !coldLooked {
			coldLooked = true
			if report.sourceHome == "" {
				coldErr = fmt.Errorf("archive keeps bundle tars apart but names no source home")
			} else {
				coldRoot, coldErr = HomeColdRoot(report.sourceHome)
			}
		}
		if coldErr != nil {
			return nil, coldErr
		}
		base := coldRoot
		if base == "" {
			base = report.sourceHome
		}
		fmt.Fprintf(&out, "%s %d %s\n", blob.SHA256, blob.Size, filepath.Join(base, filepath.FromSlash(blob.Path)))
	}
	return out.Bytes(), nil
}
