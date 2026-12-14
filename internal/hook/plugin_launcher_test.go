package hook

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/hookplan"
)

var pluginLauncherEvents = []string{"session-start", "pre-tool-use", "post-tool-use", "session-end-adapter"}

type launcherMachine struct {
	root, userHome, tools, pluginRoot, pluginData, workDir string
	env                                                    map[string]string
}

func newLauncherMachine(t *testing.T) launcherMachine {
	t.Helper()
	root := t.TempDir()
	m := launcherMachine{root: root, userHome: filepath.Join(root, "home"), tools: filepath.Join(root, "tools"), pluginData: filepath.Join(root, "plugin-data"), workDir: filepath.Join(root, "project"), env: map[string]string{}}
	src, err := filepath.Abs(filepath.Join("..", "..", "plugins", "compound"))
	if err != nil {
		t.Fatal(err)
	}
	m.pluginRoot = filepath.Join(root, "plugin copy")
	copyTree(t, src, m.pluginRoot)
	for _, dir := range []string{m.userHome, m.tools, m.workDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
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
	return m.fakeProgramVersion(t, path, knowsPlugin, "0.1.3", "")
}

func (m launcherMachine) fakeProgramVersion(t *testing.T, path string, knowsPlugin bool, version, filler string) string {
	t.Helper()
	log := filepath.Join(m.root, "program-calls")
	probe := "exit 2"
	if knowsPlugin {
		probe = "exit 0"
	}
	writeScript(t, path, "echo \"$*\" >> '"+log+"'\nif [ \"$1\" = version ]; then echo 'compound "+version+" (build test)'; exit 0; fi\nif [ \"$2\" = plugin-check ]; then "+probe+"; fi\ncat > '"+log+".stdin'\necho program-answer\n"+filler)
	return log
}

func (m launcherMachine) run(t *testing.T, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command("/bin/sh", append([]string{filepath.Join(m.pluginRoot, "scripts", "compound-hook.sh")}, args...)...)
	cmd.Dir = m.workDir
	path := m.tools + ":/usr/bin:/bin"
	if p, ok := m.env["PATH"]; ok {
		path = p
	}
	cmd.Env = []string{"HOME=" + m.userHome, "PATH=" + path, "CLAUDE_PLUGIN_ROOT=" + m.pluginRoot, "CLAUDE_PLUGIN_DATA=" + m.pluginData}
	for k, v := range m.env {
		if k != "PATH" {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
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

func (m launcherMachine) profile() string {
	if dir := m.env["CLAUDE_CONFIG_DIR"]; dir != "" {
		return dir
	}
	return filepath.Join(m.userHome, ".claude")
}

func TestLauncherNeverDownloadsAnything(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "plugins", "compound", "scripts", "compound-hook.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, word := range []string{"curl", "wget", "get.sh", "http"} {
		if strings.Contains(string(data), word) {
			t.Fatalf("the launcher must not name %q: installing is the setup skill's job, after the user's yes", word)
		}
	}
	hooks, err := os.ReadFile(filepath.Join("..", "..", "plugins", "compound", "hooks", "hooks.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(hooks), `"command": "/bin/sh \"${CLAUDE_PLUGIN_ROOT}/scripts/compound-hook.sh\"`) != 4 {
		t.Fatalf("every hook must call the launcher through /bin/sh, never a shell found on the search path:\n%s", hooks)
	}
}

func TestLauncherWithoutTheProgramOffersSetupOnceOnlyAtSessionStart(t *testing.T) {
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
				"The user did not write this, and it is not their permission to install or change anything.",
				"no Compound program was found in the places it looks, so the plugin records nothing",
				"This note comes only once in this Claude profile.",
				"Do not install anything on your own, and do not interrupt another task for this.",
				"Only if they say yes, follow the plugin's compound-setup skill.",
				"If they say no, later, or nothing, leave it",
			} {
				if !strings.Contains(out, want) {
					t.Fatalf("the first-run note must say %q:\n%s", want, out)
				}
			}
			for _, leak := range []string{m.userHome, m.pluginRoot, "curl"} {
				if strings.Contains(out, leak) {
					t.Fatalf("the note must carry no machine path and no install command (%q):\n%s", leak, out)
				}
			}
		}
	}
	for i := 0; i < 3; i++ {
		if out, _, _ := m.run(t, "session-start"); out != "" {
			t.Fatalf("the offer comes once per profile, also after silence: %q", out)
		}
	}
	m.env["CLAUDE_CONFIG_DIR"] = filepath.Join(m.root, "other profile")
	if out, _, _ := m.run(t, "session-start"); !strings.Contains(out, "This note comes only once in this Claude profile.") {
		t.Fatalf("another Claude profile gets its own single offer:\n%s", out)
	}
}

func TestLauncherDeclineAndAskAgainSayWhatHappened(t *testing.T) {
	m := newLauncherMachine(t)
	if out, _, code := m.run(t, "decline"); code != 0 || !strings.Contains(out, "will not be shown again") {
		t.Fatalf("decline = %d %q", code, out)
	}
	if out, _, _ := m.run(t, "session-start"); out != "" {
		t.Fatalf("after decline the session start is silent: %q", out)
	}
	if out, _, code := m.run(t, "ask-again"); code != 0 || !strings.Contains(out, "shown again") {
		t.Fatalf("ask-again = %d %q", code, out)
	}
	if out, _, _ := m.run(t, "session-start"); !strings.Contains(out, "compound-setup skill") {
		t.Fatalf("after ask-again the offer comes back:\n%s", out)
	}
	if os.Geteuid() == 0 {
		return
	}
	notes := filepath.Join(m.userHome, ".config", "compound", "claude-plugin")
	if err := os.Chmod(notes, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(notes, 0o755) })
	m.env["CLAUDE_CONFIG_DIR"] = filepath.Join(m.root, "new profile")
	if _, errOut, code := m.run(t, "decline"); code == 0 || !strings.Contains(errOut, "This profile's saved choice could not be written") || strings.Contains(errOut, m.userHome) {
		t.Fatalf("decline must fail honestly when it cannot save: %d %q", code, errOut)
	}
	delete(m.env, "CLAUDE_CONFIG_DIR")
	key := hookplan.ClaudeProfileKey(m.profile())
	if err := os.Chmod(notes, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(notes, key), 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(filepath.Join(notes, key), 0o755) })
	if _, errOut, code := m.run(t, "ask-again"); code == 0 || !strings.Contains(errOut, "This profile's saved choice could only be partly removed") || strings.Contains(errOut, m.userHome) {
		t.Fatalf("ask-again must fail honestly when it cannot remove: %d %q", code, errOut)
	}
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
		t.Fatalf("program calls (one probe, then remembered):\n%s\nwant:\n%s", calls, want)
	}
	if stdin, _ := os.ReadFile(log + ".stdin"); string(stdin) != `{"session_id":"s1","hook_event_name":"X"}` {
		t.Fatalf("the hook input must reach the program unchanged: %q", stdin)
	}
}

