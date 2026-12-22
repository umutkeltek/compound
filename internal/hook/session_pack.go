package hook

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"compound/internal/capgraph"
	"compound/internal/contract"
	"compound/internal/hookplan"
	"compound/internal/tooltopology"
)

// SessionPackEnv overrides the session-start pack mode for one hook process:
// "full" builds and injects the ContextPack exactly as before, "minimal" serves
// only the law line, the door map and the pointer. Any other value (or none)
// leaves the harness default from hookplan.DefaultSessionPack. The hook process
// inherits the harness environment, so an A/B run sets it per arm.
const SessionPackEnv = "COMPOUND_SESSION_PACK"

// sessionOrientationOnDemand marks a session whose start served no ContextPack.
const sessionOrientationOnDemand = "on_demand"

const (
	// SessionStartMaxBytes is the hard ceiling on the session-start text, for
	// every harness. Claude Code keeps at most 10,000 bytes of a hook's text and
	// shows only a 2,000-byte preview of anything longer; no other served harness
	// documents a limit, so all get the same ceiling, with margin. It holds
	// whatever the size of the operator model and the door map.
	SessionStartMaxBytes = 9000
	// SessionStartPreviewBytes is the preview a harness keeps of an over-long
	// text. The ask-first line, the process line and the first rules sit inside it.
	SessionStartPreviewBytes = 2000
)

// sessionPackMode decides whether this session start builds the ContextPack.
//
// Only a live session start can be minimal: a fixture replay keeps the full pack,
// so recorded fixtures do not depend on the environment of the test process.
// Without an override, an enforced hook keeps full whatever its harness, because
// the enforced posture is the unattended one.
func sessionPackMode(fx Fixture) string {
	if !fx.Live {
		return hookplan.SessionPackFull
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv(SessionPackEnv))) {
	case hookplan.SessionPackFull:
		return hookplan.SessionPackFull
	case hookplan.SessionPackMinimal:
		return hookplan.SessionPackMinimal
	}
	if fx.Enforced {
		return hookplan.SessionPackFull
	}
	return hookplan.DefaultSessionPack(fx.Harness)
}

// sessionStartOnDemand is the minimal session start. The session is recorded as
// before (HookEvent with session id, harness and input hash; the session's
// orientation marker), but no ContextRequest, EffectiveContract or ContextPack is
// built, minted or injected. Measured use of the served pack over 76 sessions was
// almost all door lines, and the blind with-and-without run showed no quality
// gain, so the agent asks for the pack with `compound orient` when a task needs it.
func sessionStartOnDemand(name string, fx Fixture, deps Deps, now time.Time) (Result, error) {
	mode := hookRequestedMode(name, fx)
	ev := newCapabilityEvent(name, fx, fx.Harness, deps, contextHookInputHash(name, fx, mode), fx.AdapterSideEffects, now)
	if strings.TrimSpace(deps.HomePath) != "" {
		// NON-FATAL like the full path's marker: losing it only degrades the
		// per-prompt pointer to its "cannot tell" wording.
		_ = recordSessionOrientation(deps.HomePath, fx.SessionID, ev.Header.ID, sessionOrientationOnDemand, now)
	}
	return Result{
		Event:   ev,
		Summary: contract.TierZeroLawLine(fx.Cwd),
		// Order is the budget: a harness may keep only the first bytes of a long
		// hook output, so the one ask-first line and the operator's rules lead, then
		// the door map, then the laws (compact: orient serves their full text).
		ContextOutput:    composeSessionStart(fx, deps, now),
		SummaryInContext: true,
	}, nil
}

// onDemandPackPointer is the one "ask Compound first" line that replaces the
// pack body: the exact command that serves the pack for this harness and
// repository, then `compound ask`, which answers a plain question or names the
// command that does, and the door map. Every command named here exists today.
func onDemandPackPointer(fx Fixture) string {
	return sessionPointer(fx, "compound", true)
}

func sessionPointer(fx Fixture, program string, doors bool) string {
	harnessName, cwd := pointerHarnessAndCwd(fx)
	tail := "."
	if doors {
		tail = fmt.Sprintf(", `%s doors serve` before acting on the machine.", program)
	}
	return fmt.Sprintf("Context pack is on demand: run `%s orient --harness %s --cwd %s --task \"<task>\" --brief` before a non-trivial task. Ask Compound first, not memory: `%s ask \"<question>\"` answers or names the command that knows%s", program, harnessName, cwd, program, tail)
}

// processPointer is the one line that says defined processes exist and which
// command offers the one that covers a task.
func processPointer(fx Fixture) string {
	return processPointerFor(fx, "compound")
}

func processPointerFor(fx Fixture, program string) string {
	harnessName, _ := pointerHarnessAndCwd(fx)
	return fmt.Sprintf("Defined processes are capability nodes of kind `procedure`: `%s capability resolve --harness %s \"<task>\"` offers the one that covers a task.", program, harnessName)
}

