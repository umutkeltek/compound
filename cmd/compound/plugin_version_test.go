package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestClaudePluginVersionIsTheProgramVersion(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(testRepoRoot, "plugins", "compound", ".claude-plugin", "plugin.json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.Version != version {
		t.Fatalf("plugins/compound/.claude-plugin/plugin.json has version %q, the program is %q. Change both in the same release commit: Claude Code updates an installed plugin only when this version changes, so a plugin change then reaches people together with a program that knows it.", manifest.Version, version)
	}
}
