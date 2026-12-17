package home

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type privatePackFixture struct {
	home  string
	store *ArtifactStore
	now   time.Time
	old   []string
	fresh []string
	body  map[string][]byte
}

func newPrivatePackFixture(t *testing.T, oldCount, freshCount int) *privatePackFixture {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	homePath := filepath.Join(base, "home")
	if err := Init(homePath, "test", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	store, err := NewArtifactStore(homePath)
	if err != nil {
		t.Fatal(err)
	}
	f := &privatePackFixture{home: homePath, store: store, now: time.Now().UTC().Add(60 * 24 * time.Hour), body: map[string][]byte{}}
	for i := 0; i < oldCount+freshCount; i++ {
		age := time.Duration(40+i%3) * 24 * time.Hour
		if i >= oldCount {
			age = 24 * time.Hour
		}
		ref := f.putAged(t, []byte(fmt.Sprintf("private evidence %d %s\n", i, strings.Repeat("p", i%5))), age)
		if i >= oldCount {
			f.fresh = append(f.fresh, ref)
		} else {
			f.old = append(f.old, ref)
		}
	}
	return f
}

func (f *privatePackFixture) putAged(t *testing.T, body []byte, age time.Duration) string {
	t.Helper()
	ref, err := f.store.PutPrivate(body)
	if err != nil {
		t.Fatal(err)
	}
	f.body[ref] = body
	mtime := f.now.Add(-age)
	if err := os.Chtimes(f.path(t, ref), mtime, mtime); err != nil {
		t.Fatal(err)
	}
	return ref
}

func (f *privatePackFixture) path(t *testing.T, ref string) string {
	t.Helper()
	hexDigest, err := ArtifactHex(ref)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(f.home, "private", "artifacts", "sha256", hexDigest)
}

func (f *privatePackFixture) readAll(t *testing.T, label string) {
	t.Helper()
	reader, err := OpenArtifactReader(f.home)
	if err != nil {
		t.Fatal(err)
	}
	for ref, want := range f.body {
		if got, err := f.store.GetPrivate(ref); err != nil || !bytes.Equal(got, want) {
			t.Fatalf("%s: store.GetPrivate(%s) = %q, %v", label, ref, got, err)
		}
		if got, err := reader.GetPrivate(ref); err != nil || !bytes.Equal(got, want) {
			t.Fatalf("%s: reader.GetPrivate(%s) = %q, %v", label, ref, got, err)
		}
		if got, err := reader.GetPrivateBounded(ref, int64(len(want))); err != nil || !bytes.Equal(got, want) {
			t.Fatalf("%s: reader.GetPrivateBounded(%s, exact) = %q, %v", label, ref, got, err)
		}
		if _, err := reader.GetPrivateBounded(ref, int64(len(want))-1); err == nil {
			t.Fatalf("%s: reader.GetPrivateBounded(%s, one byte short) passed", label, ref)
		}
		if n, err := f.store.VerifyPrivate(ref); err != nil || n != int64(len(want)) {
			t.Fatalf("%s: store.VerifyPrivate(%s) = %d, %v", label, ref, n, err)
		}
		target := filepath.Join(f.home, "private", "materialized-"+label, strings.TrimPrefix(ref, ArtifactRefPrefix))
		if n, _, err := f.store.MaterializePrivateRooted(ref, target); err != nil || n != int64(len(want)) {
			t.Fatalf("%s: MaterializePrivateRooted(%s) = %d, %v", label, ref, n, err)
		}
		info, err := os.Lstat(target)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("%s: materialized %s = %v, %v; want a 0600 file", label, ref, info, err)
		}
		if got, err := os.ReadFile(target); err != nil || !bytes.Equal(got, want) {
			t.Fatalf("%s: materialized %s = %q, %v", label, ref, got, err)
		}
	}
}

func mustPrivateMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != want {
		t.Fatalf("%s mode %04o, want %04o", path, info.Mode().Perm(), want)
	}
}

