// Package-level falsifiers for the governed execution adapter
// `internal/work/tmux_runner.go`. Tests target a real tmux server rooted
// at a private socket so the operator's running tmux stays untouched.
// Every assertion exercises production Create / SessionStatus / Kill
// against real tmux (the only seam injected is a private socket prefix
// and a *exec.Cmd factory that records argv from production code).
//
// What the tests cover:
//   - TmuxRunner.Create uses the approved new-session -> set-option
//     remain-on-exit on -> respawn-pane -k -c DIR -- sh cd-guard launch
//     sequence, preserving argv verbatim behind the guard and NOT
//     launching the real command in new-session. Verified by capturing
//     the actual production argv via the tmuxCmd factory.
//   - A respawn-pane failure leaves the half-created session intact
//     (TmuxRunner never kills); the opaque error mentions respawn-pane.
//   - A set-option remain-on-exit failure leaves the half-created
//     session intact; the opaque error mentions set-option.
//   - SessionStatus queries `#{pane_dead}`, `#{pane_dead_status}` and
//     `#{pane_dead_signal}` -- NOT #{EXIT_CODE}/#{EXIT_SIGNAL}, and
//     returns ExitCode=-1 when no observed exit value is available.
//   - Real /bin/true and /bin/false delegated sessions: SessionStatus
//     reflects observed exit 0 vs 1 (NOT 0/1 ambiguity, NOT 0/-1).
package work

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func runTmux(sock string, args ...string) error {
	full := append([]string{"-S", sock}, args...)
	cmd := exec.Command("tmux", full...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if len(out) > 0 {
			return fmt.Errorf("tmux %v: %v: %s", args, err, strings.TrimSpace(string(out)))
		}
		return fmt.Errorf("tmux %v: %v", args, err)
	}
	return nil
}

