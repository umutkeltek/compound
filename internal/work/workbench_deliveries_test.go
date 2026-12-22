package work

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestWorkbenchReadsSeparateRepositoriesSideBySideWithTheSameRows(t *testing.T) {
	now := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	roots := make([]string, 0, 2)
	for _, name := range []string{"first repository", "second repository"} {
		repo, base, candidate := sharedLandingReadyRepo(t)
		root, err := filepath.EvalSymlinks(repo)
		if err != nil {
			t.Fatal(err)
		}
		roots = append(roots, root)
		landingDeliveryWork(t, store, localGitDelivery(repo, base), name+" row a", candidate, now)
		landingDeliveryWork(t, store, localGitDelivery(repo, base), name+" row b", candidate, now)
		landingDeliveryWork(t, store, localGitDelivery(repo, base), name+" row c", "1111111111111111111111111111111111111111", now)
	}
	works, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	at := now.Add(5 * time.Minute)
	var want WorkbenchReport
	wantItems := map[string]WorkbenchItem{}
	for _, w := range works {
		item := workbenchEnvelopeItem(w)
		store.applyWorkbenchGitDeliveryWithFacts(&item, w, &want, at, nil)
		wantItems[w.ID] = item
	}

	alone := installMeetingGit(t, roots)
	report := landingProjection(t, store, at)

	if _, err := os.Stat(alone); !os.IsNotExist(err) {
		t.Fatalf("one repository waited for the other to finish before it was read: %v", err)
	}
	if len(report.Open) != len(wantItems) {
		t.Fatalf("open rows = %d, want %d", len(report.Open), len(wantItems))
	}
	for _, got := range report.Open {
		expected := wantItems[got.WorkID]
		if got.LandingStatus != expected.LandingStatus || got.NextAction != expected.NextAction || got.LandingStatus == "" {
			t.Errorf("row %s = %q %q, want %q %q", got.WorkID, got.LandingStatus, got.NextAction, expected.LandingStatus, expected.NextAction)
		}
	}
	if !reflect.DeepEqual(report.Integrity, want.Integrity) {
		t.Errorf("integrity lines = %q, want %q in work order", report.Integrity, want.Integrity)
	}
}

func installMeetingGit(t *testing.T, roots []string) string {
	t.Helper()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not on PATH")
	}
	dir := t.TempDir()
	alone := filepath.Join(dir, "alone")
	script := "#!/bin/sh\nfor a in \"$@\"; do\n  case \"$a\" in\n" +
		"    '" + roots[0] + "') : > '" + dir + "/seen0' ;;\n" +
		"    '" + roots[1] + "') : > '" + dir + "/seen1' ;;\n" +
		"  esac\ndone\nn=0\n" +
		"while [ ! -e '" + dir + "/seen0' ] || [ ! -e '" + dir + "/seen1' ]; do\n" +
		"  n=$((n+1))\n  if [ $n -gt 80 ]; then : > '" + alone + "'; break; fi\n  sleep 0.1\ndone\n" +
		"exec '" + realGit + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return alone
}
