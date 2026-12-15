package contract

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"compound/internal/mem"
)

const (
	noteValidityUsage       = "usage: compound memory note-validity <judge|show|mark|undo> (verdicts on whether a memory note is still true; see each verb's --help)"
	noteValidityJudgeUsage  = "usage: compound memory note-validity judge [--limit N] [--note PATH] [--older-than DAYS] [--ledger DIR] [--dry-run] [--json] (two judges from two companies; two sure, agreeing judges record replaced, partly or ended; two judges that both doubt the note record check; a judged verdict only marks the note in the brief)"
	noteValidityShowUsage   = "usage: compound memory note-validity show [--status current|replaced|partly|ended|check|unknown|changed] [--note PATH] [--ledger DIR] [--json]"
	noteValidityUndoUsage   = "usage: compound memory note-validity undo <note path> --by ACTOR --reason TEXT [--ledger DIR] (pins the note current until it changes)"
	MemoryChangesUsage      = "usage: compound memory changes --since <RFC3339|Nd|Nh> [--kinds notes,verdicts,facts] [--limit N] [--offset N] [--json] (read-only: corrections first, then new or changed notes)"
	memoryChangesLineMax    = 200
	memoryChangesPage       = 40
	memoryChangesPageMax    = 200
	memoryChangesClaimBytes = 1 << 20
)

type cliFlags struct {
	values map[string]string
	bools  map[string]bool
	pos    []string
}

func parseCLIFlags(args []string, valueFlags, boolFlags []string) (cliFlags, string) {
	out := cliFlags{values: map[string]string{}, bools: map[string]bool{}}
	isValue, isBool := map[string]bool{}, map[string]bool{}
	for _, f := range valueFlags {
		isValue[f] = true
	}
	for _, f := range boolFlags {
		isBool[f] = true
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		name, value, hasValue := strings.Cut(a, "=")
		switch {
		case isValue[name] && hasValue:
			out.values[name] = value
		case isValue[a]:
			if i+1 >= len(args) {
				return out, "flag " + a + " needs a value"
			}
			out.values[a] = args[i+1]
			i++
		case isBool[a]:
			out.bools[a] = true
		case strings.HasPrefix(a, "-") && a != "-":
			return out, "unknown flag " + a
		default:
			out.pos = append(out.pos, a)
		}
	}
	return out, ""
}

func cliHelp(args []string) bool {
	for _, a := range args {
		if a == "--help" || a == "-h" {
			return true
		}
	}
	return false
}

func RunMemoryValidityCLI(homePath string, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, noteValidityUsage)
		return 2
	}
	if args[0] == "changes" {
		return runMemoryChangesCLI(homePath, args[1:], time.Now(), stdout, stderr)
	}
	rest := args[1:]
	if len(rest) == 0 {
		fmt.Fprintln(stderr, noteValidityUsage)
		return 2
	}
	switch rest[0] {
	case "judge":
		return runNoteJudgeCLI(homePath, rest[1:], stdout, stderr)
	case "show":
		return runNoteShowCLI(homePath, rest[1:], stdout, stderr)
	case "undo":
		return runNoteUndoCLI(homePath, rest[1:], stdout, stderr)
	case "mark":
		return runNoteMarkCLI(homePath, rest[1:], stdout, stderr)
	case "--help", "-h":
		fmt.Fprintln(stdout, noteValidityUsage)
		return 0
	}
	if strings.HasPrefix(rest[0], "-") {
		fmt.Fprintln(stderr, "unknown flag "+rest[0])
	} else {
		fmt.Fprintln(stderr, "unknown verb "+rest[0])
	}
	fmt.Fprintln(stderr, noteValidityUsage)
	return 2
}

func cliRefuse(stderr io.Writer, problem, usage string) int {
	fmt.Fprintln(stderr, "error: "+problem)
	fmt.Fprintln(stderr, usage)
	return 2
}

func cliPositiveInt(value string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(value))
	return n, err == nil && n >= 0
}

func gitRepoRoot(dir string) string {
	for d := filepath.Clean(dir); ; d = filepath.Dir(d) {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return d
		}
		if parent := filepath.Dir(d); parent == d {
			return ""
		}
	}
}

