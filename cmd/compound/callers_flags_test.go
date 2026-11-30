package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"compound/internal/home"
)

func TestCallers_FlagsTheyAlreadySendStayAccepted(t *testing.T) {
	manifest, err := os.ReadFile(filepath.Join(initializedTestHome(t), home.ManifestName))
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		caller string
		args   []string
	}{
		{"docs/getting-started.md orient", []string{"orient", "--harness", "claude-code", "--cwd", ".", "--task", "describe what this project does", "--json"}},
		{"status journal contract compile", []string{"contract", "compile", "--harness", "codex", "--repo-kind", "generic", "--task", "fixture", "--json"}},
		{"console decision registry memory adjudicate", []string{"memory", "adjudicate", "cand_fixture", "--verdict", "promote", "--basis", "curated_page"}},
		{"agent capability resolve", []string{"capability", "resolve", "--task", "post on the product account", "--harness", "claude_code"}},
		{"agent harness skill-adapter", []string{"harness", "skill-adapter", "--skill=Browser", "--harness=claude_code"}},
	} {
		t.Run(test.caller, func(t *testing.T) {
			t.Parallel()
			c := &clawCase{t: t}
			fallback, scratch, userHome := t.TempDir(), t.TempDir(), t.TempDir()
			c.write(filepath.Join(fallback, home.ManifestName), manifest)
			code, out := writeFlagCLI(c, scratch, userHome, fallback, test.args)
			if strings.Contains(out, "unknown flag") || strings.HasPrefix(strings.ToLower(rlawFirstLine(out)), "usage:") {
				t.Fatalf("%q refused a flag its caller sends: exit=%d first=%q", test.args, code, rlawFirstLine(out))
			}
		})
	}
}
