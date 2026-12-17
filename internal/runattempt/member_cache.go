package runattempt

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"compound/internal/home"

	"golang.org/x/sys/unix"
)

const memberRecordSize = 2 * sha256.Size

type memberOwner [sha256.Size]byte

type memberSnapshot struct {
	members  map[terminalKey]memberOwner
	dirty    bool
	admitted bool
}

var memberSnapshots = struct {
	sync.Mutex
	byPath map[string]memberSnapshot
}{byPath: map[string]memberSnapshot{}}

func pendingMembers(path string) map[terminalKey]memberOwner {
	memberSnapshots.Lock()
	defer memberSnapshots.Unlock()
	return memberSnapshots.byPath[path].members
}

func keepMembers(path string, members map[terminalKey]memberOwner, dirty bool) {
	memberSnapshots.Lock()
	defer memberSnapshots.Unlock()
	admitted := memberSnapshots.byPath[path].admitted
	memberSnapshots.byPath[path] = memberSnapshot{members: members, dirty: dirty, admitted: admitted}
}

func (s *Store) AdmitMemberCacheWrite() {
	path := s.memberCachePath()
	memberSnapshots.Lock()
	defer memberSnapshots.Unlock()
	snapshot := memberSnapshots.byPath[path]
	snapshot.admitted = true
	memberSnapshots.byPath[path] = snapshot
}

func (s *Store) WriteAdmittedMemberCache() {
	writeAdmittedMemberCache(s.memberCachePath())
}

func WriteAdmittedMemberCaches() {
	memberSnapshots.Lock()
	paths := make([]string, 0, len(memberSnapshots.byPath))
	for path := range memberSnapshots.byPath {
		paths = append(paths, path)
	}
	memberSnapshots.Unlock()
	for _, path := range paths {
		writeAdmittedMemberCache(path)
	}
}

func writeAdmittedMemberCache(path string) {
	memberSnapshots.Lock()
	snapshot := memberSnapshots.byPath[path]
	write := snapshot.admitted && snapshot.dirty
	memberSnapshots.byPath[path] = memberSnapshot{members: snapshot.members, dirty: snapshot.dirty && !write}
	memberSnapshots.Unlock()
	if write {
		writeMemberCache(path, snapshot.members)
	}
}

func memberOwnerOf(workID string) memberOwner {
	return sha256.Sum256([]byte("member-owner-v1:" + workID))
}

func memberStatVersion(st *unix.Stat_t, id string, observed time.Time) (terminalKey, bool) {
	return statVersion("member-v1", st, id, observed)
}

func memberVersion(path, id string, observed time.Time) (terminalKey, bool) {
	var st unix.Stat_t
	if unix.Lstat(path, &st) != nil {
		return terminalKey{}, false
	}
	return memberStatVersion(&st, id, observed)
}

func (s *Store) memberCachePath() string {
	return filepath.Join(s.home, "state", "runs", "for-work-members.bin")
}

func readMemberCache(path string) map[terminalKey]memberOwner {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 64<<20 {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) < sha256.Size || (len(data)-sha256.Size)%memberRecordSize != 0 {
		return nil
	}
	sum := sha256.Sum256(data[sha256.Size:])
	if !bytes.Equal(data[:sha256.Size], sum[:]) {
		return nil
	}
	members := make(map[terminalKey]memberOwner, (len(data)-sha256.Size)/memberRecordSize)
	for i := sha256.Size; i < len(data); i += memberRecordSize {
		members[terminalKey(data[i:i+sha256.Size])] = memberOwner(data[i+sha256.Size : i+memberRecordSize])
	}
	return members
}

func writeMemberCache(path string, members map[terminalKey]memberOwner) {
	keys := make([]terminalKey, 0, len(members))
	for key := range members {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool { return bytes.Compare(keys[i][:], keys[j][:]) < 0 })
	data := make([]byte, sha256.Size, sha256.Size+len(keys)*memberRecordSize)
	for _, key := range keys {
		owner := members[key]
		data = append(data, key[:]...)
		data = append(data, owner[:]...)
	}
	sum := sha256.Sum256(data[sha256.Size:])
	copy(data, sum[:])
	_ = home.WriteFileAtomic(path, data, 0o600)
}

func (s *Store) memberVersions(observed time.Time) ([]string, func(string) (terminalKey, bool), error) {
	dir := filepath.Join(s.home, "run_attempts")
	lstat := func(id string) (terminalKey, bool) { return memberVersion(s.path(id), id, observed) }
	if entries, err := home.LstatDirectoryEntries(dir); err == nil {
		names := make([]string, 0, len(entries))
		for name := range entries {
			names = append(names, name)
		}
		sort.Strings(names)
		return names, func(id string) (terminalKey, bool) {
			if st, ok := listedStat(entries[id+".json"]); ok {
				return memberStatVersion(&st, id, observed)
			}
			return lstat(id)
		}, nil
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, lstat, nil
	}
	if err != nil {
		return nil, nil, err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names, lstat, nil
}
