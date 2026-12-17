package runattempt

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// ForWork discovers membership from current main records, including attempts
// created by older writers and attempts never linked to a WorkEnvelope. Every
// main record is still enumerated; the member cache only skips decoding a file
// whose exact (dev, inode, size, mtime, ctime) version was already decoded as
// valid and owned by another work, so a new or changed record is always read.
func (s *Store) ForWork(workID string) ([]RunAttempt, error) {
	return s.forWork(workID, time.Now())
}

func (s *Store) forWork(workID string, observed time.Time) ([]RunAttempt, error) {
	if strings.TrimSpace(workID) == "" || strings.TrimSpace(workID) != workID ||
		filepath.Base(workID) != workID || workID == "." || workID == ".." {
		return nil, fmt.Errorf("runattempt for-work: invalid work id %q", workID)
	}
	names, version, err := s.memberVersions(observed)
	if err != nil {
		return nil, err
	}
	cachePath := s.memberCachePath()
	prior := readMemberCache(cachePath)
	pending := pendingMembers(cachePath)
	members := make(map[terminalKey]memberOwner, len(names))
	changed := false
	wanted := memberOwnerOf(workID)
	var out []RunAttempt
	var issues []RunAttemptReadIssue
	for _, name := range names {
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		id := strings.TrimSuffix(name, ".json")
		if !Valid(id) {
			continue
		}
		key, cacheable := version(id)
		owner, hit := prior[key]
		if !hit {
			owner, hit = pending[key]
			changed = changed || (cacheable && hit)
		}
		if cacheable && hit {
			members[key] = owner
			if owner != wanted {
				continue
			}
		}
		body, err := os.ReadFile(s.path(id))
		var route RunAttempt
		if err == nil {
			err = json.Unmarshal(body, &route)
		}
		// Inline launch data has never been authority.
		route.Launch = nil
		if err == nil {
			err = validateNamedRunAttempt(id, route)
		}
		if err != nil {
			issues = append(issues, RunAttemptReadIssue{ID: id, Cause: err})
			continue
		}
		if _, hit := members[key]; cacheable && !hit {
			if after, ok := memberVersion(s.path(id), id, observed); ok && after == key {
				members[key] = memberOwnerOf(route.WorkID)
				changed = true
			}
		}
		if route.WorkID != workID {
			continue
		}
		fresh, err := s.Get(id)
		if err == nil && (fresh.ID != id || fresh.WorkID != workID) {
			err = fmt.Errorf("attempt membership changed during for-work lookup")
		}
		if err != nil {
			issues = append(issues, RunAttemptReadIssue{ID: id, Cause: err})
			continue
		}
		out = append(out, fresh)
	}
	keepMembers(cachePath, members, changed || len(members) != len(prior))
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	if len(issues) > 0 {
		return out, &UnreadableRunAttemptsError{Issues: issues}
	}
	return out, nil
}
