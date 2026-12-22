package agentloop

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type scripted struct {
	status int
	body   string
	text   string
	finish string
	calls  []FunctionCall
	usage  int
}

type fakeModel struct {
	mu       sync.Mutex
	replies  []scripted
	requests []struct {
		Messages []Message        `json:"messages"`
		Tools    []map[string]any `json:"tools"`
		Limit    int              `json:"max_tokens"`
	}
}

func (f *fakeModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, struct {
		Messages []Message        `json:"messages"`
		Tools    []map[string]any `json:"tools"`
		Limit    int              `json:"max_tokens"`
	}{})
	_ = json.NewDecoder(r.Body).Decode(&f.requests[len(f.requests)-1])
	if len(f.replies) == 0 {
		http.Error(w, "script is over", http.StatusTeapot)
		return
	}
	next := f.replies[0]
	f.replies = f.replies[1:]
	if next.status != 0 {
		http.Error(w, next.body, next.status)
		return
	}
	send := func(v any) {
		data, _ := json.Marshal(v)
		fmt.Fprintf(w, "data: %s\n\n", data)
	}
	for _, half := range []string{next.text[:len(next.text)/2], next.text[len(next.text)/2:]} {
		send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": half}}}})
	}
	for i, call := range next.calls {
		send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{map[string]any{"index": i, "id": "same", "function": map[string]any{"name": call.Name}}}}}}})
		send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{map[string]any{"index": i, "function": map[string]any{"arguments": call.Arguments}}}}}}})
	}
	finish := next.finish
	if finish == "" {
		finish = "stop"
	}
	send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{}, "finish_reason": finish}}})
	send(map[string]any{"choices": []any{}, "usage": map[string]any{"prompt_tokens": max(next.usage, 10), "completion_tokens": 5, "prompt_cache_hit_tokens": 4}})
	fmt.Fprint(w, "data: [DONE]\n\n")
}

const testKey = "not-a-real-key-not-a-real-key"

func start(t *testing.T, change func(*Config), replies ...scripted) (*fakeModel, Config) {
	t.Helper()
	model := &fakeModel{replies: replies}
	server := httptest.NewServer(model)
	t.Cleanup(server.Close)
	cfg := Config{
		Dir: t.TempDir(), Task: "Create out.txt holding hello", Version: "1.2.3", ContextWindow: 100_000, MaxOutputTokens: 9_000,
		CommandTimeout: 20 * time.Second, OutputDir: t.TempDir(), Rechecks: 1, TrajectoryPath: filepath.Join(t.TempDir(), "logs", "trajectory.json"),
		Log: t.Logf,
		Client: &Client{BaseURL: server.URL, Key: testKey, Model: "m", HTTP: server.Client(), IdleTimeout: 10 * time.Second, MaxRetries: 3,
			Backoff: func(int) time.Duration { return time.Millisecond }, Log: t.Logf},
	}
	if change != nil {
		change(&cfg)
	}
	return model, cfg
}

func bash(command string) FunctionCall {
	args, _ := json.Marshal(map[string]any{"command": command})
	return FunctionCall{"bash", string(args)}
}

func lastText(t *testing.T, model *fakeModel, request int) string {
	t.Helper()
	messages := model.requests[request].Messages
	text, _ := messages[len(messages)-1].Content.(string)
	return text
}

func TestFirstDoneIsCheckedAgainstTheTask(t *testing.T) {
	t.Parallel()
	model, cfg := start(t, nil,
		scripted{calls: []FunctionCall{bash("printf hullo > out.txt"), bash("cat out.txt")}, finish: "tool_calls"},
		scripted{text: "All done."},
		scripted{calls: []FunctionCall{{"write", `{"file_path":"out.txt","content":"hello"}`}}, finish: "tool_calls"},
		scripted{text: "Fixed the spelling."},
	)
	outcome, err := Run(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(cfg.Dir, "out.txt")); string(got) != "hello" {
		t.Fatalf("out.txt = %q", got)
	}
	if outcome.Summary != "Fixed the spelling." || outcome.Rechecks != 1 || !outcome.ChangedByRecheck || outcome.ModelCalls != 4 {
		t.Fatalf("outcome = %+v", outcome)
	}
	if again := lastText(t, model, 2); !strings.Contains(again, cfg.Task) || !strings.Contains(again, "one requirement at a time") {
		t.Fatalf("the recheck does not repeat the task: %s", again)
	}
	ids := map[string]bool{}
	for _, message := range model.requests[1].Messages {
		if message.Role == "tool" {
			ids[message.ToolCallID] = true
		}
	}
	if len(ids) != 2 {
		t.Fatalf("two calls with one id must get two ids, got %v", ids)
	}
	var record trajectory
	body, err := os.ReadFile(cfg.TrajectoryPath)
	if err != nil || json.Unmarshal(body, &record) != nil {
		t.Fatalf("trajectory: %v", err)
	}
	if len(record.Steps) != 7 || record.FinalMetrics.Prompt != 40 || record.FinalMetrics.Cached != 16 || record.Steps[2].Observation == nil {
		t.Fatalf("record has %d steps, metrics %+v", len(record.Steps), record.FinalMetrics)
	}
}

