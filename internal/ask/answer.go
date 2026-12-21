package ask

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"compound/internal/contract"
	"compound/internal/policy"
)

// RunTimeout is how long ask lets a command run before it gives up and
// prints the command instead. A variable only so tests need not wait 10 s.
var RunTimeout = 10 * time.Second

// MaxAnswerBytes bounds the answer text ask prints.
const MaxAnswerBytes = 1500

// Status of an answer.
const (
	StatusAnswered = "answered" // the command ran and its output is the answer
	StatusCommand  = "command"  // the command is printed for the caller to run
	StatusMiss     = "miss"     // no entry cleared the threshold
	StatusRecalled = "recalled"
)

// Runner runs one command line. The default runs this same executable.
type Runner interface {
	Run(ctx context.Context, argv []string) (stdout, stderr []byte, exitCode int, err error)
}

// Admission tells how the command registry admits an exact command line.
type Admission func(argv []string) policy.FirstPartyCommandAdmission

// CatalogAdmission builds an Admission from the registry's catalog, reading
// the subcommand the way the shell monitor does: the first operand after the
// command that is not a flag.
func CatalogAdmission(c policy.FirstPartyCommandCatalog) Admission {
	return func(argv []string) policy.FirstPartyCommandAdmission {
		if len(argv) < 2 || argv[0] != "compound" {
			return policy.FirstPartyCommandHold
		}
		rest := argv[2:]
		sub := ""
		for _, a := range rest {
			if a != "" && !strings.HasPrefix(a, "-") {
				sub = a
				break
			}
		}
		admission, ok := c.LookupSubcommandWithFlags(argv[1], sub, rest)
		if !ok {
			return policy.FirstPartyCommandHold
		}
		return admission
	}
}

// Options for one question.
type Options struct {
	Home      string
	Run       bool // false = never run, only print the command
	Admission Admission
	Runner    Runner
	Now       func() time.Time
	Harness   string
	Recall    func(question string) contract.QuestionRecall
}

// Answer is what ask prints.
type Answer struct {
	SchemaVersion string                   `json:"schema_version"`
	Question      string                   `json:"question"`
	Status        string                   `json:"status"`
	Entry         string                   `json:"entry,omitempty"`
	Summary       string                   `json:"summary,omitempty"`
	Command       string                   `json:"command,omitempty"`
	Ran           bool                     `json:"ran"`
	NotRunReason  string                   `json:"not_run_reason,omitempty"`
	ExitCode      *int                     `json:"exit_code,omitempty"`
	Text          string                   `json:"answer,omitempty"`
	Truncated     bool                     `json:"truncated,omitempty"`
	Focus         string                   `json:"focus,omitempty"`
	Fresh         Freshness                `json:"fresh"`
	Why           Match                    `json:"why"`
	MissLogged    string                   `json:"miss_logged,omitempty"`
	MissLogError  string                   `json:"miss_log_error,omitempty"`
	Recall        *contract.QuestionRecall `json:"recall,omitempty"`
	NameProblems  []string                 `json:"name_problems,omitempty"`
}

// Freshness says how current the answer is.
type Freshness struct {
	Text   string `json:"text"`
	At     string `json:"at,omitempty"`
	Source string `json:"source,omitempty"`
}

// AnswerSchemaVersion names the --json shape.
const AnswerSchemaVersion = "compound.ask.v0.1"

