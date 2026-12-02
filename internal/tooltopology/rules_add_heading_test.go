package tooltopology

import (
	"os"
	"strings"
	"testing"
)

func TestRulesAddCreatesAMissingSectionHeadingAtTheEnd(t *testing.T) {
	for name, in := range map[string]string{
		"own headings":          "# Notes for agents\n\n## My work\n- I build garden furniture.\n\n## Style\n- Short answers.\n",
		"no newline at the end": "## My work\n- I build garden furniture.",
		"windows line endings":  "## My work\r\n- I build garden furniture.\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			homePath := rulesHome(t)
			path := writeRules(t, homePath, in)
			code, out, errOut := runRules(t, "", "add", "--home", homePath, "--section", "4", "We stay on PostgreSQL.")
			if code != 0 {
				t.Fatalf("add = %d, stdout %q, stderr %q", code, out, errOut)
			}
			eol := "\n"
			if strings.Contains(in, "\r\n") {
				eol = "\r\n"
			}
			sep := eol
			if !strings.HasSuffix(in, "\n") {
				sep = eol + eol
			}
			want := in + sep + "## Already decided" + eol + "- We stay on PostgreSQL." + eol
			if got, _ := os.ReadFile(path); string(got) != want {
				t.Fatalf("got %q\nwant %q", got, want)
			}
			if !strings.Contains(out, `added the heading "## Already decided" at the end of `+path+" with your line under it; the rest of the file is unchanged") {
				t.Fatalf("add must say what it did: %q", out)
			}
		})
	}
}
