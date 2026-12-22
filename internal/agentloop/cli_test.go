package agentloop

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommandLine(t *testing.T) {
	model := &fakeModel{replies: []scripted{{text: "first"}, {text: "second"}}}
	server := httptest.NewServer(model)
	defer server.Close()
	folder := t.TempDir()
	config := filepath.Join(folder, "config.json")
	write := func(options map[string]any) {
		body, _ := json.Marshal(options)
		if err := os.WriteFile(config, body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(task string, args ...string) (int, string, string) {
		var out, errs bytes.Buffer
		code := CLI(append([]string{"run", "--config", config, "--dir", folder}, args...), "9.9.9", strings.NewReader(task), &out, &errs)
		return code, out.String(), errs.String()
	}
	write(map[string]any{"base-url": server.URL, "model": "from-file", "context-window": 1048576, "max-output-tokens": 7000, "images": true, "rechecks": 5})
	if code, out, errs := run("do it", "--rechecks", "1", "--max-output-tokens", "6000"); code != 0 || out != "second\n" || !strings.Contains(errs, "1 recheck(s)") {
		t.Fatalf("code %d, out %q, errors %q", code, out, errs)
	}
	if model.requests[0].Limit != 6000 {
		t.Fatalf("the command line must win over the file: %d", model.requests[0].Limit)
	}
	if code, _, errs := run("  "); code != 2 || !strings.Contains(errs, "the task is empty") {
		t.Fatalf("empty task: %d, %q", code, errs)
	}
	write(map[string]any{"modell": "x"})
	if code, _, errs := run("do it"); code != 2 || !strings.Contains(errs, `"modell"`) {
		t.Fatalf("unknown option: %d, %q", code, errs)
	}
	var out bytes.Buffer
	if code := CLI([]string{"version"}, "9.9.9", nil, &out, &out); code != 0 || out.String() != "9.9.9\n" {
		t.Fatalf("version: %d %q", code, out.String())
	}
}
