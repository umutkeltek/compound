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
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"compound/internal/home"
)

//go:embed operator_model_template.md
var operatorModelTemplate []byte

const (
	RulesUsage = "usage: compound rules show [N.M|N] [--home PATH]\n" +
		"       compound rules questions\n" +
		"       compound rules set --section <1-5|name> --stdin [--home PATH]\n" +
		"       compound rules add --section <1-5|name> \"<one line>\" [--home PATH]\n" +
		"  Your rules file (" + OperatorModelPath + " in the Compound home) is shown to every connected agent when a session starts.\n" +
		"  show prints it; show 2.3 prints only rule 3 of section 2 (the number a cut rule ends with at session start), show 2 only section 2;\n" +
		"  questions prints five questions that fill it, one per section, with examples;\n" +
		"  set replaces the text of one section (its sub-headings too) with standard input; add puts one line at the end of a section.\n" +
		"  Both keep every other byte of the file, refuse a read-only file, and start from the template when there is no file yet."
	rulesSectionMaxBytes = 8 << 10
)

type RulesSection struct {
	Name     string
	Question string
	Examples []string
}

var rulesSections = []RulesSection{
	{"Done without asking", "What would you like done without anyone checking with you first?", []string{
		"- Read and summarize the files of the project I am working in.",
		"- Run the tests and fix what they report.",
		"- Write drafts, and leave them as drafts."}},
	{"Ask me first", "What must wait for your yes: paying, sending, deleting, signing? Is there a spending limit agents must stay under, and for what?", []string{
		"- Ask before any purchase, even a small one.",
		"- Ask before changing anything on the live website.",
		"- Budget: at most 20 a month for software trials; still ask before each payment."}},
	{"Writing to me", "How should answers look: how long, lists or sentences, which language?", []string{
		"- Lead with the answer, then the reason.",
		"- Keep replies under ten lines unless I ask for more.",
		"- Reply in the language I write in."}},
	{"Already decided", "Which questions are settled, so nobody should raise them again?", []string{
		"- This project stays on PostgreSQL; do not propose another database.",
		"- New versions go out on Thursdays."}},
	{"About me", "What should an agent know about your work to guess well: your role, your hours, your tools?", []string{
		"- I teach maths at a secondary school and write code in the evenings.",
		"- Time zone: Central European Time.",
		"- Editor: VS Code; code lives on GitHub."}},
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
	case "show", "questions", "set", "add":
	default:
		fmt.Fprintln(stderr, RulesUsage)
		return 2
	}
	flags := flag.NewFlagSet("rules "+verb, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	homeFlag := flags.String("home", "", "")
	section := flags.String("section", "", "")
	fromStdin := flags.Bool("stdin", false, "")
	flagArgs, positional := splitRulesArgs(args[1:])
	if err := flags.Parse(flagArgs); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, RulesUsage)
			return 0
		}
		fmt.Fprintf(stderr, "error: %v\n%s\n", err, RulesUsage)
		return 2
	}
	positional = append(positional, flags.Args()...)
	edits := verb == "set" || verb == "add"
	wantArgs := map[bool]int{true: 1, false: 0}[verb == "add"]
	if verb == "show" && len(positional) == 1 {
		wantArgs = 1
	}
	if len(positional) != wantArgs || (!edits && *section != "") || (verb != "set" && *fromStdin) || (edits && *section == "") || (verb == "set" && !*fromStdin) {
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
	if verb == "show" && len(positional) == 1 {
		return showOneRule(path, positional[0], stdout, stderr)
	}
	if verb == "show" {
		return showRulesFile(path, stdout, stderr)
	}
	index, ok := rulesSectionIndex(*section)
	if !ok {
		fmt.Fprintf(stderr, "error: --section must be a number from 1 to %d or one of: %s\n", len(rulesSections), rulesSectionNames())
		return 2
	}
	var body string
	if verb == "add" {
		body, err = rulesLine(positional[0])
	} else {
		body, err = readRulesSectionBody(stdin)
	}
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
	edit := ReplaceRulesSection
	if verb == "add" {
		edit = AddRulesLine
	}
	found, err := editRulesFile(homePath, path, func(current []byte) ([]byte, bool, error) {
		return edit(current, name, body)
	})
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	switch {
	case !found && verb == "add":
		fmt.Fprintf(stdout, "no section named %q was found in %s; added the heading \"## %s\" at the end of %s with your line under it; the rest of the file is unchanged\n", name, path, name, path)
	case !found:
		fmt.Fprintf(stdout, "no section named %q was found in %s; added it at the end with the new text; the rest of the file is unchanged\n", name, path)
	case verb == "add":
		fmt.Fprintf(stdout, "line added at the end of section %d (%s) in %s; the rest of the file is unchanged\n", index+1, name, path)
	default:
		fmt.Fprintf(stdout, "section %d (%s) saved in %s; the rest of the file is unchanged\n", index+1, name, path)
	}
	return 0
}

