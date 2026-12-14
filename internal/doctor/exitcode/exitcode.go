package exitcode

import (
	"fmt"
	"io"
	"sort"
	"strings"
)

const (
	OK = 0

	ProblemFound = 1

	CouldNotRun = 2
)

type Doctor struct {
	Verb string

	Problems []string

	Warnings []string

	Note string
}

func (d Doctor) SortedProblems() []string {
	out := make([]string, len(d.Problems))
	copy(out, d.Problems)
	sort.Strings(out)
	return out
}

func (d Doctor) ProblemCount() int { return len(d.Problems) }

func (d Doctor) Exit() int {
	if d.ProblemCount() == 0 {
		return OK
	}
	return ProblemFound
}

func (d Doctor) FinalLine() string {
	hint := strings.TrimSpace(d.Note)
	if hint == "" {
		hint = "see lines above"
	}
	return fmt.Sprintf("%s: %d problem(s) found — %s", d.Verb, d.ProblemCount(), hint)
}

func (d Doctor) ExitWith(w io.Writer) int {
	if w == nil {
		w = io.Discard
	}
	if len(d.Problems) > 0 {
		fmt.Fprintln(w, "problems:")
		for _, line := range d.SortedProblems() {
			fmt.Fprintf(w, "  - %s\n", line)
		}
	}
	if len(d.Warnings) > 0 {
		fmt.Fprintln(w, "warnings:")
		for _, line := range d.SortedWarnings() {
			fmt.Fprintf(w, "  - %s\n", line)
		}
	}
	code := d.Exit()
	if code != OK {
		fmt.Fprintln(w, d.FinalLine())
	}
	return code
}

func (d Doctor) SortedWarnings() []string {
	out := make([]string, len(d.Warnings))
	copy(out, d.Warnings)
	sort.Strings(out)
	return out
}
