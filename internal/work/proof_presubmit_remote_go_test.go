package work

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"compound/internal/authority/gitrepository"
)

type presubmitRemoteGoFake struct {
	t                 *testing.T
	home              string
	commands          [][]string
	gateArgs          [][]string
	archives          []string
	source            *gitrepository.Snapshot
	diff              string
	localVersion      string
	probeOutput       string
	probeExit         int
	gateOutput        string
	gateExit          int
	localExit         int
	localArgs         [][]string
	localOutput       string
	truncateArchive   bool
	gateBlock         bool
	waitForHeartbeat  bool
	holdDuringArchive bool
	realArchive       bool
	trackedTarBytes   int64
	tarEntries        map[string]presubmitRemoteGoTarEntry
}

func newPresubmitRemoteGoFake(t *testing.T) *presubmitRemoteGoFake {
	t.Helper()
	source := &gitrepository.Snapshot{
		BaseSHA: strings.Repeat("a", 40), HeadSHA: strings.Repeat("b", 40), TreeSHA: strings.Repeat("c", 40),
	}
	return &presubmitRemoteGoFake{
		t: t, source: source, localVersion: "go1.27.4", probeOutput: "go1.27.4\nlinux\narm64\n",
		gateOutput: fmt.Sprintf("presubmit-remote: start tree=%s goos=linux goarch=arm64 go=go1.27.4 load=0.53\nok test\npresubmit-remote: end exit=0 load=0.42\n", source.TreeSHA),
	}
}

func (f *presubmitRemoteGoFake) run(ctx context.Context, cmd *exec.Cmd) error {
	f.t.Helper()
	args := cmd.Args
	f.commands = append(f.commands, slices.Clone(args))
	switch {
	case args[0] == "git" && args[1] == "-C" && args[3] == "diff":
		want := []string{"diff", "--name-only", "-z", "--no-renames", "--diff-filter=d", f.source.BaseSHA, f.source.HeadSHA, "--"}
		if !slices.Equal(args[3:], want) {
			f.t.Fatalf("diff args = %q, want %q", args[3:], want)
		}
		_, _ = io.WriteString(cmd.Stdout, f.diff)
	case args[0] == "go" && args[1] == "env":
		if !slices.Equal(args[1:], []string{"env", "GOVERSION"}) {
			f.t.Fatalf("unexpected local Go env args %q", args)
		}
		_, _ = io.WriteString(cmd.Stdout, f.localVersion+"\n")
	case args[0] == "git" && args[1] == "-C" && args[3] == "archive":
		f.archives = append(f.archives, args[6])
		if f.holdDuringArchive {
			f.writeWorkerHold(`{"held":true}`)
		}
		if !slices.Equal(args[3:], []string{"archive", "--format=tar", "-o", args[6], f.source.HeadSHA}) {
			f.t.Fatalf("archive is not pinned to the captured head: %q", args)
		}
		if f.realArchive {
			if err := cmd.Run(); err != nil {
				return err
			}
			info, err := os.Stat(args[6])
			if err != nil {
				return err
			}
			f.trackedTarBytes = info.Size()
			return nil
		}
		return os.WriteFile(args[6], []byte("synthetic tar transfer"), 0o600)
	case args[0] == "git" && args[1] == "-C" && slices.Contains(args, "--git-common-dir"):
		if f.realArchive {
			return cmd.Run()
		}
		f.t.Fatalf("unexpected private input source lookup %q", args)
	case args[0] == "tar":
		f.t.Fatalf("ignored input archiving launched a child: %q", args)
	case args[0] == "ssh":
		wantSSH := []string{"-T", "-e", "none", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10",
			"-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=4", "-o", "ControlMaster=no",
			"-o", "ControlPath=none", "-o", "ClearAllForwardings=yes", "-o", "PermitLocalCommand=no",
			"-o", "ForwardAgent=no", "-o", "LogLevel=ERROR", "example-host", "--"}
		if !slices.Equal(args[1:len(args)-1], wantSSH) {
			f.t.Fatalf("SSH args = %q, want %q before remote command", args, wantSSH)
		}
		if cmd.Stdin == nil {
			if until, exists := ctx.Deadline(); !exists || time.Until(until) > 20*time.Second {
				f.t.Fatalf("probe lacks 20-second deadline: %v %t", until, exists)
			}
			_, _ = io.WriteString(cmd.Stdout, f.probeOutput)
			return presubmitRemoteGoExit(f.probeExit)
		}
		return f.runGate(ctx, cmd)
	}
	return nil
}

