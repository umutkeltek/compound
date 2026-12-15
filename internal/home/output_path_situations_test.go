//go:build unix

package home

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"
)

type outputOp struct {
	name string
	call func(path string) error
}

var (
	outputOpWrite    = outputOp{"write", outputRaceWrite}
	outputOpParents  = outputOp{"write with parents", outputRaceParents}
	outputOpMkdir    = outputOp{"mkdir", func(p string) error { return CreateOutputDir(p, 0o755) }}
	outputOpOpenExcl = outputOp{"open O_EXCL", func(p string) error {
		f, err := OpenOutputFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		return f.Close()
	}}
)

func TestOutputDoorRefusesEveryProfileShape(t *testing.T) {
	a, settings := seededProfile(t)
	profile := filepath.Join(a.home, ".claude")
	if err := os.MkdirAll(filepath.Join(a.home, ".omp"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(a.home, ".config", "opencode"), 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(filepath.Dir(a.home), "outside")
	cfg := symlink(t, profile, filepath.Join(outside, "cfg"))
	hop := symlink(t, profile, filepath.Join(outside, "hop"))
	alias := symlink(t, settings, filepath.Join(outside, "alias.json"))
	dangling := symlink(t, filepath.Join(profile, "missing.json"), filepath.Join(outside, "dangling.json"))
	seat := symlink(t, filepath.Join(a.home, ".switchback", "config", "claude", "seat1"), filepath.Join(outside, "seat"))
	cases := []struct {
		name  string
		op    outputOp
		path  string
		exist bool
	}{
		{"symlinked parent", outputOpWrite, filepath.Join(cfg, "settings.json"), false},
		{"symlinked parent", outputOpOpenExcl, filepath.Join(cfg, "settings.json"), false},
		{"dotdot through a parent link", outputOpWrite, hop + "/../settings.json", false},
		{"dotdot through a parent link", outputOpParents, hop + "/../new/x.json", false},
		{"final link", outputOpWrite, alias, false},
		{"final link", outputOpOpenExcl, alias, true},
		{"dangling final link into the profile", outputOpWrite, dangling, false},
		{"seat link parent", outputOpWrite, filepath.Join(seat, "settings.json"), false},
		{"tilde", outputOpWrite, "~/.claude/settings.json", false},
		{"tilde padded", outputOpWrite, "  ~/.claude/settings.json", false},
		{"tilde", outputOpParents, "~/.claude/gen/deep/out.json", false},
		{"tilde dotdot back in", outputOpWrite, "~/.claude/../.claude/settings.json", false},
		{"tilde dot parts", outputOpWrite, "~/./.claude/./settings.json", false},
		{"trailing slash on the profile", outputOpMkdir, profile + "/", false},
		{"trailing slash on a nested profile folder", outputOpMkdir, filepath.Join(profile, "ts", "sub") + "/", false},
		{"trailing slash on a profile file", outputOpWrite, settings + "/", false},
		{"double slashes", outputOpWrite, a.home + "//.claude//settings.json", false},
		{"dot parts", outputOpWrite, a.home + "/./.claude/./settings.json", false},
		{"relative from inside the profile", outputOpWrite, "settings.json", false},
		{"relative nested from inside the profile", outputOpParents, "gen/x.json", false},
		{"dot slash from inside the profile", outputOpWrite, "./settings.json", false},
		{"relative escape out of the profile", outputOpWrite, "../escape.json", false},
		{"absolute escape out of the profile", outputOpWrite, a.home + "/.claude/../escape2.json", false},
		{"the .claude.json file", outputOpWrite, filepath.Join(a.home, ".claude.json"), false},
		{"the opencode root", outputOpMkdir, filepath.Join(a.home, ".config", "opencode", "plugin"), false},
		{"the omp root", outputOpWrite, filepath.Join(a.home, ".omp", "state.json"), false},
	}
	t.Chdir(profile)
	for _, c := range cases {
		before := profileSnapshot(t, a.home, outside)
		err := c.op.call(c.path)
		if !errors.Is(err, ErrOutputInProfile) && !(c.exist && errors.Is(err, fs.ErrExist)) {
			t.Errorf("%s (%s): err %v, want a refusal", c.name, c.op.name, err)
		}
		if after := profileSnapshot(t, a.home, outside); !slices.Equal(before, after) {
			t.Errorf("%s (%s) changed the watched folders:\nbefore %v\nafter  %v", c.name, c.op.name, before, after)
		}
	}
	if err := outputRaceWrite(filepath.Join(outside, "plain.json")); err != nil {
		t.Errorf("a plain allowed write was refused: %v", err)
	}
}

func TestOutputDoorRefusesRelativeWritesFromALinkedWorkingFolder(t *testing.T) {
	a, _ := seededProfile(t)
	profile := filepath.Join(a.home, ".claude")
	if err := os.MkdirAll(filepath.Join(profile, "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(filepath.Dir(a.home), "outside")
	for _, target := range []string{profile, filepath.Join(profile, "skills")} {
		link := symlink(t, target, filepath.Join(outside, filepath.Base(target)))
		t.Chdir(link)
		t.Setenv("PWD", link)
		for _, op := range []outputOp{outputOpWrite, outputOpParents, outputOpMkdir} {
			before := profileSnapshot(t, profile)
			expectOutputRefusal(t, target+" "+op.name, op.call("gen/out.json"), before, profile)
		}
		before := profileSnapshot(t, profile)
		expectOutputRefusal(t, target+" walk", func() error { _, err := walkOutputDir("held", true, 0o755); return err }(), before, profile)
	}
}

func TestOutputDoorWritesRelativePathsUnderAnUnsearchableParent(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores folder permissions")
	}
	_, _ = seededProfile(t)
	for _, w := range outputWriters {
		t.Run(w.name, func(t *testing.T) {
			doorRoot, plainRoot := t.TempDir(), t.TempDir()
			var errs [2]error
			for i, run := range []struct {
				root  string
				write func(dir, name string) error
			}{{plainRoot, w.plain}, {doorRoot, w.door}} {
				cwd := filepath.Join(run.root, "locked", "cwd")
				if err := os.MkdirAll(cwd, 0o755); err != nil {
					t.Fatal(err)
				}
				t.Chdir(cwd)
				t.Cleanup(func() { _ = os.Chmod(filepath.Dir(cwd), 0o755) })
				if err := os.Chmod(filepath.Dir(cwd), 0o600); err != nil {
					t.Fatal(err)
				}
				errs[i] = run.write(".", "out")
				if err := os.Chmod(filepath.Dir(cwd), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if errs[0] != nil || errs[1] != nil {
				t.Fatalf("plain write err %v, door err %v", errs[0], errs[1])
			}
			if want, got := outputTree(t, plainRoot), outputTree(t, doorRoot); !slices.Equal(want, got) {
				t.Fatalf("door differs from the plain write:\nplain %v\ndoor  %v", want, got)
			}
		})
	}
}

func TestOutputDoorRefusesCaseFoldedProfileNames(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("case folding is a property of the macOS disk")
	}
	a, _ := seededProfile(t)
	profile := filepath.Join(a.home, ".claude")
	control := filepath.Join(a.home, ".CLAUDE", "control.txt")
	if err := os.WriteFile(control, []byte("control"), 0o644); err != nil {
		t.Skipf("the disk does not fold case: %v", err)
	}
	if body, err := os.ReadFile(filepath.Join(profile, "control.txt")); err != nil || string(body) != "control" {
		t.Skipf("the disk does not fold case: %v", err)
	}
	_ = os.Remove(control)
	for _, name := range []string{".Claude", ".CLAUDE", ".cLaUdE"} {
		dir := filepath.Join(a.home, name)
		before := profileSnapshot(t, profile)
		expectOutputRefusal(t, name+" write", outputRaceWrite(filepath.Join(dir, "settings.json")), before, profile)
		expectOutputRefusal(t, name+" parents", outputRaceParents(filepath.Join(dir, "gen", "x.json")), before, profile)
		expectOutputRefusal(t, name+" mkdir", CreateOutputDir(filepath.Join(dir, "gen2"), 0o755), before, profile)
	}
}

func TestOutputDoorFailsCleanlyOnSymlinkLoops(t *testing.T) {
	a, _ := seededProfile(t)
	profile := filepath.Join(a.home, ".claude")
	outside := filepath.Join(filepath.Dir(a.home), "loops")
	self := symlink(t, filepath.Join(outside, "self"), filepath.Join(outside, "self"))
	pairA := symlink(t, filepath.Join(outside, "pb"), filepath.Join(outside, "pa"))
	symlink(t, pairA, filepath.Join(outside, "pb"))
	through := symlink(t, profile, filepath.Join(outside, "through"))
	symlink(t, through, filepath.Join(profile, "cycle", "back"))
	before := profileSnapshot(t, profile, outside)
	for _, c := range []struct {
		name, path string
		op         outputOp
	}{
		{"self loop", self + "/f", outputOpWrite},
		{"two-link loop", pairA + "/f", outputOpWrite},
		{"two-link loop", pairA + "/f", outputOp{"open", outputRaceOpen}},
		{"loop under a missing parent", pairA + "/x/f", outputOpParents},
		{"loop through the profile", through + "/cycle/back/f", outputOpWrite},
		{"loop", pairA + "/d", outputOpMkdir},
	} {
		done := make(chan error, 1)
		go func() { done <- c.op.call(c.path) }()
		select {
		case err := <-done:
			if err == nil {
				t.Errorf("%s (%s): succeeded, want an error", c.name, c.op.name)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%s (%s) did not return within 10 s", c.name, c.op.name)
		}
	}
	if after := profileSnapshot(t, profile, outside); !slices.Equal(before, after) {
		t.Errorf("the symlink loops changed the watched folders:\nbefore %v\nafter  %v", before, after)
	}
}