// lawsPointer replaces the law line when the ceiling leaves no room for it.
func lawsPointer(fx Fixture, program string) string {
	harnessName, _ := pointerHarnessAndCwd(fx)
	return fmt.Sprintf("Tier-0 constitution laws are left out here to fit the session start; `%s orient --harness %s` as above, without `--brief`, prints them in full.", program, harnessName)
}

func pointerHarnessAndCwd(fx Fixture) (string, string) {
	harnessName := safeMD(fx.Harness)
	if harnessName == "" {
		harnessName = "<harness>"
	}
	cwd := pointerShellWord(safeMD(fx.Cwd))
	if cwd == "" {
		cwd = "<repository>"
	}
	return harnessName, cwd
}

// composeSessionStart lays the start text out within SessionStartMaxBytes in a
// fixed priority order, at runtime, from whatever the home holds. The head (the
// ask-first line and the process line) and the operator's rules always come
// first, so even a preview carries them. The door map's failing and human-only
// lines come next. Passing door recipes, the MCP, model and change lines and the
// long law line are shortened or dropped first, each replaced by one line naming
// the command that prints it in full.
func composeSessionStart(fx Fixture, deps Deps, now time.Time) string {
	laws := contract.TierZeroLawLineCompact(fx.Cwd)
	if !fx.Live || strings.TrimSpace(deps.HomePath) == "" {
		return capSessionStart(joinSessionStartParts(onDemandPackPointer(fx)+"\n"+processPointer(fx), laws))
	}
	program, callBy := sessionStartCall()
	doors := tooltopology.LoadSessionDoorMap(deps.HomePath, now, tooltopology.DefaultDoorMapTTL)
	head := sessionPointer(fx, program, doors.Full() != "")
	if callBy != "" && !fx.Enforced {
		head += "\n" + callBy
	}
	if line := sleepWaitLine(fx.Harness); line != "" {
		head += "\n" + line
	}
	if line := shellChainLine(fx.Harness); line != "" {
		head += "\n" + line
	}
	if line := backgroundWaitLine(); line != "" {
		head += "\n" + line
	}
	if capgraph.Exists(deps.HomePath) {
		head += "\n" + processPointerFor(fx, program)
	}
	if tree := memoryTreeAtStart(deps.HomePath, memoryTreeStartBudget, program); tree != "" {
		head += "\n" + tree
	}
	lawsShort := ""
	if laws != "" {
		lawsShort = lawsPointer(fx, program)
	}
	words := contract.RecentOperatorWords(deps.HomePath, now, contract.RecentOperatorWordsBudget)
	text := fitSessionStart(head, laws, lawsShort, doors, deps.HomePath, words, SessionStartMaxBytes)
	if fx.Enforced {
		return text
	}
	return appendHandoffParts(text, SessionStartMaxBytes, sessionStartHandoff(deps.HomePath, fx.Cwd, program), keepForNextTimeParts(fx, deps.HomePath, program)...)
}

var t3ThreadID = func() string { return os.Getenv("T3CODE_THREAD_ID") }

func backgroundWaitLine() string {
	if strings.TrimSpace(t3ThreadID()) == "" {
		return ""
	}
	return "In T3 a finished task needs no `t3_background_wait`. For running tasks pass a list: `{\"taskIds\": [\"<id>\"]}`."
}

const closingProbe = "a closing `ls`/`cat X 2>/dev/null` needs `|| true`."

func shellChainLine(harness string) string {
	if strings.HasPrefix(strings.TrimSpace(harness), "claude") {
		return ""
	}
	return "Shell chains: the last command sets the exit code, so " + closingProbe
}

func sleepWaitLine(harness string) string {
	if !strings.HasPrefix(strings.TrimSpace(harness), "claude") {
		return ""
	}
	return "Waits: a foreground `sleep` is blocked; loop on the condition (`until grep -q DONE out.log; do sleep 5; done`), long ones with `run_in_background: true`. A closing `ls`/`cat X 2>/dev/null` needs `|| true`."
}

func fullSessionStartOutput(fx Fixture, deps Deps, now time.Time, summary string) (string, bool) {
	text := sessionStartDoorMap(fx, deps, now)
	if !fx.Live || strings.TrimSpace(deps.HomePath) == "" {
		return text, false
	}
	program, callBy := sessionStartCall()
	limit := SessionStartMaxBytes - partBytes(len(strings.TrimSpace(summary))) - partBytes(len(callBy))
	if words := contract.RecentOperatorWords(deps.HomePath, now, min(contract.RecentOperatorWordsBudget, limit/3)); words != "" {
		doors := tooltopology.LoadSessionDoorMap(deps.HomePath, now, tooltopology.DefaultDoorMapTTL)
		text = fitSessionStart("", "", "", doors, deps.HomePath, words, limit)
	}
	if fx.Enforced {
		return text, false
	}
	text = appendHandoffParts(text, limit, sessionStartHandoff(deps.HomePath, fx.Cwd, program), keepForNextTimeParts(fx, deps.HomePath, program)...)
	if callBy == "" {
		return text, false
	}
	return joinSessionStartParts(callBy, summary, text), true
}

