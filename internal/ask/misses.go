package ask

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// MissLogFile is where unanswered questions go, under the home. Later passes
// read it to learn which questions the catalog lacks.
const MissLogFile = "observed/ask-misses.ndjson"

// MissSchemaVersion names one miss line.
const MissSchemaVersion = "compound.ask_miss.v0.1"

// Miss is one line of the miss log.
type Miss struct {
	SchemaVersion string          `json:"schema_version"`
	Time          string          `json:"time"`
	Question      string          `json:"question"`
	Candidates    []MissCandidate `json:"candidates"`
	Harness       string          `json:"harness,omitempty"`
}

// MissCandidate is one of the nearest entries.
type MissCandidate struct {
	ID      string  `json:"id"`
	Command string  `json:"command"`
	Score   float64 `json:"score"`
}

// LogMiss appends one line to <home>/observed/ask-misses.ndjson and returns
// the file path. It only appends; it never rewrites earlier lines.
func LogMiss(homePath string, c Catalog, ans Answer, harness string, now time.Time) (string, error) {
	if strings.TrimSpace(homePath) == "" {
		return "", fmt.Errorf("no Compound home")
	}
	dir := filepath.Join(homePath, "observed")
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", fmt.Errorf("%s is not a directory (run `compound home init`)", dir)
	}
	line := Miss{SchemaVersion: MissSchemaVersion, Time: now.UTC().Format(time.RFC3339), Question: ans.Question, Harness: harness}
	for _, s := range ans.Why.Top {
		cand := MissCandidate{ID: s.ID, Score: s.Score}
		if e, ok := c.Entry(s.ID); ok {
			cand.Command = e.DisplayLine()
		}
		line.Candidates = append(line.Candidates, cand)
	}
	data, err := json.Marshal(line)
	if err != nil {
		return "", err
	}
	path := filepath.Join(homePath, filepath.FromSlash(MissLogFile))
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return "", err
	}
	if _, err := f.Write(append(data, '\n')); err != nil {
		f.Close()
		return "", err
	}
	return path, f.Close()
}

// DetectHarness names the harness that asked, when the environment says.
func DetectHarness() string {
	if h := strings.TrimSpace(os.Getenv("COMPOUND_HARNESS")); h != "" {
		return h
	}
	if os.Getenv("CLAUDECODE") == "1" {
		return "claude_code"
	}
	if os.Getenv("CODEX_SANDBOX") != "" || os.Getenv("CODEX_THREAD_ID") != "" {
		return "codex"
	}
	if os.Getenv("OPENCODE") != "" {
		return "opencode"
	}
	return ""
}
