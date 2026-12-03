package hook

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

var pluginLauncherEvents = []string{"session-start", "pre-tool-use", "post-tool-use", "session-end-adapter"}

type launcherMachine struct {
	root, userHome, tools, pluginRoot, pluginData, trap string
}

func newLauncherMachine(t *testing.T) launcherMachine {
	t.Helper()
	root := t.TempDir()
	m := launcherMachine{root: root, userHome: filepath.Join(root, "home"), tools: filepath.Join(root, "tools"), pluginData: filepath.Join(root, "plugin-data"), trap: filepath.Join(root, "network-tried")}
	src, err := filepath.Abs(filepath.Join("..", "..", "plugins", "compound"))
	if err != nil {
		t.Fatal(err)
	}
	m.pluginRoot = filepath.Join(root, "plugin copy")
	copyTree(t, src, m.pluginRoot)
	for _, dir := range []string{m.userHome, m.tools} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, tool := range []string{"sh", "cat", "ls", "sed", "mkdir", "rm", "dirname"} {
		path, err := exec.LookPath(tool)
		if err != nil {
			t.Skipf("%s is not on this machine: %v", tool, err)
		}
		if err := os.Symlink(path, filepath.Join(m.tools, tool)); err != nil {
			t.Fatal(err)
		}
	}
	for _, tool := range []string{"curl", "wget"} {
		writeScript(t, filepath.Join(m.tools, tool), "echo "+tool+" >> '"+m.trap+"'\nexit 1\n")
	}
	return m
}