func runTmuxCapture(sock string, args ...string) (string, error) {
	full := append([]string{"-S", sock}, args...)
	cmd := exec.Command("tmux", full...)
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return "", fmt.Errorf("tmux %v: %v", args, strings.TrimSpace(string(exitErr.Stderr)))
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func newPrivateTmuxServer(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not in PATH; integration test skipped")
	}
	// Use os.MkdirTemp("/tmp", ...) rather than t.TempDir() -- macOS's
	// tmux socket sun_path limit (~104 chars) rejects the deeply-nested
	// paths Go's TempDir produces on CI / developer machines.
	dir, err := os.MkdirTemp("/tmp", "tsx-")
	if err != nil {
		t.Fatalf("mkdir tmp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "t.sock")
	t.Cleanup(func() {
		_ = runTmux(sock, "kill-server")
	})
	ctx, cancel := loadTestsTmuxContext(t)
	defer cancel()
	out, err := exec.CommandContext(ctx, "tmux", "-f", "/dev/null", "-S", sock,
		"start-server", ";", "set-option", "-s", "exit-empty", "off", ";",
		"show-options", "-sv", "exit-empty").CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "off" {
		t.Fatalf("start private tmux server: %v: %s", err, out)
	}
	return sock
}

// hostCanRespawnPanes probes whether this HOST can respawn a tmux pane at all right
// now, driving tmux directly rather than the code under test.
//
// It exists to separate two failures that produce the identical error string.
// TmuxRunner.Create reports `tmux respawn-pane failed: exit 1` with tmux's stderr
// deliberately withheld (opaqueExitOnly, for privacy), so "the host cannot give us a
// pane" and "our respawn argv is wrong" are indistinguishable from the error alone.
// Skipping on the message would therefore hide a real Create regression, and failing
// on it reds the suite for unrelated host load.
//
// Observed 2026-07-25 (find_4a206b688909): a full-suite run failed here with
// `create /usr/bin/true: tmux respawn-pane failed: exit 1` on a host running 163
// tmux sessions from other lanes. The same test passed alone and the package passed
// on re-run, with no code change — the result was a property of the host, not the
// code. A test that reds for reasons unrelated to the code teaches the reader that
// red runs are noise, and then the next real red gets waved off too.
//
// Probe succeeds + our Create fails => our bug, fail loudly.
// Probe fails                       => the host cannot host the test, skip with why.
func hostCanRespawnPanes(sock string) bool {
	const probe = "probe-host-can-respawn"
	_ = runTmux(sock, "kill-session", "-t", probe)
	if err := runTmux(sock, "new-session", "-d", "-s", probe, "/bin/sh", "-c", "sleep 30"); err != nil {
		return false
	}
	defer func() { _ = runTmux(sock, "kill-session", "-t", probe) }()
	if err := runTmux(sock, "set-option", "-t", probe, "remain-on-exit", "on"); err != nil {
		return false
	}
	return runTmux(sock, "respawn-pane", "-k", "-t", probe, "--", "/bin/sh", "-c", "exit 0") == nil
}

func sessionExistsOnSock(t *testing.T, sock, name string) bool {
	t.Helper()
	return runTmux(sock, "has-session", "-t", name) == nil
}

// capturingRunner routes TmuxRunner through a private tmux server and
// captures every production-side argv call. It exposes a per-subcommand
// failure shim backed by /bin/false (exec returns *exec.ExitError) so
// failure tests run production code paths -- not a duplicate mirror.
type capturingRunner struct {
	*TmuxRunner
	sock     string
	mu       sync.Mutex
	calls    [][]string
	guards   []string
	failStep map[string]bool
}

func newCapturingRunner(t *testing.T, sock string) *capturingRunner {
	t.Helper()
	r := &TmuxRunner{}
	r.setTestSocketPrefix(sock)
	// Resolve a real "false" binary once. macOS lacks /bin/false; PATH
	// lookups find /usr/bin/false (or a Homebrew coreutils variant).
	falsePath, ferr := exec.LookPath("false")
	if ferr != nil {
		t.Skip("`false` not in PATH")
	}
	cr := &capturingRunner{
		TmuxRunner: r,
		sock:       sock,
		calls:      [][]string{},
		failStep:   map[string]bool{},
	}
	r.setTestCommandFactory(func(argv []string) *exec.Cmd {
		// argv is the SUB-command-only argv: TmuxRunner has already
		// applied `-S <sock>` to the *exec.Cmd path but not to the
		// factory's argv so asserts on production ordering stay simple.
		cr.mu.Lock()
		step, guard := argv, ""
		if len(argv) > 6 && argv[0] == "list-panes" && argv[1] == "-t" && argv[3] == "-F" && argv[5] == ";" {
			step, guard = argv[6:], argv[2]
		}
		cr.calls = append(cr.calls, append([]string(nil), step...))
		cr.guards = append(cr.guards, guard)
		sub := ""
		if len(step) > 0 {
			sub = step[0]
		}
		fail := cr.failStep[sub]
		cr.mu.Unlock()
		if fail {
			// falsePath exits 1; Run() returns *exec.ExitError. The
			// runner reads Run() and surfaces an opaque, argv-free error.
			return exec.Command(falsePath)
		}
		return exec.Command("tmux", append([]string{"-S", sock}, argv...)...)
	})
	return cr
}

func (cr *capturingRunner) forceFail(sub string) {
	cr.mu.Lock()
	cr.failStep[sub] = true
	cr.mu.Unlock()
}

func (cr *capturingRunner) recorded() [][]string {
	cr.mu.Lock()
	defer cr.mu.Unlock()
	out := make([][]string, len(cr.calls))
	for i, c := range cr.calls {
		out[i] = append([]string(nil), c...)
	}
	return out
}

func (cr *capturingRunner) recordedGuards() []string {
	cr.mu.Lock()
	defer cr.mu.Unlock()
	return append([]string(nil), cr.guards...)
}

func TestTmuxRunnerCreateLaunchOrderAgainstProduction(t *testing.T) {
	sock := newPrivateTmuxServer(t)
	cr := newCapturingRunner(t, sock)
	dir := t.TempDir()
	if err := cr.Create("sess-launch-order", dir, "/bin/cat", nil); err != nil {
		t.Fatalf("create: %v", err)
	}
	t.Cleanup(func() { _ = cr.Kill("sess-launch-order") })

	calls := cr.recorded()
	if len(calls) < 3 {
		t.Fatalf("captured %d tmux calls, want >=3: %+v", len(calls), calls)
	}
	first := calls[0]
	if first[0] != "new-session" || first[1] != "-d" || first[2] != "-s" || first[3] != "sess-launch-order" || first[4] != "-n" || !strings.HasPrefix(first[5], "compound-launch-") || first[6] != "-c" || first[7] != dir {
		t.Fatalf("new-session argv wrong (production): %v", first)
	}
	for _, tok := range first {
		if tok == "/bin/cat" {
			t.Fatalf("new-session launched the real command (forbidden): %v", first)
		}
	}
	second := calls[1]
	if second[0] != "set-option" || second[1] != "-t" || !validTmuxSessionID(second[2]) || second[3] != "remain-on-exit" || second[4] != "on" {
		t.Fatalf("set-option argv wrong (production): %v", second)
	}
	guards := cr.recordedGuards()
	launchWindow := second[2] + ":=" + first[5]
	if guards[0] != "" {
		t.Fatalf("new-session ran behind a guard: %q", guards[0])
	}
	for i := 1; i < len(calls); i++ {
		if guards[i] != launchWindow {
			t.Fatalf("%s ran behind guard %q, want %q", calls[i][0], guards[i], launchWindow)
		}
	}
	third := calls[2]
	// The sh cd-guard is a regression tripwire, not style: without it a
	// wedged tmux server (deleted server cwd, observed 2026-07-24)
	// ignores -c, panes start with an invalid cwd, and bun-compiled
	// harness binaries die at spawn with an opaque ENOENT while the
	// RunAttempt rots in `running`. $0 must be the workspace and the
	// caller argv must follow verbatim after the script.
	want := []string{
		"respawn-pane", "-k", "-c", dir, "-t", launchWindow, "--",
		"/bin/sh", "-c", `cd -- "$0" && exec "$@"`, dir, "/bin/cat"}
	if len(third) != len(want) {
		t.Fatalf("respawn-pane argv wrong (cd-guard or verbatim args missing): got %v want %v", third, want)
	}
	for i := range want {
		if third[i] != want[i] {
			t.Fatalf("respawn-pane argv[%d] = %q, want %q (full: %v)", i, third[i], want[i], third)
		}
	}
}

func TestTmuxRunnerCreateWithEnvironmentInstallsOpaqueValuesBeforeRespawn(t *testing.T) {
	sock := newPrivateTmuxServer(t)
	cr := newCapturingRunner(t, sock)
	dir := t.TempDir()
	opaque := `opaque value $(never-execute); "quoted"`
	if err := cr.CreateWithEnvironment(
		"sess-environment",
		dir,
		"/bin/cat",
		nil,
		map[string]string{
			"SB_LAUNCH_PROFILE_ID": "claude-minimax",
			"COMPOUND_WORK_ID":     opaque,
		},
	); err != nil {
		t.Fatalf("create with environment: %v", err)
	}
	t.Cleanup(func() { _ = cr.Kill("sess-environment") })

	calls := cr.recorded()
	if len(calls) < 5 {
		t.Fatalf("captured %d tmux calls, want >=5: %+v", len(calls), calls)
	}
	if calls[2][0] != "set-environment" ||
		calls[2][3] != "COMPOUND_WORK_ID" ||
		calls[2][4] != opaque {
		t.Fatalf("first sorted environment value was not passed as one opaque argv: %v", calls[2])
	}
	if calls[3][0] != "set-environment" ||
		calls[3][3] != "SB_LAUNCH_PROFILE_ID" ||
		calls[3][4] != "claude-minimax" {
		t.Fatalf("second sorted environment value was not passed exactly: %v", calls[3])
	}
	if calls[4][0] != "respawn-pane" {
		t.Fatalf("environment was not installed before supervised respawn: %+v", calls)
	}
	got, err := runTmuxCapture(sock, "show-environment", "-t", "sess-environment", "COMPOUND_WORK_ID")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(got) != "COMPOUND_WORK_ID="+opaque {
		t.Fatalf("tmux session environment = %q, want exact opaque value", got)
	}
}

// TestTmuxRunnerCreatePaneCwdIsWorkspace proves the pane's REAL working
// directory is the workspace by observing behavior, not argv: the spawned
// command writes $(pwd) to a file. This is the test that fails if the
// cd-guard regresses to -c-only on a server that honors -c but would not
// on a wedged one — the guard must hold regardless.
func TestTmuxRunnerCreatePaneCwdIsWorkspace(t *testing.T) {
	sock := newPrivateTmuxServer(t)
	cr := newCapturingRunner(t, sock)
	dir := t.TempDir()
	out := dir + "/pwd.txt"
	// Publish by rename: `pwd > out` creates the file before writing it, so a
	// poll between the two read "" and failed under load.
	if err := cr.Create("sess-cwd-proof", dir, "/bin/sh", []string{"-c", "pwd > " + out + ".tmp && mv " + out + ".tmp " + out}); err != nil {
		t.Fatalf("create: %v", err)
	}
	t.Cleanup(func() { _ = cr.Kill("sess-cwd-proof") })
	loadTestsWaitTmuxEvent(t, "pane cwd proof file", func(context.Context) (bool, error) {
		body, err := os.ReadFile(out)
		if os.IsNotExist(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		got := strings.TrimSpace(string(body))
		resolved, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return false, err
		}
		if got != dir && got != resolved {
			return false, fmt.Errorf("pane cwd = %q, want workspace %q", got, dir)
		}
		return true, nil
	})
}

func TestTmuxRunnerCreateSetOptionFailureDoesNotKill(t *testing.T) {
	sock := newPrivateTmuxServer(t)
	cr := newCapturingRunner(t, sock)
	cr.forceFail("set-option")
	dir := t.TempDir()
	err := cr.Create("sess-set-fail", dir, "/bin/cat", nil)
	if err == nil {
		t.Fatalf("create must fail when set-option fails")
	}
	if !strings.Contains(err.Error(), "set-option") {
		t.Fatalf("error must mention set-option: %v", err)
	}
	if strings.Contains(err.Error(), "/bin/cat") || strings.Contains(err.Error(), "/bin/false") {
		t.Fatalf("error leaks argv: %v", err)
	}
	// CRITICAL: no kill-session issued for the partial create.
	for _, c := range cr.recorded() {
		if c[0] == "kill-session" {
			t.Fatalf("TmuxRunner issued kill-session on partial create (forbidden): %v", c)
		}
	}
	// respawn-pane MUST NOT be reached because set-option failed first.
	for _, c := range cr.recorded() {
		if c[0] == "respawn-pane" {
			t.Fatalf("respawn-pane reached when set-option failed: %v", c)
		}
	}
	// The orphan session really exists on the private server -- the
	// orchestrator (not the runner) is what classifies it as ambiguous.
	if !sessionExistsOnSock(t, sock, "sess-set-fail") {
		t.Fatalf("partial session should exist on private server (orchestrator will probe)")
	}
}

func TestTmuxRunnerCreateRespawnFailureDoesNotKill(t *testing.T) {
	sock := newPrivateTmuxServer(t)
	cr := newCapturingRunner(t, sock)
	cr.forceFail("respawn-pane")
	dir := t.TempDir()
	err := cr.Create("sess-rsp-fail", dir, "/bin/cat", nil)
	if err == nil {
		t.Fatalf("create must fail when respawn-pane fails")
	}
	if !strings.Contains(err.Error(), "respawn-pane") {
		t.Fatalf("error must mention respawn-pane: %v", err)
	}
	if strings.Contains(err.Error(), "/bin/cat") || strings.Contains(err.Error(), "/bin/false") {
		t.Fatalf("error leaks argv: %v", err)
	}
	for _, c := range cr.recorded() {
		if c[0] == "kill-session" {
			t.Fatalf("TmuxRunner issued kill-session on partial create (forbidden): %v", c)
		}
	}
	if !sessionExistsOnSock(t, sock, "sess-rsp-fail") {
		t.Fatalf("partial session should exist on private server (orchestrator will probe)")
	}
}

func TestTmuxRunnerRespawnFailureNeverEchoesCommandArguments(t *testing.T) {
	sock := newPrivateTmuxServer(t)
	r := NewTmuxRunner()
	const privateArg = "SYNTHETIC-PRIVATE-UTTERANCE"
	r.setTestCommandFactory(func(argv []string) *exec.Cmd {
		if slices.Contains(argv, "respawn-pane") {
			return exec.Command("sh", "-c", "echo "+privateArg+" >&2; exit 1")
		}
		return exec.Command("tmux", append([]string{"-S", sock}, argv...)...)
	})
	err := r.Create("sess-private-error", t.TempDir(), "/usr/bin/false", []string{privateArg})
	if err == nil {
		t.Fatal("respawn failure must surface")
	}
	if strings.Contains(err.Error(), privateArg) || strings.Contains(err.Error(), "/usr/bin/false") {
		t.Fatalf("respawn error leaked command arguments: %v", err)
	}
}

func TestTmuxRunnerSessionStatusMalformedOutputIsUncertain(t *testing.T) {
	r := NewTmuxRunner()
	r.setTestCommandFactory(func(argv []string) *exec.Cmd {
		return exec.Command("sh", "-c", "printf malformed")
	})
	status, err := r.SessionStatus("sess-malformed")
	if err == nil || status.UnknownReason == "" || status.ExitCode != -1 {
		t.Fatalf("malformed status = %+v err=%v", status, err)
	}
}

func TestTmuxRunnerSessionStatusTrueAndFalseExit(t *testing.T) {
	sock := newPrivateTmuxServer(t)
	r := NewTmuxRunner()
	r.setTestSocketPrefix(sock)

	// Resolve real `true` and `false` absolute paths via LookPath -- the
	// tmux process must execve a real binary or pane_dead_status will
	// reflect a 127/command-not-found rather than 0 / 1. macOS lacks
	// /bin/{true,false}; LookPath finds them under /usr/bin.
	truePath, err := exec.LookPath("true")
	if err != nil {
		t.Skip("`true` not in PATH")
	}
	falsePath, err := exec.LookPath("false")
	if err != nil {
		t.Skip("`false` not in PATH")
	}

	dir1 := t.TempDir()
	if err := r.Create("sess-true", dir1, truePath, nil); err != nil {
		t.Fatalf("create %s: %v", truePath, err)
	}
	t.Cleanup(func() { _ = r.Kill("sess-true") })
	waitPaneDead(t, sock, "sess-true")
	stTrue, err := r.SessionStatus("sess-true")
	if err != nil {
		t.Fatalf("status %s: %v", truePath, err)
	}
	if !stTrue.Exists || !stTrue.PaneDead {
		t.Fatalf("expected exists+dead for true, got %+v", stTrue)
	}
	if stTrue.ExitCode != 0 {
		t.Fatalf("true observed exit = %d, want 0 (got %+v)", stTrue.ExitCode, stTrue)
	}

	dir2 := t.TempDir()
	if err := r.Create("sess-false", dir2, falsePath, nil); err != nil {
		t.Fatalf("create %s: %v", falsePath, err)
	}
	t.Cleanup(func() { _ = r.Kill("sess-false") })
	waitPaneDead(t, sock, "sess-false")
	stFalse, err := r.SessionStatus("sess-false")
	if err != nil {
		t.Fatalf("status %s: %v", falsePath, err)
	}
	if !stFalse.PaneDead {
		t.Fatalf("expected pane_dead for false, got %+v", stFalse)
	}
	if stFalse.ExitCode != 1 {
		t.Fatalf("false observed exit = %d, want 1 (got %+v)", stFalse.ExitCode, stFalse)
	}
}

func TestTmuxRunnerSessionStatusLivePaneReturnsMinusOne(t *testing.T) {
	sock := newPrivateTmuxServer(t)
	r := NewTmuxRunner()
	r.setTestSocketPrefix(sock)
	dir := t.TempDir()
	if err := r.Create("sess-live", dir, "/bin/cat", nil); err != nil {
		t.Fatalf("create: %v", err)
	}
	t.Cleanup(func() { _ = r.Kill("sess-live") })
	st, err := r.SessionStatus("sess-live")
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if !st.Exists || st.PaneDead {
		t.Fatalf("live pane wrong: %+v", st)
	}
	if st.ExitCode != -1 {
		t.Fatalf("live pane ExitCode = %d, want -1 (unknown)", st.ExitCode)
	}
}

func waitPaneDead(t *testing.T, sock, name string) {
	t.Helper()
	loadTestsWaitTmuxEvent(t, "dead pane "+name, func(ctx context.Context) (bool, error) {
		out, err := exec.CommandContext(ctx, "tmux", "-S", sock, "list-panes", "-t", name, "-F", "#{pane_dead}").CombinedOutput()
		if err != nil {
			return false, fmt.Errorf("list-panes: %w: %s", err, out)
		}
		return strings.TrimSpace(string(out)) == "1", nil
	})
}

func loadTestsTmuxContext(t *testing.T) (context.Context, context.CancelFunc) {
	if deadline, ok := t.Deadline(); ok {
		return context.WithDeadline(t.Context(), deadline.Add(-250*time.Millisecond))
	}
	return context.WithCancel(t.Context())
}

func loadTestsWaitTmuxEvent(t *testing.T, event string, observe func(context.Context) (bool, error)) {
	t.Helper()
	ctx, cancel := loadTestsTmuxContext(t)
	defer cancel()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		ready, err := observe(ctx)
		if err != nil {
			t.Fatalf("wait for %s: %v", event, err)
		}
		if ready {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("wait for %s: %v", event, ctx.Err())
		case <-tick.C:
		}
	}
}

func TestTmuxRunnerCreateCheckedRefusesBeforeRespawn(t *testing.T) {
	sock := newPrivateTmuxServer(t)
	cr := newCapturingRunner(t, sock)
	checked := false
	err := cr.CreateWithEnvironmentChecked(
		"sess-checked",
		t.TempDir(),
		"/bin/cat",
		nil,
		map[string]string{"CLAUDE_SEAT_PROFILE": "/fixture/profile"},
		func() error {
			checked = true
			if calls := cr.recorded(); len(calls) == 0 || calls[len(calls)-1][0] != "set-environment" {
				t.Errorf("check ran before the session environment was installed: %+v", calls)
			}
			return errors.New("launcher environment changed before start")
		},
	)
	t.Cleanup(func() { _ = cr.Kill("sess-checked") })
	if !checked {
		t.Fatal("pre-start check never ran")
	}
	if err == nil || !strings.Contains(err.Error(), "launcher environment changed before start") {
		t.Fatalf("create error = %v, want the pre-start refusal", err)
	}
	killed := false
	for _, call := range cr.recorded() {
		if call[0] == "respawn-pane" {
			t.Fatalf("respawn-pane ran after the pre-start check refused: %+v", cr.recorded())
		}
		killed = killed || call[0] == "kill-session"
	}
	var refused *SessionPreStartRefusedError
	if !errors.As(err, &refused) || refused.CleanupErr != nil || !killed {
		t.Fatalf("pre-start refusal = %#v killed=%v, want a clean refusal that removed the empty session", err, killed)
	}
	if exists, _ := cr.Has("sess-checked"); exists {
		t.Fatal("empty session still exists after the refusal")
	}
}

func TestTmuxRunnerPreStartRefusalNeverKillsAPrefixSibling(t *testing.T) {
	sock := newPrivateTmuxServer(t)
	cr := newCapturingRunner(t, sock)
	if err := runTmux(sock, "new-session", "-d", "-s", "sess-gone-sibling", "/bin/sh", "-c", "sleep 60"); err != nil {
		t.Fatalf("sibling session: %v", err)
	}
	t.Cleanup(func() { _ = cr.Kill("sess-gone-sibling") })
	err := cr.CreateWithEnvironmentChecked("sess-gone", t.TempDir(), "/bin/cat", nil, nil, func() error {
		if err := runTmux(sock, "kill-session", "-t", "=sess-gone"); err != nil {
			t.Errorf("remove the new session during the check: %v", err)
		}
		return errors.New("launcher environment changed before start")
	})
	var refused *SessionPreStartRefusedError
	if !errors.As(err, &refused) || refused.CleanupErr == nil {
		t.Fatalf("refusal = %#v, want a refusal whose cleanup reports the vanished session", err)
	}
	if exists, hasErr := cr.Has("sess-gone-sibling"); hasErr != nil || !exists {
		t.Fatalf("refusal cleanup removed a different session with the same prefix: exists=%v err=%v", exists, hasErr)
	}
}

func TestTaggedTmuxSessionIDNeedsOneTaggedID(t *testing.T) {
	for output, want := range map[string]string{
		"compound-session-id:$12":                  "$12",
		"hook says hi\ncompound-session-id:$3\n$9": "$3",
		"$4":                         "",
		"compound-session-id:$":      "",
		"compound-session-id:$1x":    "",
		"compound-session-id:sess-1": "",
		"compound-session-id:$1\ncompound-session-id:$2": "",
		"compound-session-id:$1:0.0":                     "",
		"compound-session-id:\ncompound-session-id:$2":   "",
		"": "",
	} {
		got, err := taggedTmuxSessionID(output)
		if want == "" {
			if err == nil {
				t.Fatalf("taggedTmuxSessionID(%q) = %q, want an error", output, got)
			}
			continue
		}
		if err != nil || got != want {
			t.Fatalf("taggedTmuxSessionID(%q) = %q, %v, want %q", output, got, err, want)
		}
	}
}

func TestTmuxRunnerCreateIgnoresHookOutputAroundTheSessionID(t *testing.T) {
	sock := newPrivateTmuxServer(t)
	r := NewTmuxRunner()
	r.setTestCommandFactory(func(argv []string) *exec.Cmd {
		if len(argv) > 0 && argv[0] == "new-session" {
			return exec.Command("/bin/sh", append([]string{"-c", `echo "$9 from a hook"; tmux "$@"; echo '$77'`, "sh", "-S", sock}, argv...)...)
		}
		return exec.Command("tmux", append([]string{"-S", sock}, argv...)...)
	})
	if err := r.Create("sess-hook-noise", t.TempDir(), "/bin/cat", nil); err != nil {
		t.Fatalf("create with hook output: %v", err)
	}
	t.Cleanup(func() { _ = runTmux(sock, "kill-session", "-t", "=sess-hook-noise") })
	got, err := runTmuxCapture(sock, "show-options", "-t", "sess-hook-noise", "remain-on-exit")
	if err != nil || !strings.Contains(got, "on") {
		t.Fatalf("remain-on-exit on the new session = %q, %v", got, err)
	}
}

func TestTmuxRunnerVanishedSessionNeverRespawnsAPrefixSibling(t *testing.T) {
	sock := newPrivateTmuxServer(t)
	cr := newCapturingRunner(t, sock)
	if err := runTmux(sock, "new-session", "-d", "-s", "sess-vanish-sibling", "/bin/sh", "-c", "sleep 60"); err != nil {
		t.Fatalf("sibling session: %v", err)
	}
	t.Cleanup(func() { _ = runTmux(sock, "kill-session", "-t", "=sess-vanish-sibling") })
	before, err := runTmuxCapture(sock, "list-panes", "-t", "=sess-vanish-sibling", "-F", "#{pane_pid}")
	if err != nil {
		t.Fatalf("sibling pane: %v", err)
	}
	err = cr.CreateWithEnvironmentChecked("sess-vanish", t.TempDir(), "/bin/cat", nil, nil, func() error {
		return runTmux(sock, "kill-session", "-t", "=sess-vanish")
	})
	if err == nil {
		t.Fatal("create succeeded although its session vanished before start")
	}
	after, err := runTmuxCapture(sock, "list-panes", "-t", "=sess-vanish-sibling", "-F", "#{pane_pid}")
	if err != nil || after != before {
		t.Fatalf("sibling pane changed from %q to %q (%v): the respawn hit a different session", before, after, err)
	}
	for _, call := range cr.recorded() {
		if call[0] == "respawn-pane" && !strings.Contains(call[5], ":=compound-launch-") {
			t.Fatalf("respawn-pane targeted %q, not the launch window", call[5])
		}
	}
}

func restartTmuxServerWithStranger(t *testing.T, sock, wantID string) string {
	t.Helper()
	return restartTmuxServerWithNamedStranger(t, sock, "stranger", wantID)
}

func startStrangerTmuxServer(sock, name string) ([]byte, error) {
	return exec.Command("tmux", "-f", "/dev/null", "-S", sock, "new-session", "-d", "-s", name, "-P", "-F", "#{session_id}", "/bin/sh", "-c", "sleep 60").CombinedOutput()
}

func restartTmuxServerWithNamedStranger(t *testing.T, sock, name, wantID string) string {
	t.Helper()
	if err := runTmux(sock, "kill-server"); err != nil {
		t.Fatalf("stop the tmux server: %v", err)
	}
	out, err := startStrangerTmuxServer(sock, name)
	for deadline := time.Now().Add(10 * time.Second); err != nil && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
		out, err = startStrangerTmuxServer(sock, name)
	}
	if err != nil {
		t.Fatalf("start a new tmux server with a stranger session: %v: %s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != wantID {
		t.Fatalf("stranger session id = %q, want the reused id %q", got, wantID)
	}
	pid, err := runTmuxCapture(sock, "list-panes", "-t", "="+name, "-F", "#{pane_pid}")
	if err != nil {
		t.Fatalf("stranger pane: %v", err)
	}
	return pid
}

func launchSessionID(t *testing.T, cr *capturingRunner) string {
	t.Helper()
	for _, guard := range cr.recordedGuards() {
		if guard != "" {
			return strings.SplitN(guard, ":", 2)[0]
		}
	}
	t.Fatal("no guarded tmux step was recorded")
	return ""
}

func TestTmuxRunnerRestartedServerNeverRespawnsTheReusedSessionID(t *testing.T) {
	sock := newPrivateTmuxServer(t)
	cr := newCapturingRunner(t, sock)
	before := ""
	err := cr.CreateWithEnvironmentChecked("sess-restart", t.TempDir(), "/bin/cat", nil, nil, func() error {
		before = restartTmuxServerWithStranger(t, sock, launchSessionID(t, cr))
		return nil
	})
	if err == nil {
		t.Fatal("create succeeded although its tmux server was replaced before start")
	}
	after, err := runTmuxCapture(sock, "list-panes", "-t", "=stranger", "-F", "#{pane_pid}")
	if err != nil || after != before {
		t.Fatalf("stranger pane changed from %q to %q (%v): the respawn hit a reused session id", before, after, err)
	}
}

func TestTmuxRunnerRestartedServerRefusalNeverKillsTheReusedSessionID(t *testing.T) {
	sock := newPrivateTmuxServer(t)
	cr := newCapturingRunner(t, sock)
	before := ""
	err := cr.CreateWithEnvironmentChecked("sess-restart-refused", t.TempDir(), "/bin/cat", nil, nil, func() error {
		before = restartTmuxServerWithStranger(t, sock, launchSessionID(t, cr))
		return errors.New("launcher environment changed before start")
	})
	var refused *SessionPreStartRefusedError
	if !errors.As(err, &refused) || refused.CleanupErr == nil {
		t.Fatalf("refusal = %#v, want a refusal whose cleanup reports the replaced session", err)
	}
	after, err := runTmuxCapture(sock, "list-panes", "-t", "=stranger", "-F", "#{pane_pid}")
	if err != nil || after != before {
		t.Fatalf("stranger pane changed from %q to %q (%v): the cleanup hit a reused session id", before, after, err)
	}
}

func TestTmuxRunnerKillLaunchedRemovesOnlyItsOwnLaunch(t *testing.T) {
	sock := newPrivateTmuxServer(t)
	cr := newCapturingRunner(t, sock)
	if err := cr.KillLaunched("sess-never-launched", 1); err == nil {
		t.Fatal("KillLaunched accepted a session this runner never launched")
	}
	launch, err := cr.CreateLaunch("sess-kill-launched", t.TempDir(), "/bin/cat", nil, nil, nil)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := cr.KillLaunched("sess-kill-launched", launch+1); err == nil {
		t.Fatal("KillLaunched accepted another launch's identity")
	}
	if err := cr.KillLaunched("sess-kill-launched", launch); err != nil {
		t.Fatalf("KillLaunched: %v", err)
	}
	if err := runTmux(sock, "has-session", "-t", "=sess-kill-launched"); err == nil {
		t.Fatal("the launched session is still alive after KillLaunched")
	}
	if err := cr.KillLaunched("sess-kill-launched", launch); err == nil {
		t.Fatal("KillLaunched accepted a launch it had already removed")
	}
}

func TestTmuxRunnerRestartedServerRollbackNeverKillsTheReusedSessionID(t *testing.T) {
	for _, finalizer := range []string{"direct", "spawn-failure", "launch-evidence"} {
		t.Run(finalizer, func(t *testing.T) {
			sock := newPrivateTmuxServer(t)
			cr := newCapturingRunner(t, sock)
			const name = "sess-restart-rollback"
			if err := cr.Create(name, t.TempDir(), "/bin/cat", nil); err != nil {
				t.Fatalf("create: %v", err)
			}
			launch := mustLaunch(t, cr.TmuxRunner, name)
			before := restartTmuxServerWithNamedStranger(t, sock, name, launchSessionID(t, cr))
			var err error
			switch finalizer {
			case "direct":
				err = killDefinitelyOwnedSession(cr, &DelegateBinding{Session: name, launch: launch})
			case "spawn-failure":
				s := newExperimentalDelegateStore(t)
				wID := prepareClaimedWork(t, s, "codex", "", "")
				out := DelegateResult{WorkID: wID}
				b := &DelegateBinding{Session: name, Harness: "codex", RunAttemptID: "ratt_rollback", launch: launch}
				err = s.finalizeSpawnFailureAfterBinding(&out, cr, wID, b, "codex", "claimed", errors.New("spawn evidence failed"), false, false, fixedNow)
				if out.Status != "spawned" || out.Binding != b {
					t.Fatalf("spawn-failure finalizer result = %+v, want the live binding kept", out)
				}
			case "launch-evidence":
				s := newExperimentalDelegateStore(t)
				wID := prepareClaimedWork(t, s, "codex", "", "")
				b := &DelegateBinding{Session: name, Harness: "codex", RunAttemptID: "ratt_rollback", launch: launch}
				var out DelegateResult
				out, err = s.finalizeLaunchEvidenceFailure(DelegateResult{WorkID: wID}, cr, b, "codex", "claimed", errors.New("launch evidence failed"), false, fixedNow)
				if out.Status != "spawned" || out.Binding != b {
					t.Fatalf("launch-evidence finalizer result = %+v, want the live binding kept", out)
				}
			}
			if err == nil {
				t.Fatal("rollback reported success although its tmux server was replaced")
			}
			after, perr := runTmuxCapture(sock, "list-panes", "-t", "="+name, "-F", "#{pane_pid}")
			if perr != nil || after != before {
				t.Fatalf("stranger pane changed from %q to %q (%v): the rollback hit a session that reused the name and id", before, after, perr)
			}
		})
	}
}

func TestTmuxRunnerRefusesARelaunchUntilTheEarlierLaunchIsResolved(t *testing.T) {
	for _, resolve := range []string{"release", "kill", "kill-launched"} {
		t.Run(resolve, func(t *testing.T) {
			sock := newPrivateTmuxServer(t)
			cr := newCapturingRunner(t, sock)
			const name = "sess-relaunch"
			t.Cleanup(func() { _ = runTmux(sock, "kill-session", "-t", "="+name) })
			first, err := cr.CreateLaunch(name, t.TempDir(), "/bin/cat", nil, nil, nil)
			if err != nil {
				t.Fatalf("create: %v", err)
			}
			if err := runTmux(sock, "kill-session", "-t", "="+name); err != nil {
				t.Fatalf("remove the session outside the runner: %v", err)
			}
			if err := cr.Create(name, t.TempDir(), "/bin/cat", nil); err == nil {
				t.Fatal("create reused a name whose earlier launch was never committed or rolled back")
			}
			if err := cr.Create(name, t.TempDir(), "/bin/cat", nil); err == nil {
				t.Fatal("a second refused create cleared the earlier launch")
			}
			switch resolve {
			case "release":
				cr.ReleaseLaunch(name, first)
			case "kill", "kill-launched":
				cr.ReleaseLaunch(name, first)
				second, err := cr.CreateLaunch(name, t.TempDir(), "/bin/cat", nil, nil, nil)
				if err != nil {
					t.Fatalf("relaunch after release: %v", err)
				}
				var kerr error
				if resolve == "kill" {
					kerr = cr.Kill(name)
				} else {
					kerr = cr.KillLaunched(name, second)
				}
				if kerr != nil {
					t.Fatalf("%s: %v", resolve, kerr)
				}
			}
			if err := cr.Create(name, t.TempDir(), "/bin/cat", nil); err != nil {
				t.Fatalf("relaunch after %s: %v", resolve, err)
			}
		})
	}
}

func TestTmuxRunnerConcurrentCreatesOfOneNameReserveItOnce(t *testing.T) {
	sock := newPrivateTmuxServer(t)
	cr := newCapturingRunner(t, sock)
	const name = "sess-concurrent"
	t.Cleanup(func() { _ = runTmux(sock, "kill-session", "-t", "="+name) })
	const n = 8
	start := make(chan struct{})
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			errs[i] = cr.Create(name, t.TempDir(), "/bin/cat", nil)
		}(i)
	}
	close(start)
	wg.Wait()
	won := 0
	for _, err := range errs {
		switch {
		case err == nil:
			won++
		case !strings.Contains(err.Error(), "earlier launch"):
			t.Fatalf("a concurrent create reached tmux instead of being refused by the reservation: %v", err)
		}
	}
	if won != 1 {
		t.Fatalf("concurrent creates of one name: %d launched, want exactly 1", won)
	}
	if err := cr.KillLaunched(name, mustLaunch(t, cr.TmuxRunner, name)); err != nil {
		t.Fatalf("kill the one launch: %v", err)
	}
	if err := cr.Create(name, t.TempDir(), "/bin/cat", nil); err != nil {
		t.Fatalf("relaunch after the kill: %v", err)
	}
}

