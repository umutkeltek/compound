package home

import (
	"bufio"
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

func setColdRoot(t *testing.T, homePath string) string {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "cold")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ColdRootMarkerName), []byte(homePath+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeColdRootConfig(t, homePath, root)
	return root
}

func writeColdRootConfig(t *testing.T, homePath, root string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(HomeConfigPath(homePath)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(HomeConfigPath(homePath), []byte("cold_root: "+root+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func tarsIn(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), packTarSuffix) && !strings.HasPrefix(e.Name(), ".") {
			out = append(out, strings.TrimSuffix(e.Name(), packTarSuffix))
		}
	}
	return out
}

func (f *packFixture) putAged(t *testing.T, body []byte, age time.Duration) string {
	t.Helper()
	ref, err := f.store.Put(body)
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

func packReceiptActions(t *testing.T, homePath string) []packReceipt {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(homePath, filepath.FromSlash(PackReceiptRel)))
	if err != nil {
		t.Fatal(err)
	}
	var out []packReceipt
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		var r packReceipt
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func TestColdRootPackWritesTarsThereFromSevenDaysAndNoneInTheHome(t *testing.T) {
	f := newPackFixture(t, 0, 0)
	week := f.putAged(t, []byte("ten days old"), 10*24*time.Hour)
	fresh := f.putAged(t, []byte("three days old"), 3*24*time.Hour)
	report, err := PackStore(f.home, PackOptions{ClassID: "artifacts", Now: f.now})
	if err != nil {
		t.Fatal(err)
	}
	if report.Packed != 0 || report.OlderThan != (30*24*time.Hour).String() || report.TarDir != "" {
		t.Fatalf("no cold root: report = %+v, want nothing packed at the 30-day floor", report)
	}
	root := setColdRoot(t, f.home)
	report, err = PackStore(f.home, PackOptions{ClassID: "artifacts", Now: f.now})
	if err != nil {
		t.Fatal(err)
	}
	coldDir := filepath.Join(root, "archives", "packs", "artifacts")
	if report.Packed != 1 || report.OlderThan != (7*24*time.Hour).String() || report.TarDir != coldDir {
		t.Fatalf("cold root: report = %+v, want the 10-day file packed to %s", report, coldDir)
	}
	if got := tarsIn(t, packClassDir(f.home, mustPackClass(t, "artifacts"))); len(got) != 0 {
		t.Fatalf("bundle tars written in the home: %v", got)
	}
	if got := tarsIn(t, coldDir); len(got) != 1 {
		t.Fatalf("cold root tars = %v, want 1", got)
	}
	if _, err := os.Lstat(f.path(t, week)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("packed file still loose: %v", err)
	}
	if _, err := os.Lstat(f.path(t, fresh)); err != nil {
		t.Fatalf("3-day file was packed: %v", err)
	}
	f.readAll(t)
	if _, err := PackStore(f.home, PackOptions{ClassID: "artifacts", OlderThan: 2 * 24 * time.Hour, Now: f.now}); err == nil || !strings.Contains(err.Error(), "age floor") {
		t.Fatalf("2-day pack = %v, want an age-floor refusal", err)
	}
}

func mustPackClass(t *testing.T, id string) PackClass {
	t.Helper()
	class, ok := PackClassByID(id)
	if !ok {
		t.Fatalf("no class %s", id)
	}
	return class
}

func TestColdRootMissingReadFailsClearlyAndNewCopiesStayInTheHome(t *testing.T) {
	f := newPackFixture(t, 3, 1)
	root := setColdRoot(t, f.home)
	if r := f.pack(t, false); r.Packed != 3 || r.TarDir == "" {
		t.Fatalf("pack = %+v", r)
	}
	away := root + ".unmounted"
	if err := os.Rename(root, away); err != nil {
		t.Fatal(err)
	}
	reader, err := OpenArtifactReader(f.home)
	if err != nil {
		t.Fatal(err)
	}
	old := f.old[0]
	for name, read := range map[string]func() error{
		"store.Get":  func() error { _, err := f.store.Get(old); return err },
		"reader.Get": func() error { _, err := reader.Get(old); return err },
		"Verify":     func() error { _, err := f.store.Verify(old); return err },
	} {
		err := read()
		if !IsColdRootMissing(err) || errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), "is its disk mounted?") {
			t.Fatalf("%s(old copy) with the cold root gone = %v, want a clear cold-root error", name, err)
		}
	}
	if got, err := f.store.Get(f.fresh[0]); err != nil || !bytes.Equal(got, f.body[f.fresh[0]]) {
		t.Fatalf("loose copy unreadable while the cold root is gone: %v", err)
	}
	newBody := []byte("written while the far disk is away")
	ref, err := f.store.Put(newBody)
	if err != nil {
		t.Fatalf("new Put with the cold root gone: %v", err)
	}
	if got, err := os.ReadFile(f.path(t, ref)); err != nil || !bytes.Equal(got, newBody) {
		t.Fatalf("new copy not stored in the home: %v", err)
	}
	if again, err := f.store.Put(f.body[old]); err != nil || again != old {
		t.Fatalf("re-Put of a packed copy = %s, %v", again, err)
	}
	if _, err := os.Lstat(f.path(t, old)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("re-Put wrote a second, loose copy: %v", err)
	}
	src := filepath.Join(t.TempDir(), "same")
	if err := os.WriteFile(src, f.body[old], 0o644); err != nil {
		t.Fatal(err)
	}
	if got, n, err := f.store.PutFileExpected(src, old); err != nil || got != old || n != int64(len(f.body[old])) {
		t.Fatalf("PutFileExpected of a packed copy = %s, %d, %v", got, n, err)
	}
	if _, err := PackStore(f.home, PackOptions{ClassID: "artifacts", Now: f.now}); !IsColdRootMissing(err) {
		t.Fatalf("pack with the cold root gone = %v, want a refusal", err)
	}
	if got := tarsIn(t, packClassDir(f.home, mustPackClass(t, "artifacts"))); len(got) != 0 {
		t.Fatalf("a bundle landed in the home while the cold root was gone: %v", got)
	}
	if err := os.Rename(away, root); err != nil {
		t.Fatal(err)
	}
	f.body[ref] = newBody
	f.readAll(t)
}

