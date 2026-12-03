package main

import (
	"bufio"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type pluginChatMachine struct {
	binary, root, userHome, compoundHome, project, transcript string
}

func newPluginChatMachine(t *testing.T, binary string) pluginChatMachine {
	t.Helper()
	root := t.TempDir()
	m := pluginChatMachine{binary: binary, root: root, userHome: filepath.Join(root, "user"), project: filepath.Join(root, "project")}
	m.compoundHome = filepath.Join(m.userHome, ".compound")
	m.transcript = filepath.Join(m.userHome, ".claude", "projects", "p", "chat.jsonl")
	for _, dir := range []string{m.project, filepath.Dir(m.transcript)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(m.transcript, []byte(`{"type":"user","message":{"role":"user","content":"hello"}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return m
}

func (m pluginChatMachine) run(t *testing.T, stdin string, args ...string) string {
	t.Helper()
	cmd := exec.Command(m.binary, args...)
	cmd.Dir = m.project
	cmd.Env = []string{"HOME=" + m.userHome, "COMPOUND_HOME=" + m.compoundHome, "PATH=/usr/bin:/bin", "TMPDIR=" + os.TempDir()}
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out)
	}
	return string(out)
}

func (m pluginChatMachine) playChat(t *testing.T, session string, direct, plugin bool) {
	t.Helper()
	event := func(name, extra string) string {
		return `{"session_id":"` + session + `","transcript_path":"` + m.transcript + `","cwd":"` + m.project + `","hook_event_name":"` + name + `"` + extra + `}`
	}
	steps := []struct {
		input string
		args  []string
	}{
		{event("SessionStart", `,"source":"startup"`), []string{"session-start"}},
		{event("PreToolUse", `,"tool_name":"Bash","tool_input":{"command":"ls"},"tool_use_id":"t1"`), []string{"pre-tool-use", "--spool"}},
		{event("PostToolUse", `,"tool_name":"Bash","tool_input":{"command":"ls"},"tool_response":{"stdout":"a"},"tool_use_id":"t1"`), []string{"post-tool-use"}},
		{event("PreToolUse", `,"tool_name":"Read","tool_input":{"file_path":"`+m.project+`/a.txt"},"tool_use_id":"t2"`), []string{"pre-tool-use", "--spool"}},
		{event("PostToolUse", `,"tool_name":"Read","tool_input":{"file_path":"`+m.project+`/a.txt"},"tool_response":{"content":"x"},"tool_use_id":"t2"`), []string{"post-tool-use"}},
		{event("SessionEnd", `,"reason":"other"`), []string{"session-end-adapter"}},
	}
	for _, step := range steps {
		base := []string{"hook", step.args[0], "--live", "--harness", "claude_code"}
		if direct {
			m.run(t, step.input, append(base, step.args[1:]...)...)
		}
		if plugin {
			m.run(t, step.input, append(append(base, "--source", "plugin"), step.args[1:]...)...)
		}
	}
}

func (m pluginChatMachine) records(t *testing.T) map[string]int {
	t.Helper()
	counts := map[string]int{}
	eachLine := func(pattern string, add func(map[string]any)) {
		paths, _ := filepath.Glob(filepath.Join(m.compoundHome, pattern))
		for _, path := range paths {
			file, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			scanner := bufio.NewScanner(file)
			scanner.Buffer(make([]byte, 1<<20), 1<<24)
			for scanner.Scan() {
				var row map[string]any
				if err := json.Unmarshal(scanner.Bytes(), &row); err != nil {
					t.Fatalf("%s: %v", path, err)
				}
				add(row)
			}
			file.Close()
		}
	}
	eachLine("events/hook-events.ndjson", func(row map[string]any) { counts["event "+row["hook_name"].(string)]++ })
	eachLine("events/segments/receipt/*.jsonl", func(map[string]any) { counts["receipt"]++ })
	eachLine("observed/hook-spool/*.ndjson", func(row map[string]any) { counts["spooled "+row["hook"].(string)]++ })
	return counts
}

func TestPluginAndDirectConnectionTogetherRecordEachChatOnce(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("builds and executes the compound binary: skipped in -short mode")
	}
	binary := compoundTestBinary(t)
	want := map[string]int{"event SessionStart": 1, "event PostToolUse": 2, "event SessionEnd": 1, "spooled pre-tool-use": 2, "receipt": 1}
	for name, tc := range map[string]struct {
		init           []string
		direct, plugin bool
	}{
		"direct only": {[]string{"init"}, true, false},
		"plugin only": {[]string{"init", "--plugin"}, false, true},
		"both":        {[]string{"init"}, true, true},
	} {
		t.Run(name, func(t *testing.T) {
			m := newPluginChatMachine(t, binary)
			if err := os.MkdirAll(filepath.Join(m.userHome, ".claude"), 0o755); err != nil {
				t.Fatal(err)
			}
			m.run(t, "", tc.init...)
			m.playChat(t, "chat-"+strings.ReplaceAll(name, " ", "-"), tc.direct, tc.plugin)
			if got := m.records(t); !reflect.DeepEqual(got, want) {
				t.Fatalf("one chat with %s gave records %v, want %v", name, got, want)
			}
		})
	}
	t.Run("turned off", func(t *testing.T) {
		m := newPluginChatMachine(t, binary)
		if err := os.MkdirAll(filepath.Join(m.userHome, ".claude"), 0o755); err != nil {
			t.Fatal(err)
		}
		m.run(t, "", "init", "--plugin")
		m.run(t, "", "hook", "uninstall")
		m.playChat(t, "chat-off", false, true)
		if got := m.records(t); len(got) != 0 {
			t.Fatalf("after turn-off a plugin chat must record nothing, got %v", got)
		}
		m.run(t, "", "init", "--plugin")
		m.playChat(t, "chat-on", false, true)
		if got := m.records(t); !reflect.DeepEqual(got, want) {
			t.Fatalf("after init the plugin chat records again: %v, want %v", got, want)
		}
	})
}
