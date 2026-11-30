package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"compound/internal/authority/gitrepository"
	"compound/internal/work"
)

const proofCheckTempAdmissionChildEnv = "COMPOUND_SYNTHETIC_TEMP_ADMISSION_CHILD"

type proofCheckTempAdmissionRun struct {
	exitCode int
	output   string
	elapsed  time.Duration
}

func TestProofCheckTempAdmissionChild(t *testing.T) {
	if os.Getenv(proofCheckTempAdmissionChildEnv) != "1" {
		return
	}
	cmdProofCheck(strings.Split(os.Getenv(proofCheckTempAdmissionChildEnv+"_ARGS"), "\x1f"))
}

func proofCheckTempAdmissionModes(repo, base, out string) map[string][]string {
	return map[string][]string{
		"presubmit": {"--presubmit", "--repo", repo, "--base", base, "--work", "work_synthetic_missing", "--actor", "synthetic-owner", "--execution-timeout", "1m", "--out", out},
		"full":      {"--repo", repo, "--base", base, "--work", "work_synthetic_missing", "--actor", "synthetic-owner", "--out", out},
		"ci":        {"--ci", "--repo", repo, "--out", out},
		"dev":       {"--dev", "--repo", repo, "--base", base, "--out", out},
	}
}

func proofCheckTempAdmissionGoRepo(t *testing.T) (string, string) {
	t.Helper()
	repo, base := newProofCheckPresubmitRepo(t)
	proofCheckDevelopmentWriteFile(t, filepath.Join(repo, "internal/landlease/lease.go"), "package landlease\n\nconst TTL = 1\n")
	proofCheckPresubmitCommit(t, repo, "go change")
	return repo, base
}

func proofCheckTempAdmissionHome(t *testing.T) string {
	t.Helper()
	homePath, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(homePath, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err = work.Open(homePath); err != nil {
		t.Fatal(err)
	}
	return homePath
}

func proofCheckTempAdmissionSnapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	snapshot := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		state := info.Mode().String()
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			state += " -> " + target
		case info.Mode().IsRegular():
			body, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			state += " " + string(body)
		}
		snapshot[path] = state
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func proofCheckTempAdmissionRunChild(t *testing.T, homePath string, temp *string, args []string) proofCheckTempAdmissionRun {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestProofCheckTempAdmissionChild$")
	var env []string
	for _, entry := range os.Environ() {
		if strings.HasPrefix(entry, "TMPDIR=") || strings.HasPrefix(entry, "COMPOUND_HOME=") {
			continue
		}
		env = append(env, entry)
	}
	env = append(env, proofCheckTempAdmissionChildEnv+"=1", proofCheckTempAdmissionChildEnv+"_ARGS="+strings.Join(args, "\x1f"), "COMPOUND_HOME="+homePath)
	if temp != nil {
		env = append(env, "TMPDIR="+*temp)
	}
	command.Env = env
	started := time.Now()
	output, err := command.CombinedOutput()
	run := proofCheckTempAdmissionRun{output: string(output), elapsed: time.Since(started)}
	var exit *exec.ExitError
	switch {
	case err == nil:
		run.exitCode = 0
	case errors.As(err, &exit):
		run.exitCode = exit.ExitCode()
	default:
		t.Fatalf("child did not run: %v", err)
	}
	return run
}

func proofCheckTempAdmissionRequireRefusal(t *testing.T, temp *string, component string) {
	t.Helper()
	repo, base := proofCheckTempAdmissionGoRepo(t)
	for mode, args := range proofCheckTempAdmissionModes(repo, base, filepath.Join(t.TempDir(), "report.json")) {
		t.Run(mode, func(t *testing.T) {
			homePath := proofCheckTempAdmissionHome(t)
			out := args[len(args)-1]
			before := proofCheckTempAdmissionSnapshot(t, homePath)
			run := proofCheckTempAdmissionRunChild(t, homePath, temp, args)
			if run.exitCode != 2 || !strings.Contains(run.output, "is refused before any gate") || !strings.Contains(run.output, component) || !strings.Contains(run.output, "TMPDIR") {
				t.Fatalf("temp folder not refused at admission: exit=%d output=%s", run.exitCode, run.output)
			}
			if run.elapsed >= 5*time.Second {
				t.Fatalf("refusal took %s, want under 5s", run.elapsed)
			}
			if after := proofCheckTempAdmissionSnapshot(t, homePath); !reflect.DeepEqual(before, after) {
				t.Fatalf("refusal changed the home:\nbefore=%v\nafter=%v", before, after)
			}
			if _, err := os.Stat(out); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("refusal wrote the report path: %v", err)
			}
		})
	}
}