func TestPackPrivateArtifactsEveryPrivateReaderResolvesPackedMembers(t *testing.T) {
	f := newPrivatePackFixture(t, 6, 2)
	report, err := PackStore(f.home, PackOptions{ClassID: "private-artifacts", Now: f.now})
	if err != nil {
		t.Fatal(err)
	}
	if report.Packed != 6 || report.OlderThan != (30*24*time.Hour).String() {
		t.Fatalf("pack = %+v, want the 6 old private copies at the 30-day floor", report)
	}
	for _, ref := range f.old {
		if _, err := os.Lstat(f.path(t, ref)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("packed private copy still loose: %v", err)
		}
	}
	for _, ref := range f.fresh {
		if _, err := os.Lstat(f.path(t, ref)); err != nil {
			t.Fatalf("fresh private copy was packed: %v", err)
		}
	}
	classDir := packClassDir(f.home, mustPackClass(t, "private-artifacts"))
	mustPrivateMode(t, classDir, 0o700)
	mustPrivateMode(t, filepath.Join(classDir, packLookupDir), 0o700)
	for _, bundle := range tarsIn(t, classDir) {
		mustPrivateMode(t, filepath.Join(classDir, bundle+packTarSuffix), 0o600)
	}
	f.readAll(t, "packed")

	packed := f.old[0]
	if again, err := f.store.PutPrivate(f.body[packed]); err != nil || again != packed {
		t.Fatalf("re-PutPrivate of a packed copy = %s, %v", again, err)
	}
	if _, err := os.Lstat(f.path(t, packed)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("re-PutPrivate wrote a second, loose copy: %v", err)
	}
	f.readAll(t, "after-reput")

	missing := ArtifactRefPrefix + strings.Repeat("0", 64)
	reader, err := OpenArtifactReader(f.home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.GetPrivate(missing); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("store.GetPrivate(missing) = %v, want not found", err)
	}
	if _, err := reader.GetPrivate(missing); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("reader.GetPrivate(missing) = %v, want not found", err)
	}
	if _, err := f.store.VerifyPrivate(missing); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("store.VerifyPrivate(missing) = %v, want not found", err)
	}
}

func TestPackPrivateArtifactsColdRootMissingFailsClearly(t *testing.T) {
	f := newPrivatePackFixture(t, 3, 1)
	week := f.putAged(t, []byte("private, ten days old"), 10*24*time.Hour)
	root := setColdRoot(t, f.home)
	report, err := PackStore(f.home, PackOptions{ClassID: "private-artifacts", Now: f.now})
	if err != nil {
		t.Fatal(err)
	}
	coldDir := filepath.Join(root, "archives", "packs", "private-artifacts")
	if report.Packed != 4 || report.OlderThan != (2*24*time.Hour).String() || report.TarDir != coldDir {
		t.Fatalf("cold pack = %+v, want 4 copies from the 2-day floor written to %s", report, coldDir)
	}
	mustPrivateMode(t, coldDir, 0o700)
	if got := tarsIn(t, packClassDir(f.home, mustPackClass(t, "private-artifacts"))); len(got) != 0 {
		t.Fatalf("bundle tars written in the home: %v", got)
	}
	f.readAll(t, "cold")

	away := root + ".unmounted"
	if err := os.Rename(root, away); err != nil {
		t.Fatal(err)
	}
	reader, err := OpenArtifactReader(f.home)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(f.home, "private", "materialized-away", "x")
	for name, read := range map[string]func() error{
		"store.GetPrivate":  func() error { _, err := f.store.GetPrivate(week); return err },
		"reader.GetPrivate": func() error { _, err := reader.GetPrivate(week); return err },
		"VerifyPrivate":     func() error { _, err := f.store.VerifyPrivate(week); return err },
		"Materialize":       func() error { _, _, err := f.store.MaterializePrivateRooted(week, target); return err },
	} {
		err := read()
		if !IsColdRootMissing(err) || errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), "is its disk mounted?") {
			t.Fatalf("%s(old private copy) with the cold root gone = %v, want a clear cold-root error", name, err)
		}
	}
	if got, err := f.store.GetPrivate(f.fresh[0]); err != nil || !bytes.Equal(got, f.body[f.fresh[0]]) {
		t.Fatalf("loose private copy unreadable while the cold root is gone: %v", err)
	}
	newBody := []byte("private, written while the far disk is away")
	ref, err := f.store.PutPrivate(newBody)
	if err != nil {
		t.Fatalf("new PutPrivate with the cold root gone: %v", err)
	}
	if got, err := os.ReadFile(f.path(t, ref)); err != nil || !bytes.Equal(got, newBody) {
		t.Fatalf("new private copy not stored in the home: %v", err)
	}
	if again, err := f.store.PutPrivate(f.body[week]); err != nil || again != week {
		t.Fatalf("re-PutPrivate of a packed copy with the cold root gone = %s, %v", again, err)
	}
	if _, err := os.Lstat(f.path(t, week)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("re-PutPrivate wrote a second, loose copy: %v", err)
	}
	if err := os.Rename(away, root); err != nil {
		t.Fatal(err)
	}
	f.body[ref] = newBody
	f.readAll(t, "back")
}

