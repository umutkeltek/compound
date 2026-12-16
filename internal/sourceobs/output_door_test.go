package sourceobs

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"compound/internal/home"
)

func TestManifestMaterializeTargetRefusesAIToolProfiles(t *testing.T) {
	homePath := t.TempDir()
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	if err := home.Init(homePath, "test", now); err != nil {
		t.Fatal(err)
	}
	sourcePath := filepath.Join(t.TempDir(), "note.md")
	if err := os.WriteFile(sourcePath, []byte("# Note\n\nbody\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest, err := BuildOwnedSourceManifest(homePath, "output_door", []string{sourcePath}, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RecordSourceManifest(homePath, manifest); err != nil {
		t.Fatal(err)
	}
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
	snapshot := func() []string {
		var out []string
		_ = filepath.WalkDir(profile, func(path string, d fs.DirEntry, err error) error {
			info, _ := os.Lstat(path)
			body, _ := os.ReadFile(path)
			out = append(out, path+" "+info.Mode().String()+" "+string(body))
			return nil
		})
		return out
	}
	before := snapshot()
	for _, target := range []string{filepath.Join(profile, "settings.json"), filepath.Join(profile, "skills", "note.md")} {
		_, err := MaterializeSourceManifestItem(homePath, "output_door", manifest.Items[0].ID, target)
		if !errors.Is(err, home.ErrOutputInProfile) {
			t.Errorf("manifest-materialize --target %s: err %v, want ErrOutputInProfile", target, err)
		}
		if after := snapshot(); !slices.Equal(before, after) {
			t.Errorf("manifest-materialize --target %s changed the profile:\nbefore %v\nafter  %v", target, before, after)
		}
	}
	allowed := filepath.Join(t.TempDir(), "restored", "note.md")
	if _, err := MaterializeSourceManifestItem(homePath, "output_door", manifest.Items[0].ID, allowed); err != nil {
		t.Fatalf("an allowed --target was refused: %v", err)
	}
	if body, err := os.ReadFile(allowed); err != nil || string(body) != "# Note\n\nbody\n" {
		t.Fatalf("allowed --target: %q %v", body, err)
	}
}