func appendHandoffParts(text string, limit int, handoff string, keeps ...string) string {
	tries := make([][]string, 0, 2*len(keeps)+1)
	for _, keep := range keeps {
		tries = append(tries, []string{handoff, keep})
	}
	tries = append(tries, []string{handoff})
	for _, keep := range keeps {
		tries = append(tries, []string{keep})
	}
	for _, extra := range tries {
		if more := joinSessionStartParts(append([]string{text}, extra...)...); more != text && len(more) <= limit {
			return more
		}
	}
	return text
}

func fitSessionStart(head, laws, lawsShort string, doors tooltopology.SessionDoorMap, homePath, words string, limit int) string {
	room := limit - partBytes(len(head)) - partBytes(len(words)) - partBytes(doors.Least()) - partBytes(len(lawsShort))
	if room < 1 {
		room = 1
	}
	fixed := joinSessionStartParts(head, tooltopology.ServeOperatorModelWithin(homePath, room), words)
	rest := limit - partBytes(len(fixed))
	fits := func(parts ...string) (string, bool) {
		text := joinSessionStartParts(append([]string{fixed}, parts...)...)
		return text, len(text) <= limit
	}
	full := doors.Full()
	if text, ok := fits(full, laws); ok {
		return text
	}
	if text, ok := fits(full, lawsShort); ok {
		return text
	}
	if door, complete := doors.Within(rest - partBytes(len(laws))); complete {
		if text, ok := fits(door, laws); ok {
			return text
		}
	}
	door, _ := doors.Within(rest - partBytes(len(lawsShort)))
	text, _ := fits(door, lawsShort)
	return capSessionStartWithin(text, limit)
}

// partBytes is what a part of n bytes adds to the text, its blank-line
// separator included.
func partBytes(n int) int {
	if n <= 0 {
		return 0
	}
	return n + 2
}

// capSessionStart is the backstop that makes the ceiling unconditional: it cuts
// on a rune boundary. Only a home whose first rule section alone is larger than
// the ceiling reaches it.
func capSessionStart(text string) string {
	return capSessionStartWithin(text, SessionStartMaxBytes)
}

func capSessionStartWithin(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}

// pointerShellWord single-quotes a path the agent will paste into a shell when it
// holds a character the shell would split or expand.
func pointerShellWord(s string) string {
	if s == "" || !strings.ContainsAny(s, " \t'\"$&;|<>()*?![]{}~#\\") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func joinSessionStartParts(parts ...string) string {
	kept := make([]string, 0, len(parts))
	for _, part := range parts {
		if part = strings.TrimSpace(part); part != "" {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, "\n\n")
}

const memoryTreeStartBudget = 1500 * time.Millisecond

func memoryTreeAtStart(homePath string, budget time.Duration, program string) string {
	type built struct {
		report contract.MemoryTreeReport
		err    error
	}
	done := make(chan built, 1)
	go func() {
		r, err := contract.BuildMemoryTree(homePath, contract.MemoryTreeOptions{Write: true})
		done <- built{r, err}
	}()
	select {
	case b := <-done:
		if b.err != nil || !b.report.Enabled || len(b.report.Roots) == 0 {
			return ""
		}
		return fmt.Sprintf("Memory is one tree: `%s` (%d branches, %d notes). Search with `%s memory tree find <words>`.",
			pointerShellWord(safeMD(b.report.Roots[0])), b.report.Branches, b.report.Notes, program)
	case <-time.After(budget):
		return ""
	}
}

var runningProgram = os.Executable

func sessionStartProgram() string {
	program, _ := sessionStartCall()
	return program
}

func sessionStartCall() (string, string) {
	exe, err := runningProgram()
	if err != nil || filepath.Base(exe) != "compound" || strings.ContainsRune(exe, '`') || strings.IndexFunc(exe, unicode.IsControl) >= 0 {
		return "compound", ""
	}
	full := pointerShellWord(exe)
	onPath, err := exec.LookPath("compound")
	if err != nil {
		return full, "Run Compound by its full path, `" + full + "`; the bare name `compound` is not on the search path here."
	}
	if sameProgramFile(onPath, exe) {
		return "compound", ""
	}
	return full, "Run Compound by its full path, `" + full + "`; the bare name `compound` runs another copy here."
}

func sameProgramFile(a, b string) bool {
	ai, errA := os.Stat(a)
	bi, errB := os.Stat(b)
	if errA != nil || errB != nil {
		return true
	}
	return os.SameFile(ai, bi)
}
