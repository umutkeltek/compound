package hook

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"compound/internal/contract"
)

const NoteUseUsage = "usage: compound memory note-use [--since <RFC3339 | Nd>] [--limit N] [--json] [--export-must-see FILE]"

const noteUseMaxLineBytes = 4 << 20

type NoteUseRow struct {
	Count int    `json:"count"`
	File  string `json:"file"`
}

type NoteUseReport struct {
	Since             string       `json:"since,omitempty"`
	Sessions          int          `json:"sessions"`
	SessionsWithBrief int          `json:"sessions_with_brief"`
	NoBrief           int          `json:"no_brief"`
	Briefs            int          `json:"briefs"`
	NotesServed       int          `json:"notes_served"`
	Hits              int          `json:"hits"`
	Misses            int          `json:"misses"`
	Unused            int          `json:"unused"`
	Listed            int          `json:"listed"`
	V1Sessions        int          `json:"v1_sessions"`
	MostMissed        []NoteUseRow `json:"most_missed"`
	ServedNeverOpened []NoteUseRow `json:"served_never_opened"`
	Problems          []string     `json:"problems,omitempty"`
	misses            []noteUseMiss
}

type noteUseMiss struct {
	packID string
	cwd    string
	note   string
}

type NoteUseSession struct {
	SessionID string
	Briefs    []contract.BriefServedRecord
	Opened    []string
}

type NoteUseJoin struct {
	Hits, Misses, Unused []string
}

func JoinNoteUse(s NoteUseSession) NoteUseJoin {
	served := map[string]bool{}
	var servedOrder []string
	for _, b := range s.Briefs {
		for _, n := range b.Notes {
			if !served[n] {
				served[n] = true
				servedOrder = append(servedOrder, n)
			}
		}
	}
	opened := map[string]bool{}
	var out NoteUseJoin
	for _, n := range s.Opened {
		if opened[n] {
			continue
		}
		opened[n] = true
		if served[n] {
			out.Hits = append(out.Hits, n)
		} else {
			out.Misses = append(out.Misses, n)
		}
	}
	for _, n := range servedOrder {
		if !opened[n] {
			out.Unused = append(out.Unused, n)
		}
	}
	return out
}

func readNDJSONDir(dir string, each func([]byte)) error {
	files, err := filepath.Glob(filepath.Join(dir, "*.ndjson"))
	if err != nil {
		return err
	}
	sort.Strings(files)
	for _, path := range files {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64*1024), noteUseMaxLineBytes)
		for sc.Scan() {
			if line := strings.TrimSpace(sc.Text()); line != "" {
				each([]byte(line))
			}
		}
		err = sc.Err()
		f.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	}
	return nil
}

func BuildNoteUseReport(homePath string, since time.Time, limit int) (NoteUseReport, error) {
	var report NoteUseReport
	if !since.IsZero() {
		report.Since = since.UTC().Format(time.RFC3339)
	}
	briefs := map[string]contract.BriefServedRecord{}
	bad := 0
	err := readNDJSONDir(filepath.Join(homePath, filepath.FromSlash(contract.BriefServedRelDir)), func(line []byte) {
		var rec contract.BriefServedRecord
		if json.Unmarshal(line, &rec) != nil || rec.Schema != contract.BriefServedSchema || rec.PackID == "" {
			bad++
			return
		}
		briefs[rec.PackID] = rec
	})
	if err != nil {
		return report, err
	}
	type sessionAcc struct {
		packIDs []string
		opened  []string
		listed  []string
		v1      bool
		seen    map[string]bool
	}
	sessions := map[string]*sessionAcc{}
	var order []string
	err = readNDJSONDir(filepath.Join(homePath, filepath.FromSlash(NoteOpensRelDir)), func(line []byte) {
		var rec NoteOpensRecord
		if json.Unmarshal(line, &rec) != nil || (rec.Schema != NoteOpensSchema && rec.Schema != NoteOpensSchemaV1) {
			bad++
			return
		}
		if at, err := time.Parse(time.RFC3339, rec.At); err != nil || (!since.IsZero() && at.Before(since)) {
			return
		}
		key := rec.Harness + "\x00" + rec.SessionID
		acc := sessions[key]
		if acc == nil {
			acc = &sessionAcc{seen: map[string]bool{}}
			sessions[key] = acc
			order = append(order, key)
		}
		acc.v1 = acc.v1 || rec.Schema == NoteOpensSchemaV1
		for _, p := range rec.PackIDs {
			if !acc.seen["p\x00"+p] {
				acc.seen["p\x00"+p] = true
				acc.packIDs = append(acc.packIDs, p)
			}
		}
		for _, n := range rec.Opened {
			if !acc.seen["n\x00"+n] {
				acc.seen["n\x00"+n] = true
				acc.opened = append(acc.opened, n)
			}
		}
		for _, n := range rec.Listed {
			if !acc.seen["l\x00"+n] {
				acc.seen["l\x00"+n] = true
				acc.listed = append(acc.listed, n)
			}
		}
	})
	if err != nil {
		return report, err
	}
	if bad > 0 {
		report.Problems = append(report.Problems, fmt.Sprintf("%d unreadable record lines skipped", bad))
	}
	missed, unused := map[string]int{}, map[string]int{}
	for _, key := range order {
		acc := sessions[key]
		report.Sessions++
		if acc.v1 {
			// v1 counted search listings as opens; its reads cannot be
			// told apart, so it stays out of every number but the counts.
			report.V1Sessions++
			continue
		}
		for _, n := range acc.listed {
			if !acc.seen["n\x00"+n] {
				report.Listed++
			}
		}
		s := NoteUseSession{SessionID: key, Opened: acc.opened}
		for _, p := range acc.packIDs {
			if b, ok := briefs[p]; ok {
				s.Briefs = append(s.Briefs, b)
			}
		}
		if len(s.Briefs) == 0 {
			report.NoBrief++
			continue
		}
		report.SessionsWithBrief++
		report.Briefs += len(s.Briefs)
		j := JoinNoteUse(s)
		report.NotesServed += len(j.Hits) + len(j.Unused)
		report.Hits += len(j.Hits)
		report.Misses += len(j.Misses)
		report.Unused += len(j.Unused)
		for _, n := range j.Misses {
			missed[n]++
			for _, b := range s.Briefs {
				report.misses = append(report.misses, noteUseMiss{packID: b.PackID, cwd: b.Cwd, note: n})
			}
		}
		for _, n := range j.Unused {
			unused[n]++
		}
	}
	report.MostMissed = topNoteUseRows(missed, limit)
	report.ServedNeverOpened = topNoteUseRows(unused, limit)
	return report, nil
}

