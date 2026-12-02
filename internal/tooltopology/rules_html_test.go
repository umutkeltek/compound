package tooltopology

import (
	"os"
	"strings"
	"testing"
)

const commentedOutSection = "## Done without asking\n- a\n\n## Ask me first\n- old\n\n<!--\n## Writing to me\n- Short answers.\n-->\n\n## About me\n- Teacher.\n"

func TestRulesSetLeavesACommentedOutSectionAndWhatFollowsIt(t *testing.T) {
	homePath := rulesHome(t)
	path := writeRules(t, homePath, commentedOutSection)
	if code, _, errOut := runRules(t, "- new", "set", "--home", homePath, "--section", "2", "--stdin"); code != 0 {
		t.Fatalf("set = %d %s", code, errOut)
	}
	want := strings.Replace(commentedOutSection, "- old\n", "- new\n", 1)
	if got, _ := os.ReadFile(path); string(got) != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

func TestRulesAddPutsTheLineBeforeACommentedOutSection(t *testing.T) {
	homePath := rulesHome(t)
	path := writeRules(t, homePath, commentedOutSection)
	if code, _, errOut := runRules(t, "", "add", "--home", homePath, "--section", "2", "Ask before paying."); code != 0 {
		t.Fatalf("add = %d %s", code, errOut)
	}
	want := strings.Replace(commentedOutSection, "- old\n", "- old\n- Ask before paying.\n", 1)
	if got, _ := os.ReadFile(path); string(got) != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

func TestRulesSetTreatsAHeadingInARawHTMLBlockAsText(t *testing.T) {
	for name, tc := range map[string]struct{ in, want string }{
		"pre block": {
			"## Ask me first\n- old\n<pre>\n## Writing to me\n</pre>\n\nNever send invoices.\n## About me\n- keep\n",
			"## Ask me first\n- new\n\n<pre>\n## Writing to me\n</pre>\n\nNever send invoices.\n## About me\n- keep\n"},
		"pre block with the section's own name": {
			"## Ask me first\n- old\n<PRE class=\"x\">\n## Ask me first\n</PRE>\nNever send invoices.\n## About me\n- keep\n",
			"## Ask me first\n- new\n\n<PRE class=\"x\">\n## Ask me first\n</PRE>\nNever send invoices.\n## About me\n- keep\n"},
		"div block until a blank line": {
			"## Ask me first\n- old\n<div>\n## About me\n</div>\n\n## Writing to me\n- keep\n",
			"## Ask me first\n- new\n\n<div>\n## About me\n</div>\n\n## Writing to me\n- keep\n"},
		"comment that starts after text": {
			"## Ask me first\n- old <!-- earlier:\n## About me\n-->\n## Writing to me\n- keep\n",
			"## Ask me first\n- new\n\n- old <!-- earlier:\n## About me\n-->\n## Writing to me\n- keep\n"},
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

func TestRulesSetRefusesAnHTMLBlockOrCommentThatIsNeverClosed(t *testing.T) {
	for name, in := range map[string]string{
		"pre":                "## Ask me first\n- old\n<pre>\n## About me\n- keep\n",
		"comment after text": "## Ask me first\n- old <!-- note\n## About me\n- keep\n",
		"script":             "## Ask me first\n- old\n<script>\n## About me\n",
	} {
		t.Run(name, func(t *testing.T) {
			homePath := rulesHome(t)
			path := writeRules(t, homePath, in)
			code, out, errOut := runRules(t, "- new", "set", "--home", homePath, "--section", "Ask me first", "--stdin")
			if code == 0 || out != "" || !strings.Contains(errOut, "cannot be told apart") {
				t.Fatalf("set = %d, stdout %q, stderr %q; want the plain refusal", code, out, errOut)
			}
			if got, _ := os.ReadFile(path); string(got) != in {
				t.Fatalf("a refused set changed the file:\n%q", got)
			}
		})
	}
}