func TestColdRootWithoutMarkerIsNeverWrittenTo(t *testing.T) {
	f := newPackFixture(t, 2, 0)
	root := filepath.Join(t.TempDir(), "empty-mount-point")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	writeColdRootConfig(t, f.home, root)
	if _, err := PackStore(f.home, PackOptions{ClassID: "artifacts", OlderThan: 30 * 24 * time.Hour, Now: f.now}); !IsColdRootMissing(err) {
		t.Fatalf("pack under a root with no marker = %v", err)
	}
	if _, err := RelocatePackBundles(f.home, RelocateOptions{ClassID: "artifacts", ToCold: true}); !IsColdRootMissing(err) {
		t.Fatalf("move under a root with no marker = %v", err)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		t.Fatalf("something was written under a root with no marker: %v", entries)
	}
	for _, bad := range []string{"relative/cold", f.home, filepath.Join(f.home, "cold")} {
		writeColdRootConfig(t, f.home, bad)
		if _, err := HomeColdRoot(f.home); err == nil {
			t.Fatalf("cold_root %q accepted", bad)
		}
	}
}

func lowerHomeMargin(t *testing.T) {
	t.Helper()
	saved := relocateHomeMarginBytes
	relocateHomeMarginBytes = 0
	t.Cleanup(func() { relocateHomeMarginBytes = saved })
}

