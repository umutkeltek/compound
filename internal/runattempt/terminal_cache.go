package runattempt

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"compound/internal/home"

	"golang.org/x/sys/unix"
)

type terminalKey [sha256.Size]byte

func terminalVersion(path, id string, observed time.Time) (terminalKey, bool) {
	var st unix.Stat_t
	if unix.Lstat(path, &st) != nil {
		return terminalKey{}, false
	}
	return terminalStatVersion(&st, id, observed)
}

func terminalStatVersion(st *unix.Stat_t, id string, observed time.Time) (terminalKey, bool) {
	return statVersion("terminal-v1", st, id, observed)
}

func statVersion(domain string, st *unix.Stat_t, id string, observed time.Time) (terminalKey, bool) {
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Ino == 0 ||
		st.Uid != uint32(os.Geteuid()) || st.Mode&0400 == 0 || observed.Sub(time.Unix(st.Ctim.Sec, st.Ctim.Nsec)) < 2*time.Second {
		return terminalKey{}, false
	}
	return sha256.Sum256([]byte(fmt.Sprintf("%s:%s:%d:%d:%d:%v:%v", domain, id, st.Dev, st.Ino, st.Size, st.Mtim, st.Ctim))), true
}

func readTerminalKeys(path string) map[terminalKey]bool {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 64<<20 {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) < sha256.Size || len(data)%sha256.Size != 0 {
		return nil
	}
	sum := sha256.Sum256(data[sha256.Size:])
	if !bytes.Equal(data[:sha256.Size], sum[:]) {
		return nil
	}
	keys := make(map[terminalKey]bool, len(data)/sha256.Size)
	for i := sha256.Size; i < len(data); i += sha256.Size {
		keys[terminalKey(data[i:i+sha256.Size])] = true
	}
	return keys
}

func (s *Store) ListLiveForHook() ([]RunAttempt, error) {
	return s.listLiveForHook(time.Now())
}

func (s *Store) listLiveForHook(observed time.Time) ([]RunAttempt, error) {
	path := filepath.Join(s.home, "state", "runs", "hook-terminal-attempts.bin")
	prior := readTerminalKeys(path)
	data := make([]byte, sha256.Size, (len(prior)+1)*sha256.Size)
	var mu sync.Mutex
	changed := false
	list, version := s.hookAttemptVersions(observed)
	attempts, err := list(func(id string) bool {
		file := s.path(id)
		key, ok := version(id)
		if !ok {
			return s.recordedTerminal(id)
		}
		hit := prior[key]
		if !hit {
			if !s.recordedTerminal(id) {
				return false
			}
			if after, ok := terminalVersion(file, id, observed); !ok || after != key {
				return false
			}
		}
		mu.Lock()
		changed = changed || !hit
		data = append(data, key[:]...)
		mu.Unlock()
		return true
	})
	if err == nil && changed {
		sum := sha256.Sum256(data[sha256.Size:])
		copy(data, sum[:])
		_ = home.WriteFileAtomic(path, data, 0600)
	}
	return nonTerminal(attempts), err
}

func (s *Store) hookAttemptVersions(observed time.Time) (func(func(string) bool) ([]RunAttempt, error), func(string) (terminalKey, bool)) {
	lstat := func(id string) (terminalKey, bool) { return terminalVersion(s.path(id), id, observed) }
	entries, err := home.LstatDirectoryEntries(filepath.Join(s.home, "run_attempts"))
	if err != nil {
		return s.list, lstat
	}
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	sort.Strings(names)
	ids := attemptIDs(names)
	list := func(skip func(string) bool) ([]RunAttempt, error) { return s.listIDs(ids, skip) }
	return list, func(id string) (terminalKey, bool) {
		if st, ok := listedStat(entries[id+".json"]); ok {
			return terminalStatVersion(&st, id, observed)
		}
		return lstat(id)
	}
}
