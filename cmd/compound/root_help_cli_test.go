package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"compound/internal/hook"
)

func runRootCLI(t *testing.T, args ...string) (string, string, int) {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestCLIFlagSeamChild$")
	cmd.Env = cliFlagSeamEnv(t.TempDir(),
		cliFlagSeamChildEnv+"=1",
		cliFlagSeamArgsEnv+"="+base64.RawStdEncoding.EncodeToString(raw),
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	code := 0
	if exitErr, ok := err.(*exec.ExitError); ok {
		code = exitErr.ExitCode()
	} else if err != nil {
		t.Fatalf("run compound %v: %v", args, err)
	}
	return stdout.String(), stderr.String(), code
}

func lineCount(text string) int {
	return len(strings.Split(strings.TrimSuffix(text, "\n"), "\n"))
}

func TestRootHelpIsShortOnStdoutAndExitsZero(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"help"}, {"--help"}, {"-h"}} {
		stdout, stderr, code := runRootCLI(t, args...)
		if code != 0 || stdout != hook.RootShortHelp || stderr != "" {
			t.Fatalf("compound %v: exit %d, stdout %q, stderr %q", args, code, stdout, stderr)
		}
		if n := lineCount(stdout); n > 20 {
			t.Fatalf("compound %v printed %d lines, want at most 20", args, n)
		}
	}
}

func TestRootHelpAllPrintsEveryCommandOnStdout(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"help", "--all"}, {"--help", "--all"}} {
		stdout, stderr, code := runRootCLI(t, args...)
		if code != 0 || stderr != "" || !strings.Contains(stdout, "compound work ") || !strings.Contains(stdout, "private-custody repair is explicit permission repair") {
			t.Fatalf("compound %v: exit %d, stderr %q, stdout:\n%s", args, code, stderr, stdout)
		}
	}
}

func TestRootUnknownCommandPointsAtHelp(t *testing.T) {
	t.Parallel()
	stdout, stderr, code := runRootCLI(t, "nosuchcommand")
	if code != 2 || stdout != "" {
		t.Fatalf("unknown command: exit %d, stdout %q", code, stdout)
	}
	if n := lineCount(stderr); n > 3 || !strings.Contains(stderr, `"nosuchcommand"`) || !strings.Contains(stderr, "compound help --all") {
		t.Fatalf("unknown command stderr (%d lines):\n%s", n, stderr)
	}
}

func TestRootWithoutArgumentsShowsShortHelpAndExitsTwo(t *testing.T) {
	t.Parallel()
	stdout, stderr, code := runRootCLI(t)
	if code != 2 || stdout != "" || stderr != hook.RootShortHelp {
		t.Fatalf("no arguments: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

func TestRootHelpNamesNoPrivateHomeServerSetup(t *testing.T) {
	t.Parallel()
	stdout, _, _ := runRootCLI(t, "help", "--all")
	for _, private := range []string{"NPM vhost", "apps host", "the shared Postgres", "admin-accounts@1"} {
		if strings.Contains(stdout, private) {
			t.Errorf("full help still names %q", private)
		}
	}
}

const releaseBuildSHAEnv = "COMPOUND_TEST_RELEASE_BUILD_SHA"

func TestReleaseBuildCLIChild(t *testing.T) {
	sha := os.Getenv(releaseBuildSHAEnv)
	if sha == "" {
		return
	}
	buildSHA = sha
	TestCLIFlagSeamChild(t)
}

func TestHomeDoctorAndVerifyUseTheReleaseBuildLabels(t *testing.T) {
	t.Parallel()
	target, _ := initializedCLIFlagHomes(t)
	userHome := t.TempDir()
	bin := filepath.Join(userHome, ".local", "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "compound"), []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"doctor", "verify"} {
		raw, err := json.Marshal([]string{"home", command, "--home", target})
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(os.Args[0], "-test.run=^TestReleaseBuildCLIChild$")
		cmd.Env = cliFlagSeamEnv(target,
			cliFlagSeamChildEnv+"=1",
			cliFlagSeamArgsEnv+"="+base64.RawStdEncoding.EncodeToString(raw),
			releaseBuildSHAEnv+"="+strings.Repeat("a", 40),
			"HOME="+userHome, "PATH="+bin, "GOBIN=",
		)
		output, _ := cmd.CombinedOutput()
		text := string(output)
		if !strings.Contains(text, "setup: ok\n") || !strings.Contains(text, "setup.go_toolchain: not installed (optional)") || strings.Contains(text, "make install") {
			t.Fatalf("home %s on a release build:\n%s", command, text)
		}
	}
}
