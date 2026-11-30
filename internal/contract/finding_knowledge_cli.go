package contract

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

	"compound/internal/finding"
)

const FindingKnowledgeUsage = "" +
	"  list --knowledge [--facet d=v]... [--kind K] [--all] [--json]   knowledge notes with their status (current, superseded, disputed, stale)\n" +
	"  history <id> [--json]                                          the chain of corrections, oldest first\n" +
	"  recall --task T [--cwd D] [--facet d=v]... [--limit N] [--json] the brief's recall with every score part and reason; logs nothing\n" +
	"  served [--since 7d] [--pack ctx_ID] [--json]                   what briefs showed: count, recall time, bytes added, and why\n" +
	"  reindex                                                        rebuild indexes/finding-knowledge.jsonl from the finding home"

type knowledgeArgs struct {
	values     map[string][]string
	flags      map[string]bool
	positional []string
}

func parseKnowledgeArgs(args []string, valueFlags, boolFlags []string) (knowledgeArgs, error) {
	out := knowledgeArgs{values: map[string][]string{}, flags: map[string]bool{}}
	isValue, isBool := map[string]bool{}, map[string]bool{}
	for _, f := range valueFlags {
		isValue[f] = true
	}
	for _, f := range boolFlags {
		isBool[f] = true
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case isValue[a]:
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "--") {
				return out, fmt.Errorf("flag %s needs a value", a)
			}
			out.values[a] = append(out.values[a], args[i+1])
			i++
		case isBool[a]:
			out.flags[a] = true
		case strings.HasPrefix(a, "-"):
			return out, fmt.Errorf("unknown flag %s", a)
		default:
			out.positional = append(out.positional, a)
		}
	}
	return out, nil
}

func (a knowledgeArgs) last(name string) string {
	v := a.values[name]
	if len(v) == 0 {
		return ""
	}
	return v[len(v)-1]
}

func FindingKnowledgeCLI(homePath string, args []string, stdout, stderr io.Writer, now time.Time) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: compound finding <list --knowledge|history|recall|served|reindex> ...\n"+FindingKnowledgeUsage)
		return 2
	}
	var code int
	var err error
	switch args[0] {
	case "list":
		code, err = knowledgeListCLI(homePath, args[1:], stdout, now)
	case "history":
		code, err = knowledgeHistoryCLI(homePath, args[1:], stdout)
	case "recall":
		code, err = knowledgeRecallCLI(homePath, args[1:], stdout, now)
	case "served":
		code, err = knowledgeServedCLI(homePath, args[1:], stdout, now)
	case "reindex":
		if len(args) > 1 {
			fmt.Fprintln(stderr, "usage: compound finding reindex")
			return 2
		}
		var n int
		n, err = finding.RebuildKnowledgeIndex(homePath)
		if err == nil {
			fmt.Fprintf(stdout, "knowledge index rebuilt: %d notes -> %s\n", n, finding.KnowledgeIndexRelPath)
		}
	default:
		fmt.Fprintln(stderr, "usage: compound finding <list --knowledge|history|recall|served|reindex> ...\n"+FindingKnowledgeUsage)
		return 2
	}
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		if code == 0 {
			code = 1
		}
	}
	return code
}

func knowledgeListCLI(homePath string, args []string, stdout io.Writer, now time.Time) (int, error) {
	a, err := parseKnowledgeArgs(args, []string{"--facet", "--kind"}, []string{"--knowledge", "--all", "--json"})
	if err != nil || len(a.positional) > 0 {
		return 2, fmt.Errorf("usage: compound finding list --knowledge [--facet d=v]... [--kind K] [--all] [--json]")
	}
	items, err := finding.ListKnowledge(homePath, finding.KnowledgeFilter{Facets: a.values["--facet"], Kind: a.last("--kind"), All: a.flags["--all"]}, now)
	if err != nil {
		return 1, err
	}
	if a.flags["--json"] {
		if items == nil {
			items = []finding.KnowledgeListItem{}
		}
		return 0, writeJSON(stdout, items)
	}
	if len(items) == 0 {
		fmt.Fprintln(stdout, "no knowledge notes")
		return 0, nil
	}
	for _, it := range items {
		line := knowledgeLine(KnowledgeHit{ID: it.Entry.ID, Entry: it.Entry})
		fmt.Fprintf(stdout, "%-10s %s\n", it.State.Status, line)
	}
	return 0, nil
}