func runNoteJudgeCLI(homePath string, args []string, stdout, stderr io.Writer) int {
	if cliHelp(args) {
		fmt.Fprintln(stdout, noteValidityJudgeUsage)
		return 0
	}
	f, problem := parseCLIFlags(args, []string{"--limit", "--note", "--older-than", "--ledger"}, []string{"--dry-run", "--json"})
	if problem == "" && len(f.pos) > 0 {
		problem = "unexpected argument " + f.pos[0]
	}
	opts := NoteValidityJudgeOptions{Home: homePath, DryRun: f.bools["--dry-run"], Note: f.values["--note"]}
	if v, ok := f.values["--limit"]; ok && problem == "" {
		n, valid := cliPositiveInt(v)
		if !valid {
			problem = "--limit needs a whole number"
		}
		opts.Limit = n
	}
	if v, ok := f.values["--older-than"]; ok && problem == "" {
		n, valid := cliPositiveInt(v)
		if !valid {
			problem = "--older-than needs a whole number of days"
		}
		opts.OlderThanDays = n
	}
	if problem != "" {
		return cliRefuse(stderr, problem, noteValidityJudgeUsage)
	}
	cfg, err := LoadMemoryNotesConfig(homePath)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	cwd, _ := os.Getwd()
	opts.Config, opts.Cwd, opts.RepoRoot = cfg, cwd, gitRepoRoot(cwd)
	if override := f.values["--ledger"]; override != "" {
		dir, err := NoteValidityLedgerDir(homePath, cfg.Validity, override)
		if err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 1
		}
		opts.LedgerDir = dir
	}
	report, runErr := RunNoteValidityJudge(context.Background(), opts)
	if f.bools["--json"] {
		raw, _ := json.MarshalIndent(report, "", "  ")
		fmt.Fprintln(stdout, string(raw))
	} else {
		printNoteJudgeReport(stdout, report, opts.DryRun)
	}
	if runErr != nil {
		fmt.Fprintln(stderr, "error:", runErr)
		return 1
	}
	return 0
}

func printNoteJudgeReport(w io.Writer, r NoteValidityRunReport, dryRun bool) {
	if dryRun {
		fmt.Fprintf(w, "would judge %d notes (of %d read, %d eligible; skipped %d unchanged, %d pinned, %d personal); nothing sent\n", len(r.Planned), r.Notes, r.Eligible, r.Unchanged, r.Pinned, r.Personal)
		for _, p := range r.Planned {
			fmt.Fprintln(w, "- "+p)
		}
	} else {
		fmt.Fprintf(w, "judged %d notes: %d current, %d replaced, %d partly, %d ended, %d unknown\n", r.Judged, r.Counts[NoteStatusCurrent], r.Counts[NoteStatusReplaced], r.Counts[NoteStatusPartly], r.Counts[NoteStatusEnded], r.Counts[NoteStatusUnknown])
		fmt.Fprintf(w, "read %d notes, %d eligible; skipped %d unchanged, %d pinned, %d personal; withheld %d notes and %d neighbours for secret-shaped text\n", r.Notes, r.Eligible, r.Unchanged, r.Pinned, r.Personal, r.Withheld, r.WithheldNeighbor)
		fmt.Fprintf(w, "requests %d (failed notes %d), tokens %d in / %d out, %.1fs\n", r.Requests, r.Failures, r.PromptTokens, r.CompletionTokens, r.Seconds)
	}
	fmt.Fprintln(w, "ledger "+r.Ledger)
	for i, p := range r.Problems {
		if i == 20 {
			fmt.Fprintf(w, "(+%d more problems)\n", len(r.Problems)-i)
			break
		}
		fmt.Fprintln(w, "problem: "+clipBytes(sanitizeBriefText(p), 300))
	}
}

type noteShowRow struct {
	Note        string             `json:"note"`
	Status      string             `json:"status"`
	NoteChanged bool               `json:"note_changed"`
	Record      NoteValidityRecord `json:"record"`
}

