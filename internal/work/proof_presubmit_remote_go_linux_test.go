//go:build linux

package work

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

type presubmitRemoteGoScriptFixture struct {
	t        *testing.T
	repo     string
	root     string
	hostHome string
	goBinary string
	tree     string
	source   []byte
}

func newPresubmitRemoteGoScriptFixture(t *testing.T) presubmitRemoteGoScriptFixture {
	t.Helper()
	repo, _ := initLandingRepo(t)
	writeLandingFile(t, filepath.Join(repo, ".gitignore"), "/docs_private/\n")
	landingGit(t, repo, "add", ".gitignore")
	landingGit(t, repo, "commit", "-m", "ignore test input")
	gitOutput := func(args ...string) []byte {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).Output()
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	root := t.TempDir()
	fakeGo := filepath.Join(root, "go")
	script := `#!/bin/sh
if [ "$1" = env ]; then
    case "$2" in
        GOOS) echo linux ;;
        GOARCH) echo arm64 ;;
        GOVERSION) echo go1.27.4 ;;
        GOCACHE|GOMODCACHE|GOPATH) echo "${0%/*}/cache" ;;
        *) exit 97 ;;
    esac
    exit 0
fi
slot=${PWD%/src}
expected_home="$PRESUBMIT_TEST_HOST_HOME/.cache/compound-presubmit$slot"
[ "$1" = test ] && [ "$GOTOOLCHAIN" = local ] && [ -z "$GOFLAGS" ] &&
    [ -z "${COMPOUND_HOME+x}" ] && [ "$HOME" = "$expected_home" ] &&
    [ "$(stat -c %a "$HOME")" = 700 ] && [ "$TMPDIR" = "$slot/tmp" ] || exit 98
echo "fake-slot=$slot"
echo "fake-home=$HOME"
: > file-mode
printf 'fake-mode=%s\n' "$(stat -c %a file-mode)"
if [ "${2:-}" = ignored ]; then
    [ "$(cat docs_private/profiles/fixture)" = "ignored input" ] &&
        [ -L docs_private/profiles/link ] && [ "$(readlink docs_private/profiles/link)" = fixture ]
    exit "$?"
fi
[ "${2:-}" = block ] || exit 0
(
    cd "$PRESUBMIT_TEST_HOST_HOME" || exit
    exec sleep 12
) &
child=$!
echo "fake-child=$child"
wait "$child"
`
	if err := os.WriteFile(fakeGo, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return presubmitRemoteGoScriptFixture{
		t: t, repo: repo, root: filepath.Join(root, "runs"), hostHome: t.TempDir(), goBinary: fakeGo,
		tree: strings.TrimSpace(string(gitOutput("rev-parse", "HEAD^{tree}"))), source: gitOutput("archive", "--format=tar", "HEAD"),
	}
}

func (f presubmitRemoteGoScriptFixture) run(run, tree string, body []byte, mode string) (string, int, int) {
	f.t.Helper()
	testCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	script := presubmitRemoteGoScript
	heartbeatStall := run == "heartbeat-stall"
	if heartbeatStall {
		script = strings.Replace(script, "heartbeat_limit=45", "heartbeat_limit=1", 1)
	}
	args := []string{"-c", script, "compound-presubmit", f.root, run,
		strconv.Itoa(len(f.source)), tree, "60", f.goBinary, "--", "test"}
	if mode != "" {
		args = append(args, mode)
	}
	cmd := exec.CommandContext(testCtx, "sh", args...)
	cmd.Env = append(os.Environ(), "COMPOUND_HOME=discard", "GOFLAGS=-n",
		"HOME="+f.hostHome, "PRESUBMIT_TEST_HOST_HOME="+f.hostHome)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = time.Second
	readEnd, writeEnd, err := os.Pipe()
	if err != nil {
		f.t.Fatal(err)
	}
	defer readEnd.Close()
	defer writeEnd.Close()
	cmd.Stdin = readEnd
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		f.t.Fatal(err)
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		f.t.Fatal(err)
	}
	_ = readEnd.Close()
	transferred := make(chan error, 1)
	go func() {
		_, err := writeEnd.Write(body)
		if len(body) < len(f.source) {
			_ = writeEnd.Close()
		}
		transferred <- err
	}()
	var output strings.Builder
	var process int
	var closeAt time.Time
	lines := bufio.NewScanner(stdout)
	for lines.Scan() {
		line := lines.Text()
		fmt.Fprintln(&output, line)
		if pid, ok := strings.CutPrefix(line, "fake-child="); ok {
			process, err = strconv.Atoi(pid)
			if err != nil {
				f.t.Error(err)
			}
			closeAt = time.Now()
			if heartbeatStall {
				for beat := range 11 {
					if _, err := writeEnd.Write([]byte{'.'}); err != nil {
						f.t.Errorf("remote stopped before heartbeat %d: %v", beat, err)
						break
					}
					closeAt = time.Now()
					if beat < 10 {
						time.Sleep(250 * time.Millisecond)
					}
				}
			} else {
				_ = writeEnd.Close()
			}
		}
	}
	_ = writeEnd.Close()
	err = cmd.Wait()
	if testCtx.Err() != nil || lines.Err() != nil {
		f.t.Errorf("remote script did not exit promptly: %v, scan %v, output %s", testCtx.Err(), lines.Err(), &output)
	}
	if transferErr := <-transferred; transferErr != nil && !strings.Contains(output.String(), "every slot is busy") {
		f.t.Error(transferErr)
	}
	if heartbeatStall {
		elapsed := time.Since(closeAt)
		if closeAt.IsZero() || elapsed < 500*time.Millisecond || elapsed > 5*time.Second {
			f.t.Errorf("remote exit %v after the final heartbeat is outside the expected window: %s", elapsed, &output)
		}
	}
	if !heartbeatStall && !closeAt.IsZero() && time.Since(closeAt) > 10*time.Second {
		f.t.Errorf("remote script took more than 10 seconds to exit after EOF")
	}
	code := 0
	if err != nil {
		code = ExitCodeFromRunErr(err)
	}
	return output.String(), code, process
}

