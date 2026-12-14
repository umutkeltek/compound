package runattempt

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"compound/internal/home"

	"golang.org/x/sys/unix"
)

type terminalKey [sha256.Size]byte

func terminalVersion(path, id string, observed time.Time) (terminalKey, bool) {
	var st unix.Stat_t
	if unix.Lstat(path, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Ino == 0 ||
		st.Uid != uint32(os.Geteuid()) || st.Mode&0400 == 0 || observed.Sub(time.Unix(st.Ctim.Sec, st.Ctim.Nsec)) < 2*time.Second {
		return terminalKey{}, false
	}
	return sha256.Sum256([]byte(fmt.Sprintf("terminal-v1:%s:%d:%d:%d:%v:%v", id, st.Dev, st.Ino, st.Size, st.Mtim, st.Ctim))), true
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
	attempts, err := s.list(func(id string) bool {
		file := s.path(id)
		key, ok := terminalVersion(file, id, observed)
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
