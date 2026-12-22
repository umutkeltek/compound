package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestInstalledReleaseSafetyPassesOnTheBuiltBinary(t *testing.T) {
	t.Parallel()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed; the installed safety check runs in release acceptance")
	}
	bin := compoundTestBinary(t)
	script, err := filepath.Abs(filepath.Join(testRepoRoot, "scripts", "installed-release-acceptance.mjs"))
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "safety")
	code := `const {pathToFileURL} = await import("node:url");
const {verifyInstalledSafety} = await import(pathToFileURL(process.argv[3]).href);
verifyInstalledSafety(process.argv[1], process.argv[2]);`
	cmd := exec.Command(node, "--input-type=module", "-e", code, bin, root, script)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("installed release safety check: %v\n%s", err, out)
	}
}
