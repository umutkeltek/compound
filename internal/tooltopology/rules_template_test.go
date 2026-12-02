package tooltopology

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheUntouchedTemplateGrantsNothing(t *testing.T) {
	text := string(OperatorModelTemplate())
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	var headings, comments, other []string
	for i, line := range lines {
		switch {
		case strings.HasPrefix(line, "## "):
			headings = append(headings, line)
			if i+1 >= len(lines) || !strings.HasPrefix(lines[i+1], "<!-- ") || !strings.HasSuffix(lines[i+1], " -->") {
				t.Fatalf("heading %q must be followed by one comment line", line)
			}
		case strings.HasPrefix(line, "<!-- "):
			comments = append(comments, line)
		case strings.TrimSpace(line) == "" || line == "# My rules":
		default:
			other = append(other, line)
		}
	}
	if len(headings) != len(RulesSections()) || len(comments) != len(headings) {
		t.Fatalf("%d headings and %d comment lines, want %d of each", len(headings), len(comments), len(RulesSections()))
	}
	if len(other) != 1 {
		t.Fatalf("besides the title, headings and comments the template holds only the protective paragraph; found %q", other)
	}
	guard := other[0]
	for _, want := range []string{"ask for my yes before", "spend money", "send or publish anything in my name", "delete or overwrite files", "cannot be undone", "a limit, not a yes to a payment"} {
		if !strings.Contains(guard, want) {
			t.Fatalf("the protective paragraph must say %q:\n%s", want, guard)
		}
	}
	for _, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "- ") || strings.HasPrefix(strings.TrimSpace(line), "* ") {
			t.Fatalf("the template holds an example rule: %q", line)
		}
	}
}

func TestRulesQuestionsCarryTheExamples(t *testing.T) {
	code, out, errOut := runRules(t, "", "questions")
	if code != 0 {
		t.Fatalf("questions = %d %s", code, errOut)
	}
	if !strings.Contains(out, "they are not the person's rules") {
		t.Fatalf("the examples must be marked as examples:\n%s", out)
	}
	for i, s := range RulesSections() {
		if n := len(s.Examples); n < 2 || n > 3 {
			t.Fatalf("section %q has %d examples, want 2 or 3", s.Name, n)
		}
		for _, example := range s.Examples {
			if !strings.Contains(out, "   for example: "+example+"\n") || bytes.Contains(OperatorModelTemplate(), []byte(example)) {
				t.Fatalf("question %d must show the example %q, and the template must not hold it:\n%s", i+1, example, out)
			}
		}
	}
	if !strings.Contains(out, "compound rules add --section <number>") {
		t.Fatalf("questions must name the add verb:\n%s", out)
	}
}

func rulesFile(t *testing.T, homePath string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(homePath, filepath.FromSlash(OperatorModelPath)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestRulesAddAppendsOneLineAndKeepsEveryOther(t *testing.T) {
	homePath := rulesHome(t)
	if _, err := WriteOperatorModelTemplate(homePath); err != nil {
		t.Fatal(err)
	}
	before := rulesFile(t, homePath)
	for _, line := range []string{"Releases go out on Thursdays.", "- The database stays PostgreSQL.", "Answers in English."} {
		if code, out, errOut := runRules(t, "", "add", "--home", homePath, "--section", "4", line); code != 0 || !strings.Contains(out, "line added at the end of section 4 (Already decided)") {
			t.Fatalf("add %q = %d %q %q", line, code, out, errOut)
		}
	}
	after := rulesFile(t, homePath)
	want := strings.Replace(before, "<!-- Choices I have made that should hold in later chats, one per line. -->\n",
		"<!-- Choices I have made that should hold in later chats, one per line. -->\n- Releases go out on Thursdays.\n- The database stays PostgreSQL.\n- Answers in English.\n", 1)
	if after != want {
		t.Fatalf("add changed more than the three lines:\n--- got\n%s\n--- want\n%s", after, want)
	}

	path := writeRules(t, homePath, "## Already decided\r\n- old one\r\n\r\n## About me\r\n- x\r\n")
	if code, _, errOut := runRules(t, "", "add", "--home", homePath, "--section", "Already decided", "new one"); code != 0 {
		t.Fatalf("add on a CRLF file = %d %s", code, errOut)
	}
	if got, _ := os.ReadFile(path); string(got) != "## Already decided\r\n- old one\r\n- new one\r\n\r\n## About me\r\n- x\r\n" {
		t.Fatalf("CRLF file after add: %q", got)
	}
	for name, args := range map[string][]string{
		"a heading":      {"--section", "4", "## Never"},
		"two lines":      {"--section", "4", "one\ntwo"},
		"empty":          {"--section", "4", "  "},
		"no line":        {"--section", "4"},
		"no section":     {"a line"},
		"stdin with add": {"--section", "4", "--stdin", "a line"},
	} {
		before, _ := os.ReadFile(path)
		if code, _, _ := runRules(t, "", append([]string{"add", "--home", homePath}, args...)...); code != 2 {
			t.Fatalf("add with %s = %d, want 2", name, code)
		}
		if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
			t.Fatalf("a refused add (%s) changed the file", name)
		}
	}
}

func TestRulesEditsRefuseAReadOnlyFile(t *testing.T) {
	homePath := rulesHome(t)
	path := writeRules(t, homePath, "## Ask me first\n- locked by me\n")
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"set", "--section", "2", "--stdin"}, {"add", "--section", "2", "changed"}} {
		code, _, errOut := runRules(t, "- changed", append(args, "--home", homePath)...)
		if code != 1 || !strings.Contains(errOut, "read-only") {
			t.Fatalf("%s on a read-only file = %d %q, want a plain refusal", args[0], code, errOut)
		}
		if got := rulesFile(t, homePath); got != "## Ask me first\n- locked by me\n" {
			t.Fatalf("%s changed a read-only file: %q", args[0], got)
		}
	}
}

func TestRulesSetFindsAHeadingWithAColonAndSaysWhenItAdds(t *testing.T) {
	homePath := rulesHome(t)
	path := writeRules(t, homePath, "## Ask me first:\n- old\n")
	if code, out, errOut := runRules(t, "- new", "set", "--home", homePath, "--section", "2", "--stdin"); code != 0 || !strings.Contains(out, "section 2 (Ask me first) saved") {
		t.Fatalf("set = %d %q %q", code, out, errOut)
	}
	if got, _ := os.ReadFile(path); string(got) != "## Ask me first:\n- new\n" {
		t.Fatalf("got %q", got)
	}
	if code, out, _ := runRules(t, "- tz", "set", "--home", homePath, "--section", "5", "--stdin"); code != 0 || !strings.Contains(out, `no section named "About me" was found`) {
		t.Fatalf("a missing section must be added and said so: %q", out)
	}
}