func TestRelocateMovesTarsToTheColdRootAndBackWithReceipts(t *testing.T) {
	lowerHomeMargin(t)
	f := newPackFixture(t, 6, 0)
	f.pack(t, false)
	class := mustPackClass(t, "artifacts")
	homeDir := packClassDir(f.home, class)
	bundles := tarsIn(t, homeDir)
	if len(bundles) != 3 {
		t.Fatalf("bundles = %v", bundles)
	}
	if _, err := RelocatePackBundles(f.home, RelocateOptions{ClassID: "artifacts", ToCold: true}); err == nil || !strings.Contains(err.Error(), "no cold_root") {
		t.Fatalf("move with no cold root = %v", err)
	}
	root := setColdRoot(t, f.home)
	coldDir := coldPackClassDir(root, class)
	plan, err := RelocatePackBundles(f.home, RelocateOptions{ClassID: "artifacts", ToCold: true, DryRun: true})
	if err != nil || plan.Candidates != 3 || len(plan.Moved) != 3 || plan.CandidateBytes <= 0 {
		t.Fatalf("dry run = %+v, %v", plan, err)
	}
	if got := tarsIn(t, homeDir); len(got) != 3 || len(tarsIn(t, coldDir)) != 0 {
		t.Fatalf("dry run moved something")
	}
	one, err := RelocatePackBundles(f.home, RelocateOptions{ClassID: "artifacts", ToCold: true, Limit: 1})
	if err != nil || len(one.Moved) != 1 || one.Candidates != 3 {
		t.Fatalf("limit 1 = %+v, %v", one, err)
	}
	if len(tarsIn(t, homeDir)) != 2 || len(tarsIn(t, coldDir)) != 1 {
		t.Fatalf("after limit 1: home %v, cold %v", tarsIn(t, homeDir), tarsIn(t, coldDir))
	}
	index, err := readPackIndex(homeDir, one.Moved[0].Bundle)
	if err != nil {
		t.Fatal(err)
	}
	if sum, size, err := fileSHA256(filepath.Join(coldDir, one.Moved[0].Bundle+packTarSuffix)); err != nil || sum != index.BundleSHA256 || size != index.BundleBytes {
		t.Fatalf("moved tar = %s %d %v, index %s %d", sum, size, err, index.BundleSHA256, index.BundleBytes)
	}
	f.readAll(t)
	stranded := tarsIn(t, homeDir)[0]
	data, err := os.ReadFile(filepath.Join(homeDir, stranded+packTarSuffix))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(coldDir, stranded+packTarSuffix), data, 0o600); err != nil {
		t.Fatal(err)
	}
	rest, err := RelocatePackBundles(f.home, RelocateOptions{ClassID: "artifacts", ToCold: true})
	if err != nil || len(rest.Moved) != 2 {
		t.Fatalf("rest = %+v, %v", rest, err)
	}
	if len(tarsIn(t, homeDir)) != 0 || len(tarsIn(t, coldDir)) != 3 {
		t.Fatalf("after all: home %v, cold %v", tarsIn(t, homeDir), tarsIn(t, coldDir))
	}
	f.readAll(t)
	back, err := RelocatePackBundles(f.home, RelocateOptions{ClassID: "artifacts", Limit: 1})
	if err != nil || len(back.Moved) != 1 || back.Direction != "to-home" {
		t.Fatalf("undo = %+v, %v", back, err)
	}
	if len(tarsIn(t, homeDir)) != 1 || len(tarsIn(t, coldDir)) != 2 {
		t.Fatalf("after undo: home %v, cold %v", tarsIn(t, homeDir), tarsIn(t, coldDir))
	}
	f.readAll(t)
	victim := tarsIn(t, coldDir)[0]
	if err := os.WriteFile(filepath.Join(homeDir, victim+packTarSuffix), []byte("not the bundle"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := RelocatePackBundles(f.home, RelocateOptions{ClassID: "artifacts", Limit: 1}); err == nil || !strings.Contains(err.Error(), "left both for review") {
		t.Fatalf("move onto a wrong copy = %v", err)
	}
	if _, err := os.Lstat(filepath.Join(coldDir, victim+packTarSuffix)); err != nil {
		t.Fatalf("the good copy was removed: %v", err)
	}
	moves := map[string]int{}
	for _, r := range packReceiptActions(t, f.home) {
		if strings.HasPrefix(r.Action, "relocate-") {
			if len(r.SHA256) != 64 || r.Bytes <= 0 || !strings.Contains(r.Undo, "--bundle "+r.Bundle) {
				t.Fatalf("receipt %+v", r)
			}
			if r.Phase == "committed" {
				moves[r.Action]++
			}
		}
	}
	if moves["relocate-cold"] != 3 || moves["relocate-home"] != 1 {
		t.Fatalf("receipts = %v, want 3 relocate-cold and 1 relocate-home", moves)
	}
}

func TestRetentionPackCLIMovesWithLimitAndRefusesMixedFlags(t *testing.T) {
	f := newPackFixture(t, 6, 0)
	f.pack(t, false)
	setColdRoot(t, f.home)
	for _, args := range [][]string{
		{"--to-cold", "--from-cold"},
		{"--to-cold", "--older-than", "30d"},
		{"--limit", "1"},
		{"--to-cold", "--limit", "0"},
	} {
		var out, errOut bytes.Buffer
		if code := RetentionPackCLI(append([]string{"--class", "artifacts", "--home", f.home}, args...), &out, &errOut); code == 0 {
			t.Fatalf("%v accepted", args)
		}
	}
	var out, errOut bytes.Buffer
	if code := RetentionPackCLI([]string{"--class", "artifacts", "--home", f.home, "--to-cold", "--limit", "1", "--json"}, &out, &errOut); code != 0 {
		t.Fatalf("dry run exit %d: %s", code, errOut.String())
	}
	var plan RelocateReport
	if err := json.Unmarshal(out.Bytes(), &plan); err != nil || !plan.DryRun || len(plan.Moved) != 1 || plan.Candidates != 3 {
		t.Fatalf("dry run = %+v, %v\n%s", plan, err, out.String())
	}
	homeDir := packClassDir(f.home, mustPackClass(t, "artifacts"))
	if len(tarsIn(t, homeDir)) != 3 {
		t.Fatal("dry run moved a tar")
	}
	out.Reset()
	errOut.Reset()
	if code := RetentionPackCLI([]string{"--class", "artifacts", "--home", f.home, "--to-cold", "--limit", "1", "--yes"}, &out, &errOut); code != 0 {
		t.Fatalf("move exit %d: %s", code, errOut.String())
	}
	if len(tarsIn(t, homeDir)) != 2 {
		t.Fatalf("after one move the home holds %v", tarsIn(t, homeDir))
	}
}
