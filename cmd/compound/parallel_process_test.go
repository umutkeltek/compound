package main

import (
	"bytes"
	"flag"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"
)

const testProcessName = "COMPOUND_CLI_TEST_PROCESS"

func useTestProcess() bool {
	return os.Getenv(testProcessName) == "" && testing.CoverMode() == "" && !testing.Short()
}

func parallelProcessGroup(t *testing.T) {
	t.Helper()
	if useTestProcess() {
		t.Parallel()
	}
}

func runProcessCase(t *testing.T, name string, body func(*testing.T)) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		if !runInTestProcess(t) {
			body(t)
		}
	})
}

func runInTestProcess(t *testing.T) bool {
	t.Helper()
	if !useTestProcess() {
		return false
	}
	t.Parallel()
	out, err := isolatedTestCommand(t).CombinedOutput()
	checkTestProcess(t, out, err)
	return true
}

func checkTestProcess(t *testing.T, out []byte, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("isolated test: %v\n%s", err, out)
	}
	report := string(out)
	if strings.Contains(report, "--- SKIP: "+t.Name()+" (") {
		t.Skip(report)
	}
	if !strings.Contains(report, "--- PASS: "+t.Name()+" (") {
		t.Fatalf("missing test result for %s:\n%s", t.Name(), report)
	}
	t.Log(report)
}

func parallelCommandOutput(t *testing.T, cmd *exec.Cmd) ([]byte, error) {
	t.Helper()
	if flag.Lookup("test.parallel").Value.String() == "1" {
		return cmd.CombinedOutput()
	}
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Parallel()
	err := <-done
	return output.Bytes(), err
}

func isolatedTestCommand(t *testing.T) *exec.Cmd {
	t.Helper()
	pattern := "^" + strings.ReplaceAll(regexp.QuoteMeta(t.Name()), "/", "$/^") + "$"
	args := []string{"-test.run=" + pattern, "-test.v"}
	if deadline, ok := t.Deadline(); ok {
		args = append(args, "-test.timeout="+time.Until(deadline).String())
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], args...)
	cmd.Env = append(os.Environ(), testProcessName+"="+t.Name())
	return cmd
}

func TestIsolatedTestCommandPropagatesFailure(t *testing.T) {
	const marker = "deliberate failure from isolated test"
	if os.Getenv(testProcessName) == t.Name() {
		t.Fatal(marker)
	}
	out, err := isolatedTestCommand(t).CombinedOutput()
	if err == nil || !strings.Contains(string(out), marker) {
		t.Fatalf("missing failed child: %v\n%s", err, out)
	}
}
