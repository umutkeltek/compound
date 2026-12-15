package hookplan

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"compound/internal/home"
)

// ownedFile is a hook file Compound writes whole into a harness's own discovery folder:
// oh-my-pi's TS hook module and OpenCode's plugin. Neither harness has a settings file to
// reconcile entry by entry, so ownership is a marker line and the install is all-or-nothing:
// identical bytes are a no-op, a compound-owned file is refreshed wholesale, and a foreign
// file at the same path fails closed rather than being clobbered. These files are not
// published into the installed-hooks authority: that authority reconciles settings-style
// hook entries, and a whole file has no entries to reconcile.
type ownedFile struct {
	harness         string // installer label: "oh-my-pi", "opencode"
	marker          string // ownership line the source starts with
	source          string // the exact bytes to install
	legacyRevisions []string
	legacyMarkers   []string
	bindings        []HookInstallBinding // what the file wires, for the report
}

const installedBinaryPlaceholder = `const INSTALLED_COMPOUND_BIN = ""`

func (f ownedFile) forBinary(binary string) ownedFile {
	if strings.TrimSpace(binary) == "" {
		return f
	}
	quoted, err := json.Marshal(binary)
	if err != nil {
		return f
	}
	f.source = strings.Replace(f.source, installedBinaryPlaceholder, "const INSTALLED_COMPOUND_BIN = "+string(quoted), 1)
	return f
}

// errForeignHookFile marks a file at an owned path that Compound did not write.
var errForeignHookFile = errors.New("not compound-owned")

func (f ownedFile) owns(existing string) bool {
	if first, _, _ := strings.Cut(existing, "\n"); strings.TrimSuffix(first, "\r") == f.marker || slices.Contains(f.legacyMarkers, strings.TrimSuffix(first, "\r")) {
		return true
	}
	revision := hookConfigRevision([]byte(existing))
	for _, legacy := range f.legacyRevisions {
		if revision == legacy {
			return true
		}
	}
	return false
}

func (f ownedFile) lock(target string) (*os.File, error) {
	dir := filepath.Dir(target)
	if f.harness == "opencode" {
		dir = filepath.Dir(dir)
	}
	return lockProfileSettings(filepath.Join(dir, ".compound-install.lock"))
}

func readOwnedFile(target string) ([]byte, os.FileInfo, error) {
	file, err := os.OpenFile(target, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if os.IsNotExist(err) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("%s must be a regular file", target)
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, nil, err
	}
	now, err := os.Lstat(target)
	if err != nil {
		return nil, nil, err
	}
	if !os.SameFile(info, now) || info.Mode() != now.Mode() || info.Size() != now.Size() || !info.ModTime().Equal(now.ModTime()) {
		return nil, nil, fmt.Errorf("%s changed during inspection", target)
	}
	return data, info, nil
}

func publishOwnedFile(target string, before []byte, info os.FileInfo, after []byte) error {
	if err := home.GuardProfileWrite(target); err != nil {
		return err
	}
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	temp, err := os.CreateTemp(dir, ".compound-hook-*")
	if err != nil {
		return err
	}
	name := filepath.Base(temp.Name())
	cleanup := true
	defer func() {
		if cleanup {
			_ = root.Remove(name)
		}
	}()
	mode := os.FileMode(0o644)
	if info != nil {
		mode = info.Mode().Perm()
	}
	if err = temp.Chmod(mode); err == nil {
		_, err = temp.Write(after)
	}
	if err == nil {
		err = temp.Sync()
	}
	prepared, statErr := temp.Stat()
	if err = errors.Join(err, statErr, temp.Close()); err != nil {
		return err
	}
	publication, err := home.BeginRootedFileCAS(root, filepath.Base(target), name, before, info, after, prepared)
	if err != nil {
		cleanup = publication.State() == home.RootedFileCASNotPublished
		return fmt.Errorf("publish %s using %s: %w", target, name, err)
	}
	cleanup = false
	if err := publication.Commit(); err != nil {
		return fmt.Errorf("settle %s using %s: %w", target, name, err)
	}
	return nil
}

// install writes f to target, or with check=true only reports. Entry actions follow the
// settings installers: installed, updated, ok, drift, absent.
func (f ownedFile) install(target string, check bool) (HookInstallReport, error) {
	report := HookInstallReport{Check: check, Scope: "global"}
	if !strings.HasPrefix(f.source, f.marker) {
		return report, fmt.Errorf("embedded %s hook file lost its ownership marker", f.harness)
	}
	if !check {
		lock, err := f.lock(target)
		if err != nil {
			return report, err
		}
		defer lock.Close()
	}
	existing, info, err := readOwnedFile(target)
	if err != nil {
		return report, fmt.Errorf("inspect %s: %w", target, err)
	}
	if info != nil && !f.owns(string(existing)) {
		return report, fmt.Errorf("%s exists and is %w; refusing to clobber it", target, errForeignHookFile)
	}
	changed := string(existing) != f.source
	report.Entries = append(report.Entries, HookInstallEntry{
		Harness:    f.harness,
		ConfigPath: target,
		Action:     shimAction(changed, check, info != nil),
		Bindings:   f.bindings,
	})
	if check || !changed {
		return report, nil
	}
	if err := publishOwnedFile(target, existing, info, []byte(f.source)); err != nil {
		return report, err
	}
	return report, nil
}

// uninstall removes target only when Compound owns it. Actions mirror UninstallHooks:
// "removed", "would remove" under check, "absent" when nothing of Compound's is there.
// A foreign file at the path stays untouched and reports absent.
func (f ownedFile) uninstall(target string, check bool) (HookInstallEntry, error) {
	entry := HookInstallEntry{Harness: f.harness, ConfigPath: target, Action: "absent"}
	if !check {
		if _, err := os.Lstat(filepath.Dir(target)); os.IsNotExist(err) {
			return entry, nil
		} else if err != nil {
			return entry, err
		}
		lock, err := f.lock(target)
		if err != nil {
			return entry, err
		}
		defer lock.Close()
	}
	existing, info, err := readOwnedFile(target)
	if err != nil {
		return entry, fmt.Errorf("inspect %s: %w", target, err)
	}
	if info == nil {
		return entry, nil
	}
	if !f.owns(string(existing)) {
		return entry, nil
	}
	entry.Bindings = f.bindings
	if check {
		entry.Action = "would remove"
		return entry, nil
	}
	if err := home.GuardProfileWrite(target); err != nil {
		return entry, err
	}
	root, err := os.OpenRoot(filepath.Dir(target))
	if err != nil {
		return entry, err
	}
	defer root.Close()
	if err := home.RemoveRootedRegularFileIfCurrent(root, filepath.Base(target), "owned hook file", existing, info); err != nil {
		return entry, fmt.Errorf("remove %s: %w", target, err)
	}
	entry.Action = "removed"
	return entry, nil
}

// ownedFileHarness returns the whole-file installer and the file's path under the user's
// base folder for the harnesses that have one. Settings-style harnesses report ok=false.
func ownedFileHarness(name, binary string) (file ownedFile, relPath string, ok bool) {
	switch name {
	case "oh-my-pi", "oh_my_pi":
		return ompShimFile().forBinary(binary), OmpShimRelPath, true
	case "opencode":
		return openCodePluginFile().forBinary(binary), OpenCodePluginRelPath, true
	}
	return ownedFile{}, "", false
}
