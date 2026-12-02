package hook

import (
	"strings"
	"testing"
)

func TestRootShortHelpFitsOneScreenAndNamesTheFirstCommands(t *testing.T) {
	lines := strings.Split(strings.TrimSuffix(RootShortHelp, "\n"), "\n")
	if len(lines) > 20 {
		t.Fatalf("short help has %d lines, want at most 20", len(lines))
	}
	for _, line := range lines {
		if len(line) > 100 {
			t.Errorf("short help line is %d characters, want at most 100: %q", len(line), line)
		}
	}
	for _, want := range []string{
		"compound init ", "compound init --check", "compound doctor", "compound receipt last",
		"compound handoff show", "compound hook uninstall ",
		"compound help --all", "compound version",
	} {
		if !strings.Contains(RootShortHelp, want) {
			t.Errorf("short help does not name %q", want)
		}
	}
	if !strings.HasSuffix(RootShortHelp, "\n") {
		t.Error("short help must end with a newline")
	}
}