func (f *presubmitRemoteGoFake) runGate(ctx context.Context, cmd *exec.Cmd) error {
	f.t.Helper()
	parsed := presubmitRemoteGoParseShellArgs(f.t, cmd.Args[len(cmd.Args)-1])
	if len(parsed) < 11 || parsed[0] != "sh" || parsed[1] != "-c" || parsed[2] != presubmitRemoteGoScript ||
		parsed[3] != "compound-presubmit" || parsed[7] != f.source.TreeSHA || parsed[8] != "5400" || parsed[10] != "--" {
		f.t.Fatalf("invalid remote invocation: %q", parsed)
	}
	f.gateArgs = append(f.gateArgs, parsed)
	pipe, ok := cmd.Stdin.(*os.File)
	if !ok {
		f.t.Fatalf("SSH stdin = %T, want *os.File", cmd.Stdin)
	}
	size, err := strconv.ParseInt(parsed[6], 10, 64)
	if err != nil {
		f.t.Fatal(err)
	}
	if f.truncateArchive {
		if err := pipe.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
			f.t.Fatal(err)
		}
	}
	payload, err := io.ReadAll(io.LimitReader(pipe, size))
	if f.truncateArchive {
		if err != nil {
			return fmt.Errorf("short archive did not close the pipe: %w", err)
		}
		if int64(len(payload)) >= size {
			f.t.Fatal("archive was not truncated")
		}
		_, _ = io.WriteString(cmd.Stderr, "presubmit-remote: source transfer failed\n")
		return presubmitRemoteGoExit(95)
	}
	if err != nil || int64(len(payload)) != size {
		f.t.Fatalf("transfer got %d bytes, want %d: %v", len(payload), size, err)
	}
	if f.realArchive {
		f.tarEntries = presubmitRemoteGoTarEntries(f.t, payload[f.trackedTarBytes:])
	} else if string(payload) != "synthetic tar transfer" {
		f.t.Fatalf("transfer got %q", payload)
	}
	if err := pipe.SetReadDeadline(time.Now().Add(15 * time.Millisecond)); err != nil {
		f.t.Fatal(err)
	}
	if n, err := pipe.Read(make([]byte, 1)); n != 0 || !os.IsTimeout(err) {
		f.t.Fatalf("lifeline did not stay open after transfer: read %d bytes, err %v", n, err)
	}
	if f.waitForHeartbeat {
		if err := pipe.SetReadDeadline(time.Now().Add(20 * time.Second)); err != nil {
			f.t.Fatal(err)
		}
		var beat [1]byte
		if n, err := pipe.Read(beat[:]); err != nil || n != 1 || beat[0] != '.' {
			f.t.Fatalf("Go sender heartbeat = %q, %d bytes, err %v", beat, n, err)
		}
	}
	if f.gateBlock {
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-time.After(2 * time.Second):
		}
	}
	output := strings.Replace(f.gateOutput, "ok test\n", fakePresubmitGoResultLines(parsed[12:]), 1)
	_, _ = io.WriteString(cmd.Stderr, output)
	return presubmitRemoteGoExit(f.gateExit)
}

type presubmitRemoteGoTarEntry struct {
	header tar.Header
	body   string
}

