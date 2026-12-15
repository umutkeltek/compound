package hook

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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

func TestNoteUseExportRefusesAIToolProfiles(t *testing.T) {
	homePath := noteUseFixture(t)
	profile, snapshot := outputDoorProfile(t)
	before := snapshot()
	var stdout, stderr bytes.Buffer
	code := RunNoteUse([]string{"--export-must-see", filepath.Join(profile, "settings.json")}, homePath, time.Now(), &stdout, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), home.ErrOutputInProfile.Error()) {
		t.Fatalf("exit %d stderr %s", code, stderr.String())
	}
	expectOutputDoorRefusal(t, "note-use --export-must-see", home.ErrOutputInProfile, before, snapshot)
}
