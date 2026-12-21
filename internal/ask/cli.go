package ask

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"compound/internal/contract"
	"compound/internal/home"
	"compound/internal/policy"
)

// Usage is the command's one-screen help.
const Usage = `usage: compound ask "<plain question>" [--json] [--run=false]
       compound ask --list [--json]
Answers a plain question with the Compound command that holds the answer.
It runs that command only when the command registry admits it as read-only
and it is quick; otherwise it prints the command to run. Every answer ends
with a command: line and a fresh: line. A question no entry answers is
answered from his rules, notes and words when they match it (the recall
orient uses); otherwise it is logged to
$COMPOUND_HOME/observed/ask-misses.ndjson (exit 1).`

// Run is the CLI face: `compound ask ...`. registry is the command registry's
// admission catalog; ask runs nothing it does not admit as read-only.
func Run(args []string, registry policy.FirstPartyCommandCatalog) {
	os.Exit(Main(args, os.Stdout, os.Stderr, Options{Admission: CatalogAdmission(registry), Run: true, Harness: DetectHarness()}))
}

// Main is Run without the exit, for tests: it returns the exit code (0
// answered or command printed, 1 miss, 2 usage).
func Main(args []string, stdout, stderr io.Writer, opts Options) int {
	jsonOut, list := false, false
	var words []string
	for _, a := range args {
		switch {
		case a == "--json":
			jsonOut = true
		case a == "--list":
			list = true
		case a == "--run=false" || a == "--no-run":
			opts.Run = false
		case a == "--run=true" || a == "--run":
			opts.Run = true
		case a == "-h" || a == "--help":
			fmt.Fprintln(stdout, Usage)
			return 0
		case strings.HasPrefix(a, "--"):
			fmt.Fprintf(stderr, "ask: unknown flag %q\n%s\n", a, Usage)
			return 2
		default:
			words = append(words, a)
		}
	}
	c, err := LoadCatalog()
	if err != nil {
		fmt.Fprintln(stderr, "ask:", err)
		return 1
	}
	if list {
		if len(words) > 0 {
			fmt.Fprintln(stderr, Usage)
			return 2
		}
		return printList(c, stdout, jsonOut)
	}
	question := strings.TrimSpace(strings.Join(words, " "))
	if question == "" {
		fmt.Fprintln(stderr, Usage)
		return 2
	}
	if opts.Home == "" {
		if h, err := home.Resolve(""); err == nil {
			opts.Home = h
		}
	}
	now := time.Now
	if opts.Now != nil {
		now = opts.Now
	}
	var names []Name
	var aliases []PrivateAlias
	var problems []string
	if opts.Home != "" {
		// Private entries join the matcher here, after --list: they are
		// answered, never listed.
		var catalogProblems []string
		c, catalogProblems = WithHomeEntries(c, opts.Home)
		names, aliases, problems = HomeNames(opts.Home)
		problems = append(problems, catalogProblems...)
	} else {
		problems = append(problems, "no Compound home: private names not read")
	}
	m := NewMatcher(c, NewNameIndex(names), aliases)
	ans := Ask(c, m, question, opts)
	ans.NameProblems = problems
	code := 0
	if ans.Status == StatusMiss {
		code = 1
		path, err := LogMiss(opts.Home, c, ans, opts.Harness, now())
		if err != nil {
			ans.MissLogError = err.Error()
		} else {
			ans.MissLogged = path
		}
	}
	if jsonOut {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(ans)
		return code
	}
	printAnswer(c, ans, stdout)
	return code
}

