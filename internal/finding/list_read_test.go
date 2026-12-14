package finding

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func writeListFixture(t *testing.T, dir, name string, f Finding) {
	t.Helper()
	b, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestListReadsManyFilesInStableOrderWithDefaults(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, Subdir)
	if err := os.MkdirAll(filepath.Join(dir, "nested.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("not a finding"), 0o600); err != nil {
		t.Fatal(err)
	}
	var wantAll, wantRunbook []string
	for i := range 300 {
		topic := "topic"
		if i%7 == 0 {
			topic = "Runbook"
		}
		f := Finding{
			ID:        fmt.Sprintf("find_%03d", i),
			Topic:     topic,
			Body:      fmt.Sprintf("body %d", i),
			CreatedAt: fmt.Sprintf("2026-12-%02dT00:00:00Z", 1+i%5),
		}
		writeListFixture(t, dir, fmt.Sprintf("%03d.json", 299-i), f)
	}
	for day := 5; day >= 1; day-- {
		for i := range 300 {
			if 1+i%5 != day {
				continue
			}
			wantAll = append(wantAll, fmt.Sprintf("find_%03d", i))
			if i%7 == 0 {
				wantRunbook = append(wantRunbook, fmt.Sprintf("find_%03d", i))
			}
		}
	}
	for _, tc := range []struct {
		filter string
		want   []string
	}{{"", wantAll}, {"runbook", wantRunbook}} {
		got, err := List(home, tc.filter)
		if err != nil {
			t.Fatalf("List(%q): %v", tc.filter, err)
		}
		ids := make([]string, 0, len(got))
		for _, f := range got {
			ids = append(ids, f.ID)
			if f.Privacy != PrivacyPrivate || f.Visibility != VisibilityOperational {
				t.Fatalf("finding %s lost its classification defaults: %+v", f.ID, f)
			}
		}
		if !slices.Equal(ids, tc.want) {
			t.Fatalf("List(%q) ids = %v, want %v", tc.filter, ids, tc.want)
		}
	}
}

func TestListReportsTheFirstBrokenFileInNameOrder(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, Subdir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := range 64 {
		writeListFixture(t, dir, fmt.Sprintf("a%02d.json", i), Finding{ID: fmt.Sprintf("find_%02d", i), Topic: "t", Body: "b"})
	}
	if err := os.WriteFile(filepath.Join(dir, "m.json"), []byte("{torn"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "missing.json"), filepath.Join(dir, "z.json")); err != nil {
		t.Fatal(err)
	}
	got, err := List(home, "")
	var syntax *json.SyntaxError
	if got != nil || !errors.As(err, &syntax) {
		t.Fatalf("List = %d findings, %v; want nil and the JSON error of m.json", len(got), err)
	}
	if err := os.Symlink(filepath.Join(home, "missing.json"), filepath.Join(dir, "b.json")); err != nil {
		t.Fatal(err)
	}
	got, err = List(home, "")
	var pathErr *fs.PathError
	if got != nil || !errors.As(err, &pathErr) || pathErr.Path != filepath.Join(dir, "b.json") {
		t.Fatalf("List = %d findings, %v; want nil and the read error of b.json", len(got), err)
	}
}
