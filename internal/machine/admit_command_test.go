package machine

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func dfWithFree(kib int64) string {
	return fmt.Sprintf("Filesystem 1024-blocks      Used Available Capacity  Mounted on\n/dev/disk3s5 971000000 852000000 %d    94%%    /System/Volumes/Data\n", kib)
}

func useFakeService(t *testing.T, freeKiB int64) {
	clock := t0
	r := newRunner()
	r.out["df"] = dfWithFree(freeKiB)
	r.out["sysctl"] = strings.NewReplacer("{ 198.02 292.39 431.13 }", "{ 1.00 1.00 1.00 }", "used = 32933.12M", "used = 0.00M",
		"pressure_level: 1", "pressure_level: 0").Replace(sysctlText())
	r.out["ps pid=,p"] = "  107   700   501   1.0  10000     05:00 /usr/bin/python3"
	r.out["ps pid=,a"] = "  107 /usr/bin/python3 idle"
	locks := t.TempDir()
	old := newService
	newService = func(h string) (Service, error) {
		return Service{Home: h, Limits: DefaultLimits(), Probe: testProbe(r, locks, &clock),
			Now: func() time.Time { return clock }, Sleep: func(d time.Duration) { clock = clock.Add(d) }}, nil
	}
	t.Cleanup(func() { newService = old })
}

const kib58point2GB = 61027123

func TestAdmitWaitExits75AndNeverRunsTheCommand(t *testing.T) {
	useFakeService(t, kib58point2GB)
	var ran []string
	old := execProcess
	execProcess = func(path string, argv, env []string) error { ran = argv; return nil }
	t.Cleanup(func() { execProcess = old })
	for _, extra := range [][]string{nil, {"--json"}, {"--wait", "3m"}} {
		var out, errOut strings.Builder
		args := append([]string{"admit", "--kind", "build", "--holder", "h", "--home", t.TempDir()}, extra...)
		args = append(args, "--", "sh", "-c", "exit 0")
		code := run(args, &out, &errOut)
		if code != ExitWait || ran != nil {
			t.Fatalf("%v: a wait must exit 75 and run nothing; code %d ran %v out %q err %q", extra, code, ran, out.String(), errOut.String())
		}
		if !strings.Contains(out.String(), "58.2 GB free") {
			t.Fatalf("%v: the wait must say why: %q", extra, out.String())
		}
	}
}

func TestAdmitStartRunsTheCommandOnlyAfterAdmission(t *testing.T) {
	useFakeService(t, 80*1024*1024)
	var ran []string
	old := execProcess
	execProcess = func(path string, argv, env []string) error { ran = argv; return nil }
	t.Cleanup(func() { execProcess = old })
	var out, errOut strings.Builder
	code := run([]string{"admit", "--kind", "build", "--holder", "h", "--home", t.TempDir(), "--", "sh", "-c", "exit 0"}, &out, &errOut)
	if code != ExitAdmitted || strings.Join(ran, " ") != "sh -c exit 0" || !strings.HasPrefix(out.String(), "start:") {
		t.Fatalf("an admitted build runs its command; code %d ran %v out %q err %q", code, ran, out.String(), errOut.String())
	}
}

func TestAdmitCommandFormRefusesWhatItCannotRunSafely(t *testing.T) {
	useFakeService(t, 80*1024*1024)
	old := execProcess
	execProcess = func(path string, argv, env []string) error { return errors.New("must not run") }
	t.Cleanup(func() { execProcess = old })
	for _, args := range [][]string{
		{"admit", "--kind", "build", "--holder", "h", "./run.sh"},
		{"admit", "--kind", "build", "--holder", "h", "--"},
		{"admit", "--kind", "go-test", "--holder", "h", "--", "go", "test", "./..."},
		{"status", "--", "sh"},
	} {
		var out, errOut strings.Builder
		if code := run(append([]string{args[0], "--home", t.TempDir()}, args[1:]...), &out, &errOut); code != ExitUsage {
			t.Fatalf("%v must be a usage error, got %d (%q %q)", args, code, out.String(), errOut.String())
		}
	}
}

func TestAdmitCommandHelperProcess(t *testing.T) {
	if os.Getenv("MACHINE_ADMIT_HELPER") == "" {
		t.Skip("helper process")
	}
	var free int64
	fmt.Sscan(os.Getenv("MACHINE_ADMIT_FREE_KIB"), &free)
	useFakeService(t, free)
	os.Exit(run(strings.Split(os.Getenv("MACHINE_ADMIT_ARGS"), "\x1f"), os.Stdout, os.Stderr))
}

func TestAdmitCommandRealProcessAt58GBWaitsAndAt80GBRunsWithItsOwnExitCode(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "ran")
	helper := func(freeKiB int64) (int, string) {
		args := []string{"admit", "--kind", "build", "--holder", "h", "--home", filepath.Join(dir, "home"),
			"--", "sh", "-c", "touch " + marker + "; exit 3"}
		cmd := exec.Command(os.Args[0], "-test.run=^TestAdmitCommandHelperProcess$")
		cmd.Env = append(os.Environ(), "MACHINE_ADMIT_HELPER=1", fmt.Sprintf("MACHINE_ADMIT_FREE_KIB=%d", freeKiB),
			"MACHINE_ADMIT_ARGS="+strings.Join(args, "\x1f"))
		out, err := cmd.CombinedOutput()
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitCode(), string(out)
		}
		if err != nil {
			t.Fatal(err)
		}
		return 0, string(out)
	}
	code, out := helper(kib58point2GB)
	if _, err := os.Stat(marker); code != ExitWait || err == nil || !strings.Contains(out, "wait 600s") {
		t.Fatalf("at 58.2 GB free the build must wait with exit 75 and not start; exit %d marker err %v output %q", code, err, out)
	}
	code, out = helper(80 * 1024 * 1024)
	if _, err := os.Stat(marker); code != 3 || err != nil || !strings.Contains(out, "start:") {
		t.Fatalf("at 80 GB free the command runs and its exit code comes back; exit %d marker err %v output %q", code, err, out)
	}
}