func TestPackPrivateArtifactsBackupRestoreReadsPackedCopies(t *testing.T) {
	f := newPrivatePackFixture(t, 5, 1)
	if report, err := PackStore(f.home, PackOptions{ClassID: "private-artifacts", Now: f.now}); err != nil || report.Packed != 5 {
		t.Fatalf("pack = %+v, %v", report, err)
	}
	archive := filepath.Join(t.TempDir(), "home.tar.gz")
	if _, err := BackupWithFormat(f.home, archive, ArchiveFormatStreamedV2, f.now); err != nil {
		t.Fatal(err)
	}
	if verify, err := VerifyArchive(archive); err != nil || !verify.OK {
		t.Fatalf("verify = %+v, %v", verify, err)
	}
	restored := filepath.Join(filepath.Dir(f.home), "restored")
	if _, err := RestoreArchive(archive, restored, f.now); err != nil {
		t.Fatal(err)
	}
	r := &privatePackFixture{home: restored, now: f.now, body: f.body}
	var err error
	if r.store, err = NewArtifactStore(restored); err != nil {
		t.Fatal(err)
	}
	r.readAll(t, "restored")
}

func TestPackDuplicatePrivate(t *testing.T) {
	for _, tc := range []struct {
		name                                           string
		conflict, interrupt, damageBefore, damageAfter bool
	}{
		{name: "conflict", conflict: true},
		{name: "recovery", interrupt: true},
		{name: "damaged", damageBefore: true},
		{name: "damaged-recovery", damageBefore: true, interrupt: true},
		{name: "damaged-after-index", interrupt: true, damageAfter: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPrivatePackFixture(t, 1, 0)
			ref := f.old[0]
			file := f.path(t, ref)
			data := bytes.Clone(f.body[ref])
			opts := PackOptions{ClassID: "private-artifacts", Now: f.now}
			if _, err := PackStore(f.home, opts); err != nil {
				t.Fatal(err)
			}
			c := mustPackClass(t, opts.ClassID)
			rel := c.Root + "/" + filepath.Base(file)
			lookup := func() packLocation {
				t.Helper()
				loc, ok, err := lookupPacked(f.home, c, rel)
				if err != nil || !ok {
					t.Fatalf("lookup %v %v", ok, err)
				}
				return loc
			}
			prior := lookup()
			if tc.conflict {
				data[0] ^= 1
			}
			if err := os.WriteFile(file, data, 0o600); err != nil {
				t.Fatal(err)
			}
			old := f.now.Add(-40 * 24 * time.Hour)
			if err := os.Chtimes(file, old, old); err != nil {
				t.Fatal(err)
			}
			damage := func() {
				t.Helper()
				tar, err := os.OpenFile(filepath.Join(packClassDir(f.home, c), prior.Bundle+packTarSuffix), os.O_WRONLY, 0)
				if err != nil {
					t.Fatal(err)
				}
				_, err = tar.WriteAt([]byte{data[0] ^ 1}, prior.Offset)
				if err := errors.Join(err, tar.Close()); err != nil {
					t.Fatal(err)
				}
			}
			if tc.damageBefore {
				damage()
			}
			reader, err := OpenArtifactReader(f.home)
			if err != nil {
				t.Fatal(err)
			}
			if !tc.conflict {
				if b, err := reader.GetPrivate(ref); err != nil || !bytes.Equal(b, data) {
					t.Fatalf("before pack %v", err)
				}
			}
			if tc.interrupt {
				crash := errors.New("interrupted")
				previous := packTestHookAfterIndex
				packTestHookAfterIndex = func(string) error { return crash }
				_, err = PackStore(f.home, opts)
				packTestHookAfterIndex = previous
				if !errors.Is(err, crash) {
					t.Fatalf("expected interruption, got %v", err)
				}
			}
			if tc.damageAfter {
				damage()
			}
			report, err := PackStore(f.home, opts)
			loose, statErr := os.ReadFile(file)
			if tc.conflict {
				if err == nil || !strings.Contains(err.Error(), "with different bytes") || statErr != nil || !bytes.Equal(loose, data) {
					t.Fatalf("conflict %v, loose %v", err, statErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !errors.Is(statErr, fs.ErrNotExist) {
				t.Fatalf("loose copy remains: %v", statErr)
			}
			if b, err := reader.GetPrivate(ref); err != nil || !bytes.Equal(b, data) {
				t.Fatalf("pack succeeded and removed readable loose copy, then GetPrivate failed: %v", err)
			}
			loc := lookup()
			if tc.damageBefore || tc.damageAfter {
				if loc.Bundle == prior.Bundle {
					t.Fatalf("kept damaged bundle %s", prior.Bundle)
				}
			} else if loc != prior {
				t.Fatalf("replaced healthy location %+v with %+v", prior, loc)
			}
			var unreadable []packReceipt
			receiptBytes, err := os.ReadFile(filepath.Join(f.home, filepath.FromSlash(PackReceiptRel)))
			if err != nil {
				t.Fatal(err)
			}
			for _, line := range bytes.Split(bytes.TrimSpace(receiptBytes), []byte("\n")) {
				var rec packReceipt
				if err := json.Unmarshal(line, &rec); err != nil {
					t.Fatalf("receipt line %q: %v", line, err)
				}
				if rec.Action == "prior-member-unreadable" {
					unreadable = append(unreadable, rec)
				}
			}
			if tc.damageBefore || tc.damageAfter {
				if len(unreadable) != 1 || unreadable[0].Class != c.ID || unreadable[0].Bundle != prior.Bundle || unreadable[0].Member != rel || unreadable[0].To != loc.Bundle || !strings.Contains(unreadable[0].Reason, "SHA-256") {
					t.Fatalf("damaged prior receipt %+v, want one for %s in %s moved to %s", unreadable, rel, prior.Bundle, loc.Bundle)
				}
			} else if len(unreadable) != 0 {
				t.Fatalf("healthy prior logged as unreadable: %+v", unreadable)
			}
			if tc.interrupt {
				if len(report.Recovered) != 1 || !strings.HasSuffix(report.Recovered[0], "rollforward") || report.Packed != 0 || report.BundlesCreated != 0 {
					t.Fatalf("retry %+v", report)
				}
				again, err := PackStore(f.home, opts)
				if err != nil || len(again.Recovered) != 0 || again.Packed != 0 || again.BundlesCreated != 0 {
					t.Fatalf("again %+v %v", again, err)
				}
				names, err := ListStoreDir(f.home, c.Root)
				if err != nil || len(names) != 1 || !names[0].Packed {
					t.Fatalf("list %+v %v", names, err)
				}
			}
		})
	}
}
