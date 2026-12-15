package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"compound/internal/harness"
	"compound/internal/routeevidence"
)

func writeGovernedClaudeLauncherFixture(t *testing.T, binDir, homePath string) {
	t.Helper()
	script := "#!/bin/sh\n: <<'PROTOCOL'\nGOVERNED_PROTOCOL = 12\nPROTOCOL\nexec \"$CLAUDE_SEAT_EXECUTABLE\" \"$@\"\n"
	if err := os.WriteFile(filepath.Join(binDir, routeevidence.ClaudeUnattendedLauncher), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	userHome := t.TempDir()
	t.Setenv("HOME", userHome)
	settings := filepath.Join(userHome, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	policy := harness.PermissionAuthority{
		SchemaVersion: harness.PermissionAuthoritySchemaVersion,
		Harness:       "claude_code",
		AuthorityRef:  harness.PermissionAuthorityRef("claude_code"),
		TargetPath:    settings,
		Permissions:   harness.PermissionRules{Allow: []string{"Read"}, DefaultMode: "default"},
		AutoMode:      harness.AutoModePolicy{Allow: []string{"$defaults", "Read"}},
	}
	body, err := json.MarshalIndent(policy, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	path := harness.PermissionAuthorityPath(homePath, "claude_code")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(body, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

func governedClaudeOnlyOnPath(t *testing.T, homePath string) string {
	t.Helper()
	binDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(binDir, "claude"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)
	writeGovernedClaudeLauncherFixture(t, binDir, homePath)
	return filepath.Join(binDir, routeevidence.ClaudeUnattendedLauncher)
}

func moveGovernedClaudeAuthority(t *testing.T, homePath string) {
	t.Helper()
	claude, err := exec.LookPath("claude")
	if err != nil {
		t.Fatal(err)
	}
	writeGovernedClaudeLauncherFixture(t, filepath.Dir(claude), homePath)
}