func presubmitRemoteGoTarEntries(t *testing.T, body []byte) map[string]presubmitRemoteGoTarEntry {
	t.Helper()
	r := tar.NewReader(bytes.NewReader(body))
	entries := map[string]presubmitRemoteGoTarEntry{}
	for {
		file, err := r.Next()
		if err == io.EOF {
			return entries
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		entries[file.Name] = presubmitRemoteGoTarEntry{header: *file, body: string(data)}
	}
}

func presubmitRemoteGoExit(code int) error {
	if code == 0 {
		return nil
	}
	return exec.Command("sh", "-c", "exit "+strconv.Itoa(code)).Run()
}

func presubmitRemoteGoParseShellArgs(t *testing.T, input string) []string {
	t.Helper()
	output, err := exec.Command("sh", "-c", `set -- `+input+`; printf '%s\000' "$@"`).Output()
	if err != nil || len(output) == 0 {
		t.Fatalf("shell argument parse: %v", err)
	}
	return strings.Split(string(output[:len(output)-1]), "\x00")
}

func presubmitRemoteGoFixtureRoute(t *testing.T) presubmitRemoteGoRoute {
	t.Helper()
	root := t.TempDir()
	return presubmitRemoteGoRoute{
		SchemaVersion: presubmitRemoteGoSchema, Host: "example-host", Root: filepath.Join(root, "runs"),
		Go: filepath.Join(root, "bin", "go"), GoVersion: "go1.27.4", GateTimeout: 5400, MinFreeGB: 4,
	}
}

func presubmitRemoteGoJSON(t *testing.T, route presubmitRemoteGoRoute) []byte {
	t.Helper()
	body, err := json.MarshalIndent(route, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func (f *presubmitRemoteGoFake) context(body []byte, native bool) (context.Context, error) {
	f.t.Helper()
	home := f.t.TempDir()
	f.home = home
	if body != nil {
		dir := filepath.Join(home, "config")
		if err := os.Mkdir(dir, 0o700); err != nil {
			f.t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "presubmit-remote-go.json"), body, 0o600); err != nil {
			f.t.Fatal(err)
		}
	}
	ctx := gitrepository.ContextWithCommandRunner(context.Background(), f.run)
	if native {
		ctx = context.WithValue(ctx, presubmitExecutionContextKey{}, &PresubmitExecutionResult{
			SourceSnapshot: f.source, RunAttemptID: "ratt_example",
		})
	}
	ctx, err := ContextWithPresubmitRemoteGo(ctx, home)
	if state, ok := ctx.Value(presubmitRemoteGoKey{}).(*presubmitRemoteGoState); ok {
		state.localPlatform = presubmitGoPlatform{"darwin", "arm64"}
	}
	return ctx, err
}

func fakePresubmitGoResultLines(argv []string) string {
	var output strings.Builder
	for _, arg := range argv {
		if strings.HasPrefix(arg, "compound/") {
			fmt.Fprintf(&output, "{\"Action\":\"pass\",\"Package\":%q,\"Test\":\"TestOne\"}\nok  %s 0.01s\n", arg, arg)
		}
	}
	return output.String()
}

func (f *presubmitRemoteGoFake) command(ctx context.Context, name string, argv ...string) *exec.Cmd {
	if f.truncateArchive && name == "ssh" && strings.Contains(argv[len(argv)-1], " 'compound-presubmit' ") {
		if err := os.Truncate(f.archives[len(f.archives)-1], 1); err != nil {
			f.t.Fatal(err)
		}
	}
	return exec.CommandContext(ctx, name, argv...)
}

func (f *presubmitRemoteGoFake) runLocal(_ context.Context, _ string, step ProofCheckStep) ([]byte, error) {
	f.localArgs = append(f.localArgs, step.Command)
	if f.localOutput == "" {
		return []byte(fakePresubmitGoResultLines(step.Command)), presubmitRemoteGoExit(f.localExit)
	}
	return []byte(f.localOutput), presubmitRemoteGoExit(f.localExit)
}

func (f *presubmitRemoteGoFake) step(repo string) func(context.Context, ProofCheckStep) ProofCheckStep {
	return func(ctx context.Context, step ProofCheckStep) ProofCheckStep {
		var output []byte
		var err error
		if route, ok := PresubmitRemoteGoGate(ctx, repo, step, f.command); ok {
			for _, arg := range step.Command {
				if relative, ok := strings.CutPrefix(arg, "compound/"); ok {
					if err := os.MkdirAll(filepath.Join(repo, relative), 0o700); err != nil {
						f.t.Fatal(err)
					}
				}
			}
			output, step.PresubmitRemote, err = RunPresubmitRemoteGoGate(ctx, repo, step, route, f.command, f.runLocal)
		} else {
			cmd := exec.CommandContext(ctx, step.Command[0], step.Command[1:]...)
			cmd.Dir = repo
			output, err = gitrepository.CommandOutput(ctx, cmd, true)
		}
		step.Status = "ok"
		step.OutputTail = string(output)
		if err != nil {
			step.Status = "failed"
			step.ExitCode = ExitCodeFromRunErr(err)
		}
		return step
	}
}

func (f *presubmitRemoteGoFake) report(ctx context.Context, repo string, steps []ProofCheckStep, budget time.Duration) ProofCheckReport {
	f.t.Helper()
	report, err := runNonCertifyingProofGates(ctx, presubmitBudgetReport(), steps, f.step(repo), budget)
	if err != nil {
		f.t.Fatal(err)
	}
	if warning := PresubmitRemoteGoFallbackWarning(ctx); warning != "" {
		report.Warnings = append(report.Warnings, warning)
	}
	return report
}

func assertPresubmitRemoteGoVerdict(t *testing.T, report ProofCheckReport, host string) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "report.json")
	if line := ProofCheckPresubmitVerdictLine(report, out); !strings.HasSuffix(line, " go_test_host="+host+" out="+out) {
		t.Fatalf("verdict = %q, want go_test_host=%s before out", line, host)
	}
}

func TestPresubmitRemoteGoAbsentRouteKeepsLocalCommands(t *testing.T) {
	steps := presubmitBudgetSteps()
	for _, native := range []bool{true, false} {
		fake := newPresubmitRemoteGoFake(t)
		var body []byte
		if !native {
			body = []byte("invalid route ignored outside native presubmit")
		}
		ctx, err := fake.context(body, native)
		if err != nil {
			t.Fatal(err)
		}
		report := fake.report(ctx, t.TempDir(), steps, time.Minute)
		var want [][]string
		for _, step := range steps {
			want = append(want, step.Command)
		}
		if report.Status != "ok" || len(report.Warnings) != 0 || !reflect.DeepEqual(fake.commands, want) {
			t.Fatalf("native %t, local commands = %q; want %q, warnings=%q", native, fake.commands, want, report.Warnings)
		}
		assertPresubmitRemoteGoVerdict(t, report, "local")
	}
}

