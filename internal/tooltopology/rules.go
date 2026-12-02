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
	"syscall"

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

// WriteOperatorModelTemplate writes the template to the rules path only when
// nothing is there. The text goes to a temporary file first and is published
// with a hard link, which never replaces a file: a reader never sees a half
// written rules file, and a crash leaves no empty one that a later run would
// keep.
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
	tmp, err := writeRulesTemp(filepath.Dir(path), operatorModelTemplate, 0o600)
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp)
	if err := os.Link(tmp, path); errors.Is(err, fs.ErrExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return true, nil
}

// openRegularFile opens path for reading only when it is a regular file
// (a link to one counts). A pipe, device or folder is never opened: opening a
// pipe that has no writer would block a session start.
func openRegularFile(path string) (*os.File, fs.FileInfo, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("%s is not a plain file", path)
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	if info, err = file.Stat(); err != nil || !info.Mode().IsRegular() {
		file.Close()
		if err == nil {
			err = fmt.Errorf("%s is not a plain file", path)
		}
		return nil, nil, err
	}
	return file, info, nil
}

func OperatorModelIsTemplate(homePath string) bool {
	if strings.TrimSpace(homePath) == "" {
		return false
	}
	f, _, err := openRegularFile(operatorModelFile(homePath))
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
		return showRulesFile(path, stdout, stderr)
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
	name := rulesSections[index].Name
	if err := setRulesSection(homePath, path, name, body); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	fmt.Fprintf(stdout, "section %d (%s) saved in %s; the rest of the file is unchanged\n", index+1, name, path)
	return 0
}

// showRulesFile prints the rules file byte for byte.
func showRulesFile(path string, stdout, stderr io.Writer) int {
	file, _, err := openRegularFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintf(stderr, "no rules file yet at %s; `compound init` writes one from the template\n", path)
		return 1
	}
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	defer file.Close()
	if _, err := io.Copy(stdout, file); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	return 0
}

// setRulesSection replaces one section under a lock, so two `rules set` runs
// at once take turns, and checks before the rename that nobody changed the
// file since it was read (an editor, for example); then it refuses.
func setRulesSection(homePath, path, name, body string) error {
	unlock, err := lockRulesFile(homePath)
	if err != nil {
		return err
	}
	defer unlock()
	current, mode, err := readRulesFile(path)
	if err != nil {
		return err
	}
	next, err := ReplaceRulesSection(current, name, body)
	if err != nil {
		return err
	}
	return writeRulesFile(path, next, mode, func() error {
		now, _, err := readRulesFile(path)
		if err != nil {
			return err
		}
		if !bytes.Equal(now, current) {
			return fmt.Errorf("%s changed while this command ran; nothing was saved, run it again", path)
		}
		return nil
	})
}

const rulesLockRelPath = "lock/rules.lock"

func lockRulesFile(homePath string) (func(), error) {
	path := filepath.Join(homePath, filepath.FromSlash(rulesLockRelPath))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		file.Close()
		return nil, err
	}
	// The lock file stays: removing it would let two runs lock different files.
	return func() {
		_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
		_ = file.Close()
	}, nil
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

// ReplaceRulesSection replaces the text under the "## name" heading, or adds
// the section at the end when the file has none. Headings follow Markdown: a
// heading may be indented up to three spaces, and a line inside a fenced code
// block or an HTML comment is not a heading. A file whose sections cannot be
// told apart with certainty is refused, and so is a result whose headings are
// not the file's headings (plus the new one when it was added).
func ReplaceRulesSection(current []byte, name, body string) ([]byte, error) {
	text := string(current)
	headings, err := scanRulesHeadings(text)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	start, end, found, err := findRulesSection(text, headings, name)
	if err != nil {
		return nil, err
	}
	// The section's own sub-headings go with its old text; every other
	// heading must stay.
	var kept []rulesHeading
	for _, h := range headings {
		if !found || h.start < start || h.start >= end {
			kept = append(kept, h)
		}
	}
	want := headingTitles(kept)
	if !found {
		b.WriteString(text)
		if text != "" && !strings.HasSuffix(text, "\n") {
			b.WriteString("\n")
		}
		if text != "" {
			b.WriteString("\n")
		}
		b.WriteString("## " + name + "\n" + body + "\n")
		want = append(want, "2 "+name)
	} else {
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
	}
	out := b.String()
	after, err := scanRulesHeadings(out)
	if err != nil || strings.Join(headingTitles(after), "\n") != strings.Join(want, "\n") {
		return nil, errors.New("the new text would change the file's headings (an open code block, or an underlined heading, in the text?); nothing was saved")
	}
	return []byte(out), nil
}

// rulesHeading is one Markdown heading line of the rules file.
type rulesHeading struct {
	level      int
	title      string
	start, end int // the line, its newline included
}

func headingTitles(headings []rulesHeading) []string {
	out := make([]string, 0, len(headings))
	for _, h := range headings {
		out = append(out, strconv.Itoa(h.level)+" "+h.title)
	}
	return out
}