func rulesLine(arg string) (string, error) {
	line := strings.TrimSpace(arg)
	switch {
	case line == "":
		return "", errors.New("the line to add is empty")
	case strings.ContainsAny(line, "\r\n"):
		return "", errors.New("give one line; to change a whole section use `compound rules set --section N --stdin`")
	case len(line) > 500:
		return "", errors.New("the line is over 500 bytes; a rule is one short sentence")
	case rulesHeadingLevel(line) > 0:
		return "", fmt.Errorf("the line %q is a heading; give the rule itself", line)
	}
	if !strings.HasPrefix(line, "- ") && !strings.HasPrefix(line, "* ") {
		line = "- " + line
	}
	return line, nil
}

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

func showOneRule(path, which string, stdout, stderr io.Writer) int {
	section, number, ok := parseRuleAddress(which)
	if !ok {
		fmt.Fprintf(stderr, "error: %q is not a rule number; give N.M for one rule (2.3) or N for one section\n%s\n", which, RulesUsage)
		return 2
	}
	file, _, err := openRegularFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintf(stderr, "no rules file yet at %s; `compound init` writes one from the template\n", path)
		return 1
	}
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	data, err := io.ReadAll(io.LimitReader(file, maxOperatorModelRead))
	file.Close()
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	var picked []OperatorRule
	sections := map[int]int{}
	for _, rule := range OperatorRules(string(data)) {
		sections[rule.Section]++
		if rule.Section == section && (number == 0 || rule.Number == number) {
			picked = append(picked, rule)
		}
	}
	if len(picked) == 0 {
		have := "it has no rules"
		if n := sections[section]; n > 0 {
			have = fmt.Sprintf("section %d has rules %d.1 to %d.%d", section, section, section, n)
		} else if len(sections) > 0 {
			last := 0
			for s := range sections {
				last = max(last, s)
			}
			have = fmt.Sprintf("its rules are numbered by section, up to section %d", last)
		}
		fmt.Fprintf(stderr, "no rule %s in %s: %s; `compound rules show` prints the whole file\n", which, path, have)
		return 1
	}
	if picked[0].Heading != "" {
		fmt.Fprintf(stdout, "## %s\n", picked[0].Heading)
	}
	for _, rule := range picked {
		fmt.Fprintln(stdout, rule.Text)
	}
	return 0
}

func parseRuleAddress(which string) (section, number int, ok bool) {
	sectionText, numberText, dotted := strings.Cut(strings.TrimSpace(which), ".")
	section, err := strconv.Atoi(sectionText)
	if err != nil || section < 0 || strings.HasPrefix(sectionText, "+") {
		return 0, 0, false
	}
	if !dotted {
		return section, 0, true
	}
	number, err = strconv.Atoi(numberText)
	if err != nil || number < 1 || strings.HasPrefix(numberText, "+") {
		return 0, 0, false
	}
	return section, number, true
}

func editRulesFile(homePath, path string, edit func([]byte) ([]byte, bool, error)) (bool, error) {
	unlock, err := lockRulesFile(homePath)
	if err != nil {
		return false, err
	}
	defer unlock()
	current, mode, err := readRulesFile(path)
	if err != nil {
		return false, err
	}
	if mode&0o200 == 0 {
		return false, fmt.Errorf("%s is read-only, so it was left as it is; the person made it so, and only they edit it", path)
	}
	next, found, err := edit(current)
	if err != nil {
		return false, err
	}
	return found, writeRulesFile(path, next, mode, func() error {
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
	return func() {
		_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
		_ = file.Close()
	}, nil
}

func splitRulesArgs(args []string) (flagArgs, positional []string) {
	takesValue := map[string]bool{"--home": true, "-home": true, "--section": true, "-section": true}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--":
			return flagArgs, append(positional, args[i+1:]...)
		case !strings.HasPrefix(arg, "-") || arg == "-" || strings.HasPrefix(arg, "- "):
			positional = append(positional, arg)
		default:
			flagArgs = append(flagArgs, arg)
			if takesValue[arg] && i+1 < len(args) {
				i++
				flagArgs = append(flagArgs, args[i])
			}
		}
	}
	return flagArgs, positional
}

