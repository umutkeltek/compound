package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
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
	flip := func() {
		_ = os.RemoveAll(slot)
		_ = os.Mkdir(slot, 0o755)
		time.Sleep(200 * time.Microsecond)
		_ = os.RemoveAll(slot)
		_ = os.Symlink(profile, slot)
		time.Sleep(200 * time.Microsecond)
	}
	report := proofCheckReport{Status: "ok"}
	var tries, landed, refused, flips atomic.Int64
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
				}
			}
		}()
	}
	start := time.Now()
	for {
		time.Sleep(10 * time.Millisecond)
		took := time.Since(start)
		reached := tries.Load() >= 300 && landed.Load() >= 1 && refused.Load() >= 1 && flips.Load() >= 1
		if took >= 60*time.Second || (took >= 2*time.Second && reached) {
			break
		}
	}
	stop.Store(true)
	wg.Wait()
	t.Logf("%d tries, %d landed, %d refused, %d flips in %s", tries.Load(), landed.Load(), refused.Load(), flips.Load(), time.Since(start).Round(time.Millisecond))
	if tries.Load() < 300 || landed.Load() < 1 || refused.Load() < 1 || flips.Load() < 1 {
		t.Errorf("the race did not reach its minimums within 60s")
	}
	if after := snapshot(); !slices.Equal(before, after) {
		t.Fatalf("the race wrote into the profile:\nbefore %v\nafter  %v", before, after)
	}
}
