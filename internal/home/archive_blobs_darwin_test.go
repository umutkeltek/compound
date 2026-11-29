//go:build darwin

package home

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func blobTestHome(t *testing.T) (home string, blobs map[string][]byte) {
	t.Helper()
	home, _ = captureTestHome(t)
	blobs = map[string][]byte{}
	for n := 0; n < 5; n++ {
		body := []byte(fmt.Sprintf("synthetic blob body %d %s", n, strings.Repeat("x", n*100)))
		sum := sha256.Sum256(body)
		name := hex.EncodeToString(sum[:])
		mode := fs.FileMode(0o644)
		if n == 0 {
			mode = 0o600
		}
		if err := os.WriteFile(filepath.Join(home, "artifacts", "sha256", name), body, mode); err != nil {
			t.Fatal(err)
		}
		blobs[name] = body
	}
	wrong := strings.Repeat("ab", 32)
	if err := os.WriteFile(filepath.Join(home, "artifacts", "sha256", wrong), []byte("not my hash"), 0o644); err != nil {
		t.Fatal(err)
	}
	return home, blobs
}

func archiveMemberNames(t *testing.T, archivePath string) map[string]bool {
	t.Helper()
	f, err := os.Open(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	names := map[string]bool{}
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return names
		}
		if err != nil {
			t.Fatal(err)
		}
		names[strings.TrimSuffix(hdr.Name, "/")] = true
	}
}

