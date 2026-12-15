package product

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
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

func TestRenderMarketingRefusesAIToolProfiles(t *testing.T) {
	homePath, store := openEssenceStore(t)
	if _, err := Apply(homePath, store, essenceBundle(), "harbor.yaml", tProduct); err != nil {
		t.Fatal(err)
	}
	profile, snapshot := outputDoorProfile(t)
	before := snapshot()
	for _, out := range []string{filepath.Join(profile, "settings.json"), filepath.Join(profile, "agents", "product-marketing.md")} {
		var stdout, stderr bytes.Buffer
		code := RunEssenceCLI([]string{"render-marketing", "harbor", "--out", out, "--force"}, store, &stdout, &stderr)
		if code != 1 || !strings.Contains(stderr.String(), home.ErrOutputInProfile.Error()) {
			t.Errorf("render-marketing --out %s: exit %d stderr %s", out, code, stderr.String())
		}
		expectOutputDoorRefusal(t, "render-marketing --out", home.ErrOutputInProfile, before, snapshot)
	}
}
