package gitrepository

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestLSOFCommandBoundsOpenFileLimitAndKeepsArguments(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "lsof")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nulimit -n\nprintf '%s\\n' \"$@\"\nexit 3\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	out, err := LSOFCommand(context.Background(), bin, "-n", "a path; with $(odd) 'marks'").Output()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 3 {
		t.Fatalf("exit = %v, want the program's own exit 3", err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 3 || lines[1] != "-n" || lines[2] != "a path; with $(odd) 'marks'" {
		t.Fatalf("arguments changed: %q", lines)
	}
	if runtime.GOOS == "linux" {
		if limit, err := strconv.Atoi(lines[0]); err != nil || limit > 1024 {
			t.Fatalf("open file limit = %q, want at most 1024", lines[0])
		}
	}
}

func TestLSOFCommandReportsMissingProgram(t *testing.T) {
	if err := LSOFCommand(context.Background(), filepath.Join(t.TempDir(), "lsof")).Run(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing program error = %v, want not exist", err)
	}
}