func knowledgeHistoryCLI(homePath string, args []string, stdout io.Writer) (int, error) {
	a, err := parseKnowledgeArgs(args, nil, []string{"--json"})
	if err != nil || len(a.positional) != 1 {
		return 2, fmt.Errorf("usage: compound finding history <finding-id> [--json]")
	}
	entries, err := finding.LoadKnowledgeIndex(homePath)
	if err != nil {
		return 1, err
	}
	chain, err := finding.KnowledgeHistory(entries, a.positional[0])
	if err != nil {
		return 1, err
	}
	if a.flags["--json"] {
		return 0, writeJSON(stdout, chain)
	}
	for i, e := range chain {
		fmt.Fprintf(stdout, "%d. %s  saved %s  %s\n", i+1, e.ID, e.CreatedAt, knowledgeLine(KnowledgeHit{ID: e.ID, Entry: e}))
		if c := strings.TrimSpace(e.Knowledge.Correction); c != "" {
			fmt.Fprintf(stdout, "   correction of %s: %s\n", e.Supersedes, sanitizeBriefText(c))
		}
	}
	return 0, nil
}

func knowledgeRecallCLI(homePath string, args []string, stdout io.Writer, now time.Time) (int, error) {
	a, err := parseKnowledgeArgs(args, []string{"--task", "--cwd", "--facet", "--limit"}, []string{"--json"})
	if err != nil || len(a.positional) > 0 || (a.last("--task") == "" && len(a.values["--facet"]) == 0) {
		return 2, fmt.Errorf("usage: compound finding recall --task T [--cwd D] [--facet d=v]... [--limit N] [--json]")
	}
	limit := orientBriefKnowledgeLimit
	if raw := a.last("--limit"); raw != "" {
		if limit, err = strconv.Atoi(raw); err != nil || limit < 1 {
			return 2, fmt.Errorf("--limit must be a positive whole number")
		}
	}
	in := Input{Task: a.last("--task"), Cwd: a.last("--cwd")}
	sem := resolveBriefSemantic(homePath, StartOrientBriefMeaning(homePath, in))
	recall := recallKnowledge(homePath, KnowledgeQuery{Task: in.Task, Cwd: in.Cwd, Facets: a.values["--facet"], Now: now, Limit: limit, Mix: true}, sem)
	if a.flags["--json"] {
		return 0, writeJSON(stdout, recall)
	}
	facets := "none"
	if len(recall.TaskFacets) > 0 {
		facets = strings.Join(recall.TaskFacets, ", ")
	}
	fmt.Fprintf(stdout, "task facets: %s\n", facets)
	fmt.Fprintf(stdout, "candidates: %d, shown: %d, recall %.2f ms\n", recall.Candidates, len(recall.Hits), recall.Millis)
	if recall.MeaningOff != "" {
		fmt.Fprintln(stdout, recall.MeaningOff)
	}
	if len(recall.Hits) > 0 {
		fmt.Fprintln(stdout, orientBriefKnowledgeHeader)
		fmt.Fprint(stdout, knowledgeHitsText(recall.Hits, true))
	}
	for _, p := range recall.Problems {
		fmt.Fprintln(stdout, "problem:", p)
	}
	return 0, nil
}

type servedKnowledgeRow struct {
	At                  string                 `json:"at"`
	PackID              string                 `json:"pack_id"`
	Knowledge           []BriefServedKnowledge `json:"knowledge"`
	KnowledgeMS         *float64               `json:"knowledge_ms"`
	KnowledgeBytes      int                    `json:"knowledge_bytes"`
	KnowledgeCandidates int                    `json:"knowledge_candidates"`
	BriefBytes          int                    `json:"brief_bytes"`
}

type KnowledgeServedSummary struct {
	Since          string               `json:"since"`
	Briefs         int                  `json:"briefs"`
	BriefsTimed    int                  `json:"briefs_timed"`
	BriefsWithNote int                  `json:"briefs_with_notes"`
	MedianMS       float64              `json:"median_ms"`
	P90MS          float64              `json:"p90_ms"`
	BytesAdded     int                  `json:"bytes_added"`
	Pack           []servedKnowledgeRow `json:"pack,omitempty"`
	Problems       []string             `json:"problems,omitempty"`
}

