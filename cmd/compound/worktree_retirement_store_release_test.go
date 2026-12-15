package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func releaseRetirementRecoveryStore(t *testing.T, home string) {
	t.Helper()
	release := func(path string) {
		switch runtime.GOOS {
		case "darwin":
			_ = exec.Command("chflags", "-R", "nouchg", path).Run()
		case "linux":
			_ = exec.Command("chattr", "-R", "-i", path).Run()
		}
	}
	t.Cleanup(func() { release(home) })
	probe := filepath.Join(t.TempDir(), "immutable-probe")
	if err := os.WriteFile(probe, []byte("probe"), 0o444); err != nil {
		t.Fatal(err)
	}
	var seal *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		seal = exec.Command("chflags", "uchg", probe)
	case "linux":
		seal = exec.Command("chattr", "+i", probe)
	default:
		t.Skip("retirement needs an immutable file flag this system does not offer")
	}
	if err := seal.Run(); err != nil {
		t.Skipf("retirement refuses here because stored copies cannot be made immutable: %v", err)
	}
	release(probe)
}
