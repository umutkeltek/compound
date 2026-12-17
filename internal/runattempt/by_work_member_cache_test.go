package runattempt

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func persistMembers(s *Store) {
	s.AdmitMemberCacheWrite()
	s.WriteAdmittedMemberCache()
}

func memberCacheIDs(t *testing.T, got []RunAttempt) []string {
	t.Helper()
	ids := make([]string, 0, len(got))
	for _, ra := range got {
		ids = append(ids, ra.ID)
	}
	return ids
}

func TestForWorkRecordsOwnerOfEveryStableValidRecord(t *testing.T) {
	s := Open(t.TempDir())
	mine := mintRunAttemptForTerminalizationIntent(t, s, byWorkNow)
	for i := 0; i < 2; i++ {
		if _, err := s.Mint("work_member_other", "codex:test", "claude-code", byWorkNow.Add(time.Duration(i+1)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.forWork("work_member_other", time.Now().Add(time.Minute))
	if err != nil || len(got) != 2 {
		t.Fatalf("for-work: %v, %v", memberCacheIDs(t, got), err)
	}
	persistMembers(s)
	cache := readMemberCache(s.memberCachePath())
	owners := map[memberOwner]int{}
	for _, owner := range cache {
		owners[owner]++
	}
	if len(cache) != 3 || owners[memberOwnerOf("work_member_other")] != 2 || owners[memberOwnerOf(mine.WorkID)] != 1 {
		t.Fatalf("member cache = %d records, owners %v", len(cache), owners)
	}
	if _, err := s.PrepareTerminalization(mine.ID, terminalizationIntentForTest(byWorkNow.Add(time.Minute))); err != nil {
		t.Fatal(err)
	}
	got, err = s.forWork(mine.WorkID, time.Now().Add(time.Minute))
	if err != nil || len(got) != 1 || got[0].TerminalizationIntent == nil {
		t.Fatalf("prepared close hidden after cache warmed: %+v, %v", got, err)
	}
}

func TestForWorkRereadsRecordRewrittenWithSameSizeAndMtime(t *testing.T) {
	for _, mode := range []string{"in-place", "rename"} {
		t.Run(mode, func(t *testing.T) {
			s := Open(t.TempDir())
			moved, err := s.Mint("work_member_aaaa", "codex:test", "claude-code", byWorkNow)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := s.forWork("work_member_bbbb", time.Now().Add(time.Minute)); err != nil || len(got) != 0 {
				t.Fatalf("warm: %v, %v", memberCacheIDs(t, got), err)
			}
			persistMembers(s)
			if len(readMemberCache(s.memberCachePath())) != 1 {
				t.Fatal("cache not warmed")
			}
			time.Sleep(50 * time.Millisecond)
			file := s.path(moved.ID)
			info, err := os.Stat(file)
			if err != nil {
				t.Fatal(err)
			}
			body, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			body = bytes.ReplaceAll(body, []byte("work_member_aaaa"), []byte("work_member_bbbb"))
			target := file
			if mode == "rename" {
				target = file + ".new"
			}
			if err := os.WriteFile(target, body, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(target, info.ModTime(), info.ModTime()); err != nil {
				t.Fatal(err)
			}
			if mode == "rename" {
				if err := os.Rename(target, file); err != nil {
					t.Fatal(err)
				}
			}
			got, err := s.forWork("work_member_bbbb", time.Now().Add(time.Minute))
			if err != nil || len(got) != 1 || got[0].ID != moved.ID {
				t.Fatalf("rewritten record hidden by cache: %v, %v", memberCacheIDs(t, got), err)
			}
		})
	}
}

func TestForWorkTrustsCacheOnlyForTheExactFileVersion(t *testing.T) {
	s := Open(t.TempDir())
	ra, err := s.Mint("work_member_exact", "codex:test", "claude-code", byWorkNow)
	if err != nil {
		t.Fatal(err)
	}
	observed := time.Now().Add(time.Minute)
	key, ok := memberVersion(s.path(ra.ID), ra.ID, observed)
	if !ok {
		t.Fatal("stable record is not cacheable")
	}
	writeMemberCache(s.memberCachePath(), map[terminalKey]memberOwner{key: memberOwnerOf("work_member_elsewhere")})
	if got, err := s.forWork(ra.WorkID, observed); err != nil || len(got) != 0 {
		t.Fatalf("cached owner for the exact version was not used: %v, %v", memberCacheIDs(t, got), err)
	}
	time.Sleep(50 * time.Millisecond)
	if err := os.Chtimes(s.path(ra.ID), byWorkNow, byWorkNow); err != nil {
		t.Fatal(err)
	}
	got, err := s.forWork(ra.WorkID, time.Now().Add(time.Minute))
	if err != nil || len(got) != 1 || got[0].ID != ra.ID {
		t.Fatalf("changed version still trusted the cached owner: %v, %v", memberCacheIDs(t, got), err)
	}
}

func TestForWorkNeverCachesUnreadableOrFreshRecords(t *testing.T) {
	s := Open(t.TempDir())
	ra, err := s.Mint("work_member_fresh", "codex:test", "claude-code", byWorkNow)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.forWork(ra.WorkID, time.Now()); err != nil || len(got) != 1 {
		t.Fatalf("fresh: %v, %v", memberCacheIDs(t, got), err)
	}
	persistMembers(s)
	if cache := readMemberCache(s.memberCachePath()); len(cache) != 0 {
		t.Fatalf("cached a record changed within the last two seconds: %d", len(cache))
	}
	broken := MintDeterministic("member-cache-broken", byWorkNow)
	if err := os.WriteFile(s.path(broken), []byte(`{"id":"`+broken+`","work_id":"work_member_fresh"`), 0o600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		_, err := s.forWork("work_member_unrelated", time.Now().Add(time.Minute))
		var unreadable *UnreadableRunAttemptsError
		if !errors.As(err, &unreadable) || len(unreadable.Issues) != 1 || unreadable.Issues[0].ID != broken {
			t.Fatalf("pass %d: unreadable record not reported: %v", i, err)
		}
	}
	persistMembers(s)
	if cache := readMemberCache(s.memberCachePath()); len(cache) != 1 {
		t.Fatalf("cache holds %d records, want only the valid one", len(cache))
	}
}

func TestForWorkIgnoresCorruptMemberCache(t *testing.T) {
	s := Open(t.TempDir())
	ra, err := s.Mint("work_member_corrupt", "codex:test", "claude-code", byWorkNow)
	if err != nil {
		t.Fatal(err)
	}
	key, ok := memberVersion(s.path(ra.ID), ra.ID, time.Now().Add(time.Minute))
	if !ok {
		t.Fatal("stable record is not cacheable")
	}
	wrong := memberOwnerOf("work_member_elsewhere")
	body := append(make([]byte, sha256.Size), key[:]...)
	body = append(body, wrong[:]...)
	path := s.memberCachePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := s.forWork(ra.WorkID, time.Now().Add(time.Minute))
	if err != nil || len(got) != 1 || got[0].ID != ra.ID {
		t.Fatalf("unchecked cache hid a member: %v, %v", memberCacheIDs(t, got), err)
	}
}

func memberCacheTree(t *testing.T, root string) map[string]string {
	t.Helper()
	tree := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(body)
		tree[path] = string(sum[:])
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func TestForWorkWritesNothingUntilAdmitted(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	for i := 0; i < 3; i++ {
		if _, err := s.Mint("work_member_quiet", "codex:test", "claude-code", byWorkNow.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	before := memberCacheTree(t, dir)
	for i := 0; i < 2; i++ {
		if got, err := s.forWork("work_member_elsewhere", time.Now().Add(time.Minute)); err != nil || len(got) != 0 {
			t.Fatalf("scan %d: %v, %v", i, memberCacheIDs(t, got), err)
		}
	}
	if after := memberCacheTree(t, dir); !reflect.DeepEqual(before, after) {
		t.Fatalf("a lookup changed the home: %d files before, %d after", len(before), len(after))
	}
	s.WriteAdmittedMemberCache()
	WriteAdmittedMemberCaches()
	if after := memberCacheTree(t, dir); !reflect.DeepEqual(before, after) {
		t.Fatal("an unadmitted member cache was written")
	}
	persistMembers(s)
	path := s.memberCachePath()
	if len(readMemberCache(path)) != 3 {
		t.Fatalf("persist wrote %d records, want 3", len(readMemberCache(path)))
	}
	written, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.forWork("work_member_elsewhere", time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	persistMembers(s)
	again, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(written, again) {
		t.Fatal("persist rewrote a cache the last lookup did not change")
	}
}

func TestForWorkUsesUnwrittenMembersForTheExactFileVersion(t *testing.T) {
	s := Open(t.TempDir())
	ra, err := s.Mint("work_member_pending", "codex:test", "claude-code", byWorkNow)
	if err != nil {
		t.Fatal(err)
	}
	observed := time.Now().Add(time.Minute)
	key, ok := memberVersion(s.path(ra.ID), ra.ID, observed)
	if !ok {
		t.Fatal("stable record is not cacheable")
	}
	keepMembers(s.memberCachePath(), map[terminalKey]memberOwner{key: memberOwnerOf("work_member_elsewhere")}, true)
	if got, err := s.forWork(ra.WorkID, observed); err != nil || len(got) != 0 {
		t.Fatalf("unpersisted owner for the exact version was not used: %v, %v", memberCacheIDs(t, got), err)
	}
	time.Sleep(50 * time.Millisecond)
	if err := os.Chtimes(s.path(ra.ID), byWorkNow, byWorkNow); err != nil {
		t.Fatal(err)
	}
	got, err := s.forWork(ra.WorkID, time.Now().Add(time.Minute))
	if err != nil || len(got) != 1 || got[0].ID != ra.ID {
		t.Fatalf("changed version still trusted the unpersisted owner: %v, %v", memberCacheIDs(t, got), err)
	}
}
