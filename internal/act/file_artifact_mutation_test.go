package act

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"compound/internal/policy"
)

func TestFileArtifactCompensationPreservesNewerOwner(t *testing.T) {
	for _, exists := range []bool{false, true} {
		name := "created"
		if exists {
			name = "replaced"
		}
		t.Run(name, func(t *testing.T) {
			now := fixedNow()
			store := newStore(t)
			path := filepath.Join(t.TempDir(), "artifact.txt")
			if exists {
				if err := os.WriteFile(path, []byte("before"), 0o640); err != nil {
					t.Fatal(err)
				}
			}
			ai := mkFileIntent(t, "work_file_artifact_compensation", path, now)
			pd := policy.Evaluate(ai, fileGrant(ai), now)
			recorder := recordEnvelopeFn
			t.Cleanup(func() { recordEnvelopeFn = recorder })
			recordEnvelopeFn = func(_, _ string, _ any) error {
				other := filepath.Join(filepath.Dir(path), "other.txt")
				if err := os.WriteFile(other, []byte("owner effect"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(other, path); err != nil {
					t.Fatal(err)
				}
				return errors.New("receipt unavailable")
			}
			_, err := Execute(store, NewFileArtifactAdapter(), ai, pd, []byte("action effect"), now)
			var recovery *RecoveryRequiredError
			if !errors.As(err, &recovery) {
				t.Fatalf("unresolved compensation was not surfaced: %v", err)
			}
			body, err := os.ReadFile(path)
			if err != nil || string(body) != "owner effect" {
				t.Fatalf("compensation clobbered different owner: %q, %v", body, err)
			}
		})
	}
}

func TestFileArtifactRevertToAbsentChecksCompensationPreimage(t *testing.T) {
	for _, race := range []bool{false, true} {
		name := "restored"
		if race {
			name = "newer_owner"
		}
		t.Run(name, func(t *testing.T) {
			now := fixedNow()
			store := newStore(t)
			path := filepath.Join(t.TempDir(), "artifact.txt")
			original := mkFileIntent(t, "work_file_artifact_revert", path, now)
			cfg := fileGrant(original)
			res, err := Execute(store, NewFileArtifactAdapter(), original, policy.Evaluate(original, cfg, now), []byte("action creation"), now)
			if err != nil {
				t.Fatal(err)
			}
			recorder := recordEnvelopeFn
			t.Cleanup(func() { recordEnvelopeFn = recorder })
			recordEnvelopeFn = func(_, _ string, _ any) error {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatalf("restore to absent did not remove the exact file: %v", err)
				}
				if race {
					if err := os.WriteFile(path, []byte("replacement owner"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				return errors.New("receipt unavailable")
			}
			at := now.Add(time.Second)
			revert := RevertIntent(original, res, at)
			_, err = ExecuteRevert(store, NewFileArtifactAdapter(), revert, policy.Evaluate(revert, cfg, at), res.PreImage, at)
			if err == nil {
				t.Fatal("receipt failure was hidden")
			}
			body, readErr := os.ReadFile(path)
			want := "action creation"
			if race {
				want = "replacement owner"
				var recovery *RecoveryRequiredError
				if !errors.As(err, &recovery) {
					t.Fatalf("newer owner did not stop compensation: %v", err)
				}
			}
			if readErr != nil || string(body) != want {
				t.Fatalf("wrong final artifact: %q, %v", body, readErr)
			}
		})
	}
}
