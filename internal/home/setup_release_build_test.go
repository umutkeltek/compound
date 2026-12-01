package home

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setupWithoutGoAndBun(t *testing.T, releaseBuild bool) (SetupReport, string) {
	t.Helper()
	installDir := filepath.Join(t.TempDir(), "bin")
	report := DoctorSetup(SetupOptions{
		RepoRoot:     t.TempDir(),
		HomeDir:      t.TempDir(),
		InstallDir:   installDir,
		Path:         installDir + ":/usr/bin:/bin",
		ReleaseBuild: releaseBuild,
		LookPath: func(name string) (string, error) {
			if name == "compound" {
				return filepath.Join(installDir, "compound"), nil
			}
			return "", os.ErrNotExist
		},
	})
	return report, installDir
}

func writtenSetupReport(t *testing.T, report SetupReport) string {
	t.Helper()
	var b strings.Builder
	if err := WriteSetupReport(&b, report); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestReleaseBuildSetupDoesNotRequireGoAndLabelsOptionalChecks(t *testing.T) {
	report, installDir := setupWithoutGoAndBun(t, true)
	if !report.OK {
		t.Fatalf("release build without Go must pass setup: %+v", report)
	}
	goCheck := setupCheckNamed(report, "setup.go_toolchain")
	if goCheck.Required || strings.Contains(goCheck.Fix, "make install") || !strings.Contains(goCheck.Detail, "only needed to build Compound from source") {
		t.Fatalf("release go check = %+v", goCheck)
	}
	if fix := setupCheckNamed(report, "setup.compound_on_path").Fix; strings.Contains(fix, "make install") {
		t.Fatalf("release compound fix names make install: %q", fix)
	}
	got := writtenSetupReport(t, report)
	if strings.Contains(got, "MISSING") {
		t.Fatalf("release setup output says MISSING:\n%s", got)
	}
	for _, want := range []string{
		"setup: ok\n",
		"setup.install_dir: " + installDir + "\n",
		"setup.go_toolchain: not installed (optional) — go not found; only needed to build Compound from source\n",
		"setup.bun_optional_console: not installed (optional) — bun not found; console is optional\n",
		"setup.compound_on_path: ok — " + filepath.Join(installDir, "compound") + "\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("release setup output lacks %q:\n%s", want, got)
		}
	}
}

func TestSourceBuildSetupOutputIsUnchanged(t *testing.T) {
	report, installDir := setupWithoutGoAndBun(t, false)
	if report.OK {
		t.Fatalf("source build without Go must fail setup: %+v", report)
	}
	want := "setup: MISSING\n" +
		"setup.install_dir: " + installDir + "\n" +
		"setup.go_toolchain: MISSING — go not found\n" +
		"setup.go_toolchain.fix: install Go from go.dev/dl or newer, then rerun `make install`\n" +
		"setup.install_dir_on_path: ok — install_dir=" + installDir + "\n" +
		"setup.compound_on_path: ok — " + filepath.Join(installDir, "compound") + "\n" +
		"setup.bun_optional_console: MISSING — bun not found; console is optional\n" +
		"setup.bun_optional_console.fix: install Bun from https://bun.sh when using the optional console\n"
	if got := writtenSetupReport(t, report); got != want {
		t.Fatalf("source setup output changed:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func TestReleaseBuildIDIsAFullCommit(t *testing.T) {
	for id, want := range map[string]bool{
		"2fe0179eaa02b6a32fe8e9a6b1c2993659cc55f8":   true,
		" 2fe0179eaa02b6a32fe8e9a6b1c2993659cc55f8 ": true,
		"2fe0179ea": false,
		"dev":       false,
		"":          false,
		"2FE0179EAA02B6A32FE8E9A6B1C2993659CC55F8": false,
		"2fe0179eaa02b6a32fe8e9a6b1c2993659cc55fz": false,
	} {
		if got := IsReleaseBuildID(id); got != want {
			t.Errorf("IsReleaseBuildID(%q) = %v, want %v", id, got, want)
		}
	}
}