func topNoteUseRows(counts map[string]int, limit int) []NoteUseRow {
	rows := make([]NoteUseRow, 0, len(counts))
	for f, c := range counts {
		rows = append(rows, NoteUseRow{Count: c, File: f})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Count != rows[j].Count {
			return rows[i].Count > rows[j].Count
		}
		return rows[i].File < rows[j].File
	})
	if limit >= 0 && len(rows) > limit {
		rows = rows[:limit]
	}
	return rows
}

type MustSeeFact struct {
	ID      string   `json:"id"`
	Fact    string   `json:"fact"`
	Markers []string `json:"markers"`
}

type MustSeeTask struct {
	ID    string        `json:"id"`
	Label string        `json:"label"`
	Task  string        `json:"task"`
	Cwd   string        `json:"cwd"`
	Facts []MustSeeFact `json:"facts"`
}

type MustSeeSet struct {
	WrittenAt              string        `json:"written_at"`
	WrittenBeforeAnyChange bool          `json:"written_before_any_change"`
	Rule                   string        `json:"rule"`
	Source                 string        `json:"source"`
	Tasks                  []MustSeeTask `json:"tasks"`
}

const mustSeeRule = "Each entry is a note an agent read (a read tool or a reader command named it; a search listing does not count) in a session whose brief for this task did not serve it. Served = the brief prints the note's file name. Markers are case-insensitive substrings."

func BuildMustSeeExport(homePath string, report NoteUseReport, now time.Time) (MustSeeSet, int) {
	set := MustSeeSet{WrittenAt: now.UTC().Format(time.RFC3339), Rule: mustSeeRule, Source: "compound memory note-use", Tasks: []MustSeeTask{}}
	tasks := map[string]string{}
	gone := map[string]bool{}
	skipped := 0
	seen := map[string]bool{}
	for _, m := range report.misses {
		task, ok := tasks[m.packID]
		if !ok && !gone[m.packID] {
			task, ok = packTaskText(homePath, m.packID)
			if ok {
				tasks[m.packID] = task
			} else {
				gone[m.packID] = true
			}
		}
		if !ok {
			skipped++
			continue
		}
		key := task + "\x00" + m.cwd + "\x00" + m.note
		if seen[key] {
			continue
		}
		seen[key] = true
		id := "U" + strconv.Itoa(len(set.Tasks)+1)
		file := filepath.Base(m.note)
		set.Tasks = append(set.Tasks, MustSeeTask{
			ID: id, Label: "missed " + file, Task: task, Cwd: m.cwd,
			Facts: []MustSeeFact{{ID: id + ".F1", Fact: "The agent opened " + file + " after this brief; the brief did not serve it.", Markers: []string{file}}},
		})
	}
	return set, skipped
}

func packTaskText(homePath, packID string) (string, bool) {
	if !briefPackIDPattern.MatchString(packID) || len(packID) != len("ctx_")+16 {
		return "", false
	}
	data, err := os.ReadFile(filepath.Join(homePath, "context", "packs", packID+".json"))
	if err != nil {
		return "", false
	}
	var pack struct {
		TaskContract struct {
			Intent string `json:"intent"`
		} `json:"task_contract"`
	}
	if json.Unmarshal(data, &pack) != nil || strings.TrimSpace(pack.TaskContract.Intent) == "" {
		return "", false
	}
	return pack.TaskContract.Intent, true
}

type noteUseArgs struct {
	since  time.Time
	limit  int
	json   bool
	export string
}

