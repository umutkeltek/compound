//go:build unix

package home

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

type outputWriter struct {
	name  string
	door  func(dir, name string) error
	plain func(dir, name string) error
}

var outputWriters = []outputWriter{
	{
		name:  "WriteOutputFile",
		door:  func(dir, name string) error { return WriteOutputFile(dir+"/"+name, []byte("door\n"), 0o644) },
		plain: func(dir, name string) error { return os.WriteFile(dir+"/"+name, []byte("door\n"), 0o644) },
	},
	{
		name: "OpenOutputFile",
		door: func(dir, name string) error {
			f, err := OpenOutputFile(dir+"/"+name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
			if err != nil {
				return err
			}
			if _, err := f.WriteString("door\n"); err != nil {
				return err
			}
			return f.Close()
		},
		plain: func(dir, name string) error { return os.WriteFile(dir+"/"+name, []byte("door\n"), 0o644) },
	},
	{
		name: "WriteOutputFileWithParents",
		door: func(dir, name string) error {
			return WriteOutputFileWithParents(dir+"/nest/"+name, []byte("door\n"), 0o644)
		},
		plain: func(dir, name string) error {
			if err := os.MkdirAll(dir+"/nest", 0o755); err != nil {
				return err
			}
			return os.WriteFile(dir+"/nest/"+name, []byte("door\n"), 0o644)
		},
	},
	{
		name:  "CreateOutputDir",
		door:  func(dir, name string) error { return CreateOutputDir(dir+"/made/"+name, 0o755) },
		plain: func(dir, name string) error { return os.MkdirAll(dir+"/made/"+name, 0o755) },
	},
}

func outputTree(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		entry := rel + " " + info.Mode().Type().String()
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			target, _ := os.Readlink(path)
			entry += " -> " + strings.Replace(target, root, "ROOT", 1)
		case info.Mode().IsRegular():
			body, _ := os.ReadFile(path)
			entry += " " + string(body)
		}
		out = append(out, entry)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func dotdotFixture(t *testing.T, root string) {
	t.Helper()
	for _, dir := range []string{root + "/real/subdir", root + "/work"} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(root+"/work/x", []byte("unrelated\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(root+"/real/x", []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	symlink(t, root+"/real/subdir", root+"/work/link")
	symlink(t, "x", root+"/real/alias")
}

func TestOutputDoorResolvesDotDotAfterSymlinksLikeTheKernel(t *testing.T) {
	_, _ = seededProfile(t)
	for _, w := range outputWriters {
		for _, tail := range []string{"x", "alias", "fresh"} {
			for _, relative := range []bool{false, true} {
				name := w.name + " link/../" + tail
				if relative {
					name += " relative"
				}
				t.Run(name, func(t *testing.T) {
					doorRoot, plainRoot := t.TempDir(), t.TempDir()
					dotdotFixture(t, doorRoot)
					dotdotFixture(t, plainRoot)
					prefix := func(root string) string {
						if relative {
							return "link/.."
						}
						return root + "/work/link/.."
					}
					t.Chdir(plainRoot + "/work")
					if err := w.plain(prefix(plainRoot), tail); err != nil {
						t.Fatalf("plain write: %v", err)
					}
					t.Chdir(doorRoot + "/work")
					if err := w.door(prefix(doorRoot), tail); err != nil {
						t.Fatalf("door write: %v", err)
					}
					want, got := outputTree(t, plainRoot), outputTree(t, doorRoot)
					if !slices.Equal(want, got) {
						t.Fatalf("door wrote somewhere else than the kernel path:\nplain %v\ndoor  %v", want, got)
					}
					if body, _ := os.ReadFile(doorRoot + "/work/x"); string(body) != "unrelated\n" {
						t.Fatalf("door overwrote the unrelated work/x: %q", body)
					}
				})
			}
		}
	}
}

func TestOutputDoorRefusesDotDotThatResolvesIntoAProfile(t *testing.T) {
	a, _ := seededProfile(t)
	claude := filepath.Join(a.home, ".claude")
	if err := os.MkdirAll(claude+"/skills", 0o755); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	symlink(t, claude+"/skills", outside+"/link")
	for _, w := range outputWriters {
		for _, relative := range []bool{false, true} {
			prefix := outside + "/link/.."
			name := w.name
			if relative {
				prefix, name = "link/..", name+" relative"
			}
			t.Run(name, func(t *testing.T) {
				t.Chdir(outside)
				before := profileSnapshot(t, claude, outside)
				expectOutputRefusal(t, name, w.door(prefix, "settings.json"), before, claude, outside)
			})
		}
	}
}

func TestOutputDoorKeepsPlainAllowedPaths(t *testing.T) {
	_, _ = seededProfile(t)
	for _, w := range outputWriters {
		for _, shape := range []string{"relative", "nested relative", "absolute"} {
			t.Run(w.name+" "+shape, func(t *testing.T) {
				doorRoot, plainRoot := t.TempDir(), t.TempDir()
				for _, root := range []string{doorRoot, plainRoot} {
					if err := os.MkdirAll(root+"/sub", 0o755); err != nil {
						t.Fatal(err)
					}
				}
				prefix := func(root string) string {
					switch shape {
					case "relative":
						return "."
					case "nested relative":
						return "sub"
					}
					return root + "/sub"
				}
				t.Chdir(plainRoot)
				if err := w.plain(prefix(plainRoot), "out.json"); err != nil {
					t.Fatalf("plain write: %v", err)
				}
				t.Chdir(doorRoot)
				if err := w.door(prefix(doorRoot), "out.json"); err != nil {
					t.Fatalf("door write: %v", err)
				}
				if want, got := outputTree(t, plainRoot), outputTree(t, doorRoot); !slices.Equal(want, got) {
					t.Fatalf("door changed an allowed path:\nplain %v\ndoor  %v", want, got)
				}
			})
		}
	}
}

func TestOutputDoorWritesIntoAWriteOnlyFolderLikeThePlainWrite(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores folder permissions")
	}
	_, _ = seededProfile(t)
	for _, w := range outputWriters {
		t.Run(w.name, func(t *testing.T) {
			doorRoot, plainRoot := t.TempDir(), t.TempDir()
			for _, root := range []string{doorRoot, plainRoot} {
				if err := os.Mkdir(root+"/noread", 0o300); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(root+"/noread", 0o700) })
			}
			plainErr := w.plain(plainRoot+"/noread", "out")
			doorErr := w.door(doorRoot+"/noread", "out")
			if (plainErr == nil) != (doorErr == nil) {
				t.Fatalf("plain write err %v, door err %v", plainErr, doorErr)
			}
			for _, root := range []string{doorRoot, plainRoot} {
				if err := os.Chmod(root+"/noread", 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if want, got := outputTree(t, plainRoot), outputTree(t, doorRoot); !slices.Equal(want, got) {
				t.Fatalf("door differs from the plain write:\nplain %v\ndoor  %v", want, got)
			}
		})
	}
}

func TestOutputDoorFollowsLongSymlinkChainsLikeThePlainWrite(t *testing.T) {
	_, _ = seededProfile(t)
	for _, w := range outputWriters[:2] {
		for _, links := range []int{9, 30} {
			t.Run(w.name+" "+strconv.Itoa(links), func(t *testing.T) {
				doorRoot, plainRoot := t.TempDir(), t.TempDir()
				for _, root := range []string{doorRoot, plainRoot} {
					if err := os.WriteFile(root+"/target", []byte("old\n"), 0o644); err != nil {
						t.Fatal(err)
					}
					next := "target"
					for i := links - 1; i >= 0; i-- {
						name := "link" + strconv.Itoa(i)
						symlink(t, next, root+"/"+name)
						next = name
					}
				}
				if err := w.plain(plainRoot, "link0"); err != nil {
					t.Fatalf("plain write: %v", err)
				}
				if err := w.door(doorRoot, "link0"); err != nil {
					t.Fatalf("door write: %v", err)
				}
				if want, got := outputTree(t, plainRoot), outputTree(t, doorRoot); !slices.Equal(want, got) {
					t.Fatalf("door differs from the plain write:\nplain %v\ndoor  %v", want, got)
				}
			})
		}
	}
}
