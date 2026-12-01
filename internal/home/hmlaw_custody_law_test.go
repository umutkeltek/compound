package home

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestLaw_ArtifactCustody_RetriesKeepOneExactObjectInEachClass(t *testing.T) {
	rng, trials := hmlawTrials(t, 16)
	path := hmlawTemp(t)
	t.Setenv("COMPOUND_HOME", path)
	store, err := NewArtifactStore(path)
	hmlawOK(t, err)
	inventories := [2]map[string][]byte{make(map[string][]byte), make(map[string][]byte)}
	roots := []string{store.dir, store.privateDir}
	getters := []func(string) ([]byte, error){store.Get, store.GetPrivate}
	fixture := [][]byte{nil, []byte(" "), []byte("a"), []byte("A"), []byte("a/"), make([]byte, 8)}
	for i := range fixture[5] {
		fixture[5][i] = byte(rng.Uint32())
	}
	for i := range trials {
		body := fixture[i%len(fixture)]
		if i > len(fixture) {
			body = fixture[rng.IntN(len(fixture))]
		}
		digest := fmt.Sprintf("%x", sha256.Sum256(body))
		wantRef := ArtifactRefPrefix + digest
		for turn := range 2 {
			class := (turn + i) % 2
			put, get := store.Put, store.Get
			mode := os.FileMode(0o644)
			if class == 1 {
				put, get, mode = store.PutPrivate, store.GetPrivate, 0o600
			}
			leaf := filepath.Join(roots[class], digest)
			for cls, absent := range getters {
				if _, held := inventories[cls][digest]; !held {
					if got, err := absent(wantRef); err == nil {
						hmlawFail(t, i, "class=%d served %q for an object it never stored", cls, got)
					}
				}
			}
			for repeat := range 2 {
				ref, err := put(body)
				if err != nil || ref != wantRef {
					hmlawFail(t, i, "class=%d retry=%d put ref=%q err=%v, want %q", class, repeat, ref, err, wantRef)
				}
				got, err := get(ref)
				if err != nil || !bytes.Equal(got, body) {
					hmlawFail(t, i, "class=%d retry=%d get %q err=%v, want %q", class, repeat, got, err, body)
				}
				info, err := os.Lstat(leaf)
				hmlawOK(t, err)
				stat, ok := info.Sys().(*syscall.Stat_t)
				if !ok || stat.Nlink != 1 || info.Mode() != mode {
					hmlawFail(t, i, "class=%d retry=%d object is not a single regular link with mode %04o", class, repeat, mode)
				}
			}
			inventories[class][digest] = body
			if i%4 == 0 {
				drift := append([]byte("drift:"), body...)
				hmlawOK(t, os.WriteFile(leaf, drift, mode))
				if ref, err := put(body); err == nil {
					hmlawFail(t, i, "class=%d put accepted conflicting bytes at %q", class, ref)
				}
				if _, err := get(wantRef); err == nil {
					hmlawFail(t, i, "class=%d get accepted conflicting bytes", class)
				}
				got, err := os.ReadFile(leaf)
				if err != nil || !bytes.Equal(got, drift) {
					hmlawFail(t, i, "class=%d refusal changed conflicting object: bytes=%q err=%v", class, got, err)
				}
				hmlawOK(t, os.WriteFile(leaf, body, mode))
			}
			for cls, root := range roots {
				entries, err := os.ReadDir(root)
				if os.IsNotExist(err) && len(inventories[cls]) == 0 {
					continue
				}
				hmlawOK(t, err)
				seen := 0
				for _, entry := range entries {
					expected, ok := inventories[cls][entry.Name()]
					actual, err := os.ReadFile(filepath.Join(root, entry.Name()))
					if !ok || err != nil || !bytes.Equal(actual, expected) {
						hmlawFail(t, i, "class=%d unexpected object %q: %v", cls, entry.Name(), err)
					}
					seen++
				}
				if seen != len(inventories[cls]) {
					hmlawFail(t, i, "class=%d has %d objects, want %d", cls, seen, len(inventories[cls]))
				}
			}
		}
	}
}
