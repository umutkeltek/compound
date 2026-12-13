package work

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"compound/internal/proofscope"
)

func fakeRemotePresubmitContext(t *testing.T, fake *presubmitRemoteGoFake) context.Context {
	t.Helper()
	ctx, err := fake.context(presubmitRemoteGoJSON(t, presubmitRemoteGoFixtureRoute(t)), true)
	if err != nil {
		t.Fatal(err)
	}
	return ctx
}

func TestPresubmitRemoteGoFallbackUsesBuildConstraints(t *testing.T) {
	for _, tt := range []struct {
		name, file, body, reason string
		samePlatform             bool
	}{
		{"neutral build tag", "source.go", "//go:build darwin\n\npackage sample\n", "platform-specific path changed", false},
		{"filename", "x_darwin.go", "package sample\n", "platform-specific path changed", false},
		{"platform branch", "branch.go", "package sample\nvar platform = runtime.GOOS\n", "path that branches on the platform changed", false},
		{"architecture branch", "arch.go", "package sample\nvar platform = runtime.GOARCH\n", "path that branches on the platform changed", false},
		{"linux-only", "x_linux.go", "package sample\nvar platform = runtime.GOOS\n", "", false},
		{"platform in tests", "x_test.go", "package sample\nvar platform = runtime.GOOS\n", "", false},
		{"same platform", "branch.go", "package sample\nvar platform = runtime.GOOS\n", "", true},
		{"removed", "removed_darwin.go", "", "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fake := newPresubmitRemoteGoFake(t)
			ctx := fakeRemotePresubmitContext(t, fake)
			if tt.samePlatform {
				ctx.Value(presubmitRemoteGoKey{}).(*presubmitRemoteGoState).localPlatform = presubmitGoPlatform{"linux", "arm64"}
			}
			repo := t.TempDir()
			fake.diff = tt.file + "\x00"
			if tt.body != "" {
				writeLandingFile(t, filepath.Join(repo, tt.file), tt.body)
			}
			report := fake.report(ctx, repo, presubmitBudgetSteps()[3:4], time.Minute)
			if report.Status != "ok" || fake.commands[1][0] != "ssh" {
				t.Fatalf("decision should follow a successful probe: commands=%q report=%+v", fake.commands, report)
			}
			if tt.reason == "" {
				if len(report.Warnings) != 0 || len(fake.gateArgs) != 1 {
					t.Fatalf("expected remote gate: %+v", report)
				}
				return
			}
			want := tt.reason + " (\"" + tt.file + "\")"
			if len(fake.gateArgs) != 0 || len(report.Warnings) != 1 || !strings.Contains(report.Warnings[0], want) {
				t.Fatalf("expected local fallback %q, got %+v", want, report)
			}
		})
	}
}

func fakeRemotePresubmitPlatformPackage(t *testing.T, repo string) {
	t.Helper()
	dir := filepath.Join(repo, "internal", "sample")
	writeCeremonyInput(t, filepath.Join(dir, "a_test.go"), "package sample\nfunc TestPlain() {}\n")
	writeCeremonyInput(t, filepath.Join(dir, "b_darwin_test.go"), "package sample\nfunc TestOnlyMac() {}\nfunc TestMain() {}\nfunc TestnotATest() {}\n")
	writeCeremonyInput(t, filepath.Join(dir, "c_test.go"), "package sample\nvar platform = runtime.GOOS\nfunc TestBranches() {}\nfunc TestOther() {}\nfunc (sample) TestMethod() {}\n")
	writeCeremonyInput(t, filepath.Join(repo, "internal", "plain", "a_test.go"), "package plain\nfunc TestPlain() {}\n")
}

func fakeRemotePresubmitPlatformStep() ProofCheckStep {
	return presubmitBudgetGoTest("go-test-changed", "test:changed", "compound/internal/sample", "compound/internal/plain")
}