func TestPresubmitRemoteGoRoutesAllAndOnlyGoTests(t *testing.T) {
	fake := newPresubmitRemoteGoFake(t)
	route := presubmitRemoteGoFixtureRoute(t)
	body := presubmitRemoteGoJSON(t, route)
	ctx, err := fake.context(body, true)
	if err != nil {
		t.Fatal(err)
	}
	steps := append(presubmitBudgetSteps(),
		ProofCheckStep{Name: "gofmt", Command: []string{"gofmt", "-l", "fixture.go"}},
		ProofCheckStep{Name: "diff-check", Command: []string{"git", "diff", "--check", "BASE...HEAD"}},
		ProofCheckStep{Name: "console-tsc", Command: []string{"tsc", "--noEmit"}},
	)
	report := fake.report(ctx, t.TempDir(), steps, time.Minute)
	if report.Status != "ok" || len(report.Warnings) != 0 {
		t.Fatalf("status %q, warnings %q", report.Status, report.Warnings)
	}
	wantEvidence := PresubmitRemoteEvidence{
		RouteDigest: fmt.Sprintf("%x", sha256.Sum256(body)), TreeSHA: fake.source.TreeSHA,
		GOOS: "linux", GOARCH: "arm64", GoVersion: route.GoVersion, LoadStart: "0.53", LoadEnd: "0.42",
		TarBytes: 22,
	}
	tests := 0
	var wantOwned []string
	for index, step := range report.Steps {
		if !samePresubmitStep(step, steps[index]) {
			t.Fatalf("gate differs from inventory: %+v", step)
		}
		if !strings.HasPrefix(step.Name, "go-test") {
			if step.PresubmitRemote != nil {
				t.Fatalf("non-test gate reached remote: %+v", step)
			}
			wantOwned = append(wantOwned, presubmitRemoteGoCommandLabel(step.Command))
			continue
		}
		if tests == 0 {
			wantOwned = append(wantOwned, "go env", "ssh probe", "git diff")
		}
		wantOwned = append(wantOwned, "git archive", "ssh gate")
		if step.PresubmitRemote == nil || *step.PresubmitRemote != wantEvidence || tests >= len(fake.gateArgs) {
			t.Fatalf("remote gate has wrong evidence or launch: %+v", step)
		}
		args := fake.gateArgs[tests]
		if args[4] != route.Root || args[5] != "ratt_example-"+step.Name || args[9] != route.Go || !slices.Equal(args[11:], step.Command[1:]) {
			t.Fatalf("remote gate args changed: %q; local argv %q", args, step.Command)
		}
		tests++
	}
	if tests != len(fake.archives) || tests != len(fake.gateArgs) {
		t.Fatalf("%d Go tests, %d archives, %d SSH gate launches", tests, len(fake.archives), len(fake.gateArgs))
	}
	var gotOwned []string
	for _, cmd := range fake.commands {
		switch {
		case cmd[0] == "ssh":
			if strings.Contains(cmd[len(cmd)-1], " 'compound-presubmit' ") {
				gotOwned = append(gotOwned, "ssh gate")
			} else {
				gotOwned = append(gotOwned, "ssh probe")
			}
		case cmd[0] == "git" && cmd[1] == "-C":
			gotOwned = append(gotOwned, "git "+cmd[3])
		default:
			gotOwned = append(gotOwned, presubmitRemoteGoCommandLabel(cmd))
		}
	}
	if !slices.Equal(gotOwned, wantOwned) {
		t.Fatalf("owned launches = %q, want %q", gotOwned, wantOwned)
	}
	for _, archive := range fake.archives {
		if _, err := os.Stat(archive); !os.IsNotExist(err) {
			t.Fatalf("tar not cleaned: %v", err)
		}
	}
	assertPresubmitRemoteGoVerdict(t, report, "remote")
	encoded, err := json.Marshal(report)
	if err != nil || bytes.Contains(encoded, []byte(route.Host)) || !bytes.Contains(encoded, []byte(`"presubmit_remote"`)) {
		t.Fatalf("invalid remote report: %s (%v)", encoded, err)
	}
}

func presubmitRemoteGoCommandLabel(args []string) string {
	return strings.Join(args[:min(len(args), 2)], " ")
}

func TestPresubmitRemoteGoSendsHeartbeatAfterArchive(t *testing.T) {
	fake := newPresubmitRemoteGoFake(t)
	fake.waitForHeartbeat = true
	ctx, err := fake.context(presubmitRemoteGoJSON(t, presubmitRemoteGoFixtureRoute(t)), true)
	if err != nil {
		t.Fatal(err)
	}
	step := presubmitBudgetSteps()[3]
	report := fake.report(ctx, t.TempDir(), []ProofCheckStep{step}, time.Minute)
	if report.Status != "ok" || len(fake.gateArgs) != 1 {
		t.Fatalf("remote heartbeat gate did not pass: %+v", report)
	}
	assertPresubmitRemoteGoVerdict(t, report, "remote")
}

func TestPresubmitRemoteGoShellQuoting(t *testing.T) {
	want := []string{"test", "-run", "Ceremony|ContractCompile|Orient|ProofCheck|Doctor", "compound/space and 'quote", ""}
	output, err := exec.Command("sh", "-c", `sh -c 'printf "%s\n" "$@"' x `+presubmitRemoteGoShellArgs(want...)).Output()
	if err != nil || string(output) != strings.Join(want, "\n")+"\n" {
		t.Fatalf("shell round trip = %q, want %q: %v", output, want, err)
	}
}