func TestTmuxRunnerKillLaunchedRetiresALaunchThatIsAlreadyGone(t *testing.T) {
	for _, gone := range []string{"session", "server", "stranger"} {
		t.Run(gone, func(t *testing.T) {
			sock := newPrivateTmuxServer(t)
			cr := newCapturingRunner(t, sock)
			const name = "sess-gone"
			t.Cleanup(func() { _ = runTmux(sock, "kill-session", "-t", "="+name) })
			launch, err := cr.CreateLaunch(name, t.TempDir(), "/bin/cat", nil, nil, nil)
			if err != nil {
				t.Fatalf("create: %v", err)
			}
			switch gone {
			case "session":
				if err := runTmux(sock, "kill-session", "-t", "="+name); err != nil {
					t.Fatalf("remove the session outside the runner: %v", err)
				}
			case "server":
				if err := runTmux(sock, "kill-server"); err != nil {
					t.Fatalf("stop the tmux server: %v", err)
				}
			case "stranger":
				if err := runTmux(sock, "kill-session", "-t", "="+name); err != nil {
					t.Fatalf("remove the session outside the runner: %v", err)
				}
				if err := runTmux(sock, "new-session", "-d", "-s", name, "/bin/cat"); err != nil {
					t.Fatalf("start a stranger with the same name: %v", err)
				}
			}
			if err := cr.KillLaunched(name, launch); err == nil || !strings.Contains(err.Error(), "already gone") {
				t.Fatalf("kill a launch that is already gone = %v, want an already-gone error", err)
			}
			if gone == "stranger" {
				if err := runTmux(sock, "has-session", "-t", "="+name); err != nil {
					t.Fatalf("the stranger with the same name was killed: %v", err)
				}
				if err := runTmux(sock, "kill-session", "-t", "="+name); err != nil {
					t.Fatalf("remove the stranger: %v", err)
				}
			}
			if err := cr.Create(name, t.TempDir(), "/bin/cat", nil); err != nil {
				t.Fatalf("relaunch after the gone launch was retired: %v", err)
			}
		})
	}
}

