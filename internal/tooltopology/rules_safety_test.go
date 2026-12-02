package tooltopology

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// A reader that looks while init writes the rules file sees no file or the
// whole template, never a part of it: a crash in between would otherwise leave
// an empty rules file that every later init keeps.
func TestRulesFileIsNeverSeenHalfWritten(t *testing.T) {
	for i := 0; i < 300; i++ {
		homePath := filepath.Join(t.TempDir(), "home")
		path := filepath.Join(homePath, filepath.FromSlash(OperatorModelPath))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() {
			_, err := WriteOperatorModelTemplate(homePath)
			done <- err
		}()
		for finished := false; !finished; {
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
				finished = true
			default:
			}
			data, err := os.ReadFile(path)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil || !bytes.Equal(data, OperatorModelTemplate()) {
				t.Fatalf("round %d: a reader saw %d bytes of the rules file (%v); want none or the whole template", i, len(data), err)
			}
		}
		if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
			t.Fatalf("round %d: the config folder holds %d entries, want only the rules file", i, len(entries))
		}
	}
}

// A pipe at the rules path must never be opened: with no writer, opening it
// blocks, and a session start would hang.
func TestNothingOpensAPipeAtTheRulesPath(t *testing.T) {
	homePath := rulesHome(t)
	path := filepath.Join(homePath, filepath.FromSlash(OperatorModelPath))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skipf("no named pipes here: %v", err)
	}
	t.Cleanup(func() {
		// Release a reader that did block, so the test binary can exit.
		if f, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			f.Close()
		}
	})
	for name, call := range map[string]func() string{
		"template check": func() string {
			if OperatorModelIsTemplate(homePath) {
				return "template"
			}
			return ""
		},
		"session start": func() string { return ServeOperatorModelWithin(homePath, 4000) },
		"init": func() string {
			created, err := WriteOperatorModelTemplate(homePath)
			if created || err != nil {
				return "written"
			}
			return ""
		},
		"rules show": func() string {
			code, out, _ := runRules(t, "", "show", "--home", homePath)
			if code == 0 || out != "" {
				return "shown"
			}
			return ""
		},
		"rules set": func() string {
			code, _, _ := runRules(t, "- x", "set", "--home", homePath, "--section", "1", "--stdin")
			if code == 0 {
				return "saved"
			}
			return ""
		},
	} {
		got := make(chan string, 1)
		go func() { got <- call() }()
		select {
		case out := <-got:
			if out != "" {
				t.Fatalf("%s on a pipe: %q, want nothing", name, out)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("%s blocked on a pipe at the rules path", name)
		}
	}
}