func TestPresubmitRemoteGoProbeFallback(t *testing.T) {
	for _, test := range []struct {
		name, localVersion, output, reason string
		exit                               int
	}{
		{name: "transport", output: "example-host says error", exit: 255, reason: "probe failed"},
		{name: "version", output: "go1.28\nlinux\narm64\n", reason: "host Go version"},
		{name: "os", output: "go1.27.4\ndarwin\narm64\n", reason: "GOOS"},
		{name: "low disk", exit: 1, reason: "probe failed"},
		{name: "local version", localVersion: "go1.28", reason: "local Go version"},
	} {
		t.Run(test.name, func(t *testing.T) {
			fake := newPresubmitRemoteGoFake(t)
			fake.probeExit, fake.probeOutput = test.exit, test.output
			if test.localVersion != "" {
				fake.localVersion = test.localVersion
			}
			ctx, err := fake.context(presubmitRemoteGoJSON(t, presubmitRemoteGoFixtureRoute(t)), true)
			if err != nil {
				t.Fatal(err)
			}
			report := fake.report(ctx, t.TempDir(), presubmitBudgetSteps(), time.Minute)
			probes, locals := 0, 0
			for _, cmd := range fake.commands {
				if cmd[0] == "ssh" {
					probes++
				}
				if cmd[0] == "go" && cmd[1] == "test" {
					locals++
				}
			}
			wantProbes := 1
			if test.localVersion != "" {
				wantProbes = 0
			}
			if report.Status != "ok" || probes != wantProbes || locals != 3 || len(fake.gateArgs) != 0 ||
				len(report.Warnings) != 1 || !strings.Contains(report.Warnings[0], test.reason) ||
				strings.Contains(report.Warnings[0], "example-host") {
				t.Fatalf("probes=%d locals=%d launches=%d report=%+v", probes, locals, len(fake.gateArgs), report)
			}
			assertPresubmitRemoteGoVerdict(t, report, "local_fallback")
		})
	}
}

func (f *presubmitRemoteGoFake) writeWorkerHold(body string) {
	f.t.Helper()
	dir := filepath.Join(f.home, "state", "away")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "worker-hold.json"), []byte(body), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func TestPresubmitRemoteGoWorkerHoldFallsBack(t *testing.T) {
	for _, test := range []struct {
		name              string
		body              string
		probeFirst        bool
		holdDuringArchive bool
		reason            string
	}{
		{name: "held", body: `{"held":true}`, reason: "worker is held"},
		{name: "held after a successful probe", body: `{"held":true}`, probeFirst: true, reason: "worker is held"},
		{name: "held while preparing the archive", holdDuringArchive: true, reason: "worker is held"},
		{name: "unreadable hold", body: `{"held":`, reason: "worker hold could not be read"},
	} {
		t.Run(test.name, func(t *testing.T) {
			fake := newPresubmitRemoteGoFake(t)
			ctx, err := fake.context(presubmitRemoteGoJSON(t, presubmitRemoteGoFixtureRoute(t)), true)
			if err != nil {
				t.Fatal(err)
			}
			repo := t.TempDir()
			steps := presubmitBudgetSteps()
			if test.probeFirst {
				if _, remote := PresubmitRemoteGoGate(ctx, repo, steps[3], fake.command); !remote {
					t.Fatal("healthy worker route did not pass probation")
				}
			}
			fake.holdDuringArchive = test.holdDuringArchive
			if !test.holdDuringArchive {
				fake.writeWorkerHold(test.body)
			}
			report := fake.report(ctx, repo, steps, time.Minute)
			probes := 0
			for _, cmd := range fake.commands {
				if cmd[0] == "ssh" {
					probes++
				}
			}
			wantProbes := 0
			if test.probeFirst || test.holdDuringArchive {
				wantProbes = 1
			}
			if report.Status != "ok" || probes != wantProbes || len(fake.gateArgs) != 0 ||
				len(report.Warnings) != 1 || !strings.Contains(report.Warnings[0], test.reason) {
				t.Fatalf("probes=%d launches=%d report=%+v", probes, len(fake.gateArgs), report)
			}
			assertPresubmitRemoteGoVerdict(t, report, "local_fallback")
		})
	}
}

func TestPresubmitRemoteGoHoldDuringArchiveRefusesEmptyGate(t *testing.T) {
	fake := newPresubmitRemoteGoFake(t)
	ctx, err := fake.context(presubmitRemoteGoJSON(t, presubmitRemoteGoFixtureRoute(t)), true)
	if err != nil {
		t.Fatal(err)
	}
	fake.holdDuringArchive = true
	fake.localOutput = "ok  compound/internal/changed 0.01s [no tests to run]\n"
	step := fake.step(t.TempDir())(ctx, presubmitBudgetSteps()[3])
	if step.Status != "failed" || len(fake.gateArgs) != 0 || len(fake.localArgs) != 1 ||
		!strings.Contains(step.OutputTail, "no tests passed") {
		t.Fatalf("launches=%d locals=%d step=%+v", len(fake.gateArgs), len(fake.localArgs), step)
	}
}

