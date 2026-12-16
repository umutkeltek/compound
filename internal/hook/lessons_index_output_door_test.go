package hook

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"compound/internal/home"
)

func TestLessonsIndexOutRefusesAIToolProfiles(t *testing.T) {
	ledgerTestHome(t)
	account := t.TempDir()
	profile := filepath.Join(account, ".claude")
	if err := os.MkdirAll(profile, 0o755); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{
		filepath.Join(profile, "settings.json"): "{\"hooks\":{}}\n",
		filepath.Join(account, ".claude.json"):  "{}\n",
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	saved := home.AccountHome
	t.Cleanup(func() { home.AccountHome = saved })
	home.AccountHome = func() string { return account }
	t.Setenv("HOME", account)
	snapshot := func() []string {
		var out []string
		for _, root := range []string{profile, filepath.Join(account, ".claude.json")} {
			_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
				info, _ := os.Lstat(path)
				body, _ := os.ReadFile(path)
				out = append(out, path+" "+info.Mode().String()+" "+string(body))
				return nil
			})
		}
		return out
	}
	before := snapshot()
	for _, out := range []string{
		filepath.Join(profile, "settings.json"),
		filepath.Join(profile, "hooks", "lessons.json"),
		filepath.Join(account, ".claude.json"),
	} {
		var stdout, stderr bytes.Buffer
		code := RunLessonsIndexCommand([]string{"--out", out}, &stdout, &stderr)
		if code != 1 || !strings.Contains(stderr.String(), "settings folder") {
			t.Errorf("lessons-index --out %s: code %d stderr %q", out, code, stderr.String())
		}
		if after := snapshot(); !slices.Equal(before, after) {
			t.Errorf("lessons-index --out %s changed the profile:\nbefore %v\nafter  %v", out, before, after)
		}
	}
	allowed := filepath.Join(t.TempDir(), "nested", "lessons.json")
	var stdout, stderr bytes.Buffer
	if code := RunLessonsIndexCommand([]string{"--out", allowed}, &stdout, &stderr); code != 0 {
		t.Fatalf("an allowed --out was refused: code %d stderr %q", code, stderr.String())
	}
	if info, err := os.Stat(allowed); err != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("allowed --out: %v %v", info, err)
	}
	body, err := os.ReadFile(allowed)
	if err != nil {
		t.Fatal(err)
	}
	var index LessonIndex
	if err := json.Unmarshal(body, &index); err != nil || index.SchemaVersion == "" || index.BuiltAt == "" {
		t.Fatalf("allowed --out is not a lesson index: %v %q", err, body)
	}
	want, _ := json.Marshal(index)
	if !bytes.Equal(body, append(want, '\n')) {
		t.Fatalf("allowed --out bytes differ from the index encoding:\ngot  %q\nwant %q", body, want)
	}
	if entries, _ := os.ReadDir(filepath.Dir(allowed)); len(entries) != 1 {
		t.Fatalf("allowed --out left extra files beside the index: %v", entries)
	}
}
