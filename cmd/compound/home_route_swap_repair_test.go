package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"compound/internal/home"
)

func TestHomeRouteSwapRepair_TheSubcommandIsNotAFlag(t *testing.T) {
	manifest, err := os.ReadFile(filepath.Join(initializedTestHome(t), home.ManifestName))
	if err != nil {
		t.Fatal(err)
	}
	c := &clawCase{t: t}
	fallback, scratch, userHome := t.TempDir(), t.TempDir(), t.TempDir()
	c.write(filepath.Join(fallback, home.ManifestName), manifest)
	code, out := writeFlagCLI(c, scratch, userHome, fallback, []string{"home", "route-swap-repair", "--dry-run"})
	if code == 2 || strings.Contains(out, "unknown flag route-swap-repair") {
		t.Fatalf("a correct dry-run call was refused: exit=%d first=%q", code, rlawFirstLine(out))
	}
	code, out = writeFlagCLI(c, scratch, userHome, fallback, []string{"home", "--global", "route-swap-repair", "--dry-run", "--zz-unknown-flag"})
	if line := rlawFirstLine(out); code != 2 || line != "error: unknown flag --zz-unknown-flag" {
		t.Fatalf("the repair handler did not refuse the unknown flag: exit=%d first=%q", code, line)
	}
}
