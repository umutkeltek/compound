package tooltopology

import (
	"bytes"
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"compound/internal/home"
)

//go:embed operator_model_template.md
var operatorModelTemplate []byte

const (
	RulesUsage = "usage: compound rules show|questions [--home PATH]\n" +
		"       compound rules set --section <1-5|name> --stdin [--home PATH]\n" +
		"  Your rules file (" + OperatorModelPath + " in the Compound home) is shown to every connected agent when a session starts.\n" +
		"  show prints it; questions prints five questions that fill it, one per section;\n" +
		"  set replaces the text of one section with standard input and keeps the rest of the file byte for byte."
	rulesSectionMaxBytes = 8 << 10
)

type RulesSection struct {
	Name     string
	Question string
}

var rulesSections = []RulesSection{
	{"Done without asking", "What would you like done without anyone checking with you first?"},
	{"Ask me first", "What must wait for your yes: paying, sending, deleting, signing? Is there a budget agents may spend from without asking, and for what?"},
	{"Writing to me", "How should answers look: how long, lists or sentences, which language?"},
	{"Already decided", "Which questions are settled, so nobody should raise them again?"},
	{"About me", "What should an agent know about your work to guess well: your role, your hours, your tools?"},
}

func RulesSections() []RulesSection { return append([]RulesSection(nil), rulesSections...) }

func OperatorModelTemplate() []byte { return bytes.Clone(operatorModelTemplate) }

func operatorModelFile(homePath string) string {
	return filepath.Join(homePath, filepath.FromSlash(OperatorModelPath))
}

func WriteOperatorModelTemplate(homePath string) (bool, error) {
	if strings.TrimSpace(homePath) == "" {
		return false, errors.New("no Compound home for the rules file")
	}
	path := operatorModelFile(homePath)
	if _, err := os.Lstat(path); err == nil {
		return false, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err := file.Write(operatorModelTemplate); err != nil {
		file.Close()
		os.Remove(path)
		return false, err
	}
	if err := file.Close(); err != nil {
		os.Remove(path)
		return false, err
	}
	return true, nil
}

func OperatorModelIsTemplate(homePath string) bool {
	if strings.TrimSpace(homePath) == "" {
		return false
	}
	f, err := os.Open(operatorModelFile(homePath))
	if err != nil {
		return false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, int64(len(operatorModelTemplate))+1))
	return err == nil && bytes.Equal(data, operatorModelTemplate)
}

func RulesCommand(args []string) {
	os.Exit(RunRulesCommand(args, os.Stdin, os.Stdout, os.Stderr))
}

func RunRulesCommand(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, RulesUsage)
		return 2
	}
	verb := args[0]
	switch verb {
	case "-h", "--help", "help":
		fmt.Fprintln(stdout, RulesUsage)
		return 0
	case "show", "questions", "set":
	default:
		fmt.Fprintln(stderr, RulesUsage)
		return 2
	}
	flags := flag.NewFlagSet("rules "+verb, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	homeFlag := flags.String("home", "", "")
	section := flags.String("section", "", "")
	fromStdin := flags.Bool("stdin", false, "")
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, RulesUsage)
			return 0
		}
		fmt.Fprintf(stderr, "error: %v\n%s\n", err, RulesUsage)
		return 2
	}
	if flags.NArg() > 0 || (verb != "set" && (*section != "" || *fromStdin)) || (verb == "set" && (*section == "" || !*fromStdin)) {
		fmt.Fprintln(stderr, RulesUsage)
		return 2
	}
	if verb == "questions" {
		printRulesQuestions(stdout)
		return 0
	}
	homePath, err := home.Resolve(*homeFlag)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	path := operatorModelFile(homePath)
	if verb == "show" {
		data, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(stderr, "no rules file yet at %s; `compound init` writes one from the template\n", path)
			return 1
		}
		if err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 1
		}
		stdout.Write(data)
		if len(data) > 0 && data[len(data)-1] != '\n' {
			fmt.Fprintln(stdout)
		}
		return 0
	}
	index, ok := rulesSectionIndex(*section)
	if !ok {
		fmt.Fprintf(stderr, "error: --section must be a number from 1 to %d or one of: %s\n", len(rulesSections), rulesSectionNames())
		return 2
	}
	body, err := readRulesSectionBody(stdin)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 2
	}
	if _, err := os.Lstat(filepath.Join(homePath, home.ManifestName)); errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintf(stderr, "no Compound home at %s; run `compound init` first\n", homePath)
		return 1
	}
	if err := home.RequireMutationCompatible(homePath); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	current, mode, err := readRulesFile(path)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	name := rulesSections[index].Name
	if err := writeRulesFile(path, ReplaceRulesSection(current, name, body), mode); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	fmt.Fprintf(stdout, "section %d (%s) saved in %s; the rest of the file is unchanged\n", index+1, name, path)
	return 0
}