func printRulesQuestions(w io.Writer) {
	fmt.Fprintf(w, "Five questions that fill the rules file (%s in the Compound home). Ask them one at a time and wait for each answer.\n", OperatorModelPath)
	fmt.Fprintln(w, "Turn each answer into one or two short rules a stranger could follow, show them to the person, and save only after their yes:")
	fmt.Fprintln(w, "  compound rules set --section <number> --stdin       (replaces the section with the lines on standard input)")
	fmt.Fprintln(w, "  compound rules add --section <number> \"<one line>\"  (adds one line at the end of the section)")
	fmt.Fprintln(w, "The examples show the form only; they are not the person's rules.")
	for i, s := range rulesSections {
		fmt.Fprintf(w, "\n%d. %s: %q\n", i+1, s.Name, s.Question)
		for _, example := range s.Examples {
			fmt.Fprintf(w, "   for example: %s\n", example)
		}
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

func ReplaceRulesSection(current []byte, name, body string) ([]byte, bool, error) {
	return editRulesSection(current, name, body, false)
}

func AddRulesLine(current []byte, name, line string) ([]byte, bool, error) {
	return editRulesSection(current, name, line, true)
}

func editRulesSection(current []byte, name, body string, add bool) ([]byte, bool, error) {
	text := string(current)
	headings, err := scanRulesHeadings(text)
	if err != nil {
		return nil, false, err
	}
	start, end, found, err := findRulesSection(text, headings, name)
	if err != nil {
		return nil, false, err
	}
	eol := rulesLineEnding(text)
	body = strings.ReplaceAll(body, "\n", eol)
	var b strings.Builder
	var kept []rulesHeading
	switch {
	case !found:
		kept = headings
		b.WriteString(text)
		if text != "" && !strings.HasSuffix(text, "\n") {
			b.WriteString(eol)
		}
		if text != "" {
			b.WriteString(eol)
		}
		b.WriteString("## " + name + eol + body + eol)
	case add:
		kept = headings
		at := start
		if last := strings.TrimRight(text[start:end], " \t\r\n"); last != "" {
			at = start + len(last)
			if nl := strings.IndexByte(text[at:end], '\n'); nl >= 0 {
				at += nl + 1
			} else {
				at = end
			}
		}
		b.WriteString(text[:at])
		if at > 0 && text[at-1] != '\n' {
			b.WriteString(eol)
		}
		b.WriteString(body + eol)
		b.WriteString(text[at:])
	default:
		for _, h := range headings {
			if h.start < start || h.start >= end {
				kept = append(kept, h)
			}
		}
		b.WriteString(text[:start])
		if start > 0 && text[start-1] != '\n' {
			b.WriteString(eol)
		}
		b.WriteString(body + eol)
		if end < len(text) {
			b.WriteString(eol)
		}
		b.WriteString(text[end:])
	}
	want := headingTitles(kept)
	if !found {
		want = append(want, "2 "+name)
	}
	out := b.String()
	after, err := scanRulesHeadings(out)
	if err != nil || strings.Join(headingTitles(after), "\n") != strings.Join(want, "\n") {
		return nil, false, errors.New("the new text would change the file's headings (an open code block, or an underlined heading, in the text?); nothing was saved")
	}
	if add && !found && !strings.HasPrefix(out, text) || add && found && (len(out) != len(text)+len(body)+len(eol) && len(out) != len(text)+len(body)+2*len(eol)) {
		return nil, false, errors.New("adding the line would change other text; nothing was saved")
	}
	return []byte(out), found, nil
}

func rulesLineEnding(text string) string {
	if crlf := strings.Count(text, "\r\n"); crlf > 0 && crlf == strings.Count(text, "\n") {
		return "\r\n"
	}
	return "\n"
}

type rulesHeading struct {
	level      int
	title      string
	start, end int
}

func headingTitles(headings []rulesHeading) []string {
	out := make([]string, 0, len(headings))
	for _, h := range headings {
		out = append(out, strconv.Itoa(h.level)+" "+h.title)
	}
	return out
}

func errRulesUnclear(why string) error {
	return fmt.Errorf("the rules file's sections cannot be told apart with certainty (%s); edit it by hand, or ask the person to", why)
}

func scanRulesHeadings(text string) ([]rulesHeading, error) {
	var headings []rulesHeading
	fence, fenceLen := byte(0), 0
	inComment, previousText := false, false
	htmlEnd, htmlUntilBlank := "", false
	hiddenStart, hidden := 0, false
	hide := func(line string) {
		if rest := strings.TrimLeft(line, " "); len(line)-len(rest) <= 3 && rulesHeadingLevel(rest) > 0 {
			hidden = true
		}
	}
	closeHidden := func() {
		if hidden {
			headings = append(headings, rulesHeading{level: 0, title: "text that looks like a heading", start: hiddenStart, end: hiddenStart})
		}
		hidden = false
	}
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
			hide(line)
			if inComment = commentOpenAfter(line, true); !inComment {
				closeHidden()
			}
			previousText = false
			continue
		case htmlEnd != "":
			hide(line)
			if strings.Contains(strings.ToLower(line), htmlEnd) {
				htmlEnd = ""
				closeHidden()
			}
			previousText = false
			continue
		case htmlUntilBlank:
			if blank {
				htmlUntilBlank = false
				closeHidden()
			} else {
				hide(line)
			}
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
			inComment, previousText = commentOpenAfter(rest, false), false
			hiddenStart = start
			continue
		}
		if end, untilBlank := htmlBlockStart(rest, previousText); end != "" || untilBlank {
			hiddenStart, previousText = start, false
			if end != "" && !strings.Contains(strings.ToLower(rest[1:]), end) {
				htmlEnd = end
			}
			htmlUntilBlank = untilBlank
			continue
		}
		if level := rulesHeadingLevel(rest); level > 0 {
			headings = append(headings, rulesHeading{level: level, title: atxHeadingTitle(rest[level:]), start: start, end: lineEnd})
			if inComment = commentOpenAfter(rest, false); inComment {
				hiddenStart = lineEnd
			}
			previousText = false
			continue
		}
		if previousText && isSetextUnderline(rest) {
			return nil, errRulesUnclear("an underlined heading")
		}
		if inComment = commentOpenAfter(rest, false); inComment {
			hiddenStart = start
		}
		previousText = !blank
	}
	if fence != 0 {
		return nil, errRulesUnclear("a code block that is never closed")
	}
	if inComment {
		return nil, errRulesUnclear("a comment that is never closed")
	}
	if htmlEnd != "" {
		return nil, errRulesUnclear("an HTML block that is never closed")
	}
	closeHidden()
	return headings, nil
}