func runNoteShowCLI(homePath string, args []string, stdout, stderr io.Writer) int {
	if cliHelp(args) {
		fmt.Fprintln(stdout, noteValidityShowUsage)
		return 0
	}
	f, problem := parseCLIFlags(args, []string{"--status", "--note", "--ledger"}, []string{"--json"})
	if problem == "" && len(f.pos) > 0 {
		problem = "unexpected argument " + f.pos[0]
	}
	status := strings.TrimSpace(f.values["--status"])
	if problem == "" && status != "" && !validNoteStatus(status) && status != "changed" {
		problem = "--status must be current, replaced, partly, ended, unknown or changed"
	}
	if problem != "" {
		return cliRefuse(stderr, problem, noteValidityShowUsage)
	}
	cfg, err := LoadMemoryNotesConfig(homePath)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	dir, err := NoteValidityLedgerDir(homePath, cfg.Validity, f.values["--ledger"])
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	ledger, err := LoadNoteValidityLedger(dir)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	target := ""
	if n := strings.TrimSpace(f.values["--note"]); n != "" {
		if abs, err := filepath.Abs(n); err == nil {
			target = filepath.Clean(abs)
		}
	}
	view := newNoteValidityView(ledger)
	var rows []noteShowRow
	for _, note := range ledger.Notes() {
		if target != "" && note != target {
			continue
		}
		row := noteShowRow{Note: note}
		if rec, ok := view.verdict(note); ok {
			row.Status, row.Record = rec.Status, rec
		} else if rec, ok := ledger.Newest(note); ok {
			row.Status, row.Record, row.NoteChanged = "changed", rec, true
		}
		if status != "" && row.Status != status {
			continue
		}
		rows = append(rows, row)
	}
	if f.bools["--json"] {
		raw, _ := json.MarshalIndent(map[string]any{"ledger": dir, "notes": rows}, "", "  ")
		fmt.Fprintln(stdout, string(raw))
		return 0
	}
	if len(ledger.Records) == 0 {
		fmt.Fprintln(stdout, "No note verdicts in "+dir+".")
		return 0
	}
	fmt.Fprintf(stdout, "%d notes with verdicts in %s\n", len(rows), dir)
	for _, row := range rows {
		fmt.Fprintln(stdout, noteShowLine(row))
	}
	return 0
}

func noteShowLine(row noteShowRow) string {
	rec := row.Record
	line := row.Status + " " + filepath.Base(row.Note)
	switch {
	case row.NoteChanged:
		line += " (note changed since its last verdict, " + rec.Status + "; treated as current)"
	case rec.UndoOf != "":
		line += " (pinned: undid " + rec.UndoOf + " by " + rec.By + ": " + rec.Reason + ")"
	}
	if len(rec.ReplacedBy) > 0 && !row.NoteChanged {
		var names []string
		for _, p := range rec.ReplacedBy {
			names = append(names, filepath.Base(p))
		}
		line += " -> " + strings.Join(names, ", ")
	}
	if rec.Since != "" && !row.NoteChanged {
		line += " since " + rec.Since
	}
	if rec.NowTrue != "" && !row.NoteChanged {
		line += ": " + rec.NowTrue
	}
	if rec.Evidence.Skipped != "" {
		line += " [" + rec.Evidence.Skipped + "]"
	}
	return clipBytes(sanitizeBriefText(line+" ("+rec.ID+", "+rec.At+")"), 400)
}

func runNoteUndoCLI(homePath string, args []string, stdout, stderr io.Writer) int {
	undo, ledger, help, problem := parseNoteUndoArgs(args)
	if help {
		fmt.Fprintln(stdout, noteValidityUndoUsage)
		return 0
	}
	if problem != "" {
		return cliRefuse(stderr, problem, noteValidityUndoUsage)
	}
	rec, dir, err := UndoNoteVerdictInHome(homePath, ledger, undo.Note, undo.By, undo.Reason, time.Now())
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	fmt.Fprintf(stdout, "undid %s: %s is pinned current until it changes (record %s in %s)\n", rec.UndoOf, rec.Note, rec.ID, dir)
	return 0
}

