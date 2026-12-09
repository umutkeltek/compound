package lanes

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCheckLaneDriftFreshHomeWithoutProjectIsNotAnAlarm(t *testing.T) {
	homePath := t.TempDir()
	binaryPath := filepath.Join(t.TempDir(), "compound-current")
	if err := os.WriteFile(binaryPath, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeInstalledHooksManifest(t, homePath, map[string]string{"claude_code": "binary:" + binaryPath})
	opts := RefreshLaneOptions{HomePath: homePath, BinaryPath: binaryPath, Now: time.Date(2026, 12, 9, 7, 0, 0, 0, time.UTC)}
	verdict, err := CheckLaneDrift(opts, "claude_code")
	if err != nil {
		t.Fatalf("CheckLaneDrift: %v", err)
	}
	if verdict.Status != StatusSkipped {
		t.Fatalf("status = %q, want %q (detail=%q)", verdict.Status, StatusSkipped, verdict.Detail)
	}
	if verdict.RepairCommand != "" {
		t.Fatalf("a fresh home must not be sent to a repair command, got %q", verdict.RepairCommand)
	}
}

func TestCheckLaneDriftMissingPackWithBoundProjectStillDrifts(t *testing.T) {
	homePath := t.TempDir()
	binaryPath := filepath.Join(t.TempDir(), "compound-current")
	if err := os.WriteFile(binaryPath, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeInstalledHooksManifest(t, homePath, map[string]string{"claude_code": "binary:" + binaryPath})
	writeLaneDefaults(t, homePath, "claude_code", t.TempDir(), "test-task")
	opts := RefreshLaneOptions{HomePath: homePath, BinaryPath: binaryPath, Now: time.Date(2026, 12, 9, 7, 0, 0, 0, time.UTC)}
	verdict, err := CheckLaneDrift(opts, "claude_code")
	if err != nil {
		t.Fatalf("CheckLaneDrift: %v", err)
	}
	if verdict.Status != StatusDrifted {
		t.Fatalf("status = %q, want %q (detail=%q)", verdict.Status, StatusDrifted, verdict.Detail)
	}
}
