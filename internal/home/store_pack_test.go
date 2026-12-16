package home

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// packFixture is an initialized canonical home holding public artifacts.
// Files count as old through their mtime and a run clock 60 days ahead (the
// inode change time of a fresh file is the real now).
type packFixture struct {
	home  string
	store *ArtifactStore
	now   time.Time
	old   []string // refs aged past the floor
	fresh []string // refs inside the floor
	body  map[string][]byte
}

func newPackFixture(t *testing.T, oldCount, freshCount int) *packFixture {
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
	f := &packFixture{home: homePath, store: store, now: time.Now().UTC().Add(60 * 24 * time.Hour), body: map[string][]byte{}}
	for i := 0; i < oldCount+freshCount; i++ {
		body := []byte(fmt.Sprintf("synthetic artifact %d %s\n", i, strings.Repeat("x", i%7)))
		ref, err := store.Put(body)
		if err != nil {
			t.Fatal(err)
		}
		f.body[ref] = body
		mtime := f.now.Add(-time.Duration(40+i%3) * 24 * time.Hour)
		if i >= oldCount {
			mtime = f.now.Add(-24 * time.Hour)
			f.fresh = append(f.fresh, ref)
		} else {
			f.old = append(f.old, ref)
		}
		if err := os.Chtimes(f.path(t, ref), mtime, mtime); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func (f *packFixture) path(t *testing.T, ref string) string {
	t.Helper()
	hexDigest, err := ArtifactHex(ref)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(f.home, "artifacts", "sha256", hexDigest)
}

func (f *packFixture) pack(t *testing.T, dryRun bool) PackReport {
	t.Helper()
	report, err := PackStore(f.home, PackOptions{ClassID: "artifacts", OlderThan: 30 * 24 * time.Hour, Now: f.now, DryRun: dryRun})
	if err != nil {
		t.Fatalf("PackStore(dryRun=%v): %v", dryRun, err)
	}
	return report
}

// readAll reads every fixture artifact through every public read path and
// fails on any difference from the original bytes.
func (f *packFixture) readAll(t *testing.T) {
	t.Helper()
	reader, err := OpenArtifactReader(f.home)
	if err != nil {
		t.Fatal(err)
	}
	for ref, want := range f.body {
		if got, err := f.store.Get(ref); err != nil || !bytes.Equal(got, want) {
			t.Fatalf("store.Get(%s) = %q, %v", ref, got, err)
		}
		if got, err := reader.Get(ref); err != nil || !bytes.Equal(got, want) {
			t.Fatalf("reader.Get(%s) = %q, %v", ref, got, err)
		}
		if n, err := f.store.Verify(ref); err != nil || n != int64(len(want)) {
			t.Fatalf("store.Verify(%s) = %d, %v", ref, n, err)
		}
		target := filepath.Join(f.home, "tmp", "materialized", strings.TrimPrefix(ref, ArtifactRefPrefix))
		if _, _, err := f.store.Materialize(ref, target, 0o644); err != nil {
			t.Fatalf("store.Materialize(%s): %v", ref, err)
		}
		if got, err := os.ReadFile(target); err != nil || !bytes.Equal(got, want) {
			t.Fatalf("materialized %s = %q, %v", ref, got, err)
		}
	}
	listed, err := ListStoreDir(f.home, "artifacts/sha256")
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != len(f.body) {
		t.Fatalf("ListStoreDir lists %d names, want %d", len(listed), len(f.body))
	}
}

func TestPackArtifactsReadersResolvePackedMembers(t *testing.T) {
	f := newPackFixture(t, 12, 3)
	f.readAll(t) // all loose

	plan := f.pack(t, true)
	if plan.Eligible != 12 || plan.SkippedRecent != 3 || plan.LooseBefore != 15 || plan.LooseAfter != 3 {
		t.Fatalf("dry-run plan = %+v", plan)
	}
	for _, ref := range f.old {
		if _, err := os.Lstat(f.path(t, ref)); err != nil {
			t.Fatalf("dry run touched %s: %v", ref, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(f.home, PackRootRel)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("dry run created the pack dir: %v", err)
	}

	report := f.pack(t, false)
	if report.Packed != 12 || report.LooseAfter != 3 || report.EntriesAfter != plan.EntriesAfter {
		t.Fatalf("pack report = %+v (plan %+v)", report, plan)
	}
	for _, ref := range f.old {
		if _, err := os.Lstat(f.path(t, ref)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("packed original %s still loose: %v", ref, err)
		}
	}
	for _, ref := range f.fresh {
		if _, err := os.Lstat(f.path(t, ref)); err != nil {
			t.Fatalf("recent %s was packed: %v", ref, err)
		}
	}
	f.readAll(t) // mixed loose + packed reads identical to all-loose

	// A writer putting bytes that are already packed must not recreate a
	// loose copy (that would be a both-present conflict).
	ref := f.old[0]
	if got, err := f.store.Put(f.body[ref]); err != nil || got != ref {
		t.Fatalf("Put(packed body) = %s, %v", got, err)
	}
	source := filepath.Join(f.home, "tmp", "source")
	if err := os.WriteFile(source, f.body[ref], 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.PutFileExpected(source, ref); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(f.path(t, ref)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("put recreated a loose copy of a packed artifact: %v", err)
	}

	// A second run finds nothing more to pack.
	if again := f.pack(t, false); again.Packed != 0 || again.EntriesAfter != again.EntriesBefore {
		t.Fatalf("second run = %+v", again)
	}
}

func TestPackBothLooseAndPackedFailsLoudly(t *testing.T) {
	f := newPackFixture(t, 4, 0)
	f.pack(t, false)
	ref := f.old[1]
	if err := os.WriteFile(f.path(t, ref), f.body[ref], 0o644); err != nil {
		t.Fatal(err)
	}
	var conflict *PackConflictError
	if _, err := f.store.Get(ref); !errors.As(err, &conflict) {
		t.Fatalf("store.Get with both copies = %v, want PackConflictError", err)
	}
	reader, err := OpenArtifactReader(f.home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reader.Get(ref); !errors.As(err, &conflict) {
		t.Fatalf("reader.Get with both copies = %v, want PackConflictError", err)
	}
	if _, err := ListStoreDir(f.home, "artifacts/sha256"); !errors.As(err, &conflict) {
		t.Fatalf("ListStoreDir with both copies = %v, want PackConflictError", err)
	}
}

func TestPackDetectsCorruptBundleMember(t *testing.T) {
	f := newPackFixture(t, 2, 0)
	f.pack(t, false)
	bundles, _ := filepath.Glob(filepath.Join(f.home, PackRootRel, "artifacts", "*.tar"))
	if len(bundles) == 0 {
		t.Fatal("no bundle written")
	}
	data, err := os.ReadFile(bundles[0])
	if err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(data, []byte("synthetic artifact"))
	data[i] ^= 0x20
	if err := os.WriteFile(bundles[0], data, 0o644); err != nil {
		t.Fatal(err)
	}
	failed := 0
	for _, ref := range f.old {
		if _, err := ReadStoreFile(f.home, f.path(t, ref)); err != nil {
			failed++
		}
	}
	if failed != 1 {
		t.Fatalf("corrupt member reads failed %d times, want 1", failed)
	}
}

func TestPackRefusesBelowFloorAndKeepsUnpackableFiles(t *testing.T) {
	f := newPackFixture(t, 2, 0)
	if _, err := PackStore(f.home, PackOptions{ClassID: "artifacts", OlderThan: 7 * 24 * time.Hour, Now: f.now}); err == nil || !strings.Contains(err.Error(), "age floor") {
		t.Fatalf("below-floor run = %v, want age-floor refusal", err)
	}
	if _, err := PackStore(f.home, PackOptions{ClassID: "context-packs", OlderThan: 30 * 24 * time.Hour, Now: f.now}); err == nil {
		t.Fatal("undeclared class accepted")
	}
	// A hard-linked object and a writer temp stay loose.
	linked := f.path(t, f.old[0])
	if err := os.Link(linked, filepath.Join(f.home, "tmp", "second-link")); err != nil {
		t.Fatal(err)
	}
	temp := filepath.Join(f.home, "artifacts", "sha256", ".artifact-123")
	if err := os.WriteFile(temp, []byte("partial"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := f.now.Add(-90 * 24 * time.Hour)
	if err := os.Chtimes(temp, old, old); err != nil {
		t.Fatal(err)
	}
	report := f.pack(t, false)
	if report.Packed != 1 || report.SkippedOther != 2 {
		t.Fatalf("report = %+v, want 1 packed and 2 unpackable", report)
	}
	for _, p := range []string{linked, temp} {
		if _, err := os.Lstat(p); err != nil {
			t.Fatalf("%s was packed: %v", p, err)
		}
	}
}

func TestPackRefusesConcurrentRun(t *testing.T) {
	f := newPackFixture(t, 1, 0)
	classDir := filepath.Join(f.home, PackRootRel, "artifacts")
	if err := os.MkdirAll(classDir, 0o755); err != nil {
		t.Fatal(err)
	}
	unlock, err := lockPackClass(classDir)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if _, err := PackStore(f.home, PackOptions{ClassID: "artifacts", OlderThan: 30 * 24 * time.Hour, Now: f.now}); err == nil || !strings.Contains(err.Error(), "another pack run") {
		t.Fatalf("concurrent run = %v, want lock refusal", err)
	}
}

func TestPackInterruptedCommitRollsForwardAndBack(t *testing.T) {
	f := newPackFixture(t, 5, 0)
	crash := errors.New("simulated crash after index")
	packTestHookAfterIndex = func(string) error { return crash }
	_, err := PackStore(f.home, PackOptions{ClassID: "artifacts", OlderThan: 30 * 24 * time.Hour, Now: f.now})
	packTestHookAfterIndex = func(string) error { return nil }
	if !errors.Is(err, crash) {
		t.Fatalf("crashed run = %v", err)
	}
	journals, _ := filepath.Glob(filepath.Join(f.home, PackRootRel, "artifacts", "*"+packJournalSuffix))
	if len(journals) != 1 {
		t.Fatalf("journals after crash = %v", journals)
	}
	// Mid-commit: loose and packed both exist, the journal says so, and
	// readers serve the bytes without a conflict.
	f.readAll(t)

	report := f.pack(t, false)
	if len(report.Recovered) != 1 || !strings.HasSuffix(report.Recovered[0], "rollforward") {
		t.Fatalf("recovery = %v", report.Recovered)
	}
	for _, ref := range f.old {
		if _, err := os.Lstat(f.path(t, ref)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("rollforward left %s loose: %v", ref, err)
		}
	}
	f.readAll(t)

	// A journal whose index was never published rolls back: the stray tar
	// goes and no original is touched.
	g := newPackFixture(t, 2, 0)
	classDir := filepath.Join(g.home, PackRootRel, "artifacts")
	if err := os.MkdirAll(classDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"2026-01-01-001" + packJournalSuffix, "2026-01-01-001" + packTarSuffix, ".2026-01-01-001.tar.tmp-9"} {
		if err := os.WriteFile(filepath.Join(classDir, name), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	report = g.pack(t, false)
	if len(report.Recovered) != 1 || !strings.HasSuffix(report.Recovered[0], "rollback") || report.Packed != 2 {
		t.Fatalf("rollback run = %+v", report)
	}
	for _, name := range []string{"2026-01-01-001" + packTarSuffix, ".2026-01-01-001.tar.tmp-9"} {
		if _, err := os.Lstat(filepath.Join(classDir, name)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("rollback kept %s: %v", name, err)
		}
	}
	g.readAll(t)
}

func TestPackBackupRestoreRoundTripDropsEntryCount(t *testing.T) {
	// Enough files that the lookup shards (at most 256) do not dominate.
	f := newPackFixture(t, 300, 2)
	before := filepath.Join(t.TempDir(), "before.tar.gz")
	reportBefore, err := BackupWithFormat(f.home, before, ArchiveFormatStreamedV2, f.now)
	if err != nil {
		t.Fatal(err)
	}
	pack := f.pack(t, false)
	after := filepath.Join(t.TempDir(), "after.tar.gz")
	reportAfter, err := BackupWithFormat(f.home, after, ArchiveFormatStreamedV2, f.now)
	if err != nil {
		t.Fatal(err)
	}
	// The run removes 300 loose files and adds its bundle, index, lookup and
	// lock files plus one receipt line file.
	packFiles := pack.PackFilesAfter - pack.PackFilesBefore
	walked := 0
	_ = filepath.WalkDir(filepath.Join(f.home, PackRootRel), func(_ string, d fs.DirEntry, _ error) error {
		if d != nil && !d.IsDir() {
			walked++
		}
		return nil
	})
	if walked != packFiles {
		t.Fatalf("report counts %d pack files, the pack dir holds %d", packFiles, walked)
	}
	if want := reportBefore.Files - 300 + packFiles + 1; reportAfter.Files != want {
		t.Fatalf("backup entries %d -> %d, want %d (packed 300, added %d pack files and the receipt)", reportBefore.Files, reportAfter.Files, want, packFiles)
	}
	if reportAfter.Files >= reportBefore.Files-100 {
		t.Fatalf("backup entries %d -> %d: packing did not cut the count", reportBefore.Files, reportAfter.Files)
	}
	if verify, err := VerifyArchive(after); err != nil || !verify.OK {
		t.Fatalf("verify = %+v, %v", verify, err)
	}
	restored := filepath.Join(filepath.Dir(f.home), "restored")
	if _, err := RestoreArchive(after, restored, f.now); err != nil {
		t.Fatal(err)
	}
	r := &packFixture{home: restored, now: f.now, body: f.body}
	r.store, err = NewArtifactStore(restored)
	if err != nil {
		t.Fatal(err)
	}
	r.readAll(t)
}

func TestPackMemoryCandidateArchiveWaitsAfterMoveAndRestoreRefusesPacked(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	homePath := filepath.Join(base, "home")
	if err := Init(homePath, "test", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(homePath, filepath.FromSlash(OperationalArchiveFilesRel), "inbox", "memory-candidates")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"id":"cand_fixture"}`)
	name := filepath.Join(dir, "cand_fixture.json")
	if err := os.WriteFile(name, body, 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-100 * 24 * time.Hour)
	if err := os.Chtimes(name, old, old); err != nil {
		t.Fatal(err)
	}
	// Just moved in (inode change time is now): an old mtime alone is not old.
	report, err := PackStore(homePath, PackOptions{ClassID: "memory-candidate-archive", OlderThan: 30 * 24 * time.Hour, Now: time.Now().UTC().Add(10 * 24 * time.Hour)})
	if err != nil || report.Packed != 0 || report.SkippedRecent != 1 {
		t.Fatalf("fresh move packed: %+v, %v", report, err)
	}
	report, err = PackStore(homePath, PackOptions{ClassID: "memory-candidate-archive", OlderThan: 30 * 24 * time.Hour, Now: time.Now().UTC().Add(40 * 24 * time.Hour)})
	if err != nil || report.Packed != 1 {
		t.Fatalf("aged archive not packed: %+v, %v", report, err)
	}
	rel := OperationalArchiveFilesRel + "/inbox/memory-candidates/cand_fixture.json"
	if got, err := ReadStoreFile(homePath, rel); err != nil || !bytes.Equal(got, body) {
		t.Fatalf("packed candidate = %q, %v", got, err)
	}
	entry := OperationalArchiveEntry{ID: "oparch_fixture", Operation: "archived", OriginalPath: "inbox/memory-candidates/cand_fixture.json", ArchivePath: rel, Size: int64(len(body))}
	if _, err := planOperationalRestoreMoves(homePath, []OperationalArchiveEntry{entry}, time.Now()); err == nil || !strings.Contains(err.Error(), "packed history is read-only") {
		t.Fatalf("restore of packed entry = %v, want read-only refusal", err)
	}
}

func TestRetentionPackCLIDryRunAndFloor(t *testing.T) {
	f := newPackFixture(t, 1, 0)
	var out, errOut bytes.Buffer
	if code := RetentionPackCLI([]string{"--class", "artifacts", "--home", f.home}, &out, &errOut); code != 0 {
		t.Fatalf("dry run exit %d: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "dry-run: true") || !strings.Contains(out.String(), "store entries:") {
		t.Fatalf("dry run output:\n%s", out.String())
	}
	if _, err := os.Lstat(f.path(t, f.old[0])); err != nil {
		t.Fatalf("dry run removed an artifact: %v", err)
	}
	out.Reset()
	errOut.Reset()
	if code := RetentionPackCLI([]string{"--class", "artifacts", "--older-than", "1d", "--home", f.home, "--yes"}, &out, &errOut); code == 0 || !strings.Contains(errOut.String(), "age floor") {
		t.Fatalf("below-floor exit %d: %s", code, errOut.String())
	}
}

// A bulk metadata change (a permission repair) moves every inode change time
// but changes no artifact: content-addressed files are never moved in, so
// their age is the content age alone.
func TestPackArtifactsIgnoreInodeChangeTime(t *testing.T) {
	f := newPackFixture(t, 3, 0)
	for _, ref := range f.old {
		if err := os.Chmod(f.path(t, ref), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	// The run clock is 10 days ahead: the chmod is well inside the floor.
	f.now = time.Now().UTC().Add(10 * 24 * time.Hour)
	for _, ref := range f.old {
		old := f.now.Add(-40 * 24 * time.Hour)
		if err := os.Chtimes(f.path(t, ref), old, old); err != nil {
			t.Fatal(err)
		}
	}
	if report := f.pack(t, true); report.Eligible != 3 || report.SkippedRecent != 0 {
		t.Fatalf("plan = %+v, want all 3 old artifacts eligible", report)
	}
}

func TestPackAbsorbsLooseCopyOfPackedBytes(t *testing.T) {
	f := newPackFixture(t, 3, 0)
	f.pack(t, false)
	class, _ := PackClassByID("artifacts")
	relOf := func(ref string) string {
		rel, err := filepath.Rel(f.home, f.path(t, ref))
		if err != nil {
			t.Fatal(err)
		}
		return filepath.ToSlash(rel)
	}
	recreate := func(ref string) packLocation {
		loc, packed, err := lookupPacked(f.home, class, relOf(ref))
		if err != nil || !packed {
			t.Fatalf("lookup %s = %+v, %v, %v", ref, loc, packed, err)
		}
		if err := os.WriteFile(f.path(t, ref), f.body[ref], 0o644); err != nil {
			t.Fatal(err)
		}
		old := f.now.Add(-40 * 24 * time.Hour)
		if err := os.Chtimes(f.path(t, ref), old, old); err != nil {
			t.Fatal(err)
		}
		return loc
	}
	settled := func(ref string, prior packLocation) {
		if _, err := os.Lstat(f.path(t, ref)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("loose copy of %s kept: %v", ref, err)
		}
		loc, packed, err := lookupPacked(f.home, class, relOf(ref))
		if err != nil || !packed || loc != prior {
			t.Fatalf("lookup %s = %+v, %v, %v; want %+v", ref, loc, packed, err, prior)
		}
	}

	first := f.old[0]
	prior := recreate(first)
	if report := f.pack(t, false); report.Packed != 1 {
		t.Fatalf("pack with a loose copy of packed bytes = %+v", report)
	}
	settled(first, prior)
	f.readAll(t)

	second := f.old[1]
	prior = recreate(second)
	crash := errors.New("simulated crash after index")
	packTestHookAfterIndex = func(string) error { return crash }
	_, err := PackStore(f.home, PackOptions{ClassID: "artifacts", OlderThan: 30 * 24 * time.Hour, Now: f.now})
	packTestHookAfterIndex = func(string) error { return nil }
	if !errors.Is(err, crash) {
		t.Fatalf("crashed run = %v", err)
	}
	report := f.pack(t, false)
	if len(report.Recovered) != 1 || !strings.HasSuffix(report.Recovered[0], "rollforward") {
		t.Fatalf("recovery = %v", report.Recovered)
	}
	settled(second, prior)
	f.readAll(t)

	third := f.old[2]
	recreate(third)
	if err := os.WriteFile(f.path(t, third), []byte("different bytes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := f.now.Add(-40 * 24 * time.Hour)
	if err := os.Chtimes(f.path(t, third), old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := PackStore(f.home, PackOptions{ClassID: "artifacts", OlderThan: 30 * 24 * time.Hour, Now: f.now}); err == nil {
		t.Fatal("pack with different loose bytes succeeded, want refusal")
	}
	if _, err := os.Lstat(f.path(t, third)); err != nil {
		t.Fatalf("refused pack removed the differing loose file: %v", err)
	}
}

func TestPackShardCacheDetectsReplacementWithSameSizeAndTime(t *testing.T) {
	dir := t.TempDir()
	shard := packShardPath(dir, "ab")
	if err := os.MkdirAll(filepath.Dir(shard), 0o700); err != nil {
		t.Fatal(err)
	}
	stamp := time.Date(2023, 11, 14, 22, 13, 20, 0, time.UTC)
	for _, bundle := range []string{"2026-01-01-001", "2026-01-01-002"} {
		want := packLocation{Bundle: bundle, Offset: 512, Size: 1, SHA256: strings.Repeat("a", 64)}
		data := formatPackShard(map[string]packLocation{"file": want})
		if err := writeFileSynced(filepath.Dir(shard), filepath.Base(shard), data, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(shard, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		rows, err := loadPackShard(shard)
		if err != nil || rows["file"] != want {
			t.Fatalf("read bundle %s, want %s: %v", rows["file"].Bundle, bundle, err)
		}
	}
}