func TestPresubmitRemoteGoRunsLocalPlatformTests(t *testing.T) {
	fake := newPresubmitRemoteGoFake(t)
	ctx := fakeRemotePresubmitContext(t, fake)
	repo := t.TempDir()
	fakeRemotePresubmitPlatformPackage(t, repo)
	step := fakeRemotePresubmitPlatformStep()
	report := fake.report(ctx, repo, []ProofCheckStep{step}, time.Minute)
	want := append(slices.Clone(step.Command[:6]), "-run", "^(TestBranches|TestOnlyMac|TestOther)$", "compound/internal/sample")
	if report.Status != "ok" || len(fake.gateArgs) != 1 || !slices.Equal(fake.gateArgs[0][11:], step.Command[1:]) ||
		len(fake.localArgs) != 1 || !slices.Equal(fake.localArgs[0], want) {
		t.Fatalf("wanted original remote argv and local argv %q; gates=%d local=%q report=%+v", want, len(fake.gateArgs), fake.localArgs, report)
	}
	got := report.Steps[0]
	if got.PresubmitRemote.LocalOnlyTests != 3 || !slices.Equal(got.Command, step.Command) ||
		!strings.Contains(got.OutputTail, "presubmit-remote: local-only tests=3 packages=1\nok  compound/internal/sample") {
		t.Fatalf("incomplete local test evidence: %+v", got)
	}
}

func TestPresubmitRemoteGoFiltersLocalTests(t *testing.T) {
	for _, tt := range []struct {
		name  string
		flags []string
		want  string
	}{
		{"separate", []string{"-run", "Ceremony|Doctor"}, "^(TestCeremony|TestDoctor)$"},
		{"equals and subtest", []string{"-run=Doctor/subtest"}, "^(TestDoctor)$"},
		{"unmatched", []string{"-run", "Absent"}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fake := newPresubmitRemoteGoFake(t)
			ctx := fakeRemotePresubmitContext(t, fake)
			repo := t.TempDir()
			writeCeremonyInput(t, filepath.Join(repo, "internal", "sample", "x_darwin_test.go"),
				"package sample\nfunc TestCeremony() {}\nfunc TestDoctor() {}\nfunc TestOther() {}\n")
			step := fakeRemotePresubmitPlatformStep()
			step.Command = slices.Insert(step.Command, 6, tt.flags...)
			report := fake.report(ctx, repo, []ProofCheckStep{step}, time.Minute)
			if report.Status != "ok" || len(fake.gateArgs) != 1 {
				t.Fatalf("remote step failed: %+v", report)
			}
			if tt.want == "" {
				if len(fake.localArgs) != 0 || strings.Contains(report.Steps[0].OutputTail, "local-only") {
					t.Fatalf("unmatched filter launched local tests: %q", fake.localArgs)
				}
				return
			}
			want := append(slices.Clone(step.Command[:6]), "-run", tt.want, "compound/internal/sample")
			if len(fake.localArgs) != 1 || !slices.Equal(fake.localArgs[0], want) {
				t.Fatalf("local argv = %q; want %q", fake.localArgs, want)
			}
		})
	}
}

func TestPresubmitRemoteGoLocalPartFailure(t *testing.T) {
	for _, tt := range []struct {
		name, localOutput, cause string
		remoteExit, localExit    int
	}{
		{name: "local exit", localOutput: "local output\n", localExit: 3, cause: "local output"},
		{name: "local missing package", localOutput: "local output\n", cause: "missing Go test result for package compound/internal/sample"},
		{name: "local no tests", localOutput: "ok compound/internal/sample 0.01s [no tests to run]\n", cause: "reported [no tests to run]"},
		{name: "failed SSH", remoteExit: 93},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fake := newPresubmitRemoteGoFake(t)
			fake.gateExit, fake.localExit, fake.localOutput = tt.remoteExit, tt.localExit, tt.localOutput
			ctx := fakeRemotePresubmitContext(t, fake)
			repo := t.TempDir()
			fakeRemotePresubmitPlatformPackage(t, repo)
			report := fake.report(ctx, repo, []ProofCheckStep{fakeRemotePresubmitPlatformStep()}, time.Minute)
			got := report.Steps[0]
			if report.Status != "failed" || !strings.Contains(got.OutputTail, "presubmit-remote: start") {
				t.Fatalf("failed gate lost remote output: %+v", got)
			}
			if tt.remoteExit != 0 {
				if got.ExitCode != tt.remoteExit || len(fake.localArgs) != 0 || got.PresubmitRemote.LocalOnlyTests != 0 {
					t.Fatalf("failed remote launch reached local tests: %+v %q", got, fake.localArgs)
				}
				return
			}
			if len(fake.localArgs) != 1 || !strings.Contains(got.OutputTail, "local-only tests=3 packages=1") ||
				!strings.Contains(got.OutputTail, tt.cause) {
				t.Fatalf("failed gate lost local result: %+v %q", got, fake.localArgs)
			}
		})
	}
}