func (f presubmitRemoteGoScriptFixture) assertRootEntries(want ...string) {
	f.t.Helper()
	entries, err := os.ReadDir(f.root)
	if err != nil {
		f.t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if !slices.Equal(names, want) {
		f.t.Fatalf("remote root entries = %q, want %q", names, want)
	}
	homes, err := os.ReadDir(f.slotHomes())
	if err != nil || len(homes) != 0 {
		f.t.Fatalf("isolated home survived remote exit: %v, %v", homes, err)
	}
}

func (f presubmitRemoteGoScriptFixture) slotHomes() string {
	return filepath.Join(f.hostHome, ".cache", "compound-presubmit", f.root)
}

func (f presubmitRemoteGoScriptFixture) lockSlot(slot int) {
	f.t.Helper()
	if err := os.MkdirAll(f.root, 0o700); err != nil {
		f.t.Fatal(err)
	}
	lock, err := os.OpenFile(filepath.Join(f.root, fmt.Sprintf("slot-%d.lock", slot)), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = lock.Close() })
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		f.t.Fatal(err)
	}
}

func (f presubmitRemoteGoScriptFixture) assertChildStopped(pid int) {
	f.t.Helper()
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err == nil {
		fields := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+1:]))
		if len(fields) == 0 || fields[0] != "Z" {
			f.t.Fatalf("remote Go descendant still running: %s", stat)
		}
	} else if !os.IsNotExist(err) {
		f.t.Fatal(err)
	}
}