func TestTmuxRunnerReleaseBeforeTheStartLeavesTheLaunchInProgress(t *testing.T) {
	sock := newPrivateTmuxServer(t)
	cr := newCapturingRunner(t, sock)
	const name = "sess-released"
	t.Cleanup(func() { _ = runTmux(sock, "kill-session", "-t", "="+name) })
	var during uint64
	launch, err := cr.CreateLaunch(name, t.TempDir(), "/bin/cat", nil, nil, func() error {
		rec, _ := cr.launchRecord(name)
		cr.ReleaseLaunch(name, rec.token)
		during = cr.reserveLaunch(name)
		return nil
	})
	if err != nil {
		t.Fatalf("a launch released before its start = %v, want it to go on", err)
	}
	if during != 0 {
		t.Fatalf("release before the start freed the name for another launch (token %d)", during)
	}
	if rec, ok := cr.launchRecord(name); !ok || rec.target == (tmuxLaunchTarget{}) {
		t.Fatalf("the launch was not recorded after a release before its start: %+v %v", rec, ok)
	}
	if err := cr.KillLaunched(name, launch); err != nil {
		t.Fatalf("kill the launch: %v", err)
	}
}

func TestTmuxRunnerDelayedKillNeverStopsANewerLaunchOfTheSameName(t *testing.T) {
	sock := newPrivateTmuxServer(t)
	r := &TmuxRunner{}
	r.setTestSocketPrefix(sock)
	const name = "sess-kill-race"
	t.Cleanup(func() { _ = runTmux(sock, "kill-session", "-t", "="+name) })
	armed := false
	var newerErr, olderErr error
	r.setTestCommandFactory(func(argv []string) *exec.Cmd {
		if armed {
			armed = false
			olderErr = r.KillLaunched(name, mustLaunch(t, r, name))
			newerErr = r.Create(name, t.TempDir(), "/bin/cat", nil)
		}
		return exec.Command("tmux", append([]string{"-S", sock}, argv...)...)
	})
	if err := r.Create(name, t.TempDir(), "/bin/cat", nil); err != nil {
		t.Fatalf("create: %v", err)
	}
	older, ok := r.launchRecord(name)
	if !ok {
		t.Fatal("the launch was not recorded")
	}
	armed = true
	err := r.Kill(name)
	if olderErr != nil || newerErr != nil {
		t.Fatalf("setup inside the kill: KillLaunched %v, Create %v", olderErr, newerErr)
	}
	if err == nil || !strings.Contains(err.Error(), "already gone") {
		t.Fatalf("delayed Kill = %v, want an already-gone refusal", err)
	}
	newer, ok := r.launchRecord(name)
	if !ok || newer.token == older.token || newer.target == (tmuxLaunchTarget{}) {
		t.Fatalf("the newer launch record was lost: %+v", newer)
	}
	if alive, err := r.Has(name); err != nil || !alive {
		t.Fatalf("the newer session was stopped: alive=%v err=%v", alive, err)
	}
	if err := r.KillLaunched(name, newer.token); err != nil {
		t.Fatalf("the newer launch cannot be stopped: %v", err)
	}
}

