package release

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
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

func TestReleaseExportsRefuseAIToolProfiles(t *testing.T) {
	repo := initGitRepo(t)
	writeFile(t, filepath.Join(repo, "README.md"), "public\n")
	git(t, repo, "add", "README.md")
	git(t, repo, "commit", "-m", "init")
	profile, snapshot := outputDoorProfile(t)
	before := snapshot()
	_, err := ExportPublic(context.Background(), PublicExportOptions{RepoPath: repo, TargetPath: filepath.Join(profile, "exports", "public.tar.gz")}, time.Now())
	expectOutputDoorRefusal(t, "public export --target", err, before, snapshot)
	_, err = ExportPrivateAudit(context.Background(), PrivateAuditExportOptions{RepoPath: repo, TargetPath: filepath.Join(profile, "settings.json")}, time.Now())
	expectOutputDoorRefusal(t, "private audit export --target", err, before, snapshot)
}
