package authority

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"
	"time"

	"compound/internal/policy"
	"compound/internal/work"
)

const launchdFixtureSnapshotMaxAge = time.Minute

type launchdFixtureSlot struct {
	user, compound string
}

type launchdFixtureSnapshot struct {
	files    launchdFixtureSlot
	now      time.Time
	plan     []byte
	review   []byte
	cfg      []byte
	effects  []string
	disabled bool
	loaded   bool
}

var launchdFixtureState struct {
	root      string
	busy      bool
	saved     int
	snapshots map[string]*launchdFixtureSnapshot
}

func removeLaunchdFixtureRoot() {
	if launchdFixtureState.root != "" {
		_ = os.RemoveAll(launchdFixtureState.root)
	}
}

func snapshotLaunchdFixture(t *testing.T, kind string, build func(*testing.T, launchdFixtureSlot) *adversarialLiveFixture, rewire func(*testing.T, *adversarialLiveFixture)) *adversarialLiveFixture {
	t.Helper()
	if launchdFixtureState.busy {
		return build(t, privateLaunchdFixtureSlot(t))
	}
	slot := acquireLaunchdFixtureSlot(t)
	if snap := launchdFixtureState.snapshots[kind]; snap != nil && time.Since(snap.now) < launchdFixtureSnapshotMaxAge {
		return restoreLaunchdFixture(t, slot, snap, rewire)
	}
	f := build(t, slot)
	saveLaunchdFixture(t, kind, slot, f)
	return f
}

func privateLaunchdFixtureSlot(t *testing.T) launchdFixtureSlot {
	t.Helper()
	user, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return launchdFixtureSlot{user: user, compound: t.TempDir()}
}

