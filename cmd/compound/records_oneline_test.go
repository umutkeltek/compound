package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"compound/internal/home"
	"compound/internal/hook"
)

func TestInitAfterTheInstallersHomeInitKeepsLightRecords(t *testing.T) {
	for _, used := range []bool{false, true} {
		base := t.TempDir()
		homePath := filepath.Join(t.TempDir(), "home")
		t.Setenv("COMPOUND_HOME", homePath)
		if err := home.Init(homePath, home.HomeKindGlobal, cliTestNow); err != nil {
			t.Fatal(err)
		}
		if used {
			day := filepath.Join(hook.SpoolDir(homePath), "2026-11-30.ndjson")
			if err := os.MkdirAll(filepath.Dir(day), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(day, []byte("{}\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		var stdout, stderr bytes.Buffer
		hook.RunInitCommand([]string{"--base", base, "--binary", filepath.Join(base, "compound")}, &stdout, &stderr)
		_, err := os.Stat(filepath.Join(homePath, "config", "records.json"))
		out := stdout.String()
		if used {
			if err == nil || !strings.Contains(out, "Records: full") {
				t.Fatalf("a home that already holds step records must stay full: setting written=%v, out=%s", err == nil, out)
			}
			continue
		}
		if err != nil || !strings.Contains(out, "Records: light") {
			t.Fatalf("the one-line installer creates the home with home init, then runs init; that new home must keep light records: setting err=%v, out=%s stderr=%s", err, out, stderr.String())
		}
	}
}