func knowledgeServedCLI(homePath string, args []string, stdout io.Writer, now time.Time) (int, error) {
	a, err := parseKnowledgeArgs(args, []string{"--since", "--pack"}, []string{"--json"})
	if err != nil || len(a.positional) > 0 {
		return 2, fmt.Errorf("usage: compound finding served [--since 7d] [--pack ctx_ID] [--json]")
	}
	since := 7 * 24 * time.Hour
	if raw := strings.TrimSpace(a.last("--since")); raw != "" {
		if since, err = parseSince(raw); err != nil {
			return 2, err
		}
	}
	sum, err := SummarizeKnowledgeServed(homePath, now.Add(-since), a.last("--pack"))
	if err != nil {
		return 1, err
	}
	if a.flags["--json"] {
		return 0, writeJSON(stdout, sum)
	}
	if pack := a.last("--pack"); pack != "" {
		if len(sum.Pack) == 0 {
			fmt.Fprintf(stdout, "no brief with pack %s since %s\n", pack, sum.Since)
		}
		for _, row := range sum.Pack {
			ms := "not timed"
			if row.KnowledgeMS != nil {
				ms = fmt.Sprintf("%.2f ms", *row.KnowledgeMS)
			}
			fmt.Fprintf(stdout, "pack %s at %s: %d notes shown of %d candidates, recall %s, %d bytes added\n", row.PackID, row.At, len(row.Knowledge), row.KnowledgeCandidates, ms, row.KnowledgeBytes)
			for _, k := range row.Knowledge {
				line := fmt.Sprintf("- %s score %.3f why: %s", k.ID, k.Score, strings.Join(k.Why, ", "))
				if len(k.Flags) > 0 {
					line += "; " + strings.Join(k.Flags, "; ")
				}
				fmt.Fprintln(stdout, line)
			}
		}
		return 0, nil
	}
	fmt.Fprintf(stdout, "briefs since %s: %d (with knowledge notes: %d)\n", sum.Since, sum.Briefs, sum.BriefsWithNote)
	fmt.Fprintf(stdout, "recall time: median %.2f ms, p90 %.2f ms (%d briefs timed)\n", sum.MedianMS, sum.P90MS, sum.BriefsTimed)
	fmt.Fprintf(stdout, "bytes added by knowledge notes: %d\n", sum.BytesAdded)
	for _, p := range sum.Problems {
		fmt.Fprintln(stdout, "problem:", p)
	}
	return 0, nil
}

func parseSince(raw string) (time.Duration, error) {
	if strings.HasSuffix(raw, "d") {
		days, err := strconv.Atoi(strings.TrimSuffix(raw, "d"))
		if err != nil || days < 1 {
			return 0, fmt.Errorf("--since %q must read like 7d or 36h", raw)
		}
		return time.Duration(days) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("--since %q must read like 7d or 36h", raw)
	}
	return d, nil
}

func SummarizeKnowledgeServed(homePath string, cutoff time.Time, pack string) (KnowledgeServedSummary, error) {
	sum := KnowledgeServedSummary{Since: cutoff.UTC().Format(time.RFC3339)}
	dir := filepath.Join(homePath, filepath.FromSlash(BriefServedRelDir))
	files, err := filepath.Glob(filepath.Join(dir, "*.ndjson"))
	if err != nil {
		return sum, err
	}
	sort.Strings(files)
	firstDay := cutoff.UTC().Format("2006-01-02")
	var times []float64
	for _, path := range files {
		if strings.TrimSuffix(filepath.Base(path), ".ndjson") < firstDay {
			continue
		}
		f, err := os.Open(path)
		if err != nil {
			sum.Problems = append(sum.Problems, err.Error())
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64<<10), 4<<20)
		for sc.Scan() {
			var row servedKnowledgeRow
			if json.Unmarshal(sc.Bytes(), &row) != nil {
				continue
			}
			at, err := time.Parse(time.RFC3339, row.At)
			if err != nil || at.Before(cutoff) {
				continue
			}
			if pack != "" {
				if row.PackID == pack {
					sum.Pack = append(sum.Pack, row)
				}
				continue
			}
			sum.Briefs++
			if len(row.Knowledge) > 0 {
				sum.BriefsWithNote++
			}
			sum.BytesAdded += row.KnowledgeBytes
			if row.KnowledgeMS != nil {
				times = append(times, *row.KnowledgeMS)
			}
		}
		f.Close()
	}
	sort.Float64s(times)
	sum.BriefsTimed = len(times)
	if len(times) > 0 {
		sum.MedianMS = times[(len(times)-1)/2]
		sum.P90MS = times[(len(times)*9+9)/10-1]
	}
	return sum, nil
}

func writeJSON(w io.Writer, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	_, err = w.Write(append(data, '\n'))
	return err
}