func parseNoteUseArgs(args []string, now time.Time) (noteUseArgs, error) {
	out := noteUseArgs{limit: 20}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		name, value, hasValue := strings.Cut(arg, "=")
		needValue := func() (string, error) {
			if hasValue {
				return value, nil
			}
			if i+1 >= len(args) {
				return "", fmt.Errorf("%s needs a value", name)
			}
			i++
			return args[i], nil
		}
		switch name {
		case "--json":
			if hasValue {
				return out, fmt.Errorf("--json takes no value")
			}
			out.json = true
		case "--since":
			v, err := needValue()
			if err != nil {
				return out, err
			}
			since, err := parseNoteUseSince(v, now)
			if err != nil {
				return out, err
			}
			out.since = since
		case "--limit":
			v, err := needValue()
			if err != nil {
				return out, err
			}
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				return out, fmt.Errorf("--limit needs a whole number of 0 or more, got %q", v)
			}
			out.limit = n
		case "--export-must-see":
			v, err := needValue()
			if err != nil {
				return out, err
			}
			if strings.TrimSpace(v) == "" {
				return out, fmt.Errorf("--export-must-see needs a file path")
			}
			out.export = v
		default:
			return out, fmt.Errorf("unknown argument %q", arg)
		}
	}
	return out, nil
}

func parseNoteUseSince(v string, now time.Time) (time.Time, error) {
	v = strings.TrimSpace(v)
	if strings.HasSuffix(v, "d") {
		if n, err := strconv.Atoi(strings.TrimSuffix(v, "d")); err == nil && n >= 0 {
			return now.Add(-time.Duration(n) * 24 * time.Hour), nil
		}
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return time.Time{}, fmt.Errorf("--since needs an RFC3339 time or Nd (days), got %q", v)
	}
	return t, nil
}

func RunNoteUse(args []string, homePath string, now time.Time, stdout, stderr io.Writer) int {
	for _, a := range args {
		if a == "--help" || a == "-h" {
			fmt.Fprintln(stdout, NoteUseUsage)
			return 0
		}
	}
	opts, err := parseNoteUseArgs(args, now)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		fmt.Fprintln(stderr, NoteUseUsage)
		return 2
	}
	report, err := BuildNoteUseReport(homePath, opts.since, opts.limit)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	exported, skipped := -1, 0
	if opts.export != "" {
		set, gone := BuildMustSeeExport(homePath, report, now)
		data, err := json.MarshalIndent(set, "", "  ")
		if err == nil {
			err = os.WriteFile(opts.export, append(data, '\n'), 0o600)
		}
		if err != nil {
			fmt.Fprintln(stderr, "error: export must-see:", err)
			return 1
		}
		exported, skipped = len(set.Tasks), gone
	}
	if opts.json {
		out := struct {
			NoteUseReport
			Exported          *int `json:"exported,omitempty"`
			ExportSkippedGone int  `json:"export_skipped_pack_gone,omitempty"`
		}{NoteUseReport: report, ExportSkippedGone: skipped}
		if exported >= 0 {
			out.Exported = &exported
		}
		data, err := json.MarshalIndent(out, "", "  ")
		if err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 1
		}
		fmt.Fprintln(stdout, string(data))
		return 0
	}
	window := "all records"
	if report.Since != "" {
		window = "since " + report.Since
	}
	fmt.Fprintf(stdout, "note use, %s: %d sessions recorded, %d with a brief, %d without (no_brief)\n", window, report.Sessions, report.SessionsWithBrief, report.NoBrief)
	fmt.Fprintf(stdout, "briefs %d, notes served %d, hits %d, misses %d, unused %d\n", report.Briefs, report.NotesServed, report.Hits, report.Misses, report.Unused)
	fmt.Fprintf(stdout, "notes only listed by a search, never read: %d\n", report.Listed)
	if report.V1Sessions > 0 {
		fmt.Fprintf(stdout, "%d sessions were recorded under %s: they count search listings as opens, so they are left out of these numbers and of --export-must-see\n", report.V1Sessions, NoteOpensSchemaV1)
	}
	printNoteUseRows(stdout, "most missed notes (opened, not served)", report.MostMissed)
	printNoteUseRows(stdout, "most served, never opened", report.ServedNeverOpened)
	for _, p := range report.Problems {
		fmt.Fprintln(stdout, "problem:", p)
	}
	if exported >= 0 {
		fmt.Fprintf(stdout, "exported %d must-see entries to %s (%d skipped: pack gone)\n", exported, opts.export, skipped)
	}
	return 0
}

func printNoteUseRows(w io.Writer, title string, rows []NoteUseRow) {
	fmt.Fprintf(w, "%s:\n", title)
	if len(rows) == 0 {
		fmt.Fprintln(w, "  (none)")
		return
	}
	home, _ := os.UserHomeDir()
	for _, r := range rows {
		file := r.File
		if home != "" && strings.HasPrefix(file, home+string(filepath.Separator)) {
			file = "~" + strings.TrimPrefix(file, home)
		}
		fmt.Fprintf(w, "  %4d  %s\n", r.Count, file)
	}
}
