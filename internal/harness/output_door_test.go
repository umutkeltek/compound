package harness

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"compound/internal/home"
)

func outputDoorProfile(t *testing.T) (string, func() []string) {
	t.Helper()
	account := t.TempDir()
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

func expectOutputDoorRefusal(t *testing.T, name string, err error, before []string, snapshot func() []string) {
	t.Helper()
	if !errors.Is(err, home.ErrOutputInProfile) {
		t.Errorf("%s: err %v, want ErrOutputInProfile", name, err)
	}
	if after := snapshot(); !slices.Equal(before, after) {
		t.Errorf("%s changed the profile:\nbefore %v\nafter  %v", name, before, after)
	}
}

func TestPermissionLockRefusesAHomeInsideAnAIToolProfile(t *testing.T) {
	profile, snapshot := outputDoorProfile(t)
	before := snapshot()
	ran := false
	err := withPermissionApplyLock(filepath.Join(profile, "compound-home"), func() error {
		ran = true
		return nil
	})
	expectOutputDoorRefusal(t, "permission lock", err, before, snapshot)
	if ran {
		t.Fatal("the locked work ran under a home inside a profile")
	}
}