type noteUndo struct {
	Note, By, Reason string
}

func parseNoteUndoArgs(args []string) (noteUndo, string, bool, string) {
	if cliHelp(args) {
		return noteUndo{}, "", true, ""
	}
	f, problem := parseCLIFlags(args, []string{"--by", "--reason", "--ledger"}, nil)
	switch {
	case problem != "":
	case len(f.pos) != 1:
		problem = "undo takes exactly one note path"
	case strings.TrimSpace(f.values["--by"]) == "" || strings.TrimSpace(f.values["--reason"]) == "":
		problem = "undo needs --by and --reason"
	}
	if problem != "" {
		return noteUndo{}, "", false, problem
	}
	return noteUndo{Note: f.pos[0], By: f.values["--by"], Reason: f.values["--reason"]}, f.values["--ledger"], false, ""
}

type MemoryChangeEvent struct {
	Kind       string `json:"kind"`
	Correction bool   `json:"correction"`
	At         string `json:"at"`
	Line       string `json:"line"`
	Ref        string `json:"ref"`
	at         time.Time
}

type MemoryChangesReport struct {
	Since      string              `json:"since"`
	Counts     map[string]int      `json:"counts"`
	Total      int                 `json:"total"`
	Offset     int                 `json:"offset"`
	Limit      int                 `json:"limit"`
	NextOffset int                 `json:"next_offset,omitempty"`
	Events     []MemoryChangeEvent `json:"events"`
	Notice     string              `json:"notice,omitempty"`
	Problems   []string            `json:"problems,omitempty"`
}

func parseChangesSince(value string, now time.Time) (time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, fmt.Errorf("--since is required")
	}
	if at, err := time.Parse(time.RFC3339, value); err == nil {
		return at, nil
	}
	unit := value[len(value)-1]
	n, err := strconv.Atoi(value[:len(value)-1])
	if err != nil || n < 0 || (unit != 'd' && unit != 'h') {
		return time.Time{}, fmt.Errorf("--since %q is not RFC3339, Nd or Nh", value)
	}
	if unit == 'd' {
		return now.Add(-time.Duration(n) * 24 * time.Hour), nil
	}
	return now.Add(-time.Duration(n) * time.Hour), nil
}

type MemoryChangesOptions struct {
	Since  time.Time
	Kinds  map[string]bool
	Limit  int
	Offset int
	Cwd    string
}

func MemoryChanges(homePath string, opts MemoryChangesOptions) (MemoryChangesReport, error) {
	report := MemoryChangesReport{Since: opts.Since.UTC().Format(time.RFC3339), Counts: map[string]int{}, Offset: opts.Offset, Limit: opts.Limit}
	if report.Limit <= 0 {
		report.Limit = memoryChangesPage
	}
	if report.Limit > memoryChangesPageMax {
		report.Limit = memoryChangesPageMax
	}
	cfg, err := LoadMemoryNotesConfig(homePath)
	if err != nil {
		return report, err
	}
	want := func(kind string) bool { return len(opts.Kinds) == 0 || opts.Kinds[kind] }
	var events []MemoryChangeEvent
	sources := 0
	if want("verdicts") {
		dir, err := NoteValidityLedgerDir(homePath, cfg.Validity, "")
		if err == nil {
			if _, statErr := os.Stat(dir); statErr == nil {
				sources++
			}
			ledger, err := LoadNoteValidityLedger(dir)
			if err != nil {
				report.Problems = append(report.Problems, "note verdicts unreadable: "+err.Error())
			}
			events = append(events, verdictChangeEvents(ledger, opts.Since)...)
		}
	}
	if want("facts") {
		facts, found, problem := factChangeEvents(homePath, opts.Since)
		if found {
			sources++
		}
		if problem != "" {
			report.Problems = append(report.Problems, problem)
		}
		events = append(events, facts...)
	}
	if want("notes") {
		dirs := briefNoteDirs(cfg, opts.Cwd)
		if len(dirs) > 0 {
			sources++
		}
		notes, problems := noteChangeEvents(dirs, opts.Since)
		report.Problems = append(report.Problems, problems...)
		events = append(events, notes...)
	}
	if sources == 0 {
		report.Notice = "No note verdict ledger, no memory facts and no note folders configured in this home; nothing to compare."
		return report, nil
	}
	sort.SliceStable(events, func(i, j int) bool {
		if events[i].Correction != events[j].Correction {
			return events[i].Correction
		}
		if !events[i].at.Equal(events[j].at) {
			return events[i].at.After(events[j].at)
		}
		return events[i].Ref < events[j].Ref
	})
	for _, e := range events {
		report.Counts[e.Kind]++
	}
	report.Total = len(events)
	if report.Offset > len(events) {
		report.Offset = len(events)
	}
	end := report.Offset + report.Limit
	if end > len(events) {
		end = len(events)
	}
	report.Events = events[report.Offset:end]
	if end < len(events) {
		report.NextOffset = end
	}
	return report, nil
}