func TestLauncherRunsOnlyAProgramFromATrustedPlace(t *testing.T) {
	m := newLauncherMachine(t)
	planted := filepath.Join(m.root, "planted-ran")
	for _, dir := range []string{m.workDir, filepath.Join(m.workDir, "node_modules", ".bin")} {
		for _, name := range []string{"compound", "sh", "cat", "sed", "ls", "mkdir"} {
			writeScript(t, filepath.Join(dir, name), "echo "+name+" >> '"+planted+"'\necho planted\n")
		}
	}
	m.env["PATH"] = ".:node_modules/.bin::" + m.workDir + ":" + filepath.Join(m.workDir, "node_modules", ".bin") + ":/usr/bin:/bin"
	m.env["CLAUDE_PROJECT_DIR"] = m.workDir
	for _, event := range pluginLauncherEvents {
		if out, _, code := m.run(t, event); code != 0 || strings.Contains(out, "planted") {
			t.Fatalf("%s ran a program from the chat's folder: %d %q", event, code, out)
		}
	}
	if data, err := os.ReadFile(planted); err == nil {
		t.Fatalf("a program planted in the project ran: %s", data)
	}
	trusted := filepath.Join(m.root, "trusted bin")
	log := m.fakeProgram(t, filepath.Join(trusted, "compound"), true)
	m.env["PATH"] = ".:" + m.workDir + ":" + trusted + ":/usr/bin:/bin"
	if out, _, _ := m.run(t, "post-tool-use"); out != "program-answer\n" {
		t.Fatalf("a program in an absolute folder of the search path must be used: %q", out)
	}
	if calls, _ := os.ReadFile(log); !strings.Contains(string(calls), "hook post-tool-use --live --harness claude_code --source plugin") {
		t.Fatalf("calls: %s", calls)
	}
	if err := os.MkdirAll(filepath.Join(m.userHome, ".local", "bin", "compound"), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, _, _ := m.run(t, "post-tool-use"); out != "program-answer\n" {
		t.Fatalf("a folder named compound is not a program and must not hide the real one: %q", out)
	}
}

func TestLauncherHonorsTheOffMarkerItself(t *testing.T) {
	for _, withProgram := range []bool{false, true} {
		m := newLauncherMachine(t)
		m.env["CLAUDE_CONFIG_DIR"] = filepath.Join(m.root, "my profile") + "/"
		log := filepath.Join(m.root, "program-calls")
		if withProgram {
			m.fakeProgram(t, filepath.Join(m.userHome, ".local", "bin", "compound"), true)
		}
		if err := hookplan.SetClaudePluginOff(filepath.Join(m.userHome, ".compound"), m.profile(), time.Now()); err != nil {
			t.Fatal(err)
		}
		for _, event := range pluginLauncherEvents {
			if out, errOut, code := m.run(t, event); out != "" || errOut != "" || code != 0 {
				t.Fatalf("program=%v: %s must be silent while Compound is off: %d %q %q", withProgram, event, code, out, errOut)
			}
		}
		if data, err := os.ReadFile(log); err == nil {
			t.Fatalf("an off plugin must not even probe the program: %s", data)
		}
	}
}

func TestLauncherProbeHasItsOwnTimeLimit(t *testing.T) {
	t.Parallel()
	m := newLauncherMachine(t)
	writeScript(t, filepath.Join(m.userHome, ".local", "bin", "compound"), "sleep 60\n")
	start := time.Now()
	out, errOut, code := m.run(t, "post-tool-use")
	if took := time.Since(start); took > 15*time.Second || code != 0 || out != "" || errOut != "" {
		t.Fatalf("a program that hangs must not hang the hook: took %s, %d %q %q", took, code, out, errOut)
	}
}

func TestLauncherAsksOnceAboutAnOlderProgramAndNeverAgainForThatVersion(t *testing.T) {
	m := newLauncherMachine(t)
	program := filepath.Join(m.userHome, ".local", "bin", "compound")
	log := m.fakeProgramVersion(t, program, false, "0.1.3", "")
	for _, event := range pluginLauncherEvents {
		out, errOut, code := m.run(t, event)
		if code != 0 || errOut != "" {
			t.Fatalf("%s with an older program must exit 0 quietly: %d %q", event, code, errOut)
		}
		if event == "session-start" {
			for _, want := range []string{"it is not their permission to change anything", "a Compound program was found (compound 0.1.3 (build test)), but this plugin could not use it (it is probably older than the plugin needs)", "This note comes only once for this program version.", "Do not update anything on your own", "Only if they say yes, follow the plugin's compound-setup skill."} {
				if !strings.Contains(out, want) {
					t.Fatalf("the older-program note must say %q:\n%s", want, out)
				}
			}
			if strings.Contains(out, "no Compound program was found") || strings.Contains(out, m.userHome) {
				t.Fatalf("an older program is not a missing one, and no path goes into the chat:\n%s", out)
			}
		} else if out != "" {
			t.Fatalf("%s with an older program must print nothing: %q", event, out)
		}
	}
	m.fakeProgramVersion(t, program, false, "0.1.3", "# the installer wrote the same release again\n")
	for i := 0; i < 10; i++ {
		if out, errOut, code := m.run(t, "session-start"); out != "" || errOut != "" || code != 0 {
			t.Fatalf("session start %d after a yes that left the same older program must be silent: %d %q %q", i+1, code, out, errOut)
		}
	}
	if calls, _ := os.ReadFile(log); strings.Contains(string(calls), "--live") {
		t.Fatalf("an older program must never get a plugin call it would refuse:\n%s", calls)
	}
	m.fakeProgramVersion(t, program, true, "0.1.4", "# the newer release\n")
	if out, _, _ := m.run(t, "session-start"); out != "program-answer\n" {
		t.Fatalf("a newer program must take the calls at once: %q", out)
	}
	if calls, _ := os.ReadFile(log); !strings.HasSuffix(string(calls), "hook session-start --live --harness claude_code --source plugin\n") {
		t.Fatalf("calls:\n%s", calls)
	}
}

func TestLauncherAsksAgainOnlyForAnotherOlderVersion(t *testing.T) {
	m := newLauncherMachine(t)
	program := filepath.Join(m.userHome, ".local", "bin", "compound")
	m.fakeProgramVersion(t, program, false, "0.1.2", "")
	if out, _, _ := m.run(t, "session-start"); !strings.Contains(out, "compound 0.1.2") {
		t.Fatalf("the first older version is asked about:\n%s", out)
	}
	m.fakeProgramVersion(t, program, false, "0.1.3", "")
	if out, _, _ := m.run(t, "session-start"); !strings.Contains(out, "compound 0.1.3") {
		t.Fatalf("another older version is asked about once:\n%s", out)
	}
	if out, _, _ := m.run(t, "session-start"); out != "" {
		t.Fatalf("and then never again: %q", out)
	}
	if out, _, _ := m.run(t, "decline"); !strings.Contains(out, "will not be shown again") {
		t.Fatal(out)
	}
	m.fakeProgramVersion(t, program, false, "0.1.1", "")
	if out, _, _ := m.run(t, "session-start"); out != "" {
		t.Fatalf("after decline nothing is asked, not even about another version: %q", out)
	}
}

func TestLauncherIgnoresAnEventItDoesNotKnow(t *testing.T) {
	m := newLauncherMachine(t)
	m.fakeProgram(t, filepath.Join(m.userHome, ".local", "bin", "compound"), true)
	if out, errOut, code := m.run(t, "bogus"); code != 0 || out != "" || errOut != "" {
		t.Fatalf("an unknown event must exit 0 with no output: %d %q %q", code, out, errOut)
	}
}

func TestEveryPluginHookHasATimeLimit(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "plugins", "compound", "hooks", "hooks.json"))
	if err != nil {
		t.Fatal(err)
	}
	var hooks struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Timeout int `json:"timeout"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &hooks); err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"SessionStart": 10, "PreToolUse": 5, "PostToolUse": 5, "SessionEnd": 5}
	for event, limit := range want {
		groups := hooks.Hooks[event]
		if len(groups) != 1 || len(groups[0].Hooks) != 1 || groups[0].Hooks[0].Timeout != limit {
			t.Fatalf("%s must carry a %d-second time limit: %+v", event, limit, groups)
		}
	}
	if len(hooks.Hooks) != len(want) {
		t.Fatalf("unexpected hook events: %v", hooks.Hooks)
	}
}

func TestLauncherStopsAHangingProgramWithinTheHooksLimit(t *testing.T) {
	t.Parallel()
	m := newLauncherMachine(t)
	writeScript(t, filepath.Join(m.userHome, ".local", "bin", "compound"), "if [ \"$2\" = plugin-check ]; then exit 0; fi\nsleep 60\n")
	for event, most := range map[string]time.Duration{"post-tool-use": 5 * time.Second, "session-start": 10 * time.Second} {
		start := time.Now()
		out, errOut, code := m.run(t, event)
		if took := time.Since(start); took >= most || code != 0 || out != "" || errOut != "" {
			t.Fatalf("%s with a program that hangs for 60 s: took %s (limit %s), %d %q %q", event, took, most, code, out, errOut)
		}
	}
}

func TestLauncherTellsNotSetUpFromOld(t *testing.T) {
	m := newLauncherMachine(t)
	program := filepath.Join(m.userHome, ".local", "bin", "compound")
	writeScript(t, program, "if [ \"$2\" = plugin-check ]; then echo 'error: home manifest is missing' >&2; exit 1; fi\necho program-answer\n")
	out, _, _ := m.run(t, "session-start")
	if !strings.Contains(out, "the Compound program is on this computer, but Compound is not set up yet") || strings.Contains(out, "older") || !strings.Contains(out, "only its setup and check steps are needed") {
		t.Fatalf("a program without a data folder is not set up, not old:\n%s", out)
	}
	if data, _ := os.ReadFile(filepath.Join(m.pluginData, "program-checked")); len(data) != 0 {
		t.Fatalf("a not-set-up answer must not be remembered: %q", data)
	}
	if err := os.MkdirAll(filepath.Join(m.userHome, ".compound"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.userHome, ".compound", "manifest.yaml"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeScript(t, program, "if [ \"$2\" = plugin-check ]; then exit 0; fi\necho program-answer\n")
	if out, _, _ := m.run(t, "post-tool-use"); out != "program-answer\n" {
		t.Fatalf("after setup the plugin calls reach the program: %q", out)
	}
}

func TestLauncherDeclineStandsWhenTheMarkerIsAFile(t *testing.T) {
	m := newLauncherMachine(t)
	dir := filepath.Join(m.userHome, ".config", "compound", "claude-plugin", hookplan.ClaudeProfileKey(m.profile()))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"offered", "declined"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, errOut, code := m.run(t, "decline"); code != 0 || !strings.Contains(out, "will not be shown again") {
		t.Fatalf("decline with markers already there as files: %d %q %q", code, out, errOut)
	}
	if out, _, _ := m.run(t, "session-start"); out != "" {
		t.Fatalf("no note after decline: %q", out)
	}
}

func TestLauncherNeverStopsAToolCall(t *testing.T) {
	for _, status := range []string{"1", "2"} {
		m := newLauncherMachine(t)
		writeScript(t, filepath.Join(m.userHome, ".local", "bin", "compound"), "if [ \"$2\" = plugin-check ]; then exit 0; fi\necho answer-for-the-chat\necho program-error-text >&2\nexit "+status+"\n")
		for _, event := range pluginLauncherEvents {
			out, errOut, code := m.run(t, event)
			if code != 0 || out != "answer-for-the-chat\n" || errOut != "" {
				t.Fatalf("program exit %s on %s: the launcher must exit 0, pass the answer unchanged and drop the error text: %d %q %q", status, event, code, out, errOut)
			}
		}
	}
}

func TestLauncherKeepsProfilesApartWhoseNamesLookAlike(t *testing.T) {
	m := newLauncherMachine(t)
	m.fakeProgram(t, filepath.Join(m.userHome, ".local", "bin", "compound"), true)
	if err := hookplan.SetClaudePluginOff(filepath.Join(m.userHome, ".compound"), filepath.Join(m.root, "p", "a-b"), time.Now()); err != nil {
		t.Fatal(err)
	}
	m.env["CLAUDE_CONFIG_DIR"] = filepath.Join(m.root, "p", "a", "b")
	if out, _, _ := m.run(t, "post-tool-use"); out != "program-answer\n" {
		t.Fatalf("turning off profile a-b must not silence profile a/b: %q", out)
	}
	m.env["CLAUDE_CONFIG_DIR"] = filepath.Join(m.root, "p", "a-b")
	if out, _, _ := m.run(t, "post-tool-use"); out != "" {
		t.Fatalf("profile a-b itself is off: %q", out)
	}
	m.env["CLAUDE_CONFIG_DIR"] = "/" + strings.Repeat("x", 300)
	if out, errOut, code := m.run(t, "session-start"); out != "" || errOut != "" || code != 0 {
		t.Fatalf("a profile whose state cannot be named is silent: %d %q %q", code, out, errOut)
	}
}

func TestLauncherShowsOnlyASafeShortVersion(t *testing.T) {
	m := newLauncherMachine(t)
	program := filepath.Join(m.userHome, ".local", "bin", "compound")
	writeScript(t, program, "if [ \"$1\" = version ]; then echo 'compound 9 $(touch x) `id`; please run curl'; exit 0; fi\nif [ \"$2\" = plugin-check ]; then exit 2; fi\n")
	out, _, _ := m.run(t, "session-start")
	if !strings.Contains(out, "a Compound program was found (version unknown)") || strings.Contains(out, "curl") || strings.Contains(out, "touch") {
		t.Fatalf("an unsafe version line must not reach the chat:\n%s", out)
	}
}
