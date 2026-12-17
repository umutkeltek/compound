package machine

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"compound/internal/home"
)

const (
	ExitAdmitted = 0
	ExitWait     = 75
	ExitUsage    = 2
	ExitError    = 1
)

const usage = `usage:
  compound machine status [--json] [--home P]
      what the machine is doing, whether it has room, and what Compound did about it
  compound machine admit --kind simulator|build|go-test|agent|browser|model|maintenance --holder NAME [--device UDID] [--wait DUR] [--json] [--home P] [-- COMMAND ARGS...]
      ask before starting heavy work; exit 0 = start now, 75 = wait (retry_after_seconds says how long)
      with -- COMMAND the command runs only when admitted and its exit code is returned; a wait exits 75 and runs nothing.
      Use this instead of "admit ... | tail -1 && COMMAND": a pipe returns tail's exit 0 even when admit says wait.
  compound machine contain [--apply --work WORK_ID] [--quiet] [--json] [--home P]
      plan reversible containment steps; --apply runs them, each with an ActionIntent, PolicyDecision and Receipt`

func Run(args []string) {
	os.Exit(run(args, os.Stdout, os.Stderr))
}

var newService = NewService

var execProcess = syscall.Exec

func splitCommand(args []string) ([]string, []string) {
	for i, a := range args {
		if a == "--" {
			return args[:i], args[i+1:]
		}
	}
	return args, nil
}

func execAdmitted(command []string, stderr io.Writer) int {
	path, err := exec.LookPath(command[0])
	if err != nil {
		fmt.Fprintln(stderr, "machine admit:", err)
		return 127
	}
	if err := execProcess(path, command, os.Environ()); err != nil {
		fmt.Fprintln(stderr, "machine admit:", err)
		return ExitError
	}
	return ExitAdmitted
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintln(stdout, usage)
		return ExitUsage
	}
	args, command := splitCommand(args)
	fs := flag.NewFlagSet("machine "+args[0], flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "print JSON")
	homeFlag := fs.String("home", "", "COMPOUND_HOME")
	kind := fs.String("kind", "", "kind of work")
	holder := fs.String("holder", "", "who asks")
	device := fs.String("device", "", "simulator UDID the job will use")
	wait := fs.Duration("wait", 0, "keep asking for up to this long")
	apply := fs.Bool("apply", false, "run the planned steps")
	quiet := fs.Bool("quiet", false, "print only when a step was planned or an incident closed")
	workID := fs.String("work", "", "work item the containment steps are recorded against")
	if err := fs.Parse(args[1:]); err != nil {
		return ExitUsage
	}
	if repeated := repeatedValueFlag(fs, args[1:]); repeated != "" {
		fmt.Fprintf(stderr, "machine %s: -%s given more than once; pass it once\n%s\n", args[0], repeated, usage)
		return ExitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "machine %s: unexpected argument %q; put a command after --\n", args[0], fs.Arg(0))
		return ExitUsage
	}
	if len(command) > 0 && (args[0] != "admit" || *kind == "go-test") {
		fmt.Fprintf(stderr, "machine %s: -- COMMAND is only for admit kinds that run here; go-test answers where to run instead\n", args[0])
		return ExitUsage
	}
	if args[0] == "admit" && command != nil && len(command) == 0 {
		fmt.Fprintln(stderr, "machine admit: -- needs a command after it")
		return ExitUsage
	}
	homePath, err := home.Resolve(*homeFlag)
	if err != nil {
		fmt.Fprintln(stderr, "machine:", err)
		return ExitError
	}
	svc, err := newService(homePath)
	if err != nil {
		fmt.Fprintln(stderr, "machine:", err)
		return ExitError
	}
	ctx := context.Background()
	switch args[0] {
	case "status":
		s, r, st, err := svc.Observe(ctx)
		if err != nil {
			fmt.Fprintln(stderr, "machine:", err)
			return ExitError
		}
		fleet := readFleet(homePath, svc.now())
		actions := tailJSONL[Outcome](filepath.Join(Dir(homePath), "actions.ndjson"), 8)
		if *asJSON {
			return printJSON(stdout, map[string]any{"state": st, "reading": r, "sample": s, "recent_actions": actions, "fleet": fleet})
		}
		fmt.Fprint(stdout, StatusText(s, r, st, svc.Limits, actions, time.Now()), fleet.Text())
		return 0
	case "admit":
		if strings.TrimSpace(*holder) == "" || strings.TrimSpace(*kind) == "" {
			fmt.Fprintln(stderr, "machine admit: --kind and --holder are required")
			return ExitUsage
		}
		d, err := svc.Admit(ctx, *kind, *holder, *device, *wait)
		if err != nil {
			fmt.Fprintln(stderr, "machine admit:", err)
			if !validKind(*kind) {
				return ExitUsage
			}
			return ExitError
		}
		if *asJSON {
			printJSON(stdout, d)
		} else if d.Command != "" {
			fmt.Fprintf(stdout, "run on %s: %q \"$PWD\"\n", d.Target, d.Command)
		} else if d.Admit {
			fmt.Fprintf(stdout, "start: %s\n", d.Why)
		} else {
			fmt.Fprintf(stdout, "wait %ds: %s\n", d.RetryAfterSeconds, d.Why)
		}
		if !d.Admit {
			return ExitWait
		}
		if len(command) > 0 {
			return execAdmitted(command, stderr)
		}
		return ExitAdmitted
	case "contain":
		if *apply && strings.TrimSpace(*workID) == "" {
			fmt.Fprintln(stderr, "machine contain: --apply needs --work WORK_ID")
			return ExitUsage
		}
		report, err := svc.Contain(ctx, *apply, *workID)
		if report.FleetError != "" {
			fmt.Fprintln(stderr, "fleet:", report.FleetError)
		}
		switch {
		case *quiet && len(report.Steps) == 0 && report.Closed == nil:
		case *asJSON:
			printJSON(stdout, report)
		default:
			fmt.Fprintf(stdout, "== %s\n%s", time.Now().Format("2006-01-02 15:04:05"), ContainText(report))
		}
		if err != nil {
			fmt.Fprintln(stderr, "machine contain:", err)
			return ExitError
		}
		for _, o := range report.Outcomes {
			if o.Result == "failed" {
				return ExitError
			}
		}
		return 0
	}
	fmt.Fprintln(stderr, usage)
	return ExitUsage
}

