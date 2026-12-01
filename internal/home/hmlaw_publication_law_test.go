package home

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestLaw_AtomicWrite_SyncsCompleteBodyBeforeAndDirectoryAfterPublication(t *testing.T) {
	rng, trials := hmlawTrials(t, 24)
	dir := hmlawTemp(t)
	path := filepath.Join(dir, "projection.json")
	oldFileSync, oldDirSync := atomicWriteTempFileSync, atomicWriteDirSync
	t.Cleanup(func() { atomicWriteTempFileSync, atomicWriteDirSync = oldFileSync, oldDirSync })
	injected := errors.New("fixture sync failure")
	for i := range trials {
		var wantBody []byte
		var wantMode os.FileMode
		for step := range 5 {
			body := []byte(fmt.Sprintf("step=%d state=%d", step, rng.Uint32()))
			if step == 2 {
				body = []byte{}
			}
			mode := []os.FileMode{0o600, 0o640, 0o644}[rng.IntN(3)]
			fault := (step + i) % 3
			var calls []string
			check := func(path string, body []byte, mode os.FileMode, exists bool) {
				t.Helper()
				got, err := os.ReadFile(path)
				if !exists && os.IsNotExist(err) {
					return
				}
				info, statErr := os.Stat(path)
				if !exists || err != nil || statErr != nil || !bytes.Equal(got, body) || info.Mode().Perm() != mode {
					hmlawFail(t, i, "step=%d file=%q present=%t data=%q want present=%t data=%q mode=%04o", step, filepath.Base(path), err == nil, got, exists, body, mode)
				}
			}
			atomicWriteTempFileSync = func(tmp *os.File) error {
				calls = append(calls, "file")
				check(path, wantBody, wantMode, wantBody != nil)
				if filepath.Dir(tmp.Name()) != dir || tmp.Name() == path {
					hmlawFail(t, i, "step=%d file sync did not target a sibling staging file", step)
				}
				check(tmp.Name(), body, mode, true)
				if fault == 1 {
					return injected
				}
				return nil
			}
			atomicWriteDirSync = func(parent string) error {
				calls = append(calls, "directory")
				if parent != dir {
					hmlawFail(t, i, "step=%d synced directory %q, want %q", step, parent, dir)
				}
				check(path, body, mode, true)
				if fault == 2 {
					return injected
				}
				return nil
			}
			err := WriteFileAtomic(path, body, mode)
			if (fault == 0 && err != nil) || (fault != 0 && !errors.Is(err, injected)) {
				hmlawFail(t, i, "step=%d fault=%d returned %v", step, fault, err)
			}
			if fault == 1 {
				if fmt.Sprint(calls) != "[file]" {
					hmlawFail(t, i, "step=%d file sync failed, observed sync order %v", step, calls)
				}
			} else {
				if fmt.Sprint(calls) != "[file directory]" {
					hmlawFail(t, i, "step=%d observed sync order %v, want [file directory]", step, calls)
				}
				wantBody, wantMode = body, mode
			}
			check(path, wantBody, wantMode, wantBody != nil)
			entries, err := os.ReadDir(dir)
			hmlawOK(t, err)
			if (wantBody == nil && len(entries) != 0) || (wantBody != nil && (len(entries) != 1 || entries[0].Name() != filepath.Base(path))) {
				hmlawFail(t, i, "step=%d retained unexpected directory entries %v", step, entries)
			}
		}
		if wantBody != nil {
			hmlawOK(t, os.Remove(path))
		}
	}
}