func TestPresubmitRemoteGoWithoutLocalTestsKeepsRemoteOnly(t *testing.T) {
	fake := newPresubmitRemoteGoFake(t)
	ctx := fakeRemotePresubmitContext(t, fake)
	repo := t.TempDir()
	writeCeremonyInput(t, filepath.Join(repo, "internal", "sample", "x_linux_test.go"),
		"package sample\nvar platform = runtime.GOOS\nfunc TestLinux() {}\n")
	report := fake.report(ctx, repo, []ProofCheckStep{fakeRemotePresubmitPlatformStep()}, time.Minute)
	got := report.Steps[0]
	if report.Status != "ok" || len(fake.localArgs) != 0 || got.PresubmitRemote.LocalOnlyTests != 0 ||
		strings.Contains(got.OutputTail, "local-only") {
		t.Fatalf("unexpected local work: %+v %q", got, fake.localArgs)
	}
}

func TestPresubmitRemoteGoRequiresPackageResultsAndSuccessfulEnd(t *testing.T) {
	for _, tt := range []struct {
		name, results, end, cause string
		ok                        bool
	}{
		{"missing package", "ok compound/internal/sample 0.01s", "exit=0", "missing Go test result for package compound/internal/plain", false},
		{"no tests", "ok compound/internal/sample 0.01s [no tests to run]\nok compound/internal/plain 0.01s", "exit=0", "compound/internal/sample reported [no tests to run]", false},
		{"failed end", "ok compound/internal/sample 0.01s\nok compound/internal/plain 0.01s", "exit=1", "missing end marker with exit=0", false},
		{"missing end", "ok compound/internal/sample 0.01s\nok compound/internal/plain 0.01s", "", "missing end marker with exit=0", false},
		{"all skipped", "{\"Action\":\"skip\",\"Package\":\"compound/internal/sample\",\"Test\":\"TestOne\"}\nok compound/internal/sample 0.01s\nok compound/internal/plain 0.01s", "exit=0", "no tests passed", false},
		{"package with no test files", "{\"Action\":\"pass\",\"Package\":\"compound/internal/sample\",\"Test\":\"TestOne\"}\nok compound/internal/sample 0.01s\n?\tcompound/internal/plain\t[no test files]", "exit=0", "", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fake := newPresubmitRemoteGoFake(t)
			first, _, _ := strings.Cut(fake.gateOutput, "\n")
			fake.gateOutput = first + "\n" + tt.results + "\n"
			if tt.end != "" {
				fake.gateOutput += "presubmit-remote: end " + tt.end + " load=0.42\n"
			}
			ctx := fakeRemotePresubmitContext(t, fake)
			repo := t.TempDir()
			fakeRemotePresubmitPlatformPackage(t, repo)
			report := fake.report(ctx, repo, []ProofCheckStep{fakeRemotePresubmitPlatformStep()}, time.Minute)
			if (report.Status == "ok") != tt.ok || !strings.Contains(report.Steps[0].OutputTail, tt.cause) ||
				(!tt.ok && len(fake.localArgs) != 0) {
				t.Fatalf("unexpected gate result: %+v, local launches %q", report, fake.localArgs)
			}
		})
	}
}

func TestPresubmitRemoteGoEmbeddedScriptIsGovernanceCore(t *testing.T) {
	name := "proof_presubmit_remote_go.sh"
	body, err := os.ReadFile(name)
	if err != nil || string(body) != presubmitRemoteGoScript {
		t.Fatalf("embedded script %s does not match working tree: %v", name, err)
	}
	path := "internal/work/" + name
	scope := proofscope.Derive(proofscope.Snapshot{}, proofscope.Snapshot{}, []string{path})
	if scope.GovernanceCore != path {
		t.Fatalf("script change is outside governance core: %+v", scope)
	}
}

func TestPresubmitRemoteGoTruncatedArchiveClosesPipe(t *testing.T) {
	fake := newPresubmitRemoteGoFake(t)
	fake.truncateArchive = true
	ctx := fakeRemotePresubmitContext(t, fake)
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	report := fake.report(ctx, t.TempDir(), []ProofCheckStep{fakeRemotePresubmitPlatformStep()}, time.Minute)
	if got := report.Steps[0]; got.Status != "failed" || got.ExitCode != 95 || ctx.Err() != nil ||
		!strings.Contains(got.OutputTail, "source transfer failed") {
		t.Fatalf("short transfer failed to close stdin promptly: %+v", got)
	}
}

