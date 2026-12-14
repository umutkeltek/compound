package hook

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

const hookTestChild = "COMPOUND_HOOK_TEST_PROCESS"

func runIsolatedHookTest(t *testing.T) bool {
	t.Helper()
	if os.Getenv(hookTestChild) == t.Name() || testing.CoverMode() != "" || testing.Short() {
		return false
	}
	t.Parallel()
	cmd := hookTestCommand(t)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("isolated hook test: %v\n%s", err, out)
	}
	report := string(out)
	if strings.Contains(report, "--- SKIP: "+t.Name()+" (") {
		t.Skip(report)
	}
	if !strings.Contains(report, "--- PASS: "+t.Name()+" (") {
		t.Fatalf("missing hook test result:\n%s", report)
	}
	t.Log(report)
	return true
}

func hookTestCommand(t *testing.T) *exec.Cmd {
	t.Helper()
	args := []string{"-test.run=^" + t.Name() + "$", "-test.v"}
	if deadline, ok := t.Deadline(); ok {
		args = append(args, "-test.timeout="+time.Until(deadline).String())
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], args...)
	cmd.Env = append(os.Environ(), hookTestChild+"="+t.Name())
	return cmd
}

func TestHookTestCommandPropagatesFailure(t *testing.T) {
	const marker = "deliberate failure from isolated test"
	if os.Getenv(hookTestChild) == t.Name() {
		t.Fatal(marker)
	}
	out, err := hookTestCommand(t).CombinedOutput()
	if err == nil || !strings.Contains(string(out), marker) {
		t.Fatalf("missing failed child: %v\n%s", err, out)
	}
}