func TestPresubmitRemoteGoLinuxLifelineAndCleanup(t *testing.T) {
	t.Parallel()
	t.Run("lifeline", func(t *testing.T) {
		f := newPresubmitRemoteGoScriptFixture(t)
		output, code, pid := f.run("lifeline", f.tree, f.source, "block")
		if pid == 0 || code == 0 || !strings.Contains(output, "presubmit-remote: end") {
			t.Fatalf("lifeline did not stop the fake Go group: pid=%d exit=%d output=%s", pid, code, output)
		}
		f.assertChildStopped(pid)
		f.assertRootEntries("slot-0.lock")
	})
	t.Run("heartbeat stalls while stdin remains open", func(t *testing.T) {
		f := newPresubmitRemoteGoScriptFixture(t)
		output, code, pid := f.run("heartbeat-stall", f.tree, f.source, "block")
		if pid == 0 || code == 0 || !strings.Contains(output, "presubmit-remote: end") {
			t.Fatalf("heartbeat did not stop the fake Go group: pid=%d exit=%d output=%s", pid, code, output)
		}
		f.assertChildStopped(pid)
		f.assertRootEntries("slot-0.lock")
	})
	t.Run("normal and file mode", func(t *testing.T) {
		f := newPresubmitRemoteGoScriptFixture(t)
		if output, code, _ := f.run("normal", f.tree, f.source, ""); code != 0 ||
			!strings.Contains(output, "presubmit-remote: start tree="+f.tree) ||
			!strings.Contains(output, "presubmit-remote: end exit=0 ") ||
			!strings.Contains(output, "fake-mode=644") ||
			!strings.Contains(output, "fake-home="+filepath.Join(f.slotHomes(), "slot-0")) {
			t.Fatalf("normal remote run exit=%d output=%s", code, output)
		}
		f.assertRootEntries("slot-0.lock")
	})
	t.Run("wipe free slot leftovers", func(t *testing.T) {
		f := newPresubmitRemoteGoScriptFixture(t)
		writeCeremonyInput(t, filepath.Join(f.root, "slot-0", "src", "leftover"), "old run")
		writeCeremonyInput(t, filepath.Join(f.slotHomes(), "slot-0", "leftover"), "old home")
		if output, code, _ := f.run("reuse", f.tree, f.source, ""); code != 0 ||
			!strings.Contains(output, "fake-slot="+filepath.Join(f.root, "slot-0")) {
			t.Fatalf("free slot was not reused: exit=%d output=%s", code, output)
		}
		f.assertRootEntries("slot-0.lock")
	})
	t.Run("skip held slot", func(t *testing.T) {
		f := newPresubmitRemoteGoScriptFixture(t)
		f.lockSlot(0)
		sentinel := filepath.Join(f.root, "slot-0", "held")
		writeCeremonyInput(t, sentinel, "other run")
		if output, code, _ := f.run("held", f.tree, f.source, ""); code != 0 ||
			!strings.Contains(output, "fake-slot="+filepath.Join(f.root, "slot-1")) {
			t.Fatalf("runner did not skip held slot: exit=%d output=%s", code, output)
		}
		if body, err := os.ReadFile(sentinel); err != nil || string(body) != "other run" {
			t.Fatalf("held slot changed: %q, %v", body, err)
		}
		f.assertRootEntries("slot-0", "slot-0.lock", "slot-1.lock")
	})
	t.Run("all four held", func(t *testing.T) {
		f := newPresubmitRemoteGoScriptFixture(t)
		for slot := range 4 {
			f.lockSlot(slot)
		}
		if output, code, _ := f.run("busy", f.tree, f.source, ""); code != 93 ||
			!strings.Contains(output, "every slot is busy") ||
			strings.Contains(output, "presubmit-remote: start") {
			t.Fatalf("all slots held: exit=%d output=%s", code, output)
		}
		f.assertRootEntries("slot-0.lock", "slot-1.lock", "slot-2.lock", "slot-3.lock")
	})
	t.Run("concatenated ignored inputs", func(t *testing.T) {
		f := newPresubmitRemoteGoScriptFixture(t)
		input := "docs_private/profiles"
		writeCeremonyInput(t, filepath.Join(f.repo, input, "fixture"), "ignored input")
		if err := os.Symlink("fixture", filepath.Join(f.repo, input, "link")); err != nil {
			t.Fatal(err)
		}
		archive := filepath.Join(t.TempDir(), "source.tar")
		if err := os.WriteFile(archive, f.source, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := appendPresubmitRemoteGoInputs(context.Background(), f.repo, f.repo, archive, []string{input}); err != nil {
			t.Fatal(err)
		}
		var err error
		f.source, err = os.ReadFile(archive)
		if err != nil {
			t.Fatal(err)
		}
		if output, code, _ := f.run("ignored", f.tree, f.source, "ignored"); code != 0 ||
			!strings.Contains(output, "presubmit-remote: start tree="+f.tree) {
			t.Fatalf("ignored inputs not extracted with the exact tracked tree: exit=%d output=%s", code, output)
		}
		f.assertRootEntries("slot-0.lock")
	})
	t.Run("short transfer", func(t *testing.T) {
		f := newPresubmitRemoteGoScriptFixture(t)
		if output, code, _ := f.run("short", f.tree, f.source[:len(f.source)-1], ""); code != 95 ||
			!strings.Contains(output, "source transfer was short") ||
			strings.Contains(output, "presubmit-remote: start") || strings.Contains(output, "fake-slot=") {
			t.Fatalf("short transfer exit=%d output=%s", code, output)
		}
		f.assertRootEntries("slot-0.lock")
	})
	t.Run("tree mismatch", func(t *testing.T) {
		f := newPresubmitRemoteGoScriptFixture(t)
		if output, code, _ := f.run("mismatch", strings.Repeat("1", len(f.tree)), f.source, ""); code != 94 ||
			strings.Contains(output, "presubmit-remote: start") || !strings.Contains(output, "tree mismatch") {
			t.Fatalf("wrong-tree run exit=%d output=%s", code, output)
		}
		f.assertRootEntries("slot-0.lock")
	})
}
