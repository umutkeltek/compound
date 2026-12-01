// Package leakgate runs the leak-gate's own Python suite inside the Go test run, so the
// presubmit selects it when this folder changes and the full post-land run covers it.
package leakgate

import (
	"context"
	"os/exec"
	"testing"
	"time"
)

const suiteReportMargin = 30 * time.Second

func suiteContext(t *testing.T) (context.Context, context.CancelFunc) {
	deadline, ok := t.Deadline()
	if !ok {
		return context.WithCancel(t.Context())
	}
	return context.WithDeadline(t.Context(), deadline.Add(-suiteReportMargin))
}

func TestLeakGateSuite(t *testing.T) {
	ctx, cancel := suiteContext(t)
	defer cancel()
	cmd := exec.CommandContext(ctx, "python3", "-I", "-B", "test_leak_gate.py")
	cmd.WaitDelay = 10 * time.Second
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("leak-gate suite failed: %v\n%s", err, output)
	}
}

func TestLeakGateSuiteLimitFollowsTheTestRunner(t *testing.T) {
	ctx, cancel := suiteContext(t)
	defer cancel()
	got, has := ctx.Deadline()
	deadline, ok := t.Deadline()
	if has != ok {
		t.Fatalf("suite has a time limit: %t, the test runner has one: %t", has, ok)
	}
	if want := deadline.Add(-suiteReportMargin); ok && !got.Equal(want) {
		t.Fatalf("suite limit %s, want the test runner's limit minus %s: %s", got, suiteReportMargin, want)
	}
}
