//go:build darwin

package home

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestColdRootBackupListsTarsApartAndRestorePutsThemInTheHome(t *testing.T) {
	lowerHomeMargin(t)
	f := newPackFixture(t, 4, 1)
	root := setColdRoot(t, f.home)
	if r := f.pack(t, false); r.Packed != 4 {
		t.Fatalf("pack = %+v", r)
	}
	class := mustPackClass(t, "artifacts")
	coldDir := coldPackClassDir(root, class)
	coldTars := tarsIn(t, coldDir)
	if len(coldTars) == 0 {
		t.Fatal("no cold tars")
	}
	target := filepath.Join(t.TempDir(), "night.tar.gz")
	if _, err := BackupWithFormat(f.home, target, ArchiveFormatStreamedV4BlobsApart, f.now); err != nil {
		t.Fatal(err)
	}
	movedBack := coldTars[0]
	if _, err := RelocatePackBundles(f.home, RelocateOptions{ClassID: "artifacts", Bundles: []string{movedBack}}); err != nil {
		t.Fatal(err)
	}
	list, err := ArchiveBlobList(target)
	if err != nil {
		t.Fatal(err)
	}
	store := filepath.Join(t.TempDir(), "store")
	if err := os.Mkdir(store, 0o700); err != nil {
		t.Fatal(err)
	}
	withPath := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(list)), "\n") {
		fields := strings.Fields(line)
		src := ""
		switch len(fields) {
		case 2:
			src = filepath.Join(f.home, "artifacts", "sha256", fields[0])
		case 3:
			src = fields[2]
			withPath[fields[0]] = fields[2]
		default:
			t.Fatalf("blob list line %q", line)
		}
		data, err := os.ReadFile(src)
		if err != nil {
			t.Fatalf("blob list names %s: %v", src, err)
		}
		if err := os.WriteFile(filepath.Join(store, fields[0]), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if len(withPath) != len(coldTars) {
		t.Fatalf("blob list has %d tars with a path, cold root holds %d", len(withPath), len(coldTars))
	}
	for _, bundle := range coldTars {
		index, err := readPackIndex(packClassDir(f.home, class), bundle)
		if err != nil {
			t.Fatal(err)
		}
		want := filepath.Join(coldDir, bundle+packTarSuffix)
		if bundle == movedBack {
			want = filepath.Join(packClassDir(f.home, class), bundle+packTarSuffix)
		}
		if withPath[index.BundleSHA256] != want {
			t.Fatalf("bundle %s listed from %q, want %q", bundle, withPath[index.BundleSHA256], want)
		}
	}
	if v, err := VerifyArchiveWithBlobStore(target, store); err != nil || !v.OK {
		t.Fatalf("verify with store = %+v, %v", v, err)
	}
	restored := filepath.Join(filepath.Dir(f.home), "restored")
	if _, err := RestoreArchiveWithBlobStore(target, restored, store, f.now); err != nil {
		t.Fatal(err)
	}
	if got := tarsIn(t, packClassDir(restored, class)); len(got) != len(coldTars) {
		t.Fatalf("restored home holds tars %v, want %d", got, len(coldTars))
	}
	if err := os.Rename(root, root+".unmounted"); err != nil {
		t.Fatal(err)
	}
	r := &packFixture{home: restored, now: f.now, body: f.body}
	if r.store, err = NewArtifactStore(restored); err != nil {
		t.Fatal(err)
	}
	r.readAll(t)
}