// errRulesUnclear is the refusal for a file whose sections are not certain.
func errRulesUnclear(why string) error {
	return fmt.Errorf("the rules file's sections cannot be told apart with certainty (%s); edit it by hand, or ask the person to", why)
}

// scanRulesHeadings lists the Markdown headings (# to ######, indented at
// most three spaces) outside fenced code blocks and HTML comments. It refuses
// what it cannot read with certainty: an underlined heading, or a code block
// or comment that is never closed.
func scanRulesHeadings(text string) ([]rulesHeading, error) {
	var headings []rulesHeading
	fence, fenceLen := byte(0), 0
	inComment, previousText := false, false
	for offset := 0; offset < len(text); {
		lineEnd := len(text)
		if next := strings.IndexByte(text[offset:], '\n'); next >= 0 {
			lineEnd = offset + next + 1
		}
		line := strings.TrimRight(text[offset:lineEnd], "\r\n")
		start := offset
		offset = lineEnd
		indent := 0
		for indent < len(line) && line[indent] == ' ' {
			indent++
		}
		rest := line[indent:]
		blank := strings.TrimSpace(line) == ""
		switch {
		case fence != 0:
			if indent <= 3 && fenceRun(rest, fence) >= fenceLen && strings.TrimSpace(rest[fenceRun(rest, fence):]) == "" {
				fence = 0
			}
			previousText = false
			continue
		case inComment:
			inComment = !strings.Contains(line, "-->")
			previousText = false
			continue
		}
		if indent > 3 || strings.HasPrefix(rest, "\t") {
			previousText = !blank
			continue
		}
		if n := fenceRun(rest, '`'); n >= 3 && !strings.Contains(rest[n:], "`") {
			fence, fenceLen, previousText = '`', n, false
			continue
		}
		if n := fenceRun(rest, '~'); n >= 3 {
			fence, fenceLen, previousText = '~', n, false
			continue
		}
		if strings.HasPrefix(rest, "<!--") {
			inComment, previousText = !strings.Contains(rest[4:], "-->"), false
			continue
		}
		if level := rulesHeadingLevel(rest); level > 0 {
			headings = append(headings, rulesHeading{level: level, title: atxHeadingTitle(rest[level:]), start: start, end: lineEnd})
			previousText = false
			continue
		}
		if previousText && isSetextUnderline(rest) {
			return nil, errRulesUnclear("an underlined heading")
		}
		previousText = !blank
	}
	if fence != 0 {
		return nil, errRulesUnclear("a code block that is never closed")
	}
	if inComment {
		return nil, errRulesUnclear("a comment that is never closed")
	}
	return headings, nil
}

func fenceRun(s string, c byte) int {
	n := 0
	for n < len(s) && s[n] == c {
		n++
	}
	return n
}

func isSetextUnderline(s string) bool {
	s = strings.TrimRight(s, " \t")
	if s == "" || (s[0] != '=' && s[0] != '-') {
		return false
	}
	return fenceRun(s, s[0]) == len(s)
}

// atxHeadingTitle is the text of a heading without its optional closing #s.
func atxHeadingTitle(s string) string {
	s = strings.TrimSpace(s)
	trimmed := strings.TrimRight(s, "#")
	if trimmed == "" || strings.HasSuffix(trimmed, " ") || strings.HasSuffix(trimmed, "\t") {
		s = trimmed
	}
	return strings.TrimSpace(s)
}

func findRulesSection(text string, headings []rulesHeading, name string) (int, int, bool, error) {
	found := -1
	for i, h := range headings {
		if h.level == 2 && strings.EqualFold(h.title, name) {
			if found >= 0 {
				return 0, 0, false, errRulesUnclear(fmt.Sprintf("two sections are named %q", name))
			}
			found = i
		}
	}
	if found < 0 {
		return 0, 0, false, nil
	}
	start, end := headings[found].end, len(text)
	for _, h := range headings[found+1:] {
		if h.level <= 2 {
			end = h.start
			break
		}
	}
	return start, end, true, nil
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
	file, info, err := openRegularFile(path)
	if err != nil {
		return nil, 0, err
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, 0, err
	}
	return data, info.Mode().Perm(), nil
}

// writeRulesTemp writes data to a new temporary file in dir and returns its
// name; the caller publishes or removes it.
func writeRulesTemp(dir string, data []byte, mode fs.FileMode) (string, error) {
	tmp, err := os.CreateTemp(dir, ".operator-model-*.md")
	if err != nil {
		return "", err
	}
	name := tmp.Name()
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Chmod(name, mode)
	}
	if err != nil {
		os.Remove(name)
		return "", err
	}
	return name, nil
}

// writeRulesFile replaces the rules file with data; check runs last, just
// before the rename, and stops it.
func writeRulesFile(path string, data []byte, mode fs.FileMode, check func() error) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	name, err := writeRulesTemp(filepath.Dir(path), data, mode)
	if err != nil {
		return err
	}
	if check != nil {
		if err := check(); err != nil {
			os.Remove(name)
			return err
		}
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}
