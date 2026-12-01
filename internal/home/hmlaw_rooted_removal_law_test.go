package home

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"
	"time"
)

type hmlawRemovalSnapshot struct {
	body []byte
	info os.FileInfo
}

func hmlawRootedTree(t *testing.T, root string) map[string]string {
	t.Helper()
	tree := map[string]string{}
	hmlawOK(t, filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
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
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			tree[rel] = "link " + target
		case info.IsDir():
			tree[rel] = fmt.Sprintf("dir %v", info.Mode())
		default:
			body, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			tree[rel] = fmt.Sprintf("file %v %x ino=%d mtime=%d", info.Mode(), sha256.Sum256(body), info.Sys().(*syscall.Stat_t).Ino, info.ModTime().UnixNano())
		}
		return nil
	}))
	return tree
}

func TestLaw_RootedRemoval_RemovesOnlyTheExactCheckedFileOrNothing(t *testing.T) {
	rng, trials := hmlawTrials(t, 8)
	base := time.Unix(int64(4096), 0)
	bodies := [][]byte{{}, []byte(" "), []byte("a"), []byte("A"), []byte("a/"), []byte("fixture-body")}
	for i := range trials {
		top := filepath.Join(hmlawTemp(t), "top")
		home := filepath.Join(top, "home")
		dir := filepath.Join(home, "dir")
		leaf := filepath.Join(dir, "leaf")
		outside := filepath.Join(top, "outside")
		hmlawOK(t, os.MkdirAll(dir, 0o700))
		hmlawOK(t, os.WriteFile(filepath.Join(home, "sibling"), []byte("sibling"), 0o600))
		hmlawOK(t, os.WriteFile(outside, []byte("outside"), 0o600))
		hmlawOK(t, os.Symlink("dir", filepath.Join(home, "link")))
		root, err := os.OpenRoot(dir)
		hmlawOK(t, err)
		var snapshots []hmlawRemovalSnapshot
		stamp := 0
		settle := func() {
			stamp++
			moment := base.Add(time.Duration(stamp) * time.Second)
			hmlawOK(t, os.Chtimes(leaf, moment, moment))
		}
		current := func() (hmlawRemovalSnapshot, bool) {
			info, err := os.Lstat(leaf)
			if os.IsNotExist(err) {
				return hmlawRemovalSnapshot{}, false
			}
			hmlawOK(t, err)
			body, err := os.ReadFile(leaf)
			hmlawOK(t, err)
			return hmlawRemovalSnapshot{body: body, info: info}, true
		}
		for step := range 40 {
			op := rng.IntN(10)
			if step == 0 {
				op = 0
			}
			body := bodies[rng.IntN(len(bodies))]
			var checked *hmlawRemovalSnapshot
			if snap, ok := current(); ok && op == 9 {
				checked = &snap
				keep := func() {
					moment := snap.info.ModTime()
					hmlawOK(t, os.Chtimes(leaf, moment, moment))
				}
				switch rng.IntN(6) {
				case 1:
					settle()
				case 2:
					hmlawOK(t, os.Chmod(leaf, snap.info.Mode().Perm()^0o040))
				case 3:
					hmlawOK(t, os.WriteFile(leaf, snap.body, 0o600))
					keep()
				case 4:
					staged := leaf + ".fresh"
					hmlawOK(t, os.WriteFile(staged, snap.body, 0o600))
					hmlawOK(t, os.Chmod(staged, snap.info.Mode().Perm()))
					hmlawOK(t, os.Rename(staged, leaf))
					keep()
				case 5:
					hmlawOK(t, os.WriteFile(leaf, append(append([]byte(nil), snap.body...), 'x'), 0o600))
					keep()
				}
			}
			before := hmlawRootedTree(t, top)
			present, exists := current()
			var err error
			wantRemoved, attempted := false, true
			switch op {
			case 0:
				attempted = false
				staged := leaf + ".fresh"
				hmlawOK(t, os.WriteFile(staged, body, 0o600))
				hmlawOK(t, os.Rename(staged, leaf))
				settle()
			case 1:
				attempted = false
				if exists {
					hmlawOK(t, os.WriteFile(leaf, body, present.info.Mode().Perm()))
					settle()
				}
			case 2:
				attempted = false
				if exists {
					hmlawOK(t, os.Chmod(leaf, present.info.Mode().Perm()^0o040))
				}
			case 3:
				attempted = false
				if exists {
					settle()
				}
			case 4:
				attempted = false
				if exists {
					snapshots = append(snapshots, present)
				}
			case 5, 9:
				if len(snapshots) == 0 && checked == nil {
					attempted = false
					break
				}
				var snap hmlawRemovalSnapshot
				if checked != nil {
					snap = *checked
				} else {
					snap = snapshots[rng.IntN(len(snapshots))]
					if rng.IntN(2) == 0 {
						snap = snapshots[len(snapshots)-1]
					}
				}
				err = RemoveRootedRegularFileIfCurrent(root, "leaf", "fixture", snap.body, snap.info)
				wantRemoved = exists && os.SameFile(snap.info, present.info) && snap.info.Mode() == present.info.Mode() &&
					snap.info.ModTime().Equal(present.info.ModTime()) && bytes.Equal(snap.body, present.body)
			case 6:
				expected := body
				if exists && rng.IntN(2) == 0 {
					expected = present.body
				}
				err = RemoveRootedRegularFileDurableValidated(home, leaf, "fixture", func(got []byte) error {
					if !bytes.Equal(got, expected) {
						return fmt.Errorf("fixture body differs")
					}
					return nil
				})
				wantRemoved = exists && bytes.Equal(present.body, expected)
			case 7:
				target := []string{
					filepath.Join(home, "link", "leaf"), filepath.Join(home, "..", "outside"), home,
					filepath.Join(home, "dir", "..", "..", "outside"), filepath.Join(home, "link"),
				}[rng.IntN(5)]
				err = RemoveRootedRegularFileDurableValidated(home, target, "fixture", nil)
			case 8:
				name := []string{"../leaf", "dir/leaf", "", ".", "leaf/"}[rng.IntN(5)]
				err = RemoveRootedRegularFileIfCurrent(root, name, "fixture", present.body, present.info)
				if !exists {
					err = RemoveRootedRegularFileIfCurrent(root, name, "fixture", nil, nil)
				}
			}
			after := hmlawRootedTree(t, top)
			if !attempted {
				continue
			}
			want := before
			if wantRemoved {
				want = map[string]string{}
				for name, entry := range before {
					if name != filepath.Join("home", "dir", "leaf") {
						want[name] = entry
					}
				}
			}
			if (err == nil) != wantRemoved || !reflect.DeepEqual(after, want) {
				hmlawFail(t, i, "step=%d op=%d exists=%t removal err=%v, want removed=%t\nbefore=%v\nafter=%v", step, op, exists, err, wantRemoved, before, after)
			}
		}
		hmlawOK(t, root.Close())
	}
}
