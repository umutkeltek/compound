package hook

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// servedStartText is what the agent reads: the live response puts the pack
// summary first unless the start text already carries it.
var servedStartCalls int

func servedStartText(t *testing.T, homePath, cwd, harnessName string, enforced bool) string {
	t.Helper()
	servedStartCalls++
	t.Setenv(SessionPackEnv, "")
	deps := baseDeps()
	deps.HomePath = homePath
	res, err := Run(Fixture{Hook: "session-start", Harness: harnessName, SessionID: fmt.Sprintf("sess-call-%s-%v-%d", harnessName, enforced, servedStartCalls), Cwd: cwd, RepoKind: "product", Live: true, Enforced: enforced}, deps, fixedNow.Add(time.Duration(servedStartCalls)*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	text := joinSessionStartParts(res.Summary, res.ContextOutput)
	if res.SummaryInContext {
		text = res.ContextOutput
	}
	// The pack id names the time of the call; nothing else may differ.
	return packIDPattern.ReplaceAllString(text, "ctx_<id>")
}

var packIDPattern = regexp.MustCompile(`ctx_[0-9a-f]+`)

// A one-line install puts the program in a folder that is often not on the
// search path, and a desktop app never adds it. The hooks still run (they name
// the full path), but a bare `compound` that an agent learns later fails with
// "command not found". Both start shapes then say once, near the top, how to
// call it; when the bare name reaches this program, not one byte changes.
func TestSessionStartSaysHowToCallCompoundWhenTheBareNameMissesIt(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := handoffCheckout(t, t.TempDir(), "demo")
	homePath := templateHome(t)
	bin := t.TempDir()
	exe := filepath.Join(bin, "compound")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	previous := runningProgram
	t.Cleanup(func() { runningProgram = previous })
	harnesses := []string{"claude_code", "codex", "opencode", "oh_my_pi"}

	// The bytes a start has when the program cannot name itself: today's text.
	runningProgram = func() (string, error) { return filepath.Join(bin, "hook.test"), nil }
	t.Setenv("PATH", bin)
	baseline := map[string]string{}
	for _, h := range harnesses {
		for _, enforced := range []bool{false, true} {
			baseline[fmt.Sprint(h, enforced)] = servedStartText(t, homePath, repo, h, enforced)
		}
	}

	runningProgram = func() (string, error) { return exe, nil }
	linked := t.TempDir()
	if err := os.Symlink(exe, filepath.Join(linked, "compound")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{bin, linked + string(os.PathListSeparator) + bin} {
		t.Setenv("PATH", path)
		for _, h := range harnesses {
			if got := servedStartText(t, homePath, repo, h, false); got != baseline[fmt.Sprint(h, false)] {
				t.Fatalf("%s with compound on PATH (%s) must not change one byte:\n--- got\n%s\n--- want\n%s", h, path, got, baseline[fmt.Sprint(h, false)])
			}
		}
	}

	for name, tc := range map[string]struct {
		path, sentence string
	}{
		"not on PATH":  {t.TempDir(), "Run Compound by its full path, `" + exe + "`; the bare name `compound` is not on the search path here."},
		"another copy": {"", "Run Compound by its full path, `" + exe + "`; the bare name `compound` runs another copy here."},
	} {
		if tc.path == "" {
			tc.path = t.TempDir()
			if err := os.WriteFile(filepath.Join(tc.path, "compound"), []byte("#!/bin/sh\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("PATH", tc.path)
		for _, h := range harnesses {
			text := servedStartText(t, homePath, repo, h, false)
			if n := strings.Count(text, tc.sentence); n != 1 {
				t.Fatalf("%s, %s: the call-by-path sentence appears %d times, want once:\n%s", name, h, n, text)
			}
			if lines := strings.SplitN(text, "\n", 3); lines[0] != tc.sentence && lines[1] != tc.sentence {
				t.Fatalf("%s, %s: the call-by-path sentence must be one of the first two lines:\n%s", name, h, text)
			}
			if !strings.Contains(text, "## Ask me first") || !strings.Contains(text, "`"+exe+" handoff write --decided") {
				t.Fatalf("%s, %s: the rest of the start must stay:\n%s", name, h, text)
			}
			if (h == "claude_code" || h == "codex") && len(text) > SessionStartMaxBytes {
				t.Fatalf("%s, %s: start is %d bytes, ceiling %d", name, h, len(text), SessionStartMaxBytes)
			}
			if got := servedStartText(t, homePath, repo, h, true); strings.Contains(got, tc.sentence) {
				t.Fatalf("%s, %s: an enforced start keeps its text:\n%s", name, h, got)
			}
		}
	}
}
