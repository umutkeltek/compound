package tooltopology

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	homepkg "compound/internal/home"
)

func TestRevC_ReplaceRulesSectionEdgeCases(t *testing.T) {
	cases := []struct{ name, in, section, body string }{
		{"crlf", "## Ask me first\r\n- old\r\n\r\n## Writing to me\r\n- keep\r\n", "Ask me first", "- new"},
		{"heading twice", "## Ask me first\n- old one\n\n## Ask me first\n- old two\n", "Ask me first", "- new"},
		{"heading in a code fence", "## About me\n- Role: x\n```\n## not a heading\n```\n- Tools: y\n", "About me", "- new"},
		{"heading with a colon", "## Ask me first:\n- old\n", "Ask me first", "- new"},
		{"level-3 subsection", "## Ask me first\n- old\n### Budget\n- 10 a month\n\n## About me\n- x\n", "Ask me first", "- new"},
	}
	for _, c := range cases {
		out, _, err := ReplaceRulesSection([]byte(c.in), c.section, c.body)
		t.Logf("%s:\n--- in\n%q\n--- out\n%q (%v)", c.name, c.in, out, err)
	}
}

func TestRevC_RulesSetReplacesAReadOnlyFile(t *testing.T) {
	home := t.TempDir()
	if err := homepkg.Init(home, homepkg.HomeKindGlobal, time.Now()); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "config", "operator-model.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("## Ask me first\n- locked by me\n"), 0o444); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	code := RunRulesCommand([]string{"set", "--section", "2", "--stdin", "--home", home}, strings.NewReader("- changed\n"), &out, &errOut)
	data, _ := os.ReadFile(path)
	info, _ := os.Stat(path)
	t.Logf("exit %d, stderr %q, mode %v, file now %q", code, errOut.String(), info.Mode(), data)
	if code == 0 && strings.Contains(string(data), "changed") {
		t.Errorf("PROVEN: a read-only (0444) rules file was replaced by rules set")
	}
}