func TestPresubmitRemoteGoFailuresNeverRerunLocally(t *testing.T) {
	for _, code := range []int{93, 94, 95, 96, 255} {
		t.Run(strconv.Itoa(code), func(t *testing.T) {
			fake := newPresubmitRemoteGoFake(t)
			fake.gateExit = code
			fake.gateOutput = "remote failure output\n"
			if code == 255 {
				fake.gateOutput = "ssh: example-host transport lost\n"
			}
			ctx, err := fake.context(presubmitRemoteGoJSON(t, presubmitRemoteGoFixtureRoute(t)), true)
			if err != nil {
				t.Fatal(err)
			}
			steps := presubmitBudgetSteps()[3:6]
			report := fake.report(ctx, t.TempDir(), steps, time.Minute)
			if report.Status != "failed" || len(fake.gateArgs) != len(steps) || len(report.Warnings) != 0 {
				t.Fatalf("remote launch failure changed route: %+v", report)
			}
			for _, cmd := range fake.commands {
				if cmd[0] == "go" && cmd[1] == "test" {
					t.Fatalf("local rerun: %q", cmd)
				}
			}
			for _, step := range report.Steps {
				if step.Status != "failed" || step.ExitCode != code || strings.Contains(step.OutputTail, "example-host") ||
					!strings.Contains(step.OutputTail, strings.TrimSpace(strings.ReplaceAll(fake.gateOutput, "example-host", "<remote-host>"))) {
					t.Fatalf("remote status and output not preserved: %+v", step)
				}
			}
			assertPresubmitRemoteGoVerdict(t, report, "remote")
		})
	}
}

func TestPresubmitRemoteGoRequiresMatchingStartMarker(t *testing.T) {
	for _, test := range []string{"missing", "wrong tree"} {
		t.Run(test, func(t *testing.T) {
			fake := newPresubmitRemoteGoFake(t)
			if test == "missing" {
				fake.gateOutput = "ok test\n"
			} else {
				fake.gateOutput = strings.ReplaceAll(fake.gateOutput, fake.source.TreeSHA, fake.source.BaseSHA)
			}
			ctx, err := fake.context(presubmitRemoteGoJSON(t, presubmitRemoteGoFixtureRoute(t)), true)
			if err != nil {
				t.Fatal(err)
			}
			report := fake.report(ctx, t.TempDir(), presubmitBudgetSteps()[3:4], time.Minute)
			if report.Status != "failed" || report.Steps[0].Status != "failed" || report.Steps[0].ExitCode != 1 {
				t.Fatalf("exit 0 without tree evidence passed: %+v", report)
			}
		})
	}
}

func TestPresubmitRemoteGoRouteValidationBeforeGates(t *testing.T) {
	route := presubmitRemoteGoFixtureRoute(t)
	valid := presubmitRemoteGoJSON(t, route)
	for _, test := range []struct {
		name, field, value string
	}{
		{"schema", "schema_version", `"wrong"`},
		{"empty host", "host", `""`},
		{"option host", "host", `"-flag"`},
		{"space host", "host", `"bad host"`},
		{"tab host", "host", `"bad\thost"`},
		{"carriage return host", "host", `"bad\rhost"`},
		{"newline host", "host", `"bad\nhost"`},
		{"single quote host", "host", `"bad'host"`},
		{"double quote host", "host", `"bad\"host"`},
		{"backslash host", "host", `"bad\\host"`},
		{"relative root", "root", strconv.Quote(strings.TrimPrefix(route.Root, "/"))},
		{"unclean root", "root", strconv.Quote(route.Root + "/../runs")},
		{"root slash", "root", `"/"`},
		{"root with two dots in a name", "root", strconv.Quote(route.Root + "/run..dir")},
		{"too few root components", "root", strconv.Quote("/" + filepath.Base(route.Root))},
		{"root unsafe character", "root", strconv.Quote(route.Root + "!")},
		{"relative go", "go", strconv.Quote(strings.TrimPrefix(route.Go, "/"))},
		{"go unsafe character", "go", strconv.Quote(route.Go + "!")},
		{"go version", "go_version", `"go1.27rc1"`},
		{"timeout too short", "gate_timeout_seconds", `59`},
		{"timeout too long", "gate_timeout_seconds", `14401`},
		{"null disk", "min_free_gb", `null`},
		{"disk too small", "min_free_gb", `-1`},
		{"disk too large", "min_free_gb", `1025`},
		{"absolute ignored path", "ignored_inputs", fmt.Sprintf("[%q]", filepath.Join(route.Root, "docs_private", "plan"))},
		{"ignored traversal", "ignored_inputs", `["docs_private/plan/a/../b"]`},
		{"ignored outside", "ignored_inputs", `["docs_private/extra"]`},
		{"ignored large root", "ignored_inputs", `["console/node_modules"]`},
		{"ignored large child", "ignored_inputs", `["console/node_modules/package"]`},
		{"unknown field", "unexpected", `true`},
	} {
		t.Run(test.name, func(t *testing.T) {
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(valid, &fields); err != nil {
				t.Fatal(err)
			}
			fields[test.field] = json.RawMessage(test.value)
			body, err := json.Marshal(fields)
			if err != nil {
				t.Fatal(err)
			}
			fake := newPresubmitRemoteGoFake(t)
			if _, err := fake.context(body, true); err == nil || !strings.Contains(err.Error(), test.field) || len(fake.commands) != 0 {
				t.Fatalf("invalid %s: commands %q, err %v", test.field, fake.commands, err)
			}
		})
	}
	for _, test := range []struct {
		body      []byte
		errorText string
	}{
		{append(bytes.Clone(valid), bytes.Repeat([]byte(" "), presubmitRemoteGoRouteLimit)...), "64 KiB"},
		{append(bytes.Clone(valid), []byte("{}")...), "trailing"},
		{[]byte(`{"host":"example-host","host":"example-host"}`), "host"},
	} {
		fake := newPresubmitRemoteGoFake(t)
		if _, err := fake.context(test.body, true); err == nil || !strings.Contains(err.Error(), test.errorText) {
			t.Fatalf("route validation error = %v; want %q", err, test.errorText)
		}
	}
}

