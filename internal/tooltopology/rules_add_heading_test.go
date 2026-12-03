package tooltopology

import (
	"strings"
	"testing"
)

func TestRulesEditsUseDisplayedSections(t *testing.T) {
	headings := []string{
		"Standing constraints for agents",
		"How to write to him",
		"What agents may do without asking (operator 11-11, his words; applies to every agent and harness)",
		"Autonomy (operator 11-06; ruling 07-11)",
		"Standing decisions",
		"Who",
		"Standing constraints for agents, continued (hosting)",
	}
	var fixture strings.Builder
	for _, h := range headings {
		fixture.WriteString("## " + h + "\n- Example.\n\n")
	}
	for _, verb := range []string{"add", "set"} {
		for _, tc := range []struct{ selector, number, title string }{
			{"5", "5", headings[4]},
			{"standing decisions", "5", headings[4]},
			{"7", "7", headings[6]},
			{headings[6], "7", headings[6]},
			{"8", "", ""}, {"About me", "", ""}, {"Nonexistent", "", ""},
		} {
			t.Run(verb+"/"+tc.selector, func(t *testing.T) {
				homePath := rulesHome(t)
				before := strings.TrimSuffix(fixture.String(), "\n")
				writeRules(t, homePath, before)
				args := []string{verb, "--home", homePath, "--section", tc.selector}
				input := "- Marker."
				if verb == "set" {
					args = append(args, "--stdin")
				} else {
					args = append(args, input)
				}
				code, out, errOut := runRules(t, input, args...)
				if tc.number == "" {
					if code == 0 || out != "" || !strings.Contains(errOut, "unknown rules section") || rulesFile(t, homePath) != before {
						t.Fatalf("unknown section: exit %d, stdout %q, stderr %q, file unchanged %v", code, out, errOut, rulesFile(t, homePath) == before)
					}
					return
				}
				want := "## " + tc.title + "\n"
				old := want + "- Example.\n"
				if verb == "add" {
					want = old
				}
				want += input + "\n"
				if code != 0 || rulesFile(t, homePath) != strings.Replace(before, old, want, 1) {
					t.Fatalf("wrong edit for %q: exit %d %q %q", tc.selector, code, out, errOut)
				}
				if code, out, errOut := runRules(t, "", "show", tc.number, "--home", homePath); code != 0 || out != want {
					t.Fatalf("show %s = %d %q %q, want %q", tc.number, code, out, errOut, want)
				}
			})
		}
	}
}

func TestRulesNumberVisibleHeadingsInMarkdown(t *testing.T) {
	homePath := rulesHome(t)
	writeRules(t, homePath, "## First\n- One.\n```\n## Example\n```\n  ## Second ##\n- Two.\n")
	if code, _, errOut := runRules(t, "", "add", "Marker.", "--section", "2", "--home", homePath); code != 0 {
		t.Fatal(errOut)
	}
	if code, out, errOut := runRules(t, "", "show", "2", "--home", homePath); code != 0 || out != "## Second\n- Two.\n- Marker.\n" {
		t.Fatalf("show 2 = %d %q %q", code, out, errOut)
	}
}

func TestRulesEditsRefuseAFileWithNoSections(t *testing.T) {
	homePath := rulesHome(t)
	for _, before := range []string{"", "# Notes\nA paragraph.\n"} {
		writeRules(t, homePath, before)
		for _, args := range [][]string{{"add", "Marker."}, {"set", "--stdin"}} {
			code, _, errOut := runRules(t, "Marker.", append(args, "--section", "1", "--home", homePath)...)
			if code == 0 || !strings.Contains(errOut, "unknown rules section") || rulesFile(t, homePath) != before {
				t.Fatalf("%s on file with no sections: exit %d, stderr %q", args[0], code, errOut)
			}
		}
	}
}
