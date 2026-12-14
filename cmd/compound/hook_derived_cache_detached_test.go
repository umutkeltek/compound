package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/home"
)

func TestLiveHookRebuildsStaleDerivedCachesInADetachedChild(t *testing.T) {
	binary := compoundTestBinary(t)
	homePath := t.TempDir()
	now := time.Now().UTC()
	if err := home.Init(homePath, "test", now); err != nil {
		t.Fatal(err)
	}
	old := now.Add(-400 * time.Hour).Format(time.RFC3339)
	bodies := map[string]string{
		"projections/capability-usage.json":   "generated_at",
		"projections/memory-temperature.json": "computed_at",
		"projections/negatives.json":          "computed_at",
	}
	for rel, field := range bodies {
		raw, err := json.Marshal(map[string]any{"schema_version": "test", field: old})
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(homePath, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	payload, err := json.Marshal(map[string]any{
		"hook_event_name": "PostToolUse", "session_id": "sess_detached_refresh", "cwd": homePath,
		"tool_name": "Read", "tool_input": map[string]any{"file_path": filepath.Join(homePath, "manifest.yaml")},
		"tool_response": map[string]any{"type": "text"},
	})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(binary, "hook", "post-tool-use", "--live", "--harness", "claude_code")
	cmd.Env = append(os.Environ(), "COMPOUND_HOME="+homePath)
	cmd.Stdin = bytes.NewReader(payload)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if out, err := cmd.Output(); err != nil {
		t.Fatalf("live PostToolUse: %v\n%s\n%s", err, out, stderr.String())
	}
	if _, err := os.Stat(filepath.Join(homePath, "state", "runs", "derived-cache-refresh", "last-attempt.json")); err != nil {
		t.Fatalf("the hook did not claim the rebuild: %v", err)
	}
	stale := func() []string {
		var left []string
		for rel, field := range bodies {
			raw, err := os.ReadFile(filepath.Join(homePath, filepath.FromSlash(rel)))
			var doc map[string]any
			if err != nil || json.Unmarshal(raw, &doc) != nil || doc[field] == old {
				left = append(left, rel)
			}
		}
		return left
	}
	deadline := time.Now().Add(3 * time.Minute)
	for left := stale(); len(left) > 0; left = stale() {
		if time.Now().After(deadline) {
			t.Fatalf("the detached rebuild never rewrote %s", strings.Join(left, ", "))
		}
		time.Sleep(100 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
}
