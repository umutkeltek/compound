package tooltopology

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"compound/internal/home"
)

func rulesHome(t *testing.T) string {
	t.Helper()
	homePath := filepath.Join(t.TempDir(), "home")
	if err := home.Init(homePath, home.HomeKindGlobal, time.Date(2026, 6, 28, 12, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	return homePath
}

func runRules(t *testing.T, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := RunRulesCommand(args, strings.NewReader(stdin), &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestOperatorModelTemplateIsByteIdenticalToTheWorkingMethodsTemplate(t *testing.T) {
	shipped, err := os.ReadFile(filepath.Join("..", "..", "skills", "working-methods", "my-rules", "template.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(shipped, OperatorModelTemplate()) {
		t.Fatal("internal/tooltopology/operator_model_template.md must be a byte-identical copy of skills/working-methods/my-rules/template.md; copy the file again")
	}
}

func TestRulesSectionsFollowTheTemplateHeadingsAndTheSkillQuestions(t *testing.T) {
	var headings []string
	for _, line := range strings.Split(string(OperatorModelTemplate()), "\n") {
		if strings.HasPrefix(line, "## ") {
			headings = append(headings, strings.TrimPrefix(line, "## "))
		}
	}
	skill, err := os.ReadFile(filepath.Join("..", "..", "skills", "working-methods", "my-rules", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	part := string(skill)
	part = part[strings.Index(part, "## Five questions that fill it"):]
	part = part[:strings.Index(part[3:], "\n## ")+3]
	var questions []string
	for _, m := range regexp.MustCompile(`(?ms)^\d\. "(.*?)"`).FindAllStringSubmatch(part, -1) {
		questions = append(questions, strings.Join(strings.Fields(m[1]), " "))
	}
	sections := RulesSections()
	if len(headings) != len(sections) || len(questions) != len(sections) {
		t.Fatalf("template headings %q and skill questions %q must both number %d", headings, questions, len(sections))
	}
	for i, s := range sections {
		if s.Name != headings[i] || s.Question != questions[i] {
			t.Fatalf("section %d is %q / %q; the template says %q and the skill asks %q", i+1, s.Name, s.Question, headings[i], questions[i])
		}
	}
}

func TestWriteOperatorModelTemplateWritesOnlyWhenNoFileIsThere(t *testing.T) {
	homePath := rulesHome(t)
	path := filepath.Join(homePath, filepath.FromSlash(OperatorModelPath))
	created, err := WriteOperatorModelTemplate(homePath)
	if err != nil || !created {
		t.Fatalf("first write = %v, %v", created, err)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, OperatorModelTemplate()) || !OperatorModelIsTemplate(homePath) {
		t.Fatal("a fresh home must get the template byte for byte")
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("the rules file is private; mode %v", info.Mode().Perm())
	}
	if created, err := WriteOperatorModelTemplate(homePath); err != nil || created {
		t.Fatalf("second write = %v, %v; want left alone", created, err)
	}

	own := rulesHome(t)
	ownPath := filepath.Join(own, filepath.FromSlash(OperatorModelPath))
	odd := []byte("#My   rules\r\n\n\n##  Done without asking\n  - keep    this spacing\t\n## Ask me first\nno final newline")
	if err := os.MkdirAll(filepath.Dir(ownPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ownPath, odd, 0o640); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if created, err := WriteOperatorModelTemplate(own); err != nil || created {
			t.Fatalf("write over an existing file = %v, %v", created, err)
		}
	}
	if got, _ := os.ReadFile(ownPath); !bytes.Equal(got, odd) || OperatorModelIsTemplate(own) {
		t.Fatalf("an existing rules file must stay byte-identical:\n%q", got)
	}

	linked := rulesHome(t)
	linkedPath := filepath.Join(linked, filepath.FromSlash(OperatorModelPath))
	target := filepath.Join(t.TempDir(), "elsewhere.md")
	if err := os.Symlink(target, linkedPath); err != nil {
		t.Fatal(err)
	}
	if created, err := WriteOperatorModelTemplate(linked); err != nil || created {
		t.Fatalf("a dangling link in place of the file = %v, %v; want left alone", created, err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("the template must never be written through a link")
	}
}

func TestRulesSetReplacesOneSectionAndKeepsTheRestByteForByte(t *testing.T) {
	homePath := rulesHome(t)
	if _, err := WriteOperatorModelTemplate(homePath); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(homePath, filepath.FromSlash(OperatorModelPath))
	before, _ := os.ReadFile(path)
	code, out, errOut := runRules(t, "- Keep answers under five lines.\n- Use British spelling.\n\n", "set", "--home", homePath, "--section", "3", "--stdin")
	if code != 0 || !strings.Contains(out, "section 3 (Writing to me) saved") {
		t.Fatalf("set = %d %q %q", code, out, errOut)
	}
	after, _ := os.ReadFile(path)
	head := before[:bytes.Index(before, []byte("## Writing to me\n"))+len("## Writing to me\n")]
	tail := before[bytes.Index(before, []byte("## Already decided")):]
	want := string(head) + "- Keep answers under five lines.\n- Use British spelling.\n\n" + string(tail)
	if string(after) != want {
		t.Fatalf("only section 3 may change:\n--- got\n%s\n--- want\n%s", after, want)
	}
	if OperatorModelIsTemplate(homePath) {
		t.Fatal("after set the file is no longer the untouched template")
	}

	code, _, errOut = runRules(t, "- Role: office manager", "set", "--home", homePath, "--section", "about ME", "--stdin")
	last, _ := os.ReadFile(path)
	if code != 0 || !strings.HasSuffix(string(last), "## About me\n- Role: office manager\n") || !bytes.HasPrefix(last, after[:bytes.Index(after, []byte("## About me"))]) {
		t.Fatalf("set by name on the last section = %d %s:\n%s", code, errOut, last)
	}

	code, out, _ = runRules(t, "", "show", "--home", homePath)
	if code != 0 || out != string(last) {
		t.Fatalf("show must print the file as it is: %d\n%s", code, out)
	}
	code, out, _ = runRules(t, "", "questions")
	if code != 0 || len(regexp.MustCompile(`(?m)^[1-5]\. `).FindAllString(out, -1)) != 5 || !strings.Contains(out, "rules set --section") {
		t.Fatalf("questions must print five numbered questions and how to save: %d\n%s", code, out)
	}
}

func TestRulesSetRefusesWhatWouldBreakTheFile(t *testing.T) {
	homePath := rulesHome(t)
	if _, err := WriteOperatorModelTemplate(homePath); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(homePath, filepath.FromSlash(OperatorModelPath))
	for name, tc := range map[string]struct {
		stdin string
		args  []string
	}{
		"empty text":       {"\n  \n", []string{"--section", "1", "--stdin"}},
		"a heading inside": {"- ok\n## Never\n- x", []string{"--section", "1", "--stdin"}},
		"section 0":        {"- x", []string{"--section", "0", "--stdin"}},
		"section 6":        {"- x", []string{"--section", "6", "--stdin"}},
		"unknown name":     {"- x", []string{"--section", "Never", "--stdin"}},
		"no --stdin":       {"- x", []string{"--section", "1"}},
		"no --section":     {"- x", []string{"--stdin"}},
	} {
		t.Run(name, func(t *testing.T) {
			code, _, _ := runRules(t, tc.stdin, append([]string{"set", "--home", homePath}, tc.args...)...)
			if code != 2 {
				t.Fatalf("exit %d, want 2", code)
			}
			if got, _ := os.ReadFile(path); !bytes.Equal(got, OperatorModelTemplate()) {
				t.Fatal("a refused set must leave the file as it was")
			}
		})
	}
}

func TestReplaceRulesSectionHandlesFilesItDidNotWrite(t *testing.T) {
	for name, tc := range map[string]struct{ in, want string }{
		"heading is the last line": {"# R\n## Ask me first", "# R\n## Ask me first\n- new\n"},
		"heading missing":          {"# R\n## About me\n- x", "# R\n## About me\n- x\n\n## Ask me first\n- new\n"},
		"empty file":               {"", "## Ask me first\n- new\n"},
		"crlf file stays crlf":     {"## Ask me first\r\n- old\r\n## Writing to me\r\n- w\r\n", "## Ask me first\r\n- new\r\n\r\n## Writing to me\r\n- w\r\n"},
		"subheadings are its body": {"## Ask me first\n- old\n### Money\n- m\n## About me\n", "## Ask me first\n- new\n\n## About me\n"},
	} {
		t.Run(name, func(t *testing.T) {
			got, _, err := ReplaceRulesSection([]byte(tc.in), "Ask me first", "- new")
			if err != nil || string(got) != tc.want {
				t.Fatalf("got %q (%v), want %q", got, err, tc.want)
			}
		})
	}
}

func TestRulesShowPrintsOneRuleOrOneSectionByNumber(t *testing.T) {
	homePath := rulesHome(t)
	path := filepath.Join(homePath, filepath.FromSlash(OperatorModelPath))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	model := "# Rules\n## First\n- one\n- two\n## Second\n- three\n  goes on here\n- four\n- five\n"
	if err := os.WriteFile(path, []byte(model), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runRules(t, "", "show", "--home", homePath, "2.1")
	if code != 0 || out != "## Second\n- three\n  goes on here\n" {
		t.Fatalf("show 2.1 = %d %q %q", code, out, errOut)
	}
	code, out, _ = runRules(t, "", "show", "2", "--home", homePath)
	if code != 0 || out != "## Second\n- three\n  goes on here\n- four\n- five\n" {
		t.Fatalf("show 2 = %d %q", code, out)
	}
	code, _, errOut = runRules(t, "", "show", "--home", homePath, "2.4")
	if code != 1 || !strings.Contains(errOut, "section 2 has rules 2.1 to 2.3") {
		t.Fatalf("show 2.4 = %d %q", code, errOut)
	}
	code, _, errOut = runRules(t, "", "show", "--home", homePath, "9.1")
	if code != 1 || !strings.Contains(errOut, "up to section 2") {
		t.Fatalf("show 9.1 = %d %q", code, errOut)
	}
	for _, bad := range []string{"x", "1.0", "1.x", "-1", "+1.1"} {
		if code, _, _ := runRules(t, "", "show", "--home", homePath, bad); code != 2 {
			t.Fatalf("show %q = %d, want 2", bad, code)
		}
	}
	if code, _, _ := runRules(t, "", "show", "--home", homePath, "1", "2"); code != 2 {
		t.Fatalf("show with two numbers must be refused")
	}
}