func printRulesQuestions(w io.Writer) {
	fmt.Fprintf(w, "Five questions that fill the rules file (%s in the Compound home). Ask them one at a time and wait for each answer.\n", OperatorModelPath)
	fmt.Fprintln(w, "Turn each answer into one or two short rules a stranger could follow, show them to the person, and save a section only after their yes:")
	fmt.Fprintln(w, "  compound rules set --section <number> --stdin   (the section's new lines on standard input)")
	fmt.Fprintln(w)
	for i, s := range rulesSections {
		fmt.Fprintf(w, "%d. %s: %q\n", i+1, s.Name, s.Question)
	}
}

func rulesSectionNames() string {
	names := make([]string, 0, len(rulesSections))
	for _, s := range rulesSections {
		names = append(names, strconv.Quote(s.Name))
	}
	return strings.Join(names, ", ")
}

func rulesSectionIndex(value string) (int, bool) {
	value = strings.TrimSpace(value)
	if n, err := strconv.Atoi(value); err == nil {
		return n - 1, n >= 1 && n <= len(rulesSections)
	}
	for i, s := range rulesSections {
		if strings.EqualFold(value, s.Name) {
			return i, true
		}
	}
	return 0, false
}

func readRulesSectionBody(stdin io.Reader) (string, error) {
	data, err := io.ReadAll(io.LimitReader(stdin, rulesSectionMaxBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > rulesSectionMaxBytes {
		return "", fmt.Errorf("the section text is over %d bytes; keep the rules file to about one page", rulesSectionMaxBytes)
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	for _, line := range lines {
		if strings.HasPrefix(strings.TrimLeft(line, " \t"), "#") && rulesHeadingLevel(strings.TrimLeft(line, " \t")) > 0 {
			return "", fmt.Errorf("the section text holds a heading line %q; give only the lines under the heading", line)
		}
	}
	body := strings.Trim(text, "\n")
	if strings.TrimSpace(body) == "" {
		return "", errors.New("the section text on standard input is empty")
	}
	return strings.TrimRight(body, " \t\n"), nil
}

func rulesHeadingLevel(line string) int {
	level := 0
	for level < len(line) && line[level] == '#' {
		level++
	}
	if level == 0 || level > 6 || (level < len(line) && line[level] != ' ' && line[level] != '\t') {
		return 0
	}
	return level
}

func ReplaceRulesSection(current []byte, name, body string) []byte {
	text := string(current)
	start, end, found := findRulesSection(text, name)
	if !found {
		var b strings.Builder
		b.WriteString(text)
		if text != "" && !strings.HasSuffix(text, "\n") {
			b.WriteString("\n")
		}
		if text != "" {
			b.WriteString("\n")
		}
		b.WriteString("## " + name + "\n" + body + "\n")
		return []byte(b.String())
	}
	var b strings.Builder
	b.WriteString(text[:start])
	if start > 0 && text[start-1] != '\n' {
		b.WriteString("\n")
	}
	b.WriteString(body)
	b.WriteString("\n")
	if end < len(text) {
		b.WriteString("\n")
	}
	b.WriteString(text[end:])
	return []byte(b.String())
}

func findRulesSection(text, name string) (int, int, bool) {
	offset := 0
	start := -1
	for offset < len(text) {
		next := strings.IndexByte(text[offset:], '\n')
		lineEnd := len(text)
		if next >= 0 {
			lineEnd = offset + next + 1
		}
		line := strings.TrimRight(text[offset:lineEnd], "\r\n")
		level := rulesHeadingLevel(line)
		if start >= 0 && level > 0 && level <= 2 {
			return start, offset, true
		}
		if start < 0 && level == 2 && strings.EqualFold(strings.TrimSpace(line[2:]), name) {
			start = lineEnd
			if next < 0 {
				return len(text), len(text), true
			}
		}
		offset = lineEnd
	}
	if start >= 0 {
		return start, len(text), true
	}
	return 0, 0, false
}

func readRulesFile(path string) ([]byte, fs.FileMode, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return OperatorModelTemplate(), 0o600, nil
	}
	if err != nil {
		return nil, 0, err
	}
	if !info.Mode().IsRegular() {
		return nil, 0, fmt.Errorf("%s is not a plain file; edit it by hand", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, err
	}
	return data, info.Mode().Perm(), nil
}

func writeRulesFile(path string, data []byte, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".operator-model-*.md")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Chmod(name, mode); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}