func TestPresubmitRemoteGoBudgetCutDefersBlockedSSH(t *testing.T) {
	fake := newPresubmitRemoteGoFake(t)
	fake.gateBlock = true
	ctx, err := fake.context(presubmitRemoteGoJSON(t, presubmitRemoteGoFixtureRoute(t)), true)
	if err != nil {
		t.Fatal(err)
	}
	step := presubmitBudgetSteps()[4]
	report := fake.report(ctx, t.TempDir(), []ProofCheckStep{step}, 500*time.Millisecond)
	if report.Status != "ok" || len(fake.gateArgs) != 1 || report.Steps[0].Status != "deferred" ||
		!strings.Contains(report.Steps[0].SkipReason, "cut this gate") || report.Steps[0].ExitCode != 0 {
		t.Fatalf("cancelled remote gate did not defer: %+v", report)
	}
	if !slices.Equal(report.PresubmitBudgetDeferred, step.Command[6:]) {
		t.Fatalf("deferred packages = %q, want %q", report.PresubmitBudgetDeferred, step.Command[6:])
	}
	assertPresubmitRemoteGoVerdict(t, report, "remote")
}

func TestPresubmitRemoteGoTarPicksOwnedIgnoredInputs(t *testing.T) {
	main, _ := initLandingRepo(t)
	writeLandingFile(t, filepath.Join(main, ".gitignore"), "/docs_private/\n")
	landingGit(t, main, "add", ".gitignore")
	landingGit(t, main, "commit", "-m", "ignore ceremony inputs")
	repo := filepath.Join(t.TempDir(), "worktree")
	landingGit(t, main, "worktree", "add", "--detach", repo)
	const (
		mainOnly  = "docs_private/leak-tokens.txt"
		preferred = "docs_private/profiles/overlay.json"
		missing   = "docs_private/source-leak-tokens.txt"
	)
	writeCeremonyInput(t, filepath.Join(main, mainOnly), "main only")
	writeCeremonyInput(t, filepath.Join(main, preferred), "main copy")
	writeCeremonyInput(t, filepath.Join(repo, preferred), "worktree copy")
	link := "docs_private/profiles/link"
	if err := os.Symlink("overlay.json", filepath.Join(repo, link)); err != nil {
		t.Fatal(err)
	}

	fake := newPresubmitRemoteGoFake(t)
	fake.realArchive = true
	head, err := exec.Command("git", "-C", repo, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	fake.source.HeadSHA = strings.TrimSpace(string(head))
	route := presubmitRemoteGoFixtureRoute(t)
	route.IgnoredInputs = []string{mainOnly, "docs_private/profiles", missing}
	ctx, err := fake.context(presubmitRemoteGoJSON(t, route), true)
	if err != nil {
		t.Fatal(err)
	}
	report := fake.report(ctx, repo, presubmitBudgetSteps()[3:4], time.Minute)
	if report.Status != "ok" {
		t.Fatalf("remote transfer failed: %+v", report.Steps)
	}
	if fake.tarEntries[mainOnly].body != "main only" || fake.tarEntries[preferred].body != "worktree copy" {
		t.Fatalf("wrong tar input sources: %+v", fake.tarEntries)
	}
	if _, exists := fake.tarEntries[missing]; exists {
		t.Fatalf("missing ignored input was transferred")
	}
	if entry, exists := fake.tarEntries[link]; !exists || entry.body != "" ||
		entry.header.Typeflag != tar.TypeSymlink || entry.header.Linkname != "overlay.json" {
		t.Fatalf("symlink followed or dropped: %+v exists=%t", entry, exists)
	}
	metadata, err := os.Stat(filepath.Join(repo, preferred))
	if err != nil {
		t.Fatal(err)
	}
	if entry := fake.tarEntries[preferred]; entry.header.Format != tar.FormatUSTAR || len(entry.header.PAXRecords) != 0 ||
		entry.header.Mode != int64(metadata.Mode().Perm()) || !entry.header.ModTime.Equal(metadata.ModTime().Truncate(time.Second)) {
		t.Fatalf("unexpected file metadata: %+v", entry.header)
	}
	var lookups int
	for _, command := range fake.commands {
		if slices.Contains(command, "--git-common-dir") {
			lookups++
		}
	}
	if lookups != 1 {
		t.Fatalf("main checkout lookup ran %d times through the owned runner", lookups)
	}
	for _, refused := range []string{"docs_private/extra", "console/node_modules/package"} {
		route.IgnoredInputs = []string{refused}
		if _, err := fake.context(presubmitRemoteGoJSON(t, route), true); err == nil || !strings.Contains(err.Error(), "ignored_inputs") {
			t.Fatalf("invalid ignored input %q: %v", refused, err)
		}
	}
}

func TestPresubmitRemoteGoProbeChecksSpaceAndFreeSlot(t *testing.T) {
	base := t.TempDir()
	bin := filepath.Join(base, "bin")
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	goPath := filepath.Join(bin, "go")
	cache := filepath.Join(base, "cache")
	if err := os.Mkdir(cache, 0o700); err != nil {
		t.Fatal(err)
	}
	goStub := `case "$2" in GOCACHE) printf '%s\n' "$TEST_PROBE_CACHE" ;; *) printf 'go1.27.4\nlinux\narm64\n' ;; esac`
	dfStub := `[ "$1" = -Pk ] || exit 42
case "$2" in
    "$TEST_PROBE_CACHE") space=$TEST_PROBE_CACHE_SPACE ;;
    "$TEST_PROBE_ROOT") space=$TEST_PROBE_ROOT_SPACE ;;
    *) exit 42 ;;
esac
printf '%s\n' 'Filesystem 1024-blocks Used Available Capacity Mounted on'
printf 'fs 9000 5 %s 0%% /\n' "$space"`
	flockStub := `[ "$1:$2" = -n:9 ] || exit 42
case "$TEST_PROBE_SLOTS" in
    busy) exit 1 ;;
    second) [ -f "$TEST_PROBE_ROOT/slot-1.lock" ] ;;
esac`
	for name, stub := range map[string]string{"go": goStub, "df": dfStub, "flock": flockStub} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+stub+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, tool := range []string{"git", "tar", "timeout", "head", "find", "readlink", "cut"} {
		if err := os.Symlink("/bin/sh", filepath.Join(bin, tool)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/bin/mkdir", filepath.Join(bin, "mkdir")); err != nil {
		t.Fatal(err)
	}
	const cacheMin, rootMin = 4 * 1024 * 1024, 2 * 1024 * 1024
	for _, tt := range []struct {
		name, slots          string
		cacheSpace, runSpace int
		ok                   bool
	}{
		{"cache full", "", cacheMin - 1, rootMin, false},
		{"root full", "", cacheMin, rootMin - 1, false},
		{"all slots busy", "busy", cacheMin, rootMin, false},
		{"first slot free", "", cacheMin, rootMin, true},
		{"second slot free", "second", cacheMin, rootMin, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "runs")
			cmd := exec.Command("sh", "-c", presubmitRemoteGoProbe, "probe", root, goPath, strconv.Itoa(cacheMin))
			cmd.Env = append(os.Environ(), "PATH="+bin, "TEST_PROBE_CACHE="+cache, "TEST_PROBE_ROOT="+root,
				"TEST_PROBE_CACHE_SPACE="+strconv.Itoa(tt.cacheSpace), "TEST_PROBE_ROOT_SPACE="+strconv.Itoa(tt.runSpace),
				"TEST_PROBE_SLOTS="+tt.slots)
			out, err := cmd.CombinedOutput()
			if (err == nil) != tt.ok || tt.ok && string(out) != "go1.27.4\nlinux\narm64\n" {
				t.Fatalf("probe output = %q, err = %v, wanted success=%t", out, err, tt.ok)
			}
			if tt.slots == "second" || tt.slots == "busy" {
				last := "slot-1.lock"
				if tt.slots == "busy" {
					last = "slot-3.lock"
				}
				if _, err := os.Stat(filepath.Join(root, last)); err != nil {
					t.Fatalf("probe did not try %s: %v", last, err)
				}
			}
		})
	}
}

