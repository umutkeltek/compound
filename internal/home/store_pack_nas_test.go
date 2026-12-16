package home

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func useFixtureDisks(t *testing.T) {
	t.Helper()
	saved := separatePackDisks
	separatePackDisks = func(a, b uint64) bool { return true }
	t.Cleanup(func() { separatePackDisks = saved })
}

func nasFixture(t *testing.T) (*packFixture, string, string, string) {
	t.Helper()
	lowerHomeMargin(t)
	useFixtureDisks(t)
	f := newPackFixture(t, 0, 0)
	cold := setColdRoot(t, f.home)
	nas, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nas, ColdRootMarkerName), []byte(f.home+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(HomeConfigPath(f.home), []byte("cold_root: "+cold+"\npack_nas_root: "+nas+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ref := f.putAged(t, []byte("move me"), 91*24*time.Hour)
	f.putAged(t, []byte("keep today minus thirty"), 90*24*time.Hour)
	f.putAged(t, []byte("keep recent"), 72*24*time.Hour)
	if r := f.pack(t, false); r.Packed != 3 {
		t.Fatalf("pack = %+v", r)
	}
	return f, cold, nas, ref
}

func nasCLI(t *testing.T, home string, args ...string) RelocateReport {
	t.Helper()
	var out, diag bytes.Buffer
	if rc := RetentionPackCLI(append([]string{"--home", home, "--class", "artifacts", "--json"}, args...), &out, &diag); rc != 0 {
		t.Fatalf("%v exit %d: %s", args, rc, diag.String())
	}
	var report RelocateReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.NASMinDays != 0 && !bytes.Contains(out.Bytes(), []byte(`"nas_min_days"`)) {
		t.Fatalf("missing NAS age in %s", out.String())
	}
	return report
}

func TestNASBundleRoundTrip(t *testing.T) {
	f, cold, nas, ref := nasFixture(t)
	class := mustPackClass(t, "artifacts")
	workDir, nasDir := coldPackClassDir(cold, class), coldPackClassDir(nas, class)
	names := tarsIn(t, workDir)
	plan := nasCLI(t, f.home, "--to-nas")
	if !plan.DryRun || plan.Candidates != 1 || len(plan.Moved) != 1 || plan.Moved[0].Bundle != names[0] || len(tarsIn(t, workDir)) != 3 || len(tarsIn(t, nasDir)) != 0 {
		t.Fatalf("wrong day cutoff or dry run wrote: %+v, names %v", plan, names)
	}
	b := names[0]
	src := filepath.Join(workDir, b+packTarSuffix)
	want, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	moved := nasCLI(t, f.home, "--to-nas", "--bundle", b, "--yes")
	if len(moved.Moved) != 1 || !strings.Contains(moved.Moved[0].Undo, "--from-nas") || len(tarsIn(t, workDir)) != 2 {
		t.Fatalf("move = %+v", moved)
	}
	path, err := packBundlePath(f.home, class, b)
	if err != nil || path != filepath.Join(nasDir, b+packTarSuffix) {
		t.Fatalf("resolved %q, %v", path, err)
	}
	list, err := archiveBlobSources(f.home, []archiveBlobRef{{Path: PackRootRel + "/" + class.ID + "/" + b + packTarSuffix, SHA256: moved.Moved[0].SHA256, Size: moved.Moved[0].Bytes}})
	if err != nil || !strings.HasSuffix(string(list), " "+path+"\n") {
		t.Fatalf("backup source %q, %v", list, err)
	}
	f.readAll(t)
	if err := os.Rename(nas, nas+".away"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Get(ref); !IsColdRootMissing(err) || errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("offline NAS read = %v", err)
	}
	if err := os.Rename(nas+".away", nas); err != nil {
		t.Fatal(err)
	}
	restored := nasCLI(t, f.home, "--from-nas", "--bundle", b, "--yes")
	if data, err := os.ReadFile(src); err != nil || !bytes.Equal(data, want) || len(restored.Moved) != 1 {
		t.Fatalf("restore %+v, %v", restored, err)
	}
	f.readAll(t)
	nasCLI(t, f.home, "--to-nas", "--yes")
	nasCLI(t, f.home, "--from-cold", "--bundle", b, "--yes")
	if data, err := os.ReadFile(filepath.Join(packClassDir(f.home, class), b+packTarSuffix)); err != nil || !bytes.Equal(data, want) {
		t.Fatalf("original undo lost the NAS tar: %v", err)
	}
	f.readAll(t)
}

func TestNASCopyCheckAndFailureGuards(t *testing.T) {
	f, cold, nas, ref := nasFixture(t)
	class := mustPackClass(t, "artifacts")
	workDir, nasDir := coldPackClassDir(cold, class), coldPackClassDir(nas, class)
	homeDir := packClassDir(f.home, class)
	b := tarsIn(t, workDir)[0]
	src := filepath.Join(workDir, b+packTarSuffix)
	dst := filepath.Join(nasDir, b+packTarSuffix)
	pointer := filepath.Join(homeDir, b+nasPointerSuffix)
	original, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	refuse := func() {
		t.Helper()
		if _, err := RelocatePackBundles(f.home, RelocateOptions{ClassID: class.ID, ToNAS: true}); err == nil {
			t.Fatal("unsafe NAS move succeeded")
		}
		if got, err := os.ReadFile(src); err != nil || !bytes.Equal(got, original) {
			t.Fatalf("lost original: %v", err)
		}
		if _, err := os.Lstat(pointer); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("unexpected pointer: %v", err)
		}
	}
	unlock, err := lockPackClass(homeDir)
	if err != nil {
		t.Fatal(err)
	}
	refuse()
	unlock()
	journal := filepath.Join(homeDir, b+packJournalSuffix)
	if err := os.WriteFile(journal, nil, 0600); err != nil {
		t.Fatal(err)
	}
	refuse()
	if err := os.Rename(journal, journal+".old"); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(nas, ColdRootMarkerName)
	if err := os.WriteFile(marker, []byte(t.TempDir()), 0600); err != nil {
		t.Fatal(err)
	}
	refuse()
	if err := os.WriteFile(marker, []byte(f.home), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(nasDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(src, dst); err != nil {
		t.Fatal(err)
	}
	refuse()
	if err := os.Rename(dst, dst+".link"); err != nil {
		t.Fatal(err)
	}
	bad := bytes.Clone(original)
	bad[0] ^= 1
	if err := os.WriteFile(dst, bad, 0600); err != nil {
		t.Fatal(err)
	}
	refuse()
	if err := os.Rename(dst, dst+".bad"); err != nil {
		t.Fatal(err)
	}
	check := nasCLI(t, f.home, "--check-nas", "--yes")
	if check.Checked == nil || check.Checked.Bundle != b || len(check.Moved) > 0 || len(tarsIn(t, workDir)) != 3 {
		t.Fatalf("restore rehearsal: %+v", check)
	}
	if _, err := os.Lstat(pointer); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("rehearsal left pointer: %v", err)
	}
	if err := os.WriteFile(src, bad, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := RelocatePackBundles(f.home, RelocateOptions{ClassID: class.ID, ToNAS: true}); err == nil {
		t.Fatal("stale source accepted on retry")
	}
	if got, err := os.ReadFile(src); err != nil || !bytes.Equal(got, bad) {
		t.Fatalf("changed source lost: %v", err)
	}
	if err := os.WriteFile(src, original, 0600); err != nil {
		t.Fatal(err)
	}
	nasCLI(t, f.home, "--to-nas", "--yes")
	var phases []string
	for _, rec := range packReceiptActions(t, f.home) {
		if rec.Action == "relocate-nas" && rec.Bundle == b && rec.From == src && rec.To == dst && rec.SHA256 == check.Checked.SHA256 && strings.Contains(rec.Undo, "--from-nas") {
			phases = append(phases, rec.Phase)
		}
	}
	if strings.Join(phases, ",") != "copied,committed" {
		t.Fatalf("receipts: %v", phases)
	}
	if err := os.WriteFile(dst, bad, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := RelocatePackBundles(f.home, RelocateOptions{ClassID: class.ID, FromNAS: true}); err == nil {
		t.Fatal("bad NAS copy restored")
	}
	if _, err := os.Lstat(src); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("corrupt restore published: %v", err)
	}
	if err := os.WriteFile(dst, original, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pointer, []byte("../../other"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Get(ref); err == nil || errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("bad pointer read: %v", err)
	}
}

func TestNASPrivateBundle(t *testing.T) {
	lowerHomeMargin(t)
	useFixtureDisks(t)
	f := newPrivatePackFixture(t, 0, 0)
	f.putAged(t, []byte("private bundle"), 100*24*time.Hour)
	cold := setColdRoot(t, f.home)
	nas, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nas, ColdRootMarkerName), []byte(f.home), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(HomeConfigPath(f.home), []byte("cold_root: "+cold+"\npack_nas_root: "+nas+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	id := "private-artifacts"
	if _, err := PackStore(f.home, PackOptions{ClassID: id, Now: f.now}); err != nil {
		t.Fatal(err)
	}
	moved, err := RelocatePackBundles(f.home, RelocateOptions{ClassID: id, ToNAS: true})
	if err != nil || len(moved.Moved) != 1 {
		t.Fatalf("private move: %+v %v", moved, err)
	}
	mustPrivateMode(t, moved.To, 0700)
	mustPrivateMode(t, filepath.Join(moved.To, moved.Moved[0].Bundle+packTarSuffix), 0600)
	f.readAll(t, "NAS")
	if _, err := RelocatePackBundles(f.home, RelocateOptions{ClassID: id, FromNAS: true}); err != nil {
		t.Fatal(err)
	}
	f.readAll(t, "restored")
}

func TestNASUnavailableBulkUndo(t *testing.T) {
	f, cold, nas, _ := nasFixture(t)
	b := nasCLI(t, f.home, "--to-nas", "--yes").Moved[0].Bundle
	if err := os.Rename(nas, nas+".away"); err != nil {
		t.Fatal(err)
	}
	if _, err := RelocatePackBundles(f.home, RelocateOptions{ClassID: "artifacts", Bundles: []string{b}}); !IsColdRootMissing(err) {
		t.Fatalf("named offline bundle: %v", err)
	}
	report := nasCLI(t, f.home, "--from-cold", "--yes")
	if len(report.SkippedNAS) != 1 || report.SkippedNAS[0] != b || len(report.Moved) != 2 || len(tarsIn(t, coldPackClassDir(cold, mustPackClass(t, "artifacts")))) != 0 {
		t.Fatalf("bulk restore: %+v", report)
	}
}

func TestNASRejectsColdDisk(t *testing.T) {
	f := newPackFixture(t, 0, 0)
	cold := setColdRoot(t, f.home)
	nas, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nas, ColdRootMarkerName), []byte(f.home), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(HomeConfigPath(f.home), []byte("cold_root: "+cold+"\npack_nas_root: "+nas+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := RelocatePackBundles(f.home, RelocateOptions{ClassID: "artifacts", ToNAS: true}); err == nil || !strings.Contains(err.Error(), "different disks") {
		t.Fatalf("same disk accepted: %v", err)
	}
}

func TestNASDay(t *testing.T) {
	now := time.Date(2026, 12, 16, 23, 59, 59, 0, time.UTC)
	for _, name := range []string{"2026-11-16-001", "2026-11-17-001", "2026-10-32-002", "2026-01-01-1x2", "2026-01-01", "other"} {
		if nasBundleOldEnough(name, now, 30) {
			t.Fatalf("invalid or recent day accepted: %s", name)
		}
	}
	if !nasBundleOldEnough("2026-11-15-001", now, 30) {
		t.Fatal("eligible day skipped")
	}
}

func TestNASAgeFloor(t *testing.T) {
	f, cold, nas, _ := nasFixture(t)
	for _, age := range []int{29, 3, 2, 1} {
		f.putAged(t, []byte{byte(age)}, time.Duration(60+age)*24*time.Hour)
	}
	if r := f.pack(t, false); r.Packed != 4 {
		t.Fatalf("pack = %+v", r)
	}
	class := mustPackClass(t, "artifacts")
	workDir := coldPackClassDir(cold, class)
	names := tarsIn(t, workDir)
	b := names[len(names)-3]
	src := filepath.Join(workDir, b+packTarSuffix)
	want, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("default", func(t *testing.T) {
		r := nasCLI(t, f.home, "--to-nas")
		if len(r.Moved) != 1 || r.Moved[0].Bundle != names[0] || r.NASMinDays != 30 {
			t.Fatalf("default plan: %+v", r)
		}
	})
	t.Run("invalid", func(t *testing.T) {
		before := packReceiptActions(t, f.home)
		for _, days := range []int{-1, 1, 31} {
			if _, err := RelocatePackBundles(f.home, RelocateOptions{ClassID: class.ID, ToNAS: true, NASMinDays: days}); err == nil {
				t.Fatalf("accepted NAS floor %d", days)
			}
		}
		for _, raw := range []string{"1d", "0d", "36h", "48h", "31d", "2.5d", "-2d", "2", ""} {
			var out, diag bytes.Buffer
			args := []string{"--home", f.home, "--class", class.ID, "--to-nas", "--yes", "--nas-older-than", raw}
			if rc := RetentionPackCLI(args, &out, &diag); rc != 2 || !strings.Contains(diag.String(), "2d") {
				t.Errorf("age %q exit %d: %s", raw, rc, diag.String())
			}
		}
		for _, dir := range []string{"--from-nas", "--from-cold", "--to-cold", "--yes"} {
			var out, diag bytes.Buffer
			if rc := RetentionPackCLI([]string{"--home", f.home, "--class", class.ID, dir, "--nas-older-than", "2d"}, &out, &diag); rc != 2 {
				t.Errorf("%s exit %d: %s", dir, rc, diag.String())
			}
		}
		if len(packReceiptActions(t, f.home)) != len(before) || len(tarsIn(t, workDir)) != len(names) || len(tarsIn(t, coldPackClassDir(nas, class))) != 0 {
			t.Fatal("invalid age wrote to disk")
		}
	})
	t.Run("pressure", func(t *testing.T) {
		plan := nasCLI(t, f.home, "--to-nas", "--nas-older-than", "2d")
		if plan.NASMinDays != 2 || len(plan.Moved) != len(names)-2 || plan.Moved[len(plan.Moved)-1].Bundle != b {
			t.Fatalf("pressure plan: %+v", plan)
		}
		if r := nasCLI(t, f.home, "--to-nas", "--nas-older-than", "30d"); len(r.Moved) != 1 || r.NASMinDays != 30 {
			t.Fatalf("30d plan: %+v", r)
		}
		check := nasCLI(t, f.home, "--check-nas", "--nas-older-than", "2d", "--bundle", b, "--yes")
		if check.Checked == nil || check.Checked.Bundle != b || check.NASMinDays != 2 {
			t.Fatalf("check = %+v", check)
		}
		moved := nasCLI(t, f.home, "--to-nas", "--nas-older-than", "2d", "--bundle", b, "--yes")
		if moved.NASMinDays != 2 || len(moved.Moved) != 1 || !strings.Contains(moved.Moved[0].Undo, "--from-nas") {
			t.Fatalf("move = %+v", moved)
		}
		var phases []string
		for _, rec := range packReceiptActions(t, f.home) {
			if rec.Bundle == b && rec.Action == "relocate-nas" && rec.NASMinDays == 2 {
				phases = append(phases, rec.Phase)
			}
		}
		if strings.Join(phases, ",") != "copied,committed" {
			t.Fatalf("age receipts: %v", phases)
		}
		if _, err := os.Lstat(src); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("cold copy still present: %v", err)
		}
		f.readAll(t)
		nasCLI(t, f.home, "--from-nas", "--bundle", b, "--yes")
		if data, err := os.ReadFile(src); err != nil || !bytes.Equal(data, want) {
			t.Fatalf("restore differs: %v", err)
		}
		f.readAll(t)
	})
}
