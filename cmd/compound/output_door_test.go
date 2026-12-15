package main

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"compound/internal/home"
)

const outputDoorChildAccount = "COMPOUND_TEST_OUTPUT_DOOR_ACCOUNT"

func outputDoorAccount(t *testing.T, account string) (string, func() []string) {
	t.Helper()
	profile := filepath.Join(account, ".claude")
	if err := os.MkdirAll(profile, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profile, "settings.json"), []byte("{\"hooks\":{}}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	saved := home.AccountHome
	t.Cleanup(func() { home.AccountHome = saved })
	home.AccountHome = func() string { return account }
	t.Setenv("HOME", account)
	return profile, func() []string {
		var out []string
		_ = filepath.WalkDir(profile, func(path string, d fs.DirEntry, err error) error {
			info, _ := os.Lstat(path)
			body, _ := os.ReadFile(path)
			out = append(out, path+" "+info.Mode().String()+" "+string(body))
			return nil
		})
		return out
	}
}

func refusedOutput(t *testing.T, name string, err error, before []string, snapshot func() []string) {
	t.Helper()
	if !errors.Is(err, home.ErrOutputInProfile) {
		t.Errorf("%s: err %v, want ErrOutputInProfile", name, err)
	}
	if after := snapshot(); !slices.Equal(before, after) {
		t.Errorf("%s changed the profile:\nbefore %v\nafter  %v", name, before, after)
	}
}

func TestCommandOutputFlagsRefuseAIToolProfiles(t *testing.T) {
	profile, snapshot := outputDoorAccount(t, t.TempDir())
	before := snapshot()
	settings := filepath.Join(profile, "settings.json")
	nested := filepath.Join(profile, "new", "out.json")

	inPath := filepath.Join(t.TempDir(), "acceptance.json")
	if err := os.WriteFile(inPath, []byte(`{"schema_version":1,"cases":[{"id":"case-a","prompt":"a prompt","selected_rule":"r","required_anywhere":["node:alpha"]}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := runBench([]string{"convert", "acceptance", "--in", inPath, "--out", settings, "--name", "syn"}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), home.ErrOutputInProfile.Error()) {
		t.Errorf("bench convert --out: exit %d stderr %s", code, stderr.String())
	}
	refusedOutput(t, "bench convert", home.ErrOutputInProfile, before, snapshot)

	refusedOutput(t, "latent-tax --out", writeLatentTaxFile(nested, []byte("x")), before, snapshot)
	refusedOutput(t, "experiential baseline", writeExperientialJSONFile(nested, map[string]string{"a": "b"}), before, snapshot)
	refusedOutput(t, "experiential frictions", writeFrictionsJSONL(nested, nil), before, snapshot)
	_, err := runExperientialSmoke(experientialSmokeOptions{Root: filepath.Join(profile, "root"), WriteBaseline: true})
	refusedOutput(t, "experiential --root", err, before, snapshot)
	_, err = runExperientialSmoke(experientialSmokeOptions{Root: t.TempDir(), BaselinePath: settings, WriteBaseline: true})
	refusedOutput(t, "experiential --baseline", err, before, snapshot)

	_, _, err = consolePairOutput([]string{"--out", filepath.Join(profile, "pair.txt")}, os.Stdout)
	refusedOutput(t, "console pair --out", err, before, snapshot)
	refusedOutput(t, "home restore --blob-list-out", writeNewFile(filepath.Join(profile, "blobs.txt"), []byte("x")), before, snapshot)
	_, err = recordReviewFinding(recordReviewFindingInput{TargetPath: "state/runs/x/finding.json", Root: profile, Summary: "x"}, cliTestNow)
	refusedOutput(t, "reviews record-finding", err, before, snapshot)
}

func TestSchemaExportDirRefusesAIToolProfiles(t *testing.T) {
	if account := os.Getenv(outputDoorChildAccount); account != "" {
		home.AccountHome = func() string { return account }
		cmdSchema([]string{"export", "--all", "--dir", filepath.Join(account, ".claude", "schemas")})
		os.Exit(0)
	}
	account := t.TempDir()
	profile, snapshot := outputDoorAccount(t, account)
	before := snapshot()
	cmd := exec.Command(os.Args[0], "-test.run=^TestSchemaExportDirRefusesAIToolProfiles$")
	cmd.Env = append(os.Environ(), outputDoorChildAccount+"="+account, "HOME="+account)
	output, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 || !strings.Contains(string(output), home.ErrOutputInProfile.Error()) {
		t.Fatalf("schema export --dir into %s: err %v output %s", profile, err, output)
	}
	refusedOutput(t, "schema export --dir", home.ErrOutputInProfile, before, snapshot)
}