func TestTmuxRunnerKillByNameHoldsTheNameWhileItRuns(t *testing.T) {
	sock := newPrivateTmuxServer(t)
	r := &TmuxRunner{}
	r.setTestSocketPrefix(sock)
	const name = "sess-kill-outside"
	t.Cleanup(func() { _ = runTmux(sock, "kill-session", "-t", "="+name) })
	if err := runTmux(sock, "new-session", "-d", "-s", name, "/bin/cat"); err != nil {
		t.Fatalf("outside session: %v", err)
	}
	var during error
	r.setTestCommandFactory(func(argv []string) *exec.Cmd {
		if len(argv) > 0 && argv[0] == "kill-session" && during == nil {
			during = r.Create(name, t.TempDir(), "/bin/cat", nil)
		}
		return exec.Command("tmux", append([]string{"-S", sock}, argv...)...)
	})
	if err := r.Kill(name); err != nil {
		t.Fatalf("kill: %v", err)
	}
	if during == nil || !strings.Contains(during.Error(), "earlier launch") {
		t.Fatalf("Create while Kill ran = %v, want the earlier-launch refusal", during)
	}
	if _, held := r.launchRecord(name); held {
		t.Fatal("Kill left its hold on the name")
	}
	if err := runTmux(sock, "has-session", "-t", "="+name); err == nil {
		t.Fatal("the outside session survived")
	}
}

