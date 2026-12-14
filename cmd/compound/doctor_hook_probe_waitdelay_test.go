package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"compound/internal/doctor"
)

func killRecordedPID(t *testing.T, pidPath string) {
	t.Helper()
	b, err := os.ReadFile(pidPath)
	if err != nil {
		return
	}
	if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && pid > 0 {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}

func TestHookProbeWaitDelayBoundsAChildThatKeepsThePipeOpen(t *testing.T) {
	saved := hookEnforcementProbeTimeout
	hookEnforcementProbeTimeout = time.Second
	t.Cleanup(func() { hookEnforcementProbeTimeout = saved })
	for _, tc := range []struct {
		name string
		tail string
	}{
		{name: "hook hangs past the timeout", tail: "sleep 120\n"},
		{name: "hook exits but its child holds stdout", tail: "exit 0\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			pidPath := filepath.Join(dir, "holder.pid")
			t.Cleanup(func() { killRecordedPID(t, pidPath) })
			stub := writeExecutable(t, filepath.Join(dir, "compound"),
				"#!/bin/sh\nsleep 120 &\necho $! > "+quoteJSON(pidPath)+"\n"+tc.tail)
			homes := doctor.NewProbeHomes(initHookProbeHome)
			t.Cleanup(func() { _ = homes.Close() })
			start := time.Now()
			detail := probeHookPostureRun(homes, stub, []string{"hook", "pre-tool-use", "--live"}, hookPostureObservationOnly, nil)
			elapsed := time.Since(start)
			if want := "observation-only probe timed out after 1s"; detail != want {
				t.Fatalf("detail = %q, want %q", detail, want)
			}
			if elapsed > 60*time.Second {
				t.Fatalf("probe returned after %s; a child holding stdout must not stall the doctor", elapsed)
			}
		})
	}
}