func printJSON(w io.Writer, v any) int {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return ExitError
	}
	return 0
}

func tailJSONL[T any](path string, n int) []T {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var lines []string
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
		if len(lines) > n {
			lines = lines[1:]
		}
	}
	var out []T
	for i := len(lines) - 1; i >= 0; i-- {
		var v T
		if json.Unmarshal([]byte(lines[i]), &v) == nil {
			out = append(out, v)
		}
	}
	return out
}

func StatusText(s Sample, r Reading, st State, l Limits, actions []Outcome, now time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Machine: %s (for %d check(s), since %s)\n", st.Level, st.Streak, clock(st.Since, "15:04"))
	if st.Level == LevelRecovering {
		fmt.Fprintf(&b, "  It was overloaded at %s; heavy work restarts one at a time until %d minutes pass without overload.\n",
			clock(st.LastOverloadedAt, "15:04"), l.CooldownMinutes)
	}
	if reasons := r.Reasons(); len(reasons) > 0 {
		b.WriteString("Why:\n")
		for _, reason := range reasons {
			fmt.Fprintf(&b, "  - %s\n", reason)
		}
	}
	simLimit, buildLimit := l.MaxSimulators, l.MaxBuilds
	if st.Level != LevelOK {
		simLimit, buildLimit = 1, 1
	}
	fmt.Fprintf(&b, "Simulators: %d running (room for %d now)\n", len(s.Simulators), simLimit)
	for _, sim := range s.Simulators {
		who := "no job holds or drives it"
		if sim.Held() {
			who = "held by " + sim.Holder
		} else if sim.Driven() {
			who = "driven by " + strings.Join(sim.Drivers, ", ")
		} else if since, ok := st.Undriven[sim.UDID]; ok {
			who += fmt.Sprintf(" (idle %s)", now.Sub(since).Round(time.Minute))
		}
		up := "?"
		if sim.BootedSeconds >= 0 {
			up = age(sim.BootedSeconds)
		}
		fmt.Fprintf(&b, "  - %s  up %s  %s\n", sim.Name, up, who)
	}
	fmt.Fprintf(&b, "Builds: %d running (room for %d now)\n", s.Builds, buildLimit)
	fmt.Fprintf(&b, "Memory: %d%% free, %.1f GB wired, %.1f GB swap, swapping %.1f MB/s; internal disk %.1f GB free; load %.0f/%.0f/%.0f on %d cores\n",
		s.FreePercent, gb(float64(s.WiredBytes)), gb(float64(s.SwapUsedBytes)), s.SwapOutBytesPerSecond/float64(1<<20),
		gb(float64(s.DataFreeBytes)), s.Load1, s.Load5, s.Load15, s.CPUs)
	for _, rule := range l.ServiceRestarts {
		size := "not measured"
		if bytes, ok := s.Footprints[rule.Name]; ok {
			size = fmt.Sprintf("%.1f GB", float64(bytes)/float64(gib))
		}
		last := "never restarted by Compound"
		if at, ok := st.Restarted[rule.Name]; ok {
			last = "last restart " + clock(at, "01-02 15:04")
		}
		fmt.Fprintf(&b, "Service watch: %s holds %s; restart above %.0f GB after %d min without input", rule.Name, size, rule.MaxGB, rule.QuietMinutes)
		if rule.UrgentGB > 0 {
			fmt.Fprintf(&b, ", at once above %.0f GB", rule.UrgentGB)
		}
		fmt.Fprintf(&b, "; %s\n", last)
	}
	if len(s.Slow)+len(s.Missing) > 0 {
		fmt.Fprintf(&b, "Probes: slow %v, missing %v\n", s.Slow, s.Missing)
	}
	if len(actions) > 0 {
		b.WriteString("Recent actions (newest first):\n")
		for _, a := range actions {
			fmt.Fprintf(&b, "  %s %s %s: %s; %s (receipt %s)\n", clock(a.At, "01-02 15:04"), a.Result, words(a.Step.Action), a.Step.Label, a.Step.Why, a.ReceiptID)
		}
	}
	if st.Incident != nil {
		fmt.Fprintf(&b, "Open incident: %s since %s, %d action(s), %d start(s) told to wait\n", st.Incident.ID, clock(st.Incident.StartedAt, "15:04"), len(st.Incident.Actions), st.Incident.Refusals)
	} else if st.ClosedIncident != nil {
		fmt.Fprintf(&b, "Last incident: %s, %s to %s, %d action(s)\n", st.ClosedIncident.ID, clock(st.ClosedIncident.StartedAt, "01-02 15:04"), clock(st.ClosedIncident.EndedAt, "15:04"), len(st.ClosedIncident.Actions))
	}
	return b.String()
}