func TestTmuxLaunchGoneOnlyForAMissingTargetOrServer(t *testing.T) {
	cases := map[string]bool{
		"can't find session: $3":                 true,
		"no server running on /tmp/tsx-1/t.sock": true,
		"no current target":                      true,
		"error connecting to /tmp/tsx-1/t.sock (No such file or directory)":      true,
		"error connecting to /tmp/tsx-1/t.sock (Connection refused)":             true,
		"error connecting to /tmp/tsx-1/t.sock (Permission denied)":              false,
		"server exited unexpectedly":                                             false,
		"error connecting to /tmp/connection refused/t.sock (Permission denied)": false,
	}
	for stderr, want := range cases {
		if got := tmuxLaunchGone(&tmuxOpaqueErr{sub: "list-panes", exitCode: 1, stderr: stderr}); got != want {
			t.Errorf("tmuxLaunchGone(%q) = %v, want %v", stderr, got, want)
		}
	}
	if tmuxLaunchGone(&tmuxOpaqueErr{sub: "list-panes", exitCode: 2, stderr: "can't find session: $3"}) {
		t.Error("a failure other than exit 1 was taken as a gone launch")
	}
}

func TestTmuxRunnerKillByNameNeverStopsASessionWithALongerName(t *testing.T) {
	sock := newPrivateTmuxServer(t)
	r := &TmuxRunner{}
	r.setTestSocketPrefix(sock)
	const sibling = "sess-gone-sibling"
	t.Cleanup(func() { _ = runTmux(sock, "kill-session", "-t", "="+sibling) })
	if err := runTmux(sock, "new-session", "-d", "-s", sibling, "/bin/cat"); err != nil {
		t.Fatalf("sibling session: %v", err)
	}
	if err := r.Kill("sess-gone"); err == nil {
		t.Fatal("kill of a missing name reported success")
	}
	if err := runTmux(sock, "has-session", "-t", "="+sibling); err != nil {
		t.Fatalf("kill of a missing name stopped the sibling: %v", err)
	}
}

