package act

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"compound/internal/home"
)

func TestActFileMutationsRefuseRealProfilesFromAScratchBuild(t *testing.T) {
	account := t.TempDir()
	scratchBin := filepath.Join(t.TempDir(), "compound")
	if err := os.WriteFile(scratchBin, []byte("scratch"), 0o755); err != nil {
		t.Fatal(err)
	}
	savedHome, savedExe := home.AccountHome, home.RunningExecutable
	t.Cleanup(func() { home.AccountHome, home.RunningExecutable = savedHome, savedExe })
	home.AccountHome = func() string { return account }
	home.RunningExecutable = func() (string, error) { return scratchBin, nil }

	dir := filepath.Join(account, ".claude")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	settings := filepath.Join(dir, "settings.json")
	original := "{\"routing\":\"original\"}\n"
	if err := os.WriteFile(settings, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	untouched := func(name string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "not the installed compound") {
			t.Errorf("%s: err %v, want a refusal", name, err)
		}
		entries, readErr := os.ReadDir(dir)
		if readErr != nil || len(entries) != 1 {
			t.Errorf("%s left files in the profile: %v %v", name, entries, readErr)
		}
		if body, readErr := os.ReadFile(settings); readErr != nil || string(body) != original {
			t.Errorf("%s changed the settings: %q %v", name, body, readErr)
		}
	}
	now := fixedNow()

	keyIntent := mkIntent(t, "work_profile_key", "outbound.config_key.write", settings, "routing", now)
	key, err := openConfigKeyMutation(keyIntent.Target)
	if err != nil {
		t.Fatal(err)
	}
	defer key.close()
	if _, err := key.ReadCurrent(keyIntent.Target); err != nil {
		t.Fatal(err)
	}
	untouched("config key", key.write(keyIntent.Target, []byte("updated")))

	for name, path := range map[string]string{"file artifact replace": settings, "file artifact create": filepath.Join(dir, "agents", "new.md")} {
		fileIntent := mkIntent(t, "work_profile_file", "outbound.file_artifact.write", path, "", now)
		file := &fileArtifactMutation{}
		if _, err := file.ReadCurrent(fileIntent.Target); err != nil {
			t.Fatal(err)
		}
		untouched(name, file.write(fileIntent.Target, []byte("new")))
		file.close()
	}

	removeIntent := mkIntent(t, "work_profile_remove", "outbound.file_artifact.write", settings, "", now)
	remove := &fileArtifactMutation{}
	if _, err := remove.ReadCurrent(removeIntent.Target); err != nil {
		t.Fatal(err)
	}
	defer remove.close()
	untouched("file artifact remove", remove.restorePreImage(removeIntent.Target, encodeFilePreImage(false, nil)))
}
