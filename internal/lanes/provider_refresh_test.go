package lanes

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/home"
)

func TestRefreshRegisteredProviderUsesOnlyItsRecordOnlyHome(t *testing.T) {
	hp, base := t.TempDir(), t.TempDir()
	if err := home.Init(hp, home.HomeKindGlobal, time.Now()); err != nil {
		t.Fatal(err)
	}
	opts := RefreshLaneOptions{HomePath: hp, BaseDir: base, BinaryPath: "/opt/example/bin/compound", Now: time.Now()}
	file := func(label string) string {
		return filepath.Join(base, ".switchback", "config", "claude", "_providers", label, "settings.json")
	}
	write := func(label, body string) {
		p := file(label)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(label string) string {
		b, err := os.ReadFile(file(label))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	write("kimi", "{}")
	write("deepseek-flash-api", "{}")
	if got := preflightLaneRefresh(opts, "claude_kimi"); got.Status != statusRefreshReady {
		t.Fatalf("registered and discovered provider preflight: %+v", got)
	}
	if read("kimi") != "{}" {
		t.Fatal("preflight modified provider profile")
	}
	if err := refreshLaneHookInstall(opts, "claude_kimi"); err != nil {
		t.Fatal(err)
	}
	if body := read("kimi"); !strings.Contains(body, "--spool") || !strings.Contains(body, "claude_kimi") || strings.Contains(body, "--enforce-governed") {
		t.Fatalf("record-only hooks = %s", body)
	}
	if read("deepseek-flash-api") != "{}" {
		t.Fatal("one lane refresh changed its neighbor")
	}
	write("kimi", "{broken")
	if got := preflightLaneRefresh(opts, "claude_kimi"); got.Status != StatusError {
		t.Fatalf("malformed profile passed: %+v", got)
	}
	if err := os.Remove(file("kimi")); err != nil {
		t.Fatal(err)
	}
	if got := preflightLaneRefresh(opts, "claude_kimi"); got.Status != StatusError {
		t.Fatalf("missing profile passed: %+v", got)
	}
}

func TestRefreshLaneRefusesAccountProfilesFromAScratchBuild(t *testing.T) {
	hp, account := t.TempDir(), t.TempDir()
	if err := home.Init(hp, home.HomeKindGlobal, time.Now()); err != nil {
		t.Fatal(err)
	}
	saved := home.AccountHome
	t.Cleanup(func() { home.AccountHome = saved })
	home.AccountHome = func() string { return account }
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	scratchBin := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(scratchBin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(exe, filepath.Join(scratchBin, "compound")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", scratchBin)
	t.Setenv("GOBIN", scratchBin)
	t.Setenv("HOME", account)
	t.Setenv("COMPOUND_HOME", hp)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	profiles := map[string]string{
		"claude_kimi": filepath.Join(account, ".switchback", "config", "claude", "_providers", "kimi", "settings.json"),
		"claude_code": filepath.Join(account, ".claude", "settings.json"),
	}
	for _, p := range profiles {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(t.TempDir(), "home-link")
	if err := os.Symlink(account, link); err != nil {
		t.Fatal(err)
	}
	for _, base := range []string{account, link} {
		opts := RefreshLaneOptions{HomePath: hp, BaseDir: base, BinaryPath: filepath.Join(scratchBin, "compound"), Now: time.Now()}
		for name, p := range profiles {
			err := refreshLaneHookInstall(opts, name)
			if err == nil || !strings.Contains(err.Error(), "not the installed compound") {
				t.Fatalf("%s from %s: err %v, want a refusal", name, base, err)
			}
			if body, _ := os.ReadFile(p); string(body) != "{}" {
				t.Fatalf("%s: a scratch refresh changed %s: %s", name, p, body)
			}
		}
	}
	installed := filepath.Join(account, ".local", "bin", "compound")
	if err := os.MkdirAll(filepath.Dir(installed), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(exe, installed); err != nil {
		t.Fatal(err)
	}
	opts := RefreshLaneOptions{HomePath: hp, BaseDir: account, BinaryPath: installed, Now: time.Now()}
	for name, p := range profiles {
		if err := refreshLaneHookInstall(opts, name); err != nil {
			t.Fatalf("%s from the installed compound: %v", name, err)
		}
		if body, _ := os.ReadFile(p); !strings.Contains(string(body), "--harness "+name) {
			t.Fatalf("%s: the installed refresh did not wire %s: %s", name, p, body)
		}
	}
}