func commentOpenAfter(line string, open bool) bool {
	for {
		marker := "<!--"
		if open {
			marker = "-->"
		}
		at := strings.Index(line, marker)
		if at < 0 {
			return open
		}
		line, open = line[at+len(marker):], !open
	}
}

var (
	htmlRawBlock    = regexp.MustCompile(`(?i)^<(pre|script|style|textarea)(?:[ \t>]|$)`)
	htmlBlockTag    = regexp.MustCompile(`(?i)^</?(address|article|aside|base|basefont|blockquote|body|caption|center|col|colgroup|dd|details|dialog|dir|div|dl|dt|fieldset|figcaption|figure|footer|form|frame|frameset|h[1-6]|head|header|hr|html|iframe|legend|li|link|main|menu|menuitem|nav|noframes|ol|optgroup|option|p|param|search|section|summary|table|tbody|td|tfoot|th|thead|title|tr|track|ul)(?:[ \t>]|/>|$)`)
	htmlLoneTag     = regexp.MustCompile(`^(?:<[A-Za-z][A-Za-z0-9-]*(?:[ \t][^<>]*)?/?>|</[A-Za-z][A-Za-z0-9-]*[ \t]*>)[ \t]*$`)
	htmlDeclaration = regexp.MustCompile(`^<![A-Za-z]`)
)

func htmlBlockStart(rest string, previousText bool) (end string, untilBlank bool) {
	switch {
	case !strings.HasPrefix(rest, "<"):
		return "", false
	case htmlRawBlock.MatchString(rest):
		return "</" + strings.ToLower(htmlRawBlock.FindStringSubmatch(rest)[1]) + ">", false
	case strings.HasPrefix(rest, "<?"):
		return "?>", false
	case strings.HasPrefix(rest, "<![CDATA["):
		return "]]>", false
	case htmlDeclaration.MatchString(rest):
		return ">", false
	case htmlBlockTag.MatchString(rest):
		return "", true
	case !previousText && htmlLoneTag.MatchString(rest):
		return "", true
	}
	return "", false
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
		if h.level == 2 && strings.EqualFold(strings.TrimSpace(strings.TrimRight(h.title, ":")), name) {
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