func changeEvent(kind string, correction bool, at time.Time, line, ref string) MemoryChangeEvent {
	return MemoryChangeEvent{Kind: kind, Correction: correction, at: at, At: at.UTC().Format(time.RFC3339), Line: clipBytes(sanitizeBriefText(line), memoryChangesLineMax), Ref: ref}
}

func verdictChangeEvents(ledger *NoteValidityLedger, since time.Time) []MemoryChangeEvent {
	if ledger == nil {
		return nil
	}
	var out []MemoryChangeEvent
	for _, rec := range ledger.Records {
		at := rec.atTime()
		if at.Before(since) {
			continue
		}
		file := filepath.Base(rec.Note)
		switch {
		case rec.UndoOf != "":
			out = append(out, changeEvent("verdicts", true, at, "note verdict undone: "+file+" is current again ("+rec.By+": "+rec.Reason+")", rec.ID))
		case noteStatusCorrects(rec.Status) && !ledger.Undone(rec.ID):
			line := "note " + rec.Status + ": " + file
			if len(rec.ReplacedBy) > 0 {
				var names []string
				for _, p := range rec.ReplacedBy {
					names = append(names, filepath.Base(p))
				}
				line += " -> " + strings.Join(names, ", ")
			}
			if rec.Status == NoteStatusEnded && rec.EndedOn != "" {
				line += " ended " + rec.EndedOn
			} else if rec.Since != "" {
				line += " since " + rec.Since
			}
			if rec.NowTrue != "" {
				line += ": now " + rec.NowTrue
			}
			out = append(out, changeEvent("verdicts", true, at, line, rec.ID))
		}
	}
	return out
}

func factChangeEvents(homePath string, since time.Time) ([]MemoryChangeEvent, bool, string) {
	path := filepath.Join(homePath, "ledger", "claims.jsonl")
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, ""
		}
		return nil, false, "facts unreadable: " + err.Error()
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	var out []MemoryChangeEvent
	for {
		var row struct {
			ID         string `json:"id"`
			Entity     string `json:"entity"`
			Predicate  string `json:"predicate"`
			Object     string `json:"object"`
			ClaimType  string `json:"claim_type"`
			Supersedes string `json:"supersedes"`
			Visibility string `json:"visibility"`
			CreatedAt  string `json:"created_at"`
		}
		err := dec.Decode(&row)
		if err == io.EOF {
			break
		}
		if err != nil {
			return out, true, "facts partly unreadable: " + err.Error()
		}
		at, perr := time.Parse(time.RFC3339Nano, row.CreatedAt)
		if perr != nil || at.Before(since) || statusFactRow(row.ID, row.ClaimType) {
			continue
		}
		slot := row.Entity + "." + row.Predicate + " = " + row.Object
		switch {
		case row.Visibility == "retired":
			out = append(out, changeEvent("facts", true, at, "fact retired: "+slot, row.ID))
		case strings.TrimSpace(row.Supersedes) != "":
			out = append(out, changeEvent("facts", true, at, "fact replaced: "+slot+" (replaces "+row.Supersedes+")", row.ID))
		}
	}
	return out, true, ""
}

func statusFactRow(id, claimType string) bool {
	return mem.StatusNeverPromotes(id, claimType) != nil
}