func TestPresubmitRemoteGoRouteMustBeRegularFile(t *testing.T) {
	for _, kind := range []string{"symlink", "directory"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			config := filepath.Join(dir, "config")
			if err := os.Mkdir(config, 0o700); err != nil {
				t.Fatal(err)
			}
			route := filepath.Join(config, "presubmit-remote-go.json")
			if kind == "directory" {
				if err := os.Mkdir(route, 0o700); err != nil {
					t.Fatal(err)
				}
			} else {
				target := filepath.Join(dir, "route.json")
				if err := os.WriteFile(target, presubmitRemoteGoJSON(t, presubmitRemoteGoFixtureRoute(t)), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, route); err != nil {
					t.Fatal(err)
				}
			}
			ctx := context.WithValue(t.Context(), presubmitExecutionContextKey{}, &PresubmitExecutionResult{})
			if _, err := ContextWithPresubmitRemoteGo(ctx, dir); err == nil || !strings.Contains(err.Error(), "must be a regular file") {
				t.Fatalf("%s route accepted: %v", kind, err)
			}
		})
	}
}

func TestPresubmitRemoteGoIgnoredInputLimitBeforeSSH(t *testing.T) {
	repo, _ := initLandingRepo(t)
	paths := []string{"docs_private/profiles/first", "docs_private/profiles/second"}
	for _, name := range paths {
		file := filepath.Join(repo, name)
		writeCeremonyInput(t, file, "")
		if err := os.Truncate(file, 2<<20); err != nil {
			t.Fatal(err)
		}
	}
	inputs := []string{"docs_private/profiles"}
	if err := validatePresubmitRemoteGoInputs(t.Context(), repo, "", inputs); err != nil {
		t.Fatalf("4 MiB boundary rejected: %v", err)
	}
	if err := os.Truncate(filepath.Join(repo, paths[1]), 2<<20+1); err != nil {
		t.Fatal(err)
	}
	fake := newPresubmitRemoteGoFake(t)
	fake.realArchive = true
	route := presubmitRemoteGoFixtureRoute(t)
	route.IgnoredInputs = inputs
	ctx, err := fake.context(presubmitRemoteGoJSON(t, route), true)
	if err != nil {
		t.Fatal(err)
	}
	state, ok := PresubmitRemoteGoGate(ctx, repo, fakeRemotePresubmitPlatformStep(), fake.command)
	if !ok || state.decisionErr == nil || !strings.Contains(state.decisionErr.Error(), "4 MiB") {
		t.Fatalf("oversized input did not fail with the limit: %+v", state)
	}
	for _, cmd := range fake.commands {
		if cmd[0] == "ssh" {
			t.Fatalf("oversized input reached SSH: %q", cmd)
		}
	}
}

func TestPresubmitRemoteGoNonNativeProfilesIgnoreValidRoute(t *testing.T) {
	for _, mode := range []string{"--dev", "--presubmit", "canonical"} {
		t.Run(mode, func(t *testing.T) {
			fake := newPresubmitRemoteGoFake(t)
			ctx, err := fake.context(presubmitRemoteGoJSON(t, presubmitRemoteGoFixtureRoute(t)), false)
			if err != nil {
				t.Fatal(err)
			}
			step := fakeRemotePresubmitPlatformStep()
			repo := t.TempDir()
			switch mode {
			case "canonical":
				ctx = ContextWithCanonicalProofPlan(ctx, CanonicalProofPlan{Steps: []ProofCheckStep{step}})
				if got := fake.step(repo)(ctx, step); got.Status != "ok" || got.PresubmitRemote != nil {
					t.Fatalf("canonical step reached presubmit routing: %+v", got)
				}
			default:
				report := presubmitBudgetReport()
				if ProofCheckNonCertifyingMode([]string{mode}) == "--dev" {
					report.ProfileKind, report.Presubmit = ProofCheckProfileDevelopment, nil
				}
				output, err := RunNonCertifyingProofGates(ctx, report, []ProofCheckStep{step}, fake.step(repo))
				if err != nil || output.Status != "ok" || output.Steps[0].PresubmitRemote != nil {
					t.Fatalf("%s reached native routing: %+v %v", mode, output, err)
				}
			}
			if len(fake.commands) != 1 || !slices.Equal(fake.commands[0], step.Command) {
				t.Fatalf("%s built an unexpected command: %q", mode, fake.commands)
			}
		})
	}
}