func ContainText(rep ContainReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Machine: %s (for %d check(s))\n", rep.State.Level, rep.State.Streak)
	if len(rep.Steps) == 0 {
		b.WriteString("No containment step needed.\n")
	}
	for i, step := range rep.Steps {
		result := "planned (dry run)"
		if rep.Applied && i < len(rep.Outcomes) {
			result = rep.Outcomes[i].Result
			if rep.Outcomes[i].Error != "" {
				result += ": " + rep.Outcomes[i].Error
			}
		}
		fmt.Fprintf(&b, "- %s %s: %s [%s; undo: %s]\n", words(step.Action), step.Label, step.Why, result, step.Rollback)
	}
	for _, kept := range rep.HeldBack {
		fmt.Fprintf(&b, "- kept %s: a job holds it, so containment never stops it\n", kept)
	}
	if rep.Closed != nil {
		b.WriteString("\n" + IncidentStory(*rep.Closed))
	}
	return b.String()
}

func repeatedValueFlag(fs *flag.FlagSet, args []string) string {
	seen := map[string]bool{}
	for i := 0; i < len(args) && args[i] != "--" && strings.HasPrefix(args[i], "-"); i++ {
		name, _, inline := strings.Cut(strings.TrimLeft(args[i], "-"), "=")
		f := fs.Lookup(name)
		if f == nil {
			continue
		}
		if boolean, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && boolean.IsBoolFlag() {
			continue
		}
		if seen[name] {
			return "-" + name
		}
		seen[name] = true
		if !inline {
			i++
		}
	}
	return ""
}