func printAnswer(c Catalog, ans Answer, w io.Writer) {
	switch ans.Status {
	case StatusAnswered:
		if ans.Focus != "" {
			fmt.Fprintf(w, "(%s; run the command for all of it)\n", ans.Focus)
		}
		fmt.Fprintln(w, ans.Text)
		if ans.ExitCode != nil && *ans.ExitCode != 0 {
			fmt.Fprintf(w, "(the command exited %d)\n", *ans.ExitCode)
		}
	case StatusCommand:
		fmt.Fprintf(w, "answer: run `%s` — %s\n", ans.Command, ans.Summary)
		fmt.Fprintf(w, "(not run: %s)\n", ans.NotRunReason)
	case StatusRecalled:
		printRecall(*ans.Recall, w)
	case StatusMiss:
		if ans.MissLogError != "" {
			fmt.Fprintf(w, "no answer; the miss could not be logged: %s\n", ans.MissLogError)
		} else {
			fmt.Fprintln(w, "no answer; the miss is logged")
		}
		fmt.Fprintln(w, "nearest:")
		for _, s := range ans.Why.Top {
			if e, ok := c.Entry(s.ID); ok {
				fmt.Fprintf(w, "  %.2f  %s — %s\n", s.Score, e.DisplayLine(), e.Summary)
			}
		}
		fmt.Fprintln(w, "command: none")
		fmt.Fprintf(w, "fresh: %s\n", ans.Fresh.Text)
		return
	}
	fmt.Fprintf(w, "command: %s\n", ans.Command)
	fmt.Fprintf(w, "fresh: %s\n", ans.Fresh.Text)
}

func printList(c Catalog, w io.Writer, jsonOut bool) int {
	if jsonOut {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		_ = enc.Encode(c)
		return 0
	}
	byCommand := map[string][]Entry{}
	for _, e := range c.Entries {
		byCommand[e.Command] = append(byCommand[e.Command], e)
	}
	commands := make([]string, 0, len(byCommand))
	for k := range byCommand {
		commands = append(commands, k)
	}
	sort.Strings(commands)
	fmt.Fprintf(w, "# compound ask catalog: %d entries for %d commands\n", len(c.Entries), len(commands))
	for _, cmd := range commands {
		fmt.Fprintf(w, "\n%s\n", cmd)
		for _, e := range byCommand[cmd] {
			mark := "prints"
			if e.Run {
				mark = "runs"
			}
			fmt.Fprintf(w, "  %-28s %s  [%s]\n", e.ID, e.DisplayLine(), mark)
			fmt.Fprintf(w, "    %s; e.g. %q\n", e.Summary, e.Questions[0])
			if len(e.Also) > 0 {
				fmt.Fprintf(w, "    also: %s\n", strings.Join(e.Also, ", "))
			}
		}
	}
	return 0
}

const recallLineMax = 320

func printRecall(found contract.QuestionRecall, w io.Writer) {
	fmt.Fprintln(w, "Compound found these records. Check the source before acting.")
	for _, p := range found.Products {
		fmt.Fprintf(w, "- %s.%s = %s [%s, %s]\n", p.Entity, p.Predicate, clipLine(p.Value), p.ClaimID, p.ValidFrom)
	}
	for _, h := range found.Knowledge {
		fmt.Fprintln(w, "- "+h.Line)
	}
	for _, rule := range found.Rules {
		label := "rule"
		if rule.Address != "" {
			label += " " + rule.Address
		}
		part := ""
		if rule.Part {
			part = " (one part; `" + strings.TrimSpace("compound rules show "+rule.Address) + "` prints the whole rule)"
		}
		fmt.Fprintf(w, "- %s, %s: %s%s\n", label, rule.Heading, clipLine(rule.Text), part)
	}
	for _, note := range found.Notes {
		where := note.Title
		if note.Branch != "" {
			where = note.Branch + " › " + note.Topic + " › " + note.Title
		}
		if !note.Date.IsZero() {
			where += " (" + note.Date.Format("2006-01-02") + ")"
		}
		fmt.Fprintf(w, "- note: %s\n    %s\n    %s\n", where, clipLine(note.Line), note.Path)
	}
	for _, words := range found.Words {
		fmt.Fprintf(w, "- his words, %s (%s): %s\n", words.Day, words.Page, clipLine(words.Statement))
	}
}

func clipLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= recallLineMax {
		return s
	}
	cut := recallLineMax
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}
