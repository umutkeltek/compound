package doctor

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"compound/internal/home"
)

type probeHomeEntry struct {
	mode fs.FileMode
	data string
}

func probeHomeSnapshot(t *testing.T, root string) map[string]probeHomeEntry {
	t.Helper()
	out := map[string]probeHomeEntry{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		entry := probeHomeEntry{mode: info.Mode()}
		if info.Mode().IsRegular() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			entry.data = string(data)
		}
		out[filepath.ToSlash(rel)] = entry
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestProbeHomesCopyMatchesAFreshInit(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	var calls atomic.Int32
	initHome := func(path string) error {
		calls.Add(1)
		return home.Init(path, "doctor-hook-probe", now)
	}
	root := t.TempDir()
	fresh := filepath.Join(root, "fresh", "home")
	if err := os.MkdirAll(filepath.Dir(fresh), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := home.Init(fresh, "doctor-hook-probe", now); err != nil {
		t.Fatal(err)
	}
	want := probeHomeSnapshot(t, fresh)
	if len(want) < 10 {
		t.Fatalf("fresh probe home has only %d entries", len(want))
	}
	wantReport := home.Doctor(fresh)

	homes := NewProbeHomes(initHome)
	var template string
	for _, name := range []string{"a", "b", "c"} {
		sandbox := filepath.Join(root, name)
		if err := os.Mkdir(sandbox, 0o700); err != nil {
			t.Fatal(err)
		}
		got := filepath.Join(sandbox, "home")
		if err := homes.Make(got); err != nil {
			t.Fatalf("Make(%s): %v", name, err)
		}
		if snap := probeHomeSnapshot(t, got); !maps.Equal(snap, want) {
			t.Fatalf("probe home %s differs from a fresh init:\n got %v\nwant %v", name, snap, want)
		}
		report := home.Doctor(got)
		if report.OK != wantReport.OK || report.ManifestOK != wantReport.ManifestOK || report.DirsOK != wantReport.DirsOK || report.HabitatOK != wantReport.HabitatOK || report.PrivateCustody.OK != wantReport.PrivateCustody.OK {
			t.Fatalf("home doctor on probe home %s = %+v, fresh init = %+v", name, report, wantReport)
		}
		template = homes.template
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("init ran %d times for three probe homes, want once", n)
	}
	if err := homes.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(template)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("template %s survived Close: %v", template, err)
	}
}

func TestProbeHomesFallBackToInitWhenTheTemplateCannotServe(t *testing.T) {
	root := t.TempDir()
	failTemplate := func(path string) error {
		if strings.Contains(path, "compound-hook-probe-template-") {
			return errors.New("template refused")
		}
		return os.WriteFile(path, []byte("fresh"), 0o600)
	}
	homes := NewProbeHomes(failTemplate)
	target := filepath.Join(root, "fallback")
	if err := homes.Make(target); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "fresh" {
		t.Fatalf("fallback did not run init on the probe path: %q %v", data, err)
	}
	if err := homes.Close(); err != nil {
		t.Fatal(err)
	}

	broken := NewProbeHomes(func(path string) error { return errors.New("init failed at " + filepath.Base(path)) })
	if err := broken.Make(filepath.Join(root, "probe")); err == nil || err.Error() != "init failed at probe" {
		t.Fatalf("Make error = %v, want the probe path's own init error", err)
	}
	if err := broken.Close(); err != nil {
		t.Fatal(err)
	}

	withLink := NewProbeHomes(func(path string) error {
		if strings.Contains(path, "compound-hook-probe-template-") {
			if err := os.Mkdir(path, 0o700); err != nil {
				return err
			}
			return os.Symlink("elsewhere", filepath.Join(path, "link"))
		}
		return os.Mkdir(path, 0o711)
	})
	partial := filepath.Join(root, "partial")
	if err := withLink.Make(partial); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(partial); err != nil || info.Mode().Perm() != 0o711 {
		t.Fatalf("a template the copy cannot reproduce must fall back to a fresh init: %v %v", info, err)
	}
	if _, err := os.Lstat(filepath.Join(partial, "link")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("partial copy survived the fallback: %v", err)
	}
	existing := filepath.Join(root, "existing")
	if err := os.Mkdir(existing, 0o700); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(existing, "keep")
	if err := os.WriteFile(keep, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := withLink.Make(existing); err == nil {
		t.Fatal("Make over an existing directory must report the init error")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("Make removed a directory it did not create: %v", err)
	}
	if err := withLink.Close(); err != nil {
		t.Fatal(err)
	}
}