func TestLaw_RootedCAS_FinalizationRequiresBothExactGenerations(t *testing.T) {
	rng, trials := hmlawTrials(t, 42)
	dir := hmlawTemp(t)
	oldSync := syncRootedCASDirectoryFile
	syncRootedCASDirectoryFile = func(*os.File) error { return nil }
	t.Cleanup(func() { syncRootedCASDirectoryFile = oldSync })
	for i := range trials {
		path := filepath.Join(dir, fmt.Sprintf("attempt-%d", i))
		hmlawOK(t, os.Mkdir(path, 0o700))
		root, err := os.OpenRoot(path)
		hmlawOK(t, err)
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			defer root.Close()
			const canonical = "state"
			const staged = ".staged"
			before, after := []byte(fmt.Sprintf("old-%d", rng.Uint32())), []byte(fmt.Sprintf("new-%d", rng.Uint32()))
			var identity os.FileInfo
			hasBefore := i%3 != 0
			if hasBefore {
				hmlawOK(t, root.WriteFile(canonical, before, 0o600))
				identity, err = root.Lstat(canonical)
				hmlawOK(t, err)
			}
			hmlawOK(t, root.WriteFile(staged, after, 0o600))
			prepared, err := root.Lstat(staged)
			hmlawOK(t, err)
			scenario := (i / 6) % 7
			check := func(name string, want []byte, wantInfo os.FileInfo) {
				t.Helper()
				got, err := root.ReadFile(name)
				if wantInfo == nil && os.IsNotExist(err) {
					return
				}
				info, infoErr := root.Lstat(name)
				if err != nil || infoErr != nil || wantInfo == nil || !bytes.Equal(got, want) || !os.SameFile(wantInfo, info) {
					hmlawFail(t, i, "scenario=%d path=%q has bytes=%q err=%v, want bytes=%q with expected inode=%t", scenario, name, got, err, want, wantInfo != nil)
				}
			}
			replace := func(name string, data []byte) os.FileInfo {
				t.Helper()
				hmlawOK(t, root.WriteFile(".foreign", data, 0o600))
				hmlawOK(t, root.Rename(".foreign", name))
				info, err := root.Lstat(name)
				hmlawOK(t, err)
				return info
			}
			switch scenario {
			case 1, 6:
				stale := before
				var current os.FileInfo
				if scenario == 1 {
					current = replace(canonical, before)
				} else {
					stale = []byte(fmt.Sprintf("rewritten-in-place-%d", rng.Uint32()))
					hmlawOK(t, root.WriteFile(canonical, stale, 0o600))
					current, err = root.Lstat(canonical)
					hmlawOK(t, err)
				}
				pub, err := BeginRootedFileCAS(root, canonical, staged, before, identity, after, prepared)
				if err == nil || pub.State() != RootedFileCASNotPublished {
					hmlawFail(t, i, "begin accepted a stale preimage: scenario=%d state=%s err=%v", scenario, pub.State(), err)
				}
				check(canonical, stale, current)
				if hasBefore {
					check(staged, nil, nil)
				} else {
					check(staged, after, prepared)
				}
				return
			case 2:
				current := replace(staged, after)
				pub, err := BeginRootedFileCAS(root, canonical, staged, before, identity, after, prepared)
				if err == nil || pub.State() != RootedFileCASNotPublished {
					hmlawFail(t, i, "begin accepted a replaced stage: state=%s err=%v", pub.State(), err)
				}
				check(canonical, before, identity)
				check(staged, after, current)
				return
			}
			pub, err := BeginRootedFileCAS(root, canonical, staged, before, identity, after, prepared)
			if err != nil || pub.State() != RootedFileCASPublished {
				hmlawFail(t, i, "begin state=%s err=%v, want published", pub.State(), err)
			}
			saved, savedInfo := before, identity
			if !hasBefore {
				saved, savedInfo = after, prepared
			}
			check(canonical, after, prepared)
			check(staged, saved, savedInfo)
			current := prepared
			switch scenario {
			case 3:
				savedInfo = replace(staged, saved)
			case 4:
				current = replace(canonical, after)
			case 5:
				saved = []byte("drifted")
				hmlawOK(t, root.WriteFile(staged, saved, 0o600))
				if !hasBefore {
					after = saved
				}
			}
			final := pub.Commit
			if i%2 == 1 {
				final = pub.Rollback
			}
			err = final()
			if scenario != 0 {
				if err == nil || pub.State() != RootedFileCASAmbiguous {
					hmlawFail(t, i, "finalization accepted drift: state=%s err=%v", pub.State(), err)
				}
				check(canonical, after, current)
				check(staged, saved, savedInfo)
			} else {
				hmlawOK(t, err)
				if i%2 == 0 {
					check(canonical, after, prepared)
				} else {
					check(canonical, before, identity)
				}
				check(staged, nil, nil)
			}
			if pub.Commit() == nil || pub.Rollback() == nil {
				hmlawFail(t, i, "resolved publication accepted another finalization")
			}
		})
	}
}
