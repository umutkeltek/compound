package harness

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/envelope"
	homepkg "compound/internal/home"
)

func scratchBuildAccount(t *testing.T) string {
	t.Helper()
	account := t.TempDir()
	scratch := filepath.Join(t.TempDir(), "compound")
	if err := os.WriteFile(scratch, []byte("scratch"), 0o755); err != nil {
		t.Fatal(err)
	}
	savedHome, savedExe := homepkg.AccountHome, homepkg.RunningExecutable
	t.Cleanup(func() { homepkg.AccountHome, homepkg.RunningExecutable = savedHome, savedExe })
	homepkg.AccountHome = func() string { return account }
	homepkg.RunningExecutable = func() (string, error) { return scratch, nil }
	return account
}

func treeSnapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			target, _ := os.Readlink(path)
			out[rel] = "link:" + target
		case info.IsDir():
			out[rel] = "dir:" + info.Mode().String()
		default:
			body, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			out[rel] = info.Mode().String() + ":" + string(body)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func requireRefusedAndUntouched(t *testing.T, name string, err error, dir string, before map[string]string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "not the installed compound") {
		t.Errorf("%s: err %v, want a refusal", name, err)
	}
	if after := treeSnapshot(t, dir); !maps.Equal(before, after) {
		t.Errorf("%s changed the profile directory:\nbefore %v\nafter  %v", name, before, after)
	}
}

func TestPermissionWritersRefuseRealProfilesFromAScratchBuild(t *testing.T) {
	account := scratchBuildAccount(t)
	claude := filepath.Join(account, ".claude")
	if err := os.MkdirAll(claude, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(claude, "settings.json")
	if err := os.WriteFile(target, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := treeSnapshot(t, claude)
	homePath := t.TempDir()
	homeBefore := treeSnapshot(t, homePath)
	render := PermissionRender{
		TargetPath: target, Content: []byte("{\"permissions\":{}}\n"), Preimage: []byte("{}\n"), PreExisted: true, Changed: true,
		Artifact: HarnessArtifact{Harness: "claude_code", Path: target},
	}
	allow := func(envelope.ActionIntent, envelope.PolicyDecision, time.Time) error { return nil }
	reserve := func(PermissionApplyOutcome, PermissionApplyAuthorization) error { return nil }
	done := func(PermissionApplyOutcome) error { return nil }
	check := func(PermissionApplyOutcome) (bool, error) { return false, nil }
	_, err := ApplyPermissions(homePath, render, envelope.ActionIntent{}, envelope.PolicyDecision{}, allow, reserve, done, done, check)
	requireRefusedAndUntouched(t, "apply", err, claude, before)
	if after := treeSnapshot(t, homePath); !maps.Equal(homeBefore, after) {
		t.Errorf("a refused apply wrote into the Compound home: %v", after)
	}
	_, err = beginPermissionTargetPublication(render, ".settings.json.compound-recovery")
	requireRefusedAndUntouched(t, "publication", err, claude, before)
	pending := permissionApplyPending{
		TargetPath: target, RecoveryName: ".settings.json.compound-recovery", RollbackName: ".settings.json.compound-rollback",
		BeforeExisted: true, BeforeContent: []byte("{}\n"), IntendedContent: render.Content,
	}
	_, err = beginPermissionRecoveryPublication(pending, []byte("{}\n"))
	requireRefusedAndUntouched(t, "recovery publication", err, claude, before)
	requireRefusedAndUntouched(t, "published cleanup", cleanupPublishedPermissionRecovery(pending), claude, before)
	requireRefusedAndUntouched(t, "unused cleanup", cleanupUnusedPermissionRecovery(pending), claude, before)
	requireRefusedAndUntouched(t, "creation cleanup", cleanupInterruptedPermissionCreation(pending, true), claude, before)
	requireRefusedAndUntouched(t, "atomic write", writePermissionFileAtomic(target, []byte("{}")), claude, before)
	root, err := os.OpenRoot(claude)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	requireRefusedAndUntouched(t, "quarantine", quarantineAndRemovePermissionLeaf(root, claude, "settings.json", nil, nil, nil), claude, before)
	_, err = writePermissionRootedReplacement(root, ".settings.json.compound-recovery", []byte("{}"), nil)
	requireRefusedAndUntouched(t, "rooted replacement", err, claude, before)
}
