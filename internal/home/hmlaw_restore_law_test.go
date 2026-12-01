package home

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestLaw_StreamedRestore_OnlyVerifiedDurableContentCrossesPublication(t *testing.T) {
	rng, _ := hmlawTrials(t, 1)
	root := hmlawTemp(t)
	source := filepath.Join(root, "source")
	t.Setenv("COMPOUND_HOME", source)
	hmlawOK(t, Init(source, "test", archiveTestNow))
	const ledger = "ledger/fixture.json"
	body := []byte(fmt.Sprintf("fixture-%d", rng.Uint32()))
	hmlawOK(t, os.WriteFile(filepath.Join(source, ledger), body, 0o640))
	archive := filepath.Join(root, "backup.tar.gz")
	_, err := BackupWithFormat(source, archive, ArchiveFormatStreamedV2, archiveTestNow)
	hmlawOK(t, err)

	fileSync, barrier, parentSync, rename, before := restoreStreamedFileSync, restoreStreamedDeviceBarrier,
		restoreStreamedPublishParentSync, restoreNoReplace, restoreBeforePublish
	t.Cleanup(func() {
		restoreStreamedFileSync, restoreStreamedDeviceBarrier, restoreStreamedPublishParentSync, restoreNoReplace, restoreBeforePublish =
			fileSync, barrier, parentSync, rename, before
	})
	injected := errors.New("fixture restore interruption")
	scenarios := []struct {
		fault   string
		calls   []string
		content []byte
	}{
		{"", []string{"file", "file", "verify", "prepare", "publish", "parent", "finish"}, body},
		{"file", []string{"file"}, nil},
		{"corrupt", []string{"file", "file", "verify"}, nil},
		{"prepare", []string{"file", "file", "verify", "prepare"}, nil},
		{"publish", []string{"file", "file", "verify", "prepare", "publish"}, nil},
		{"parent", []string{"file", "file", "verify", "prepare", "publish", "parent"}, body},
		{"finish", []string{"file", "file", "verify", "prepare", "publish", "parent", "finish"}, body},
	}
	for i, scenario := range scenarios {
		target := filepath.Join(root, fmt.Sprintf("restored-%d", i))
		var calls []string
		step := func(name string) error {
			calls = append(calls, name)
			if name == scenario.fault {
				return injected
			}
			return nil
		}
		restoreStreamedFileSync = func(*os.File) error { return step("file") }
		restoreBeforePublish = func(stage, final string) error {
			if final != target {
				hmlawFail(t, i, "restore validated the wrong target: %q", final)
			}
			got, err := os.ReadFile(filepath.Join(stage, ledger))
			if err != nil || !bytes.Equal(got, body) {
				hmlawFail(t, i, "staged bytes differ before verification: %q (%v)", got, err)
			}
			if scenario.fault == "corrupt" {
				hmlawOK(t, os.WriteFile(filepath.Join(stage, ledger), []byte("bad"), 0o640))
			}
			return step("verify")
		}
		restoreStreamedDeviceBarrier = func(*archiveRestoreTarget) error {
			if _, err := os.Lstat(target); os.IsNotExist(err) {
				return step("prepare")
			}
			return step("finish")
		}
		restoreNoReplace = func(parent *os.File, from, to string) error {
			if err := step("publish"); err != nil {
				return err
			}
			return rename(parent, from, to)
		}
		restoreStreamedPublishParentSync = func(*os.File, os.FileInfo) error { return step("parent") }
		_, err := RestoreArchive(archive, target, archiveTestNow)
		if !slices.Equal(calls, scenario.calls) {
			hmlawFail(t, i, "fault=%q observed restore order %v, want %v (err=%v)", scenario.fault, calls, scenario.calls, err)
		}
		switch scenario.fault {
		case "":
			hmlawOK(t, err)
		case "corrupt":
			if err == nil {
				hmlawFail(t, i, "staged corruption did not cause refusal")
			}
		default:
			if !errors.Is(err, injected) {
				hmlawFail(t, i, "fault=%q lost restore error: %v", scenario.fault, err)
			}
		}
		if scenario.content == nil {
			if _, err := os.Lstat(target); !os.IsNotExist(err) {
				hmlawFail(t, i, "fault=%q left a published target: %v", scenario.fault, err)
			}
		} else {
			got, err := os.ReadFile(filepath.Join(target, ledger))
			if err != nil || !bytes.Equal(got, scenario.content) {
				hmlawFail(t, i, "fault=%q published %q (%v), want %q", scenario.fault, got, err, scenario.content)
			}
		}
		for _, stage := range restoreStagingPaths(t, root) {
			entries, err := os.ReadDir(stage)
			if err != nil || len(entries) != 0 {
				hmlawFail(t, i, "fault=%q retained staged data: %v (%v)", scenario.fault, entries, err)
			}
		}
	}
}
