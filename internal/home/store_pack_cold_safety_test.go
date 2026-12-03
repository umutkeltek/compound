package home

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestColdRootServesOnlyTheHomeItsMarkerNames(t *testing.T) {
	a := newPackFixture(t, 3, 0)
	root := setColdRoot(t, a.home)
	if r := a.pack(t, false); r.Packed != 3 || r.TarDir == "" {
		t.Fatalf("pack = %+v", r)
	}
	coldDir := coldPackClassDir(root, mustPackClass(t, "artifacts"))
	before := tarsIn(t, coldDir)
	restored := newPackFixture(t, 3, 0)
	writeColdRootConfig(t, restored.home, root)
	if _, err := PackStore(restored.home, PackOptions{ClassID: "artifacts", Now: restored.now}); !IsColdRootMissing(err) || !strings.Contains(err.Error(), "one cold root serves one home") {
		t.Fatalf("pack of a second home onto the first home's cold root = %v, want a clear refusal", err)
	}
	if _, err := RelocatePackBundles(restored.home, RelocateOptions{ClassID: "artifacts", ToCold: true}); !IsColdRootMissing(err) {
		t.Fatalf("move of a second home onto the first home's cold root = %v", err)
	}
	if got := tarsIn(t, coldDir); !slices.Equal(got, before) {
		t.Fatalf("cold root tars changed by another home: %v -> %v", before, got)
	}
	a.readAll(t)
	if err := os.WriteFile(filepath.Join(root, ColdRootMarkerName), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := a.store.Get(a.old[0]); !IsColdRootMissing(err) {
		t.Fatalf("read with a marker that names no home = %v", err)
	}
}

func writeTestJournal(t *testing.T, classDir string, j packJournal) {
	t.Helper()
	j.SchemaVersion, j.Class = packJournalSchema, "artifacts"
	data, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(classDir, j.Bundle+packJournalSuffix), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPackRollbackRemovesOnlyTheTarItWrote(t *testing.T) {
	f := newPackFixture(t, 2, 0)
	root := setColdRoot(t, f.home)
	f.pack(t, false)
	class := mustPackClass(t, "artifacts")
	classDir, coldDir := packClassDir(f.home, class), coldPackClassDir(root, class)
	ours, other, legacy := []byte("tar this pack wrote"), []byte("tar of something else"), []byte("tar of an old journal")
	sum := func(b []byte) string {
		p := filepath.Join(t.TempDir(), "b")
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		s, _, err := fileSHA256(p)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	for dir, tars := range map[string]map[string][]byte{
		coldDir:  {"2001-01-01-001": ours, "2001-01-02-001": other, "2001-01-04-001": other},
		classDir: {"2001-01-03-001": legacy},
	} {
		for bundle, body := range tars {
			if err := os.WriteFile(filepath.Join(dir, bundle+packTarSuffix), body, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	writeTestJournal(t, classDir, packJournal{Bundle: "2001-01-01-001", PublishByLink: true, TarSHA256: sum(ours)})
	writeTestJournal(t, classDir, packJournal{Bundle: "2001-01-02-001", PublishByLink: true, TarSHA256: sum(ours)})
	writeTestJournal(t, classDir, packJournal{Bundle: "2001-01-03-001"})
	writeTestJournal(t, classDir, packJournal{Bundle: "2001-01-04-001", PublishByLink: true})
	report, err := PackStore(f.home, PackOptions{ClassID: "artifacts", Now: f.now})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Recovered) != 4 {
		t.Fatalf("recovered = %v", report.Recovered)
	}
	for _, c := range []struct {
		path string
		kept bool
	}{
		{filepath.Join(coldDir, "2001-01-01-001.tar"), false},
		{filepath.Join(coldDir, "2001-01-02-001.tar"), true},
		{filepath.Join(classDir, "2001-01-03-001.tar"), false},
		{filepath.Join(coldDir, "2001-01-04-001.tar"), true},
	} {
		_, err := os.Lstat(c.path)
		if c.kept != (err == nil) {
			t.Fatalf("%s kept=%v after rollback, want %v (%v)", c.path, err == nil, c.kept, err)
		}
	}
	if pending, err := pendingPackJournals(classDir); err != nil || len(pending) != 0 {
		t.Fatalf("journals left = %v, %v", pending, err)
	}
	kept := 0
	for _, r := range packReceiptActions(t, f.home) {
		if r.Action == "rollback-kept-other-tar" {
			kept++
		}
	}
	if kept != 2 {
		t.Fatalf("rollback receipts keeping another tar = %d, want 2", kept)
	}
	f.readAll(t)
}

func TestPackSkipsABundleNameTakenOnTheColdRoot(t *testing.T) {
	f := newPackFixture(t, 1, 0)
	root := setColdRoot(t, f.home)
	day := f.now.Add(-40 * 24 * time.Hour).UTC().Format("2006-01-02")
	coldDir := coldPackClassDir(root, mustPackClass(t, "artifacts"))
	if err := os.MkdirAll(coldDir, 0o755); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(coldDir, day+"-001"+packTarSuffix)
	if err := os.WriteFile(foreign, []byte("not this home's bundle"), 0o600); err != nil {
		t.Fatal(err)
	}
	report := f.pack(t, false)
	if report.Packed != 1 || len(report.Days) != 1 || !slices.Equal(report.Days[0].Bundles, []string{day + "-002"}) {
		t.Fatalf("pack = %+v, want one bundle named %s-002", report, day)
	}
	if got, err := os.ReadFile(foreign); err != nil || string(got) != "not this home's bundle" {
		t.Fatalf("the other tar changed: %q, %v", got, err)
	}
	f.readAll(t)
}

func TestRelocateRefusesAFarCopyThatIsALink(t *testing.T) {
	lowerHomeMargin(t)
	f := newPackFixture(t, 2, 0)
	f.pack(t, false)
	class := mustPackClass(t, "artifacts")
	homeDir := packClassDir(f.home, class)
	bundle := tarsIn(t, homeDir)[0]
	root := setColdRoot(t, f.home)
	coldDir := coldPackClassDir(root, class)
	if err := os.MkdirAll(coldDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(homeDir, bundle+packTarSuffix), filepath.Join(coldDir, bundle+packTarSuffix)); err != nil {
		t.Fatal(err)
	}
	if _, err := RelocatePackBundles(f.home, RelocateOptions{ClassID: "artifacts", ToCold: true, Bundles: []string{bundle}}); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("move onto a link = %v, want a refusal", err)
	}
	if info, err := os.Lstat(filepath.Join(homeDir, bundle+packTarSuffix)); err != nil || !info.Mode().IsRegular() {
		t.Fatalf("the only copy was removed: %v", err)
	}
	f.readAll(t)
}

func TestRelocateReceiptUndoPutsTheBundleBack(t *testing.T) {
	lowerHomeMargin(t)
	f := newPackFixture(t, 4, 0)
	f.pack(t, false)
	class := mustPackClass(t, "artifacts")
	homeDir := packClassDir(f.home, class)
	bundles := tarsIn(t, homeDir)
	if len(bundles) < 2 {
		t.Fatalf("bundles = %v", bundles)
	}
	pick := bundles[len(bundles)-1]
	root := setColdRoot(t, f.home)
	if _, err := RelocatePackBundles(f.home, RelocateOptions{ClassID: "artifacts", ToCold: true, Bundles: []string{"no-such-bundle"}}); err == nil {
		t.Fatal("unknown --bundle accepted")
	}
	var out, errOut bytes.Buffer
	if code := RetentionPackCLI([]string{"--class", "artifacts", "--home", f.home, "--to-cold", "--bundle", pick, "--yes"}, &out, &errOut); code != 0 {
		t.Fatalf("move exit %d: %s", code, errOut.String())
	}
	if got := tarsIn(t, coldPackClassDir(root, class)); !slices.Equal(got, []string{pick}) {
		t.Fatalf("cold root holds %v, want only %s", got, pick)
	}
	var phases []string
	var undo string
	for _, r := range packReceiptActions(t, f.home) {
		if r.Action == "relocate-cold" && r.Bundle == pick {
			phases = append(phases, r.Phase)
			undo = r.Undo
		}
	}
	if !slices.Equal(phases, []string{"copied", "committed"}) {
		t.Fatalf("receipt phases = %v, want copied then committed", phases)
	}
	words := strings.Fields(undo)
	if len(words) < 4 || strings.Join(words[:3], " ") != "compound retention pack" {
		t.Fatalf("undo = %q", undo)
	}
	out.Reset()
	errOut.Reset()
	if code := RetentionPackCLI(words[3:], &out, &errOut); code != 0 {
		t.Fatalf("undo %q exit %d: %s", undo, code, errOut.String())
	}
	if got := tarsIn(t, homeDir); !slices.Equal(got, bundles) {
		t.Fatalf("after undo the home holds %v, want %v", got, bundles)
	}
	f.readAll(t)
}

func TestBackupFormatsWithoutBlobsApartRefuseColdTars(t *testing.T) {
	f := newPackFixture(t, 3, 0)
	setColdRoot(t, f.home)
	if r := f.pack(t, false); r.Packed != 3 {
		t.Fatalf("pack = %+v", r)
	}
	for _, format := range []string{"", ArchiveFormatStreamedV3} {
		target := filepath.Join(t.TempDir(), "backup.tar.gz")
		_, err := BackupWithFormat(f.home, target, format, f.now)
		if err == nil || !strings.Contains(err.Error(), ArchiveFormatStreamedV4BlobsApart) {
			t.Fatalf("backup format %q of a home with cold tars = %v, want a refusal naming the blobs-apart format", format, err)
		}
		if _, err := os.Lstat(target); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("backup format %q left an archive: %v", format, err)
		}
	}
}

func TestArchiveListsTarsApartFromItsOwnIndexesWhereverTheTarIsNow(t *testing.T) {
	f := newPackFixture(t, 3, 0)
	f.pack(t, false)
	class := mustPackClass(t, "artifacts")
	bundles := tarsIn(t, packClassDir(f.home, class))
	if len(bundles) != 3 {
		t.Fatalf("bundles = %v", bundles)
	}
	var c packBodyCheck
	rel := func(b, suffix string) string { return PackRootRel + "/artifacts/" + b + suffix }
	for _, b := range bundles {
		c.observe(rel(b, packIndexSuffix))
	}
	c.observe(rel(bundles[0], packTarSuffix))
	refs, err := c.tarsApart(f.home)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 2 {
		t.Fatalf("refs = %+v, want the two tars missing from the archive though both sit in the home", refs)
	}
	for i, ref := range refs {
		index, err := readPackIndex(packClassDir(f.home, class), bundles[i+1])
		if err != nil {
			t.Fatal(err)
		}
		if ref.Path != rel(bundles[i+1], packTarSuffix) || ref.SHA256 != index.BundleSHA256 || ref.Size != index.BundleBytes {
			t.Fatalf("ref %+v, index %s %d", ref, index.BundleSHA256, index.BundleBytes)
		}
	}
}

func TestArchivePackTarRelAcceptsOnlyTheExactForm(t *testing.T) {
	for rel, want := range map[string]bool{
		"archives/packs/artifacts/2026-01-01-001.tar":              true,
		"./archives/packs/artifacts/2026-01-01-001.tar":            false,
		"archives//packs/artifacts/2026-01-01-001.tar":             false,
		"archives/packs/artifacts/../artifacts/2026-01-01-001.tar": false,
		"archives/packs/artifacts/./2026-01-01-001.tar":            false,
		"archives/packs/unknown/2026-01-01-001.tar":                false,
		"archives/packs/artifacts/.2026-01-01-001.tar":             false,
		"archives/packs/artifacts/2026-01-01-001.index.json":       false,
	} {
		if got := archivePackTarRel(rel); got != want {
			t.Fatalf("archivePackTarRel(%q) = %v, want %v", rel, got, want)
		}
	}
}

func TestColdPlaceOnAnotherDiskGetsNoBundle(t *testing.T) {
	f := newPackFixture(t, 2, 0)
	setColdRoot(t, f.home)
	class := mustPackClass(t, "artifacts")
	place, err := prepareColdClassDir(f.home, class, "test")
	if err != nil {
		t.Fatal(err)
	}
	place.dev++
	members, _, _, _, err := scanPackCandidates(f.home, class, f.now.Add(-30*24*time.Hour))
	if err != nil || len(members) == 0 {
		t.Fatalf("candidates = %d, %v", len(members), err)
	}
	published := false
	if _, err := writeVerifiedBundle(place, class, "2001-01-01-001", "2001-01-01", members, f.now, func(string) error { published = true; return nil }); err == nil || !strings.Contains(err.Error(), "not on the cold root's disk") || published {
		t.Fatalf("bundle on the wrong disk = %v (published %v), want a refusal", err, published)
	}
	src := filepath.Join(t.TempDir(), "src")
	if err := os.WriteFile(src, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := copyFileVerified(src, place, "copy.tar", strings.Repeat("0", 64), 1, 0o600); err == nil || !strings.Contains(err.Error(), "not on the cold root's disk") {
		t.Fatalf("copy to the wrong disk = %v", err)
	}
	if entries, err := os.ReadDir(place.dir); err != nil || len(entries) != 0 {
		t.Fatalf("files left in the cold folder: %v, %v", entries, err)
	}
}
