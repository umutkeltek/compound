package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProofCheckOutRefusesAIToolProfiles(t *testing.T) {
	profile, snapshot := outputDoorAccount(t, t.TempDir())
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
}