func TestTmuxRunnerReleaseDuringAKillByNameKeepsTheHold(t *testing.T) {
	sock := newPrivateTmuxServer(t)
	r := &TmuxRunner{}
	r.setTestSocketPrefix(sock)
	const name = "sess-kill-release"
	t.Cleanup(func() { _ = runTmux(sock, "kill-session", "-t", "="+name) })
	if err := runTmux(sock, "new-session", "-d", "-s", name, "/bin/cat"); err != nil {
		t.Fatalf("outside session: %v", err)
	}
	var during error
	armed := true
	r.setTestCommandFactory(func(argv []string) *exec.Cmd {
		if armed && len(argv) > 0 && argv[0] == "kill-session" {
			armed = false
			hold, _ := r.launchRecord(name)
			r.ReleaseLaunch(name, hold.token)
			during = r.Create(name, t.TempDir(), "/bin/cat", nil)
		}
		return exec.Command("tmux", append([]string{"-S", sock}, argv...)...)
	})
	if err := r.Kill(name); err != nil {
		t.Fatalf("kill: %v", err)
	}
	if during == nil || !strings.Contains(during.Error(), "earlier launch") {
		t.Fatalf("Create after a release during Kill = %v, want the earlier-launch refusal", during)
	}
	if _, held := r.launchRecord(name); held {
		t.Fatal("Kill left its hold on the name")
	}
}

