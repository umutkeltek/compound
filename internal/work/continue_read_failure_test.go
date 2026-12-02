package work

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExecuteStageReportsFailedWorkbenchRead(t *testing.T) {
	s := newStore(t)
	installDetachedGreenGates(t, s)
	dir := filepath.Join(s.home, "work", "work")
	if err := os.Rename(dir, filepath.Join(s.home, "saved-board")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := s.executeStage(fixedNow, ContinueOptions{MaxExecuteSteps: 1}, "codex")
	if err == nil || !strings.Contains(err.Error(), dir) {
		t.Fatalf("board read failure missing: error %v, result %q", err, result.Human)
	}
}

func TestContinueReportsMalformedDetachedRecord(t *testing.T) {
	for _, mode := range []string{"execute", "preview"} {
		t.Run(mode, func(t *testing.T) {
			s := newStore(t)
			dir := DetachedLaunchDir(s.home)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			const workID = "work_unreadable"
			path := filepath.Join(dir, workID+".json")
			if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
			result, err := s.Continue(fixedNow, ContinueOptions{Actor: "codex", MaxExecuteSteps: 1, DryRun: mode == "preview"})
			if err == nil || !strings.Contains(err.Error(), workID) {
				t.Fatalf("unreadable detached record missing: error %v, no action %q", err, result.NoAction)
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != "{" {
				t.Fatalf("record changed after failed read: %q, %v", data, err)
			}
		})
	}
}