var safeSlotValue = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@-]*$`)

// Ask matches the question and answers it.
func Ask(c Catalog, m *Matcher, question string, opts Options) Answer {
	now := time.Now
	if opts.Now != nil {
		now = opts.Now
	}
	match := m.Match(question)
	ans := Answer{SchemaVersion: AnswerSchemaVersion, Question: question, Why: match}
	if !match.Hit() {
		ans.Status = StatusMiss
		ans.Fresh = Freshness{Text: "live at " + now().Format(time.RFC3339)}
		recall := opts.Recall
		if recall == nil && strings.TrimSpace(opts.Home) != "" {
			recall = func(q string) contract.QuestionRecall { return contract.RecallQuestion(opts.Home, q, now()) }
		}
		if recall != nil {
			if found := recall(question); !found.Empty() {
				ans.Status, ans.Recall = StatusRecalled, &found
				ans.Command = recallCommand(found, question)
			}
		}
		return ans
	}
	entry := c.Entries[match.Best.entryIndex]
	ans.Entry, ans.Summary = entry.ID, entry.Summary
	argv, filled := fillSlot(entry, match.Names)
	if !filled && entry.Unfilled != "" {
		argv = strings.Fields(entry.Unfilled)
	}
	ans.Command = strings.Join(argv, " ")
	ans.Status = StatusCommand
	ans.NotRunReason = runRefusal(entry, argv, filled, opts)
	if ans.NotRunReason == "" {
		ans.Ran = true
		ans.Status = StatusAnswered
		runner := opts.Runner
		if runner == nil {
			runner = selfRunner{}
		}
		ctx, cancel := context.WithTimeout(context.Background(), RunTimeout)
		stdout, stderr, code, err := runner.Run(ctx, argv)
		cancel()
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded):
			ans.Ran, ans.Status = false, StatusCommand
			ans.NotRunReason = fmt.Sprintf("it did not finish within %s; run it yourself", RunTimeout)
		case err != nil:
			ans.Ran, ans.Status = false, StatusCommand
			ans.NotRunReason = "could not start it: " + err.Error()
		default:
			ans.ExitCode = &code
			out := stdout
			if len(bytes.TrimSpace(out)) == 0 {
				out = stderr
			}
			if len(out) > MaxAnswerBytes {
				if focused, about, ok := focusLines(string(out), match.Names); ok {
					out, ans.Focus = []byte(focused), "lines naming "+about
				}
			}
			ans.Text, ans.Truncated = trimAnswer(out, MaxAnswerBytes)
		}
	}
	ans.Fresh = freshness(opts.Home, entry, ans.Ran, now())
	return ans
}

// runRefusal returns why the line must not run, or "" when it may. Every
// condition must hold: the caller allows running, the catalog marks the
// entry safe, the line is complete, and the registry itself admits the exact
// line as read-only. ask never runs itself.
func runRefusal(entry Entry, argv []string, filled bool, opts Options) string {
	switch {
	case !opts.Run:
		return "--run=false"
	case !entry.Run:
		if entry.Note != "" {
			return entry.Note
		}
		return "the catalog does not mark this command safe to run here"
	case !filled:
		return "the question names no " + strings.Trim(entry.slot(), "{}") + " the command needs"
	case len(argv) < 2 || argv[0] != "compound" || argv[1] != entry.Command || argv[1] == "ask":
		return "the line is not a compound command ask may run"
	case opts.Admission == nil:
		return "no command registry to check the line against"
	}
	if a := opts.Admission(argv); a != policy.FirstPartyCommandRead {
		return fmt.Sprintf("the command registry admits it as %q, not read-only", a)
	}
	return ""
}

// fillSlot puts the first fitting name into the line's slot. It reports false
// when the line has a slot and no name fits (the placeholder stays, as
// <product> or <machine>, so the printed line still reads right).
func fillSlot(entry Entry, names []FoundName) ([]string, bool) {
	argv := strings.Fields(entry.Line)
	slot := entry.slot()
	if slot == "" {
		return argv, true
	}
	value := ""
	for _, kind := range slotKinds[slot] {
		for _, n := range names {
			if n.Kind == kind && safeSlotValue.MatchString(n.ID) {
				value = n.ID
				break
			}
		}
		if value != "" {
			break
		}
	}
	filled := value != ""
	if !filled {
		value = "<" + strings.Trim(slot, "{}") + ">"
	}
	for i, a := range argv {
		if a == slot {
			argv[i] = value
		}
	}
	return argv, filled
}

// focusLines keeps, from a long answer, the lines that name a thing the
// question names (compared the way names are joined, so "gpu-box" and
// "gpu box" meet), each with the more-indented lines under it (a door and its
// "use:" line). ok is false when no line names it.
func focusLines(text string, names []FoundName) (string, string, bool) {
	var keys, about []string
	for _, n := range names {
		short := n.ID[strings.LastIndex(n.ID, ":")+1:]
		for _, k := range []string{n.ID, short, n.Spelled} {
			if k = squash(k); len(k) >= minNameLen {
				keys = append(keys, k)
			}
		}
		about = append(about, n.Spelled)
	}
	if len(keys) == 0 {
		return "", "", false
	}
	lines := strings.Split(text, "\n")
	var out []string
	for i := 0; i < len(lines); i++ {
		folded := squash(lines[i])
		hit := false
		for _, k := range keys {
			if strings.Contains(folded, k) {
				hit = true
				break
			}
		}
		if !hit {
			continue
		}
		out = append(out, lines[i])
		depth := indentOf(lines[i])
		for i+1 < len(lines) && strings.TrimSpace(lines[i+1]) != "" && indentOf(lines[i+1]) > depth {
			i++
			out = append(out, lines[i])
		}
	}
	if len(out) == 0 {
		return "", "", false
	}
	return strings.Join(out, "\n"), strings.Join(about, ", "), true
}

func indentOf(line string) int {
	return len(line) - len(strings.TrimLeft(line, " \t"))
}

// trimAnswer cuts output to at most max bytes at a line end, on a rune
// boundary, and says how much was left out.
func trimAnswer(out []byte, max int) (string, bool) {
	text := strings.TrimRight(string(out), "\n ")
	if len(text) <= max {
		return text, false
	}
	cut := text[:max]
	for !utf8.ValidString(cut) && len(cut) > 0 {
		cut = cut[:len(cut)-1]
	}
	if i := strings.LastIndex(cut, "\n"); i > max/2 {
		cut = cut[:i]
	}
	return cut + fmt.Sprintf("\n… (%d more bytes; run the command for all of it)", len(text)-len(cut)), true
}

// freshness reads the entry's data timestamp, or says the answer is live.
func freshness(homePath string, entry Entry, ran bool, now time.Time) Freshness {
	live := Freshness{Text: "live at " + now.Format(time.RFC3339)}
	if !ran {
		live.Text = "live: the command reads current state when run (asked at " + now.Format(time.RFC3339) + ")"
	}
	f := entry.Fresh
	if f.File == "" {
		return live
	}
	what := f.What
	if what == "" {
		what = "data"
	}
	if homePath == "" {
		return Freshness{Text: what + " age unknown (no home)", Source: f.File}
	}
	path := filepath.Join(homePath, filepath.FromSlash(f.File))
	var at time.Time
	if f.Key == "" {
		info, err := os.Stat(path)
		if err != nil {
			return Freshness{Text: what + " age unknown (" + f.File + " not readable)", Source: f.File}
		}
		at = info.ModTime().UTC()
	} else {
		value, err := jsonKey(path, f.Key)
		if err == nil {
			at, err = time.Parse(time.RFC3339, value)
		}
		if err != nil {
			return Freshness{Text: what + " age unknown (" + f.File + " " + f.Key + ": " + err.Error() + ")", Source: f.File + "#" + f.Key}
		}
		at = at.UTC()
	}
	source := f.File
	if f.Key != "" {
		source += "#" + f.Key
	}
	return Freshness{
		Text:   fmt.Sprintf("%s observed %s (%s ago)", what, at.Format(time.RFC3339), age(now.Sub(at))),
		At:     at.Format(time.RFC3339),
		Source: source,
	}
}

func age(d time.Duration) string {
	switch {
	case d < 0:
		return "0 min"
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%.1f h", d.Hours())
	default:
		return fmt.Sprintf("%.1f days", d.Hours()/24)
	}
}

// jsonKey reads a dotted key from a JSON object file.
func jsonKey(path, key string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var doc any
	if err := json.Unmarshal(data, &doc); err != nil {
		return "", err
	}
	for _, part := range strings.Split(key, ".") {
		obj, ok := doc.(map[string]any)
		if !ok {
			return "", fmt.Errorf("no key %q", key)
		}
		doc = obj[part]
	}
	s, ok := doc.(string)
	if !ok || s == "" {
		return "", fmt.Errorf("no key %q", key)
	}
	return s, nil
}

// selfRunner runs the line with this same executable, so the answer comes
// from the binary the caller asked.
type selfRunner struct{}

func (selfRunner) Run(ctx context.Context, argv []string) ([]byte, []byte, int, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, nil, 0, err
	}
	cmd := exec.CommandContext(ctx, exe, argv[1:]...)
	cmd.Stdin = nil
	cmd.WaitDelay = time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	if ctx.Err() != nil {
		return stdout.Bytes(), stderr.Bytes(), -1, ctx.Err()
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return stdout.Bytes(), stderr.Bytes(), exitErr.ExitCode(), nil
	}
	if err != nil {
		return stdout.Bytes(), stderr.Bytes(), -1, err
	}
	return stdout.Bytes(), stderr.Bytes(), 0, nil
}

func recallCommand(found contract.QuestionRecall, question string) string {
	if len(found.Products) > 0 {
		return "compound memory query " + strconvQuote(question)
	}
	if len(found.Knowledge) > 0 {
		return "compound finding recall --task " + strconvQuote(question)
	}
	for _, rule := range found.Rules {
		if rule.Address != "" {
			return "compound rules show " + rule.Address
		}
	}
	if len(found.Rules) > 0 {
		return "compound rules show"
	}
	if len(found.Notes) > 0 {
		return "compound memory tree find " + strconvQuote(question)
	}
	return "compound orient --task " + strconvQuote(question) + " --brief"
}

func strconvQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