func noteChangeEvents(dirs []string, since time.Time) ([]MemoryChangeEvent, []string) {
	var out []MemoryChangeEvent
	var problems []string
	seen := map[string]bool{}
	for _, dir := range dirs {
		dir = filepath.Clean(strings.TrimSpace(dir))
		if seen[dir] || !filepath.IsAbs(dir) {
			continue
		}
		seen[dir] = true
		entries, err := os.ReadDir(dir)
		if err != nil {
			problems = append(problems, "notes folder unreadable: "+err.Error())
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() || !strings.HasSuffix(name, ".md") || strings.EqualFold(name, "MEMORY.md") {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			path := filepath.Join(dir, name)
			h := readNoteHead(path)
			at := info.ModTime()
			datedRecent := !h.modified.IsZero() && h.modified.Add(24*time.Hour).After(since)
			if at.Before(since) && !datedRecent {
				continue
			}
			if datedRecent && h.modified.After(at) {
				at = h.modified
			}
			line := "note: " + name
			if !h.modified.IsZero() {
				line += " (" + h.modified.Format(noteValidityDateLayout) + ")"
			}
			if h.description != "" {
				line += ": " + h.description
			}
			out = append(out, changeEvent("notes", false, at, line, path))
		}
	}
	return out, problems
}

func runMemoryChangesCLI(homePath string, args []string, now time.Time, stdout, stderr io.Writer) int {
	if cliHelp(args) {
		fmt.Fprintln(stdout, MemoryChangesUsage)
		return 0
	}
	f, problem := parseCLIFlags(args, []string{"--since", "--kinds", "--limit", "--offset"}, []string{"--json"})
	if problem == "" && len(f.pos) > 0 {
		problem = "unexpected argument " + f.pos[0]
	}
	opts := MemoryChangesOptions{Kinds: map[string]bool{}}
	if problem == "" {
		since, err := parseChangesSince(f.values["--since"], now)
		if err != nil {
			problem = err.Error()
		}
		opts.Since = since
	}
	if v := strings.TrimSpace(f.values["--kinds"]); v != "" && problem == "" {
		for _, k := range strings.Split(v, ",") {
			k = strings.TrimSpace(k)
			if k != "notes" && k != "verdicts" && k != "facts" {
				problem = "--kinds takes notes, verdicts and facts, not " + k
				break
			}
			opts.Kinds[k] = true
		}
	}
	for _, flag := range []string{"--limit", "--offset"} {
		if v, ok := f.values[flag]; ok && problem == "" {
			n, valid := cliPositiveInt(v)
			if !valid {
				problem = flag + " needs a whole number"
			}
			if flag == "--limit" {
				opts.Limit = n
			} else {
				opts.Offset = n
			}
		}
	}
	if problem != "" {
		return cliRefuse(stderr, problem, MemoryChangesUsage)
	}
	opts.Cwd, _ = os.Getwd()
	report, err := MemoryChanges(homePath, opts)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	if f.bools["--json"] {
		raw, _ := json.MarshalIndent(report, "", "  ")
		fmt.Fprintln(stdout, string(raw))
		return 0
	}
	if report.Notice != "" {
		fmt.Fprintln(stdout, report.Notice)
		return 0
	}
	fmt.Fprintf(stdout, "Changes since %s: %d note corrections, %d fact corrections, %d new or changed notes (showing %d-%d of %d)\n",
		report.Since, report.Counts["verdicts"], report.Counts["facts"], report.Counts["notes"], min(report.Offset+1, report.Total), report.Offset+len(report.Events), report.Total)
	for _, e := range report.Events {
		fmt.Fprintln(stdout, "- "+e.Line)
	}
	for _, p := range report.Problems {
		fmt.Fprintln(stdout, "problem: "+clipBytes(sanitizeBriefText(p), memoryChangesLineMax))
	}
	if report.NextOffset > 0 {
		fmt.Fprintf(stdout, "next_offset %d: compound memory changes --since %s --offset %d\n", report.NextOffset, shellWord(f.values["--since"]), report.NextOffset)
	}
	return 0
}
