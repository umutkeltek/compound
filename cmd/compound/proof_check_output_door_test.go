package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"compound/internal/home"
)

func TestProofCheckOutRefusesAIToolProfiles(t *testing.T) {
	account := t.TempDir()
	profile, snapshot := outputDoorAccount(t, account)
	installed := home.InstalledCompoundPath(account)
	if err := os.MkdirAll(filepath.Dir(installed), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(installed, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	savedExe := home.RunningExecutable
	t.Cleanup(func() { home.RunningExecutable = savedExe })
	home.RunningExecutable = func() (string, error) { return installed, nil }
	before := snapshot()
	linked := filepath.Join(t.TempDir(), "linked")
	if err := os.Symlink(profile, linked); err != nil {
		t.Fatal(err)
	}
	report := proofCheckReport{Status: "ok"}
	for name, path := range map[string]string{
		"existing settings file":  filepath.Join(profile, "settings.json"),
		"new file in profile":     filepath.Join(profile, "report.json"),
		"through a linked folder": filepath.Join(linked, "report.json"),
	} {
		refusedOutput(t, "proof-check --out "+name, proofCheckWriteReportFile(path, report), before, snapshot)
		_, err := proofCheckCaptureOutPath(path)
		refusedOutput(t, "proof-check --out custody "+name, err, before, snapshot)
		_, _, err = proofCheckPrepareDevelopmentOutPath(path)
		refusedOutput(t, "proof-check --dev --out "+name, err, before, snapshot)
	}
	allowed := filepath.Join(t.TempDir(), "report.json")
	if err := proofCheckWriteReportFile(allowed, report); err != nil {
		t.Fatalf("an allowed --out was refused: %v", err)
	}
	if info, err := os.Stat(allowed); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("allowed --out: %v %v", info, err)
	}
	want, _ := json.MarshalIndent(report, "", "  ")
	if body, err := os.ReadFile(allowed); err != nil || !bytes.Equal(body, append(want, '\n')) {
		t.Fatalf("allowed --out bytes: %q %v, want %q", body, err, want)
	}
	if entries, _ := os.ReadDir(filepath.Dir(allowed)); len(entries) != 1 {
		t.Fatalf("allowed --out left extra files beside the report: %v", entries)
	}
}

func proofCheckRaceOtherError(err error) bool {
	var pathErr *fs.PathError
	var linkErr *os.LinkError
	var sysErr *os.SyscallError
	var errno syscall.Errno
	return errors.As(err, &pathErr) || errors.As(err, &linkErr) || errors.As(err, &sysErr) || errors.As(err, &errno) || strings.HasPrefix(err.Error(), "--out ")
}

func TestProofCheckOutHoldsAgainstAFolderSwapRace(t *testing.T) {
	account := t.TempDir()
	profile, snapshot := outputDoorAccount(t, account)
	installed := home.InstalledCompoundPath(account)
	if err := os.MkdirAll(filepath.Dir(installed), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(installed, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	savedExe := home.RunningExecutable
	t.Cleanup(func() { home.RunningExecutable = savedExe })
	home.RunningExecutable = func() (string, error) { return installed, nil }
	before := snapshot()
	slot := filepath.Join(t.TempDir(), "slot")
	stable := t.TempDir()
	flip := func() {
		_ = os.RemoveAll(slot)
		_ = os.Mkdir(slot, 0o755)
		runtime.Gosched()
		time.Sleep(time.Millisecond)
		_ = os.RemoveAll(slot)
		_ = os.Symlink(profile, slot)
		runtime.Gosched()
		time.Sleep(time.Millisecond)
	}
	report := proofCheckReport{Status: "ok"}
	const minTries, minRefused, minFlips, minStable = 200, 1, 20, 50
	var tries, landed, refused, other, flips, stableLanded atomic.Int64
	var unexpected, stableErr atomic.Value
	var stop atomic.Bool
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for !stop.Load() {
			flip()
			flips.Add(1)
		}
	}()
	for w := 0; w < 3; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; !stop.Load(); i++ {
				tries.Add(1)
				switch err := proofCheckWriteReportFile(filepath.Join(slot, fmt.Sprintf("r%d-%d.json", w, i)), report); {
				case err == nil:
					landed.Add(1)
				case errors.Is(err, home.ErrOutputInProfile):
					refused.Add(1)
				case proofCheckRaceOtherError(err):
					other.Add(1)
				default:
					unexpected.CompareAndSwap(nil, err.Error())
				}
				if err := proofCheckWriteReportFile(filepath.Join(stable, fmt.Sprintf("s%d-%d.json", w, i)), report); err != nil {
					stableErr.CompareAndSwap(nil, err.Error())
				} else {
					stableLanded.Add(1)
				}
			}
		}()
	}
	reached := func() bool {
		return tries.Load() >= minTries && refused.Load() >= minRefused && flips.Load() >= minFlips && stableLanded.Load() >= minStable
	}
	start := time.Now()
	for {
		time.Sleep(10 * time.Millisecond)
		took := time.Since(start)
		if took >= 60*time.Second || (took >= 2*time.Second && reached()) {
			break
		}
	}
	stop.Store(true)
	wg.Wait()
	t.Logf("swap folder: %d tries, %d landed, %d refused, %d other; stable folder: %d landed; %d flips in %s", tries.Load(), landed.Load(), refused.Load(), other.Load(), stableLanded.Load(), flips.Load(), time.Since(start).Round(time.Millisecond))
	if !reached() {
		t.Errorf("the race did not reach its minimums within 60s: want %d tries, %d refused, %d flips, %d stable writes", minTries, minRefused, minFlips, minStable)
	}
	if v := stableErr.Load(); v != nil {
		t.Errorf("a write into the stable allowed folder failed during the race: %v", v)
	}
	if v := unexpected.Load(); v != nil {
		t.Errorf("a swap-folder write failed with an error that is neither a refusal nor a filesystem error: %v", v)
	}
	if after := snapshot(); !slices.Equal(before, after) {
		t.Fatalf("the race wrote into the profile:\nbefore %v\nafter  %v", before, after)
	}
}