func mustLaunch(t *testing.T, r *TmuxRunner, name string) uint64 {
	t.Helper()
	rec, ok := r.launchRecord(name)
	if !ok || rec.token == 0 {
		t.Fatalf("no launch recorded for %s", name)
	}
	return rec.token
}

func TestTmuxRunnerDelayedReleaseNeverTouchesANewerLaunchOfTheSameName(t *testing.T) {
	sock := newPrivateTmuxServer(t)
	r := &TmuxRunner{}
	r.setTestSocketPrefix(sock)
	const name = "sess-release-race"
	t.Cleanup(func() { _ = runTmux(sock, "kill-session", "-t", "="+name) })
	older, err := r.CreateLaunch(name, t.TempDir(), "/bin/cat", nil, nil, nil)
	if err != nil {
		t.Fatalf("create the older launch: %v", err)
	}
	if err := r.KillLaunched(name, older); err != nil {
		t.Fatalf("stop the older launch: %v", err)
	}
	newer, err := r.CreateLaunch(name, t.TempDir(), "/bin/cat", nil, nil, nil)
	if err != nil {
		t.Fatalf("create the newer launch: %v", err)
	}
	r.ReleaseLaunch(name, older)
	if err := r.KillLaunched(name, older); err == nil {
		t.Fatal("a stop with the older launch identity was accepted")
	}
	if alive, err := r.Has(name); err != nil || !alive {
		t.Fatalf("the newer session was touched: alive=%v err=%v", alive, err)
	}
	if err := r.KillLaunched(name, newer); err != nil {
		t.Fatalf("a delayed release of the older launch broke rollback of the newer one: %v", err)
	}
	if err := runTmux(sock, "has-session", "-t", "="+name); err == nil {
		t.Fatal("the newer session survived its rollback")
	}
}
