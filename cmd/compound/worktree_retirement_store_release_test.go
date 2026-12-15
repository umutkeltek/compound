package main

import (
	"os/exec"
	"runtime"
	"testing"
)

func releaseRetirementRecoveryStore(t *testing.T, home string) {
	t.Helper()
	t.Cleanup(func() {
		switch runtime.GOOS {
		case "darwin":
			_ = exec.Command("chflags", "-R", "nouchg", home).Run()
		case "linux":
			_ = exec.Command("chattr", "-R", "-i", home).Run()
		}
	})
}