func acquireLaunchdFixtureSlot(t *testing.T) launchdFixtureSlot {
	t.Helper()
	if launchdFixtureState.root == "" {
		root, err := os.MkdirTemp("", "authority-launchd-fixture-")
		if err != nil {
			t.Fatal(err)
		}
		launchdFixtureState.root = root
		launchdFixtureState.snapshots = map[string]*launchdFixtureSnapshot{}
	}
	resolved, err := filepath.EvalSymlinks(launchdFixtureState.root)
	if err != nil {
		t.Fatal(err)
	}
	slot := launchdFixtureSlot{user: filepath.Join(resolved, "live", "user"), compound: filepath.Join(launchdFixtureState.root, "live", "compound")}
	if err = os.RemoveAll(filepath.Join(launchdFixtureState.root, "live")); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{slot.user, slot.compound} {
		if err = os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	launchdFixtureState.busy = true
	t.Cleanup(func() { launchdFixtureState.busy = false })
	return slot
}

func saveLaunchdFixture(t *testing.T, kind string, slot launchdFixtureSlot, f *adversarialLiveFixture) {
	t.Helper()
	plan, err := json.Marshal(f.plan)
	if err != nil {
		t.Fatal(err)
	}
	review, err := json.Marshal(f.review)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := json.Marshal(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	snap := &launchdFixtureSnapshot{now: f.now, plan: plan, review: review, cfg: cfg, effects: append([]string(nil), f.effects...), disabled: f.disabled, loaded: f.loaded}
	gotPlan, gotReview, gotCfg := snap.decode(t)
	fresh := adversarialLaunchdFixtureAt(t, slot.user)
	if !reflect.DeepEqual(gotPlan, f.plan) || !reflect.DeepEqual(gotReview, f.review) || !reflect.DeepEqual(gotCfg, f.cfg) || f.failAfter != "" ||
		!reflect.DeepEqual(fresh.before, f.f.before) || !reflect.DeepEqual(fresh.after, f.f.after) || !reflect.DeepEqual(fresh.proofs, f.f.proofs) ||
		fresh.plist != f.f.plist || fresh.candidate != f.f.candidate || f.f.env.UserHome != slot.user || f.f.env.UID != os.Getuid() || f.f.env.Checkpoint != nil || f.home != slot.compound {
		t.Fatalf("launchd fixture %s cannot be rebuilt exactly from its snapshot", kind)
	}
	launchdFixtureState.saved++
	dir := filepath.Join(launchdFixtureState.root, "snapshots", fmt.Sprintf("%s-%d", kind, launchdFixtureState.saved))
	snap.files = launchdFixtureSlot{user: filepath.Join(dir, "user"), compound: filepath.Join(dir, "compound")}
	copyLaunchdFixtureTree(t, slot.user, snap.files.user)
	copyLaunchdFixtureTree(t, slot.compound, snap.files.compound)
	if old := launchdFixtureState.snapshots[kind]; old != nil {
		if err = os.RemoveAll(filepath.Dir(old.files.user)); err != nil {
			t.Fatal(err)
		}
	}
	launchdFixtureState.snapshots[kind] = snap
}

func (s *launchdFixtureSnapshot) decode(t *testing.T) (LaunchdRepairPlan, LaunchdRepairReview, policy.Config) {
	t.Helper()
	var plan LaunchdRepairPlan
	var review LaunchdRepairReview
	var cfg policy.Config
	for _, pair := range []struct {
		b []byte
		v any
	}{{s.plan, &plan}, {s.review, &review}, {s.cfg, &cfg}} {
		if err := json.Unmarshal(pair.b, pair.v); err != nil {
			t.Fatal(err)
		}
	}
	return plan, review, cfg
}

func restoreLaunchdFixture(t *testing.T, slot launchdFixtureSlot, snap *launchdFixtureSnapshot, rewire func(*testing.T, *adversarialLiveFixture)) *adversarialLiveFixture {
	t.Helper()
	copyLaunchdFixtureTree(t, snap.files.user, slot.user)
	copyLaunchdFixtureTree(t, snap.files.compound, slot.compound)
	f := &adversarialLiveFixture{f: adversarialLaunchdFixtureAt(t, slot.user), home: slot.compound, now: snap.now, disabled: snap.disabled, loaded: snap.loaded, effects: append([]string(nil), snap.effects...)}
	f.plan, f.review, f.cfg = snap.decode(t)
	var err error
	if f.store, err = work.Open(f.home); err != nil {
		t.Fatal(err)
	}
	f.f.env.Now = func() time.Time { return f.now }
	rewire(t, f)
	return f
}

func copyLaunchdFixtureTree(t *testing.T, src, dst string) {
	t.Helper()
	var dirs []string
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		switch {
		case info.IsDir():
			if err = os.MkdirAll(target, 0700); err != nil {
				return err
			}
			dirs = append(dirs, path)
			return nil
		case info.Mode()&fs.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		case info.Mode().IsRegular():
			if st, ok := info.Sys().(*syscall.Stat_t); !ok || st.Nlink != 1 {
				return fmt.Errorf("fixture file %s is not a single-link regular file", path)
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if err != nil {
				return err
			}
			_, err = out.Write(b)
			if closeErr := out.Close(); err == nil {
				err = closeErr
			}
			if err != nil {
				return err
			}
			return os.Chmod(target, info.Mode().Perm())
		default:
			return fmt.Errorf("fixture entry %s has unsupported type %s", path, info.Mode().Type())
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		info, err := os.Lstat(dirs[i])
		if err != nil {
			t.Fatal(err)
		}
		rel, err := filepath.Rel(src, dirs[i])
		if err != nil {
			t.Fatal(err)
		}
		if err = os.Chmod(filepath.Join(dst, rel), info.Mode().Perm()); err != nil {
			t.Fatal(err)
		}
	}
}

func launchdFixtureTree(t *testing.T, root string) map[string]string {
	t.Helper()
	tree := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		entry := info.Mode().String()
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			entry += " -> " + link
		case info.Mode().IsRegular():
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			entry += " " + launchdBytesDigest(b)
		}
		tree[rel] = entry
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func TestLaunchdFixtureSnapshotRestoresAnIsolatedExactCopy(t *testing.T) {
	for _, kind := range []string{"live", "completed"} {
		t.Run(kind, func(t *testing.T) {
			build := map[string]func(*testing.T) *adversarialLiveFixture{"live": newAdversarialLiveFixture, "completed": completedLaunchdPredecessor}[kind]
			var first *adversarialLiveFixture
			t.Run("first", func(t *testing.T) {
				first = build(t)
				if err := os.WriteFile(filepath.Join(first.home, "leak"), []byte("first"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(first.f.plist, []byte("first test drift"), 0600); err != nil {
					t.Fatal(err)
				}
				first.effects = append(first.effects, "first")
				first.f.after["ProgramArguments"] = []any{"first"}
				first.cfg.StandingGrants[len(first.cfg.StandingGrants)-1].Destination = "first"
			})
			t.Run("second", func(t *testing.T) {
				second := build(t)
				snap := launchdFixtureState.snapshots[kind]
				if snap == nil || second.home != first.home || second.f.env.UserHome != first.f.env.UserHome {
					t.Fatalf("second fixture did not reuse the shared slot: %s %s", second.home, first.home)
				}
				for _, pair := range [][2]string{{snap.files.user, second.f.env.UserHome}, {snap.files.compound, second.home}} {
					if want, got := launchdFixtureTree(t, pair[0]), launchdFixtureTree(t, pair[1]); !reflect.DeepEqual(want, got) {
						t.Fatalf("restored tree differs from snapshot:\nwant %v\ngot  %v", want, got)
					}
				}
				if _, err := os.Stat(filepath.Join(second.home, "leak")); !os.IsNotExist(err) {
					t.Fatalf("first test state leaked: %v", err)
				}
				if b, err := os.ReadFile(second.f.plist); err != nil || bytes.Equal(b, []byte("first test drift")) {
					t.Fatalf("first test plist drift leaked: %q %v", b, err)
				}
				plan, review, cfg := snap.decode(t)
				if !reflect.DeepEqual(second.plan, plan) || !reflect.DeepEqual(second.review, review) || !second.now.Equal(snap.now) ||
					!reflect.DeepEqual(second.effects, snap.effects) || !reflect.DeepEqual(second.cfg, cfg) || second.cfg.StandingGrants[len(cfg.StandingGrants)-1].Destination == "first" ||
					!reflect.DeepEqual(second.f.after, adversarialLaunchdFixtureAt(t, second.f.env.UserHome).after) {
					t.Fatalf("restored fixture state differs from snapshot")
				}
				if _, err := second.store.Get(second.plan.WorkID); err != nil {
					t.Fatal(err)
				}
				if kind != "live" {
					return
				}
				private := build(t)
				if private.home == second.home || private.f.env.UserHome == second.f.env.UserHome {
					t.Fatal("a second fixture in one test shared the busy slot")
				}
				for _, f := range []*adversarialLiveFixture{second, private} {
					r, err := f.apply()
					if err != nil || len(r.Phases) != 3 || !f.loaded || f.disabled {
						t.Fatalf("fixture did not apply: %+v %v", r, err)
					}
				}
			})
		})
	}
}