func TestRepliesThatAreNotAnEndAreSentBack(t *testing.T) {
	t.Parallel()
	for name, broken := range map[string]scripted{
		leakedCallNote: {text: `<｜DSML｜invoke name="bash">ls</｜DSML｜invoke>`},
		emptyReplyNote: {text: "  "},
		cutReplyNote:   {text: "and then", finish: "length"},
	} {
		model, cfg := start(t, func(c *Config) { c.Rechecks = 0 }, broken, scripted{text: "ok"})
		outcome, err := Run(context.Background(), cfg)
		if err != nil || outcome.Summary != "ok" || lastText(t, model, 1) != name {
			t.Errorf("%q: outcome %+v, err %v", broken.text, outcome, err)
		}
	}
	_, cfg := start(t, func(c *Config) { c.Rechecks = 0 }, scripted{}, scripted{}, scripted{}, scripted{})
	if outcome, err := Run(context.Background(), cfg); err != nil || outcome.ModelCalls != 1+maxNudges {
		t.Errorf("a model that only sends empty replies must end: %+v, %v", outcome, err)
	}
}

func TestServerFailures(t *testing.T) {
	t.Parallel()
	_, cfg := start(t, func(c *Config) { c.Rechecks = 0 }, scripted{status: 503, body: "busy"}, scripted{status: 429, body: "slow down"}, scripted{text: "ok"})
	if outcome, err := Run(context.Background(), cfg); err != nil || outcome.Summary != "ok" {
		t.Errorf("retryable failures: %+v, %v", outcome, err)
	}
	model, cfg := start(t, nil, scripted{status: 401, body: "bad key"}, scripted{text: "ok"})
	if _, err := Run(context.Background(), cfg); err == nil || len(model.requests) != 1 {
		t.Errorf("a refused key must stop at once: %v after %d calls", err, len(model.requests))
	}
}

func TestFullWindowIsShortenedAndWorkGoesOn(t *testing.T) {
	t.Parallel()
	long := bash("seq 1 4000; echo tail-$RANDOM-$RANDOM")
	replies := []scripted{}
	for range 12 {
		replies = append(replies, scripted{calls: []FunctionCall{long}, finish: "tool_calls"})
	}
	replies = append(replies, scripted{status: 400, body: "This model's maximum context length is 100000 tokens"}, scripted{status: 400, body: "maximum context length"},
		scripted{text: "NOTES: seq was run"}, scripted{text: "ok"})
	model, cfg := start(t, func(c *Config) { c.Rechecks = 0 }, replies...)
	outcome, err := Run(context.Background(), cfg)
	if err != nil || outcome.Summary != "ok" {
		t.Fatalf("outcome %+v, err %v", outcome, err)
	}
	final := model.requests[len(model.requests)-1].Messages
	if final[1].Content != cfg.Task || !strings.Contains(final[2].Content.(string), "NOTES: seq was run") || final[3].Role != "assistant" {
		t.Fatalf("after shortening the conversation starts with %+v", final[:4])
	}
	if before := model.requests[11].Messages; estimate(final) >= estimate(before) {
		t.Fatalf("not shorter: %d then %d", estimate(before), estimate(final))
	}
}

func TestKeyStaysHidden(t *testing.T) {
	t.Setenv("AGENT_TEST_KEY", testKey)
	model, cfg := start(t, func(c *Config) { c.Rechecks, c.HiddenEnv = 0, []string{"AGENT_TEST_KEY"} },
		scripted{calls: []FunctionCall{bash("echo env=$AGENT_TEST_KEY; echo " + testKey)}, finish: "tool_calls"}, scripted{text: "ok"})
	if _, err := Run(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	if seen := lastText(t, model, 1); !strings.HasPrefix(seen, "env=\n[hidden key]") {
		t.Fatalf("the model saw %q", seen)
	}
	if body, _ := os.ReadFile(cfg.TrajectoryPath); strings.Contains(string(body), testKey) {
		t.Fatal("the key is in the record")
	}
}
