package authority

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"compound/internal/envelope"
	"compound/internal/work"
)

type ownedRetirementFixtureState struct {
	Plan    WorktreeRetirementPlan
	W       envelope.WorkEnvelope
	Request work.WorktreeRetirementDeliveryCaptureRequest
	Result  WorktreeRetirementResult
	Failed  WorktreeRetirementResult
	Now     time.Time
}

type ownedRetirementSnapshot struct {
	home, git string
	now       time.Time
	state     []byte
}

var ownedRetirementSnapshots = map[string]*ownedRetirementSnapshot{}

func snapshotOwnedRetirementFixture(t *testing.T, kind string, build func(*testing.T, string, string) ownedRetirementFixture) ownedRetirementFixture {
	t.Helper()
	if launchdFixtureState.busy {
		return build(t, t.TempDir(), t.TempDir())
	}
	slot := acquireLaunchdFixtureSlot(t)
	home, gitRoot := slot.compound, filepath.Join(filepath.Dir(slot.compound), "git")
	if err := os.MkdirAll(gitRoot, 0700); err != nil {
		t.Fatal(err)
	}
	if snap := ownedRetirementSnapshots[kind]; snap != nil && time.Since(snap.now) < launchdFixtureSnapshotMaxAge {
		return restoreOwnedRetirementFixture(t, home, gitRoot, snap)
	}
	f := build(t, home, gitRoot)
	saveOwnedRetirementFixture(t, kind, home, gitRoot, f)
	return f
}

func ownedRetirementStateOf(f ownedRetirementFixture) ownedRetirementFixtureState {
	return ownedRetirementFixtureState{Plan: f.plan, W: f.w, Request: f.request, Result: f.result, Failed: f.failed, Now: f.now}
}

func (s *ownedRetirementSnapshot) decode(t *testing.T) ownedRetirementFixtureState {
	t.Helper()
	var state ownedRetirementFixtureState
	if err := json.Unmarshal(s.state, &state); err != nil {
		t.Fatal(err)
	}
	return state
}

func saveOwnedRetirementFixture(t *testing.T, kind, home, gitRoot string, f ownedRetirementFixture) {
	t.Helper()
	body, err := json.Marshal(ownedRetirementStateOf(f))
	if err != nil {
		t.Fatal(err)
	}
	snap := &ownedRetirementSnapshot{now: f.now, state: body}
	stored, err := f.s.Get(f.w.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(snap.decode(t), ownedRetirementStateOf(f)) || !reflect.DeepEqual(stored, f.w) || f.homePath != home {
		t.Fatalf("owned retirement fixture %q cannot be rebuilt exactly from its snapshot", kind)
	}
	launchdFixtureState.saved++
	dir := filepath.Join(launchdFixtureState.root, "snapshots", fmt.Sprintf("owned-%d", launchdFixtureState.saved))
	snap.home, snap.git = filepath.Join(dir, "home"), filepath.Join(dir, "git")
	copyLaunchdFixtureTree(t, home, snap.home)
	copyLaunchdFixtureTree(t, gitRoot, snap.git)
	if old := ownedRetirementSnapshots[kind]; old != nil {
		if err = os.RemoveAll(filepath.Dir(old.home)); err != nil {
			t.Fatal(err)
		}
	}
	ownedRetirementSnapshots[kind] = snap
}

func restoreOwnedRetirementFixture(t *testing.T, home, gitRoot string, snap *ownedRetirementSnapshot) ownedRetirementFixture {
	t.Helper()
	copyLaunchdFixtureTree(t, snap.home, home)
	copyLaunchdFixtureTree(t, snap.git, gitRoot)
	state := snap.decode(t)
	s, err := work.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	return ownedRetirementFixture{s: s, homePath: home, plan: state.Plan, w: state.W, request: state.Request, result: state.Result, failed: state.Failed, now: state.Now}
}

func TestOwnedRetirementFixtureSnapshotRestoresAnIsolatedExactCopy(t *testing.T) {
	var first ownedRetirementFixture
	var firstGit string
	t.Run("first", func(t *testing.T) {
		first = newOwnedRetirementFixture(t)
		firstGit = filepath.Join(filepath.Dir(first.homePath), "git")
		for _, dir := range []string{first.homePath, firstGit} {
			if err := os.WriteFile(filepath.Join(dir, "leak"), []byte("first"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Remove(first.plan.RecoveryProofs[0].Path); err != nil {
			t.Fatal(err)
		}
		if _, err := first.s.Create(work.CreateInput{Owner: "operator:test", Actor: "operator:test", State: "ready", SuccessPredicate: "first test only"}, first.now); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("second", func(t *testing.T) {
		second := newOwnedRetirementFixture(t)
		var snap *ownedRetirementSnapshot
		for _, s := range ownedRetirementSnapshots {
			if s.now.Equal(second.now) {
				snap = s
			}
		}
		if snap == nil || second.homePath != first.homePath {
			t.Fatalf("second fixture did not reuse the shared slot: %s %s", second.homePath, first.homePath)
		}
		for _, pair := range [][2]string{{snap.home, second.homePath}, {snap.git, firstGit}} {
			if want, got := launchdFixtureTree(t, pair[0]), launchdFixtureTree(t, pair[1]); !reflect.DeepEqual(want, got) {
				t.Fatalf("restored tree differs from snapshot:\nwant %v\ngot  %v", want, got)
			}
		}
		for _, path := range []string{filepath.Join(second.homePath, "leak"), filepath.Join(firstGit, "leak")} {
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("first test state leaked: %v", err)
			}
		}
		if _, err := os.Stat(second.plan.RecoveryProofs[0].Path); err != nil {
			t.Fatalf("first test removal leaked: %v", err)
		}
		if !reflect.DeepEqual(ownedRetirementStateOf(second), snap.decode(t)) {
			t.Fatal("restored fixture state differs from snapshot")
		}
		all, err := second.s.List()
		if err != nil {
			t.Fatal(err)
		}
		if len(all) != 1 || all[0].ID != second.w.ID {
			t.Fatalf("first test work leaked: %d items", len(all))
		}
		private := newOwnedRetirementFixture(t)
		if private.homePath == second.homePath || private.plan.RecoveryProofs[0].Path == second.plan.RecoveryProofs[0].Path {
			t.Fatal("a second fixture in one test shared the busy slot")
		}
		for _, f := range []ownedRetirementFixture{second, private} {
			bindOwnedRetirement(t, f)
		}
	})
}