func proofCheckTempAdmissionWritableParent(t *testing.T, mode fs.FileMode) (string, string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(base, "shared")
	temp := filepath.Join(parent, "owner-only")
	if err = os.MkdirAll(temp, 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(parent, mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(parent, 0o700) })
	return parent, temp
}

func proofCheckTempAdmissionRefusalUnder(t *testing.T, temp string) error {
	t.Helper()
	original := os.Getenv("TMPDIR")
	t.Setenv("TMPDIR", temp)
	defer os.Setenv("TMPDIR", original)
	return proofCheckTempFolderRefusal()
}

func TestProofCheckTempAdmissionRefusesUnsetTMPDIROnDarwin(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("only macOS links /tmp to /private/tmp")
	}
	err := proofCheckTempAdmissionRefusalUnder(t, "")
	if err == nil || !strings.Contains(err.Error(), "temp folder /tmp ") || !strings.Contains(err.Error(), "symlinked root component /tmp") {
		t.Fatalf("Go's /tmp fallback was not refused: %v", err)
	}
	proofCheckTempAdmissionRequireRefusal(t, nil, "symlinked root component /tmp")
}

func TestProofCheckTempAdmissionRefusesRelativeTMPDIR(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(filepath.Join(root, "relative-temp"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	t.Setenv("TMPDIR", "relative-temp")
	verdict := make(chan error, 1)
	go func() { verdict <- proofCheckTempFolderRefusal() }()
	select {
	case err = <-verdict:
		if err == nil || !strings.Contains(err.Error(), "temp folder relative-temp is refused before any gate") || !strings.Contains(err.Error(), "not an absolute path") {
			t.Fatalf("relative temp folder not refused: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a relative temp folder was not refused within 5s")
	}
}

func TestProofCheckTempAdmissionRefusesWritableParent(t *testing.T) {
	for name, mode := range map[string]fs.FileMode{"group-writable": 0o775, "world-writable-without-sticky": 0o777} {
		t.Run(name, func(t *testing.T) {
			parent, temp := proofCheckTempAdmissionWritableParent(t, mode)
			err := proofCheckTempAdmissionRefusalUnder(t, temp)
			if err == nil || !strings.Contains(err.Error(), parent+" is owned by another user or writable by group or others") {
				t.Fatalf("writable parent %s not refused: %v", parent, err)
			}
			proofCheckTempAdmissionRequireRefusal(t, &temp, parent+" is owned by another user or writable by group or others")
		})
	}
}

func TestProofCheckTempAdmissionAcceptsStickySharedParent(t *testing.T) {
	_, temp := proofCheckTempAdmissionWritableParent(t, 0o777|fs.ModeSticky)
	t.Setenv("TMPDIR", temp)
	if err := proofCheckTempFolderRefusal(); err != nil {
		t.Fatalf("owner-only folder under a sticky shared parent refused: %v", err)
	}
}

func TestProofCheckTempAdmissionAcceptsDarwinSessionDefault(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the per-user session temp folder is a macOS layout")
	}
	raw, err := exec.Command("getconf", "DARWIN_USER_TEMP_DIR").Output()
	if err != nil {
		t.Fatal(err)
	}
	session := strings.TrimSpace(string(raw))
	resolved, err := filepath.EvalSymlinks(session)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(session, "/var/") || !strings.HasPrefix(resolved, "/private/var/") {
		t.Fatalf("session temp folder %s (%s) does not sit behind the /var alias", session, resolved)
	}
	t.Setenv("TMPDIR", session)
	if err = proofCheckTempFolderRefusal(); err != nil {
		t.Fatalf("macOS session default temp folder refused: %v", err)
	}
	private, err := os.MkdirTemp("/private/tmp", "compound-temp-admission-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(private) })
	t.Setenv("TMPDIR", private)
	if err = proofCheckTempFolderRefusal(); err != nil {
		t.Fatalf("owner-only folder under /private/tmp refused: %v", err)
	}
}

func TestProofCheckTempAdmissionAcceptsLinuxSharedMemoryFolder(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("/dev/shm is a Linux layout")
	}
	if info, err := os.Stat("/dev/shm"); err != nil || !info.IsDir() {
		t.Skip("no /dev/shm on this host")
	}
	private, err := os.MkdirTemp("/dev/shm", "compound-temp-admission-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(private) })
	t.Setenv("TMPDIR", private)
	if err = proofCheckTempFolderRefusal(); err != nil {
		t.Fatalf("private folder under /dev/shm refused: %v", err)
	}
}

func TestProofCheckTempAdmissionRefusalLeavesHomeUnchanged(t *testing.T) {
	_, temp := proofCheckTempAdmissionWritableParent(t, 0o775)
	homePath := proofCheckTempAdmissionHome(t)
	before := proofCheckTempAdmissionSnapshot(t, homePath)
	if len(before) < 2 {
		t.Fatalf("throwaway home has no stored state to compare: %v", before)
	}
	out := filepath.Join(t.TempDir(), "report.json")
	repo, base := proofCheckTempAdmissionGoRepo(t)
	run := proofCheckTempAdmissionRunChild(t, homePath, &temp, proofCheckTempAdmissionModes(repo, base, out)["full"])
	if run.exitCode != 2 || !strings.Contains(run.output, "is refused before any gate") {
		t.Fatalf("full check not refused at admission: exit=%d output=%s", run.exitCode, run.output)
	}
	if after := proofCheckTempAdmissionSnapshot(t, homePath); !reflect.DeepEqual(before, after) {
		t.Fatalf("refusal changed the home or took a slot:\nbefore=%v\nafter=%v", before, after)
	}
}

func TestProofCheckTempAdmissionLetsConsumerProofsUseDarwinTmp(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("only macOS links /tmp to /private/tmp")
	}
	if err := proofCheckTempAdmissionRefusalUnder(t, ""); err == nil {
		t.Fatal("Go's /tmp fallback is no longer refused for proofs that run this repository's Go tests")
	}
	for profile, markers := range map[string]map[string]string{
		"node_npm_consumers_v1": {"package.json": `{"name":"synthetic-consumer","private":true}`, "package-lock.json": `{"name":"synthetic-consumer","lockfileVersion":3}`},
		"go_consumers_v1":       {"go.mod": "module example.invalid/product\n\ngo 1.26.4\n"},
	} {
		t.Run(profile, func(t *testing.T) {
			contract := consumerContractFixture(profile)
			if profile == "node_npm_consumers_v1" {
				consumer := contract["consumers"].([]any)[0].(map[string]any)
				consumer["command"], consumer["required_tools"], consumer["report_kind"] = []string{"node", "proof.mjs"}, []string{"node"}, "node_test_junit"
				consumer["required_tests"] = []string{`["checks.test.mjs","product checks","keeps the contract",["product checks"]]`}
			}
			files := map[string]string{"compound-proof.json": consumerContractJSON(t, contract)}
			for name, body := range markers {
				files[name] = body
			}
			repo := initCanonicalProofRepo(t, files)
			base := proofSourceGitOutput(t, repo, "rev-parse", "HEAD")
			writeCanonicalProofFile(t, repo, "README.md", "synthetic candidate\n")
			runCommandGit(t, repo, "add", "README.md")
			runCommandGit(t, repo, "commit", "-m", "candidate")
			source, err := gitrepository.CaptureCleanSnapshot(repo, base)
			if err != nil {
				t.Fatal(err)
			}
			plan, err := work.ResolveCanonicalProofPlan(repo, source, nil)
			if err != nil || plan.ID != profile {
				t.Fatalf("consumer plan = %+v, %v", plan, err)
			}
			if err = proofCheckTempFolderRefusalFor(plan.Steps); err != nil {
				t.Fatalf("consumer plan refused by the temp folder guard: %v", err)
			}
			homePath := proofCheckTempAdmissionHome(t)
			out := filepath.Join(t.TempDir(), "report.json")
			run := proofCheckTempAdmissionRunChild(t, homePath, nil, proofCheckTempAdmissionModes(repo, base, out)["full"])
			if strings.Contains(run.output, "is refused before any gate") || strings.Contains(run.output, "temp folder") {
				t.Fatalf("consumer proof with TMPDIR unset refused by the temp folder guard: exit=%d output=%s", run.exitCode, run.output)
			}
			if run.exitCode != 2 || !strings.Contains(run.output, "work_synthetic_missing") {
				t.Fatalf("consumer proof did not reach admission past the guard: exit=%d output=%s", run.exitCode, run.output)
			}
		})
	}
}
