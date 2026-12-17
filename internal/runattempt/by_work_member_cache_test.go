package runattempt

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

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