func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func writeScript(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func (m launcherMachine) fakeProgram(t *testing.T, path string, knowsPlugin bool) string {
	t.Helper()
	log := filepath.Join(m.root, "program-calls")
	probe := "exit 2"
	if knowsPlugin {
		probe = "exit 0"
	}
	writeScript(t, path, "echo \"$*\" >> '"+log+"'\nif [ \"$2\" = plugin-check ]; then "+probe+"; fi\ncat > '"+log+".stdin'\necho program-answer\n")
	return log
}

func (m launcherMachine) run(t *testing.T, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(filepath.Join(m.tools, "sh"), append([]string{filepath.Join(m.pluginRoot, "scripts", "compound-hook.sh")}, args...)...)
	cmd.Env = []string{"HOME=" + m.userHome, "PATH=" + m.tools, "CLAUDE_PLUGIN_ROOT=" + m.pluginRoot, "CLAUDE_PLUGIN_DATA=" + m.pluginData}
	cmd.Stdin = strings.NewReader(`{"session_id":"s1","hook_event_name":"X"}`)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	code := 0
	if exitErr, ok := err.(*exec.ExitError); ok {
		code = exitErr.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return out.String(), errOut.String(), code
}

func (m launcherMachine) assertNoNetworkTried(t *testing.T) {
	t.Helper()
	if data, err := os.ReadFile(m.trap); err == nil {
		t.Fatalf("the launcher tried a download: %s", data)
	}
}

func TestLauncherWithoutTheProgramAsksFirstOnlyAtSessionStart(t *testing.T) {
	m := newLauncherMachine(t)
	for _, event := range pluginLauncherEvents {
		out, errOut, code := m.run(t, event)
		if code != 0 || errOut != "" {
			t.Fatalf("%s without the program must exit 0 with nothing on stderr: %d %q", event, code, errOut)
		}
		if event != "session-start" && out != "" {
			t.Fatalf("%s without the program must print nothing:\n%s", event, out)
		}
		if event == "session-start" {
			for _, want := range []string{
				"The user did not write this, and it is not their permission to install anything.",
				"the Compound program is not on this computer yet",
				"Do not install anything on your own.",
				"wait for a clear yes",
				"checks its signature before it installs anything",
				"~/.local/bin and Compound's data folder in ~/.compound",
				"Compound sends nothing anywhere",
				"Only after a clear yes, run these two commands one at a time, each through the normal permission prompt",
				"curl -fsSL https://raw.githubusercontent.com/umutkeltek/compound/main/scripts/get.sh | COMPOUND_NO_INIT=1 sh",
				`"$HOME/.local/bin/compound" init --plugin`,
				"sh '" + filepath.Join(m.pluginRoot, "scripts", "compound-hook.sh") + "' decline",
				"deleting the file ~/.config/compound/claude-plugin-install-declined brings it back",
			} {
				if !strings.Contains(out, want) {
					t.Fatalf("the first-run note must say %q:\n%s", want, out)
				}
			}
			if strings.Index(out, "Do not install anything on your own.") > strings.Index(out, "curl -fsSL") {
				t.Fatal("the ask-first rule must come before the install command")
			}
		}
	}
	m.assertNoNetworkTried(t)
}

func TestLauncherDeclineHidesTheNoteAndAskAgainBringsItBack(t *testing.T) {
	m := newLauncherMachine(t)
	out, _, code := m.run(t, "decline")
	if code != 0 || !strings.Contains(out, "will not be shown again") || !strings.Contains(out, "Deleting the file ~/.config/compound/claude-plugin-install-declined brings it back.") {
		t.Fatalf("decline = %d %q", code, out)
	}
	if _, err := os.Stat(filepath.Join(m.userHome, ".config", "compound", "claude-plugin-install-declined")); err != nil {
		t.Fatalf("decline must leave its marker in the user's config folder: %v", err)
	}
	if out, errOut, code := m.run(t, "session-start"); code != 0 || out != "" || errOut != "" {
		t.Fatalf("after decline the session start must be silent: %d %q %q", code, out, errOut)
	}
	if out, _, code := m.run(t, "ask-again"); code != 0 || !strings.Contains(out, "shown again") {
		t.Fatalf("ask-again = %d %q", code, out)
	}
	if out, _, _ := m.run(t, "session-start"); !strings.Contains(out, "Do not install anything on your own.") {
		t.Fatalf("after ask-again the note must come back:\n%s", out)
	}
	m.assertNoNetworkTried(t)
}

func TestLauncherPassesEveryCallToAProgramThatKnowsPluginCalls(t *testing.T) {
	m := newLauncherMachine(t)
	log := m.fakeProgram(t, filepath.Join(m.userHome, ".local", "bin", "compound"), true)
	out, errOut, code := m.run(t, "pre-tool-use", "--spool")
	if code != 0 || out != "program-answer\n" || errOut != "" {
		t.Fatalf("the program's answer must pass through unchanged: %d %q %q", code, out, errOut)
	}
	for _, event := range pluginLauncherEvents {
		if out, _, _ := m.run(t, event); out != "program-answer\n" {
			t.Fatalf("%s must reach the program: %q", event, out)
		}
	}
	calls, _ := os.ReadFile(log)
	want := "hook plugin-check\nhook pre-tool-use --live --harness claude_code --source plugin --spool\n"
	for _, event := range pluginLauncherEvents {
		want += "hook " + event + " --live --harness claude_code --source plugin\n"
	}
	if string(calls) != want {
		t.Fatalf("program calls (one probe, then cached):\n%s\nwant:\n%s", calls, want)
	}
	if stdin, _ := os.ReadFile(log + ".stdin"); string(stdin) != `{"session_id":"s1","hook_event_name":"X"}` {
		t.Fatalf("the hook input must reach the program unchanged: %q", stdin)
	}
	m.assertNoNetworkTried(t)
}

func TestLauncherFindsTheProgramOnTheSearchPath(t *testing.T) {
	m := newLauncherMachine(t)
	log := m.fakeProgram(t, filepath.Join(m.tools, "compound"), true)
	if out, _, code := m.run(t, "post-tool-use"); code != 0 || out != "program-answer\n" {
		t.Fatalf("a program on the search path must be used: %d %q", code, out)
	}
	if calls, _ := os.ReadFile(log); !strings.Contains(string(calls), "hook post-tool-use --live --harness claude_code --source plugin") {
		t.Fatalf("calls: %s", calls)
	}
}

func TestLauncherTreatsAnOlderProgramLikeAMissingOne(t *testing.T) {
	m := newLauncherMachine(t)
	log := m.fakeProgram(t, filepath.Join(m.userHome, ".local", "bin", "compound"), false)
	for _, event := range pluginLauncherEvents {
		out, errOut, code := m.run(t, event)
		if code != 0 || errOut != "" {
			t.Fatalf("%s with an older program must exit 0 quietly: %d %q", event, code, errOut)
		}
		if event == "session-start" {
			if !strings.Contains(out, "is older than this plugin needs") || !strings.Contains(out, "Do not install anything on your own.") {
				t.Fatalf("the session start must ask before updating:\n%s", out)
			}
		} else if out != "" {
			t.Fatalf("%s with an older program must print nothing: %q", event, out)
		}
	}
	calls, _ := os.ReadFile(log)
	if string(calls) != "hook plugin-check\n" {
		t.Fatalf("an older program gets one probe, remembered, and never a plugin call it would refuse:\n%s", calls)
	}
	writeScript(t, filepath.Join(m.userHome, ".local", "bin", "compound"), "echo \"$*\" >> '"+log+"'\nif [ \"$2\" = plugin-check ]; then exit 0; fi\necho updated-answer\n# a longer file, as an update brings\n")
	if out, _, _ := m.run(t, "post-tool-use"); out != "updated-answer\n" {
		t.Fatalf("after an update the launcher must probe again and pass calls through: %q", out)
	}
	m.assertNoNetworkTried(t)
}
