package agentloop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

type trajectory struct {
	SchemaVersion string         `json:"schema_version"`
	SessionID     string         `json:"session_id"`
	Agent         trajectoryTool `json:"agent"`
	Steps         []step         `json:"steps"`
	FinalMetrics  finalMetrics   `json:"final_metrics"`
	Extra         map[string]any `json:"extra,omitempty"`
	path          string
	secret        string
}

type trajectoryTool struct {
	Name        string           `json:"name"`
	Version     string           `json:"version"`
	ModelName   string           `json:"model_name"`
	Definitions []map[string]any `json:"tool_definitions,omitempty"`
}

type step struct {
	StepID           int            `json:"step_id"`
	Timestamp        string         `json:"timestamp"`
	Source           string         `json:"source"`
	ModelName        string         `json:"model_name,omitempty"`
	Message          string         `json:"message"`
	ReasoningContent string         `json:"reasoning_content,omitempty"`
	ToolCalls        []stepCall     `json:"tool_calls,omitempty"`
	Observation      *observation   `json:"observation,omitempty"`
	Metrics          *stepMetrics   `json:"metrics,omitempty"`
	Extra            map[string]any `json:"extra,omitempty"`
}

type stepCall struct {
	ID        string         `json:"tool_call_id"`
	Name      string         `json:"function_name"`
	Arguments map[string]any `json:"arguments"`
}

type observation struct {
	Results []stepResult `json:"results"`
}

type stepResult struct {
	SourceCallID string `json:"source_call_id"`
	Content      string `json:"content"`
}

type stepMetrics struct {
	Prompt     int `json:"prompt_tokens"`
	Completion int `json:"completion_tokens"`
	Cached     int `json:"cached_tokens"`
}

type finalMetrics struct {
	Prompt     int `json:"total_prompt_tokens"`
	Completion int `json:"total_completion_tokens"`
	Cached     int `json:"total_cached_tokens"`
	Steps      int `json:"total_steps"`
}

func (t *trajectory) add(s step) *step {
	s.StepID, s.Timestamp = len(t.Steps)+1, time.Now().UTC().Format(time.RFC3339Nano)
	if s.Metrics != nil {
		t.FinalMetrics.Prompt += s.Metrics.Prompt
		t.FinalMetrics.Completion += s.Metrics.Completion
		t.FinalMetrics.Cached += s.Metrics.Cached
	}
	t.Steps = append(t.Steps, s)
	t.FinalMetrics.Steps = len(t.Steps)
	return &t.Steps[len(t.Steps)-1]
}

func (t *trajectory) save() error {
	if t.path == "" {
		return nil
	}
	body, err := json.MarshalIndent(t, "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(t.path), 0o755); err != nil {
		return err
	}
	partial := t.path + ".partial"
	if err := os.WriteFile(partial, []byte(redact(string(body), t.secret)), 0o644); err != nil {
		return err
	}
	return os.Rename(partial, t.path)
}
