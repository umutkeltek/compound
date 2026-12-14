package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestStrangerCheckPassesOnTheBuiltBinary(t *testing.T) {
	t.Parallel()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed; the stranger check runs in release acceptance")
	}
	bin := compoundTestBinary(t)
	root := filepath.Join(t.TempDir(), "stranger")
	cmd := exec.Command(node, filepath.Join(testRepoRoot, "scripts", "stranger-check.mjs"), bin, root)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	out, runErr := cmd.CombinedOutput()
	data, err := os.ReadFile(filepath.Join(root, "stranger-check.json"))
	if err != nil {
		t.Fatalf("no stranger report (%v): %s", runErr, out)
	}
	var report struct {
		Status string `json:"status"`
		Error  string `json:"error"`
	}
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatal(err)
	}
	if runErr != nil || report.Status != "passed" {
		t.Fatalf("a fresh home's first session must not be empty or confusing: %s (%v)\n%s", report.Error, runErr, out)
	}
}