func writeRules(t *testing.T, homePath, text string) string {
	t.Helper()
	path := filepath.Join(homePath, filepath.FromSlash(OperatorModelPath))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// Section edges follow Markdown, so a set never eats a neighbour.
func TestRulesSetFollowsMarkdownHeadings(t *testing.T) {
	for name, tc := range map[string]struct{ in, want string }{
		"indented heading ends the section": {
			"## Ask me first\nOld\n\n  ## About me\nKeep this\n",
			"## Ask me first\n- new\n\n  ## About me\nKeep this\n"},
		"a heading in a code block is not a section": {
			"# R\n```\n## Ask me first\nexample\n```\n## Ask me first\nOld\n## About me\nKeep\n",
			"# R\n```\n## Ask me first\nexample\n```\n## Ask me first\n- new\n\n## About me\nKeep\n"},
		"a heading in a tilde block is not a boundary": {
			"## Ask me first\nOld\n~~~\n## About me\n~~~\n## Writing to me\nKeep\n",
			"## Ask me first\n- new\n\n## Writing to me\nKeep\n"},
		"closing hashes": {
			"## Ask me first ##\nOld\n## About me ##\nKeep\n",
			"## Ask me first ##\n- new\n\n## About me ##\nKeep\n"},
		"a heading in a comment is not a section": {
			"<!--\n## Ask me first\n-->\n## Ask me first\nOld\n",
			"<!--\n## Ask me first\n-->\n## Ask me first\n- new\n"},
	} {
		t.Run(name, func(t *testing.T) {
			homePath := rulesHome(t)
			path := writeRules(t, homePath, tc.in)
			if code, _, errOut := runRules(t, "- new", "set", "--home", homePath, "--section", "Ask me first", "--stdin"); code != 0 {
				t.Fatalf("set = %d %s", code, errOut)
			}
			if got, _ := os.ReadFile(path); string(got) != tc.want {
				t.Fatalf("got %q\nwant %q", got, tc.want)
			}
		})
	}
}

// A file whose sections are not certain is refused with a plain message and
// left byte for byte as it was.
func TestRulesSetRefusesAFileItCannotRead(t *testing.T) {
	for name, tc := range map[string]struct{ in, stdin string }{
		"underlined heading":      {"Ask me first\n------------\n- old\n", "- new"},
		"unclosed code block":     {"## Ask me first\n- old\n```\n## About me\n- keep\n", "- new"},
		"two sections, one name":  {"## Ask me first\n- a\n## Ask me first\n- b\n", "- new"},
		"unclosed comment":        {"## Ask me first\n- old\n<!-- note\n## About me\n", "- new"},
		"text opens a code block": {"## Ask me first\n- old\n## About me\n- keep\n", "- new\n```"},
		"text underlines a line":  {"## Ask me first\n- old\n## About me\n- keep\n", "new\n---"},
	} {
		t.Run(name, func(t *testing.T) {
			homePath := rulesHome(t)
			path := writeRules(t, homePath, tc.in)
			code, out, errOut := runRules(t, tc.stdin, "set", "--home", homePath, "--section", "Ask me first", "--stdin")
			if code == 0 || out != "" || !strings.Contains(errOut, "nothing was saved") && !strings.Contains(errOut, "edit it by hand") {
				t.Fatalf("set = %d, stdout %q, stderr %q; want a plain refusal", code, out, errOut)
			}
			if got, _ := os.ReadFile(path); string(got) != tc.in {
				t.Fatalf("a refused set changed the file:\n%q", got)
			}
		})
	}
}

// Two sets at once both land: neither silently loses the other's edit.
func TestTwoRulesSetsAtOnceKeepBothEdits(t *testing.T) {
	homePath := rulesHome(t)
	path := writeRules(t, homePath, "## Done without asking\n- a0\n\n## Ask me first\n- b0\n")
	for round := 1; round <= 60; round++ {
		var wg sync.WaitGroup
		start := make(chan struct{})
		errs := make(chan string, 2)
		for _, edit := range []struct{ section, body string }{{"1", "- a" + strings.Repeat("x", round)}, {"2", "- b" + strings.Repeat("y", round)}} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				if code, _, errOut := runRules(t, edit.body, "set", "--home", homePath, "--section", edit.section, "--stdin"); code != 0 {
					errs <- errOut
				}
			}()
		}
		close(start)
		wg.Wait()
		close(errs)
		for e := range errs {
			t.Fatalf("round %d: a set failed: %s", round, e)
		}
		got, _ := os.ReadFile(path)
		if !strings.Contains(string(got), "- a"+strings.Repeat("x", round)+"\n") || !strings.Contains(string(got), "- b"+strings.Repeat("y", round)+"\n") {
			t.Fatalf("round %d: an edit was lost:\n%s", round, got)
		}
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

// show prints the file byte for byte, and a failed write is a failure.
func TestRulesShowPrintsTheFileByteForByte(t *testing.T) {
	homePath := rulesHome(t)
	text := "## Ask me first\n- no newline at the end"
	writeRules(t, homePath, text)
	if code, out, errOut := runRules(t, "", "show", "--home", homePath); code != 0 || out != text {
		t.Fatalf("show = %d %q %q, want the file byte for byte", code, out, errOut)
	}
	var errOut bytes.Buffer
	if code := RunRulesCommand([]string{"show", "--home", homePath}, strings.NewReader(""), failingWriter{}, &errOut); code == 0 || !strings.Contains(errOut.String(), "disk full") {
		t.Fatalf("show into a failing output = %d %q, want a failure", code, errOut.String())
	}
}
