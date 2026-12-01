package hook

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	LessonRepeatAfter   = 6 * time.Hour
	LessonEveryCallEnv  = "COMPOUND_HOOK_LESSON_EVERY_CALL"
	lessonSessionSchema = "compound.lesson_session.v0.1"
	lessonSessionDir    = "observed/lesson-sessions"
)

var lessonSessionLockWait = 25 * time.Millisecond

var errLessonSessionLockBusy = errors.New("lesson session state is locked")

type lessonServedRecord struct {
	At         string `json:"at"`
	TextSHA256 string `json:"text_sha256"`
}

type lessonSessionState struct {
	Schema     string                        `json:"schema"`
	SessionKey string                        `json:"session_key"`
	Served     map[string]lessonServedRecord `json:"served"`
	UpdatedAt  string                        `json:"updated_at"`
}

func lessonEveryCall(getenv func(string) string) bool {
	if getenv == nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(getenv(LessonEveryCallEnv))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func capLessonMatches(matches []LessonMatch) []LessonMatch {
	if len(matches) > LessonMaxInjected {
		return matches[:LessonMaxInjected]
	}
	return matches
}

func lessonServedText(match LessonMatch) string {
	return hashStr(LessonContext([]LessonMatch{match}))
}

// LessonSessionContext names one context whose lessons are tracked apart: the
// main context of a session, or one subagent of it (AgentID set).
type LessonSessionContext struct {
	SessionID string
	AgentID   string
}

// lessonSessionKey is the on-disk name of a context's state: the hashed
// session id, plus "." and the hashed agent id for a subagent. Raw ids never
// reach the disk, and every file of a session starts with its hash and ".".
func lessonSessionKey(ctx LessonSessionContext) string {
	key := hashStr(strings.TrimSpace(ctx.SessionID))
	if agent := strings.TrimSpace(ctx.AgentID); agent != "" {
		key += "." + hashStr(agent)
	}
	return key
}

// ServeLessonsOncePerSession serves each matched lesson once per context.
// lockBy is the end of the call's own time budget: the wait for the state
// lock never runs past it (zero time means only lessonSessionLockWait bounds
// the wait).
func ServeLessonsOncePerSession(homePath string, ctx LessonSessionContext, matches []LessonMatch, now time.Time, getenv func(string) string, lockBy time.Time) ([]LessonMatch, []string) {
	if len(matches) == 0 {
		return nil, nil
	}
	everyCall := capLessonMatches(matches)
	if strings.TrimSpace(homePath) == "" || strings.TrimSpace(ctx.SessionID) == "" || lessonEveryCall(getenv) {
		return everyCall, nil
	}
	dir := filepath.Join(homePath, filepath.FromSlash(lessonSessionDir))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return everyCall, nil
	}
	key := lessonSessionKey(ctx)
	unlock, err := lockLessonSession(filepath.Join(dir, key+".lock"), lockBy)
	if err != nil {
		return everyCall, nil
	}
	defer unlock()
	statePath := filepath.Join(dir, key+".json")
	prior, ok := readLessonSessionState(statePath, key)
	if !ok {
		return everyCall, nil
	}
	served, suppressed, next := decideSessionLessons(prior, matches, now)
	next.UpdatedAt = now.UTC().Format(time.RFC3339Nano)
	if writeLessonSessionState(statePath, next) != nil {
		return everyCall, nil
	}
	return served, suppressed
}

// LessonSessionEnded is the trigger ForgetLessonSession takes at session end.
const LessonSessionEnded = "session-end"

// ForgetLessonSession drops what a session's lesson state remembers, so its
// lessons are served again. trigger is a session-start source or
// LessonSessionEnded. After a compaction (a source that contains "compact")
// only the main context's state goes: the lesson text left that context,
// while each subagent keeps its own. At session end every state and lock file
// of the session goes. Any other trigger does nothing. Fail-soft: errors are
// ignored and never change what a hook returns.
func ForgetLessonSession(homePath, sessionID, trigger string) {
	trigger = strings.ToLower(strings.TrimSpace(trigger))
	ended := trigger == LessonSessionEnded
	if strings.TrimSpace(homePath) == "" || strings.TrimSpace(sessionID) == "" || (!ended && !strings.Contains(trigger, "compact")) {
		return
	}
	dir := filepath.Join(homePath, filepath.FromSlash(lessonSessionDir))
	key := lessonSessionKey(LessonSessionContext{SessionID: sessionID})
	if !ended {
		lockPath := filepath.Join(dir, key+".lock")
		if _, err := os.Stat(lockPath); err != nil {
			return
		}
		unlock, err := lockLessonSession(lockPath, time.Time{})
		if err != nil {
			return
		}
		defer unlock()
		_ = os.Remove(filepath.Join(dir, key+".json"))
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), key+".") {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
}

func decideSessionLessons(prior lessonSessionState, matches []LessonMatch, now time.Time) ([]LessonMatch, []string, lessonSessionState) {
	next := lessonSessionState{Schema: lessonSessionSchema, SessionKey: prior.SessionKey, Served: map[string]lessonServedRecord{}}
	for id, rec := range prior.Served {
		if at, err := time.Parse(time.RFC3339Nano, rec.At); err == nil && now.Sub(at) < LessonRepeatAfter {
			next.Served[id] = rec
		}
	}
	var served []LessonMatch
	var suppressed []string
	for _, match := range matches {
		if len(served) >= LessonMaxInjected {
			break
		}
		text := lessonServedText(match)
		if rec, seen := next.Served[match.ID]; seen && rec.TextSHA256 == text {
			suppressed = append(suppressed, match.ID)
			continue
		}
		served = append(served, match)
		next.Served[match.ID] = lessonServedRecord{At: now.UTC().Format(time.RFC3339Nano), TextSHA256: text}
	}
	return served, suppressed, next
}

func lockLessonSession(path string, lockBy time.Time) (func(), error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(lessonSessionLockWait)
	if !lockBy.IsZero() && lockBy.Before(deadline) {
		deadline = lockBy
	}
	for {
		if lockSpoolFile(file, false) == nil {
			return func() {
				unlockSpoolFile(file)
				_ = file.Close()
			}, nil
		}
		if time.Now().After(deadline) {
			_ = file.Close()
			return nil, errLessonSessionLockBusy
		}
		time.Sleep(time.Millisecond)
	}
}

func readLessonSessionState(path, key string) (lessonSessionState, bool) {
	fresh := lessonSessionState{Schema: lessonSessionSchema, SessionKey: key, Served: map[string]lessonServedRecord{}}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return fresh, true
	}
	if err != nil {
		return lessonSessionState{}, false
	}
	var st lessonSessionState
	if json.Unmarshal(data, &st) != nil || st.Schema != lessonSessionSchema || st.SessionKey != key || st.Served == nil {
		_ = os.Remove(path)
		return lessonSessionState{}, false
	}
	return st, true
}

func writeLessonSessionState(path string, st lessonSessionState) error {
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