func storeFromHome(t *testing.T, blobs map[string][]byte) string {
	t.Helper()
	store := filepath.Join(t.TempDir(), "store")
	if err := os.Mkdir(store, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range blobs {
		if err := os.WriteFile(filepath.Join(store, name), body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return store
}

func fileHashes(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Type()&fs.ModeSymlink != 0 {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		sum := sha256.Sum256(data)
		out[filepath.ToSlash(rel)] = fmt.Sprintf("%x %o", sum, info.Mode().Perm())
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestBlobsApartBackupListsEveryBlobAndArchivesTheRest(t *testing.T) {
	captureTestHooks(t)
	home, blobs := blobTestHome(t)
	target := filepath.Join(t.TempDir(), "night.tar.gz")
	report, err := BackupWithFormat(home, target, ArchiveFormatStreamedV4BlobsApart, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if report.Blobs != len(blobs) {
		t.Fatalf("report blobs = %d, want %d", report.Blobs, len(blobs))
	}
	members := archiveMemberNames(t, target)
	listed := map[string]bool{}
	list, err := ArchiveBlobList(target)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(list)), "\n") {
		listed[strings.Fields(line)[0]] = true
	}
	entries, err := os.ReadDir(filepath.Join(home, "artifacts", "sha256"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		inArchive := members["artifacts/sha256/"+e.Name()]
		if inArchive == listed[e.Name()] {
			t.Fatalf("blob folder file %s: archived=%t listed=%t; want exactly one", e.Name(), inArchive, listed[e.Name()])
		}
	}
	if !members["artifacts/sha256/"+strings.Repeat("ab", 32)] {
		t.Fatal("a file whose bytes do not match its name must stay inside the archive")
	}
	if !members["ledger/a.json"] {
		t.Fatal("ordinary files must stay inside the archive")
	}
	if v, err := VerifyArchive(target); err != nil || !v.OK || v.Blobs != len(blobs) {
		t.Fatalf("verify without store = %+v, %v", v, err)
	}
}

func TestBlobsApartRestoreRebuildsTheHomeExactly(t *testing.T) {
	captureTestHooks(t)
	home, blobs := blobTestHome(t)
	target := filepath.Join(t.TempDir(), "night.tar.gz")
	if _, err := BackupWithFormat(home, target, ArchiveFormatStreamedV4BlobsApart, time.Now()); err != nil {
		t.Fatal(err)
	}
	store := storeFromHome(t, blobs)
	if v, err := VerifyArchiveWithBlobStore(target, store); err != nil || !v.OK {
		t.Fatalf("verify with store = %+v, %v", v, err)
	}
	restored := filepath.Join(t.TempDir(), "restored")
	if _, err := RestoreArchive(target, restored, time.Now()); err == nil || !strings.Contains(err.Error(), "blob store") {
		t.Fatalf("restore without the store must refuse, got %v", err)
	}
	if _, err := os.Lstat(restored); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("refused restore left a target: %v", err)
	}
	report, err := RestoreArchiveWithBlobStore(target, restored, store, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if report.Blobs != len(blobs) {
		t.Fatalf("restored blobs = %d", report.Blobs)
	}
	want, got := fileHashes(t, filepath.Join(home, "artifacts")), fileHashes(t, filepath.Join(restored, "artifacts"))
	if len(want) != len(got) {
		t.Fatalf("restored %d artifact files, home has %d", len(got), len(want))
	}
	for rel, h := range want {
		if got[rel] != h {
			t.Fatalf("restored %s = %q, home %q", rel, got[rel], h)
		}
	}
}

func TestBlobsApartRestoreRefusesMissingOrWrongBlob(t *testing.T) {
	captureTestHooks(t)
	home, blobs := blobTestHome(t)
	target := filepath.Join(t.TempDir(), "night.tar.gz")
	if _, err := BackupWithFormat(home, target, ArchiveFormatStreamedV4BlobsApart, time.Now()); err != nil {
		t.Fatal(err)
	}
	var victim string
	for name := range blobs {
		if len(blobs[name]) > 100 {
			victim = name
			break
		}
	}
	cases := map[string]func(store string){
		"missing": func(store string) { _ = os.Remove(filepath.Join(store, victim)) },
		"same size, other bytes": func(store string) {
			body := append([]byte(nil), blobs[victim]...)
			body[len(body)-1] ^= 1
			_ = os.WriteFile(filepath.Join(store, victim), body, 0o644)
		},
		"truncated": func(store string) { _ = os.Truncate(filepath.Join(store, victim), 3) },
		"longer":    func(store string) { _ = os.WriteFile(filepath.Join(store, victim), append(blobs[victim], 'x'), 0o644) },
	}
	for name, breakStore := range cases {
		t.Run(name, func(t *testing.T) {
			store := storeFromHome(t, blobs)
			breakStore(store)
			if _, err := VerifyArchiveWithBlobStore(target, store); err == nil {
				t.Fatal("verify with a broken store passed")
			}
			restored := filepath.Join(t.TempDir(), "restored")
			if _, err := RestoreArchiveWithBlobStore(target, restored, store, time.Now()); err == nil {
				t.Fatal("restore with a broken store passed")
			}
			if _, err := os.Lstat(restored); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("refused restore left a target: %v", err)
			}
		})
	}
}

func TestBlobsApartReaderRejectsAnEditedBlobList(t *testing.T) {
	captureTestHooks(t)
	home, _ := blobTestHome(t)
	target := filepath.Join(t.TempDir(), "night.tar.gz")
	if _, err := BackupWithFormat(home, target, ArchiveFormatStreamedV4BlobsApart, time.Now()); err != nil {
		t.Fatal(err)
	}
	rows := readStreamedRawRows(t, target)
	for i := range rows {
		if rows[i].hdr.Name == archiveStreamBlobsName {
			body := string(rows[i].body)
			cut := strings.Index(body, "},{")
			rows[i].body = []byte("[{" + body[cut+3:])
			rows[i].hdr.Size = int64(len(rows[i].body))
		}
	}
	edited := writeRestoreRawTarGz(t, rows)
	if v, err := VerifyArchive(edited); err == nil || v.OK {
		t.Fatalf("verify accepted an archive whose blob list lost an entry: %+v", v)
	} else {
		t.Logf("refusal: %v", err)
	}
}

func TestBlobsApartOlderFormatsStillCarryBlobsInside(t *testing.T) {
	captureTestHooks(t)
	home, blobs := blobTestHome(t)
	target := filepath.Join(t.TempDir(), "v3.tar.gz")
	if _, err := BackupWithFormat(home, target, ArchiveFormatStreamedV3EventSnapshot, time.Now()); err != nil {
		t.Fatal(err)
	}
	members := archiveMemberNames(t, target)
	for name := range blobs {
		if !members["artifacts/sha256/"+name] {
			t.Fatalf("v3 archive lost blob %s", name)
		}
	}
	if members[archiveStreamBlobsName] {
		t.Fatal("v3 archive must not carry a blob list")
	}
}