func TestPresubmitRemoteGoUnsafeIgnoredInputsRefuseBeforeSSH(t *testing.T) {
	for _, kind := range []string{"absolute link", "relative escape", "transitive escape", "named pipe"} {
		t.Run(kind, func(t *testing.T) {
			repo, _ := initLandingRepo(t)
			directory := filepath.Join(repo, "docs_private", "profiles")
			if err := os.MkdirAll(directory, 0o700); err != nil {
				t.Fatal(err)
			}
			outside := filepath.Join(filepath.Dir(directory), "outside")
			writeLandingFile(t, outside, "synthetic outside input")
			entry := filepath.Join(directory, "fixture")
			var err error
			switch kind {
			case "absolute link":
				err = os.Symlink(outside, entry)
			case "relative escape":
				err = os.Symlink("../outside", entry)
			case "transitive escape":
				if err := os.Symlink(".", filepath.Join(directory, "alias")); err != nil {
					t.Fatal(err)
				}
				err = os.Symlink("alias/../outside", entry)
			case "named pipe":
				err = syscall.Mkfifo(entry, 0o600)
			}
			if err != nil {
				t.Fatal(err)
			}
			fake := newPresubmitRemoteGoFake(t)
			fake.realArchive = true
			route := presubmitRemoteGoFixtureRoute(t)
			route.IgnoredInputs = []string{"docs_private/profiles"}
			ctx, err := fake.context(presubmitRemoteGoJSON(t, route), true)
			if err != nil {
				t.Fatal(err)
			}
			report := fake.report(ctx, repo, presubmitBudgetSteps()[3:4], time.Minute)
			if report.Status != "failed" {
				t.Fatalf("unsafe ignored input passed: %+v", report.Steps)
			}
			for _, cmd := range fake.commands {
				if cmd[0] == "ssh" || cmd[0] == "git" && cmd[3] == "archive" {
					t.Fatalf("unsafe ignored input reached transport: %q", cmd)
				}
			}
		})
	}
}
