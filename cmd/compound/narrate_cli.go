package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"compound/internal/capgraph"
	"compound/internal/envelope"
	"compound/internal/eventstore"
	"compound/internal/home"
	"compound/internal/narrate"
	"compound/internal/reviewartifact"
	"compound/internal/routeevidence"
)

const narrateUsage = "usage: compound narrate [--json|--text] [--mood decide|wander|worry] [--recent N] [--since RFC3339|DURATION] [--home P]"

// cmdNarrate emits the compound.narrate.v0.1 correspondent script. It mirrors
// attention_cli's loader wiring and reuses the orient operator cursor/changed
// helpers read-only. Narration is a pure projection: it never advances the
// orient cursor or persists an emphasis sidecar.
func cmdNarrate(args []string) {
	if hasUsageFlag(args) {
		fmt.Println(narrateUsage)
		return
	}
	jsonOut := false
	textOut := false
	homeFlag := ""
	recent := 5
	mood := narrate.MoodDecide
	now := time.Now()
	var since time.Time
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--json":
			jsonOut = true
		case "--text":
			textOut = true
		case "--mood":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, narrateUsage)
				os.Exit(2)
			}
			i++
			m, ok := parseNarrateMood(args[i])
			if !ok {
				fmt.Fprintln(os.Stderr, "error: --mood must be decide, wander, or worry")
				os.Exit(2)
			}
			mood = m
		case "--recent":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, narrateUsage)
				os.Exit(2)
			}
			i++
			recent = parsePositiveInt(args[i], "--recent")
		case "--since":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, narrateUsage)
				os.Exit(2)
			}
			i++
			var err error
			since, err = parseNarrateSince(args[i], now)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(2)
			}
		case "--home":
			if i+1 >= len(args) || strings.TrimSpace(args[i+1]) == "" {
				fmt.Fprintln(os.Stderr, narrateUsage)
				os.Exit(2)
			}
			i++
			homeFlag = strings.TrimSpace(args[i])
		default:
			fmt.Fprintln(os.Stderr, narrateUsage)
			os.Exit(2)
		}
	}

	homePath, err := home.Resolve(homeFlag)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err, "(run `compound home init`)")
		os.Exit(1)
	}
	res, err := buildNarrateSince(homePath, mood, recent, now, since)
	if err != nil {
		fmt.Fprintln(os.Stderr, "narrate:", err)
		os.Exit(1)
	}
	if jsonOut {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", " ")
		if err := enc.Encode(res.Script); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
		return
	}
	_ = textOut
	printNarrateText(res.Script)
}

func parseNarrateMood(value string) (narrate.Mood, bool) {
	switch strings.TrimSpace(value) {
	case string(narrate.MoodDecide):
		return narrate.MoodDecide, true
	case string(narrate.MoodWander):
		return narrate.MoodWander, true
	case string(narrate.MoodWorry):
		return narrate.MoodWorry, true
	default:
		return narrate.MoodDecide, false
	}
}

func parseNarrateSince(value string, now time.Time) (time.Time, error) {
	if duration, err := time.ParseDuration(value); err == nil && duration > 0 {
		return now.Add(-duration), nil
	}
	if stamp, err := time.Parse(time.RFC3339, value); err == nil && !stamp.After(now) {
		return stamp, nil
	}
	return time.Time{}, fmt.Errorf("--since needs a past RFC3339 time or a positive duration such as 48h")
}

func buildNarrateScript(homePath string, mood narrate.Mood, recent int, now time.Time) (narrate.Result, error) {
	return buildNarrateSince(homePath, mood, recent, now, time.Time{})
}

func buildNarrateSince(homePath string, mood narrate.Mood, recent int, now, since time.Time) (narrate.Result, error) {
	return narrate.ReadScript(homePath, mood, recent, now, since, narrate.ScriptReaders{
		Reviews: func(ctx context.Context) (reviewartifact.QueueReport, error) {
			return loadReviewQueueReport(ctx, homePath, "", false)
		},
		Cursor: func() (narrate.LastLook, error) {
			cursor, _, first, err := readOrientOperatorCursor(homePath)
			if err != nil || first {
				return narrate.LastLook{}, err
			}
			at, err := time.Parse(time.RFC3339, cursor.UpdatedAt)
			return narrate.LastLook{At: at, Seq: cursor.LastSeenSeq}, err
		},
		ClaimSeq:  func() (int64, error) { return maxClaimSeq(homePath) },
		Seen:      func() (map[string]narrate.ThreadSeen, error) { return readNarrateThreadSeen(homePath) },
		Traffic:   func() (narrate.TrafficSplit, error) { return loadCheapShare(homePath) },
		Injection: func() (*narrate.InjectionLegibility, error) { return loadNarrateInjection(homePath) },
		Receipts: func(ctx context.Context, limit int) (narrate.ReceiptRead, error) {
			return loadNarrateReceipts(ctx, homePath, limit)
		},
	})
}

// loadNarrateInjection reduces the latest ContextPack's injection meter to the
// narrate beat's input. Best-effort: no pack → nil (beat absent), never an error.
func loadNarrateInjection(homePath string) (*narrate.InjectionLegibility, error) {
	leg, err := capgraph.LatestServedInjectionLegibility(homePath)
	if err != nil || leg.PackID == "" {
		return nil, err
	}
	return &narrate.InjectionLegibility{
		Present:         true,
		PackID:          leg.PackID,
		ServedRefs:      leg.ServedRefs,
		ServedMemory:    leg.ServedMemory,
		ServedPositions: leg.ServedPositions,
		ServedOffers:    leg.ServedOffers,
		ExcludedRefs:    leg.ExcludedRefs,
		ExcludedNoTask:  leg.ExcludedNoTask,
		InjectionBytes:  leg.InjectionBytes,
	}, nil
}

// loadCheapShare reads the imported route-evidence ledger and reduces it to the
// spend-based cheap-share split (routeevidence owns the computation; narrate only
// renders it). When no provider ledger has been imported the split reports
// Present=false, so narrate omits the beat entirely rather than fabricating a
// ratio (`compound route import-provider-ledger` writes the underlying ledger).
func loadCheapShare(homePath string) (narrate.TrafficSplit, error) {
	rows, _, err := routeevidence.LoadRouteEvidenceLedger(homePath)
	if err != nil {
		return narrate.TrafficSplit{}, err
	}
	share := routeevidence.ComputeCheapShare(rows)
	return narrate.TrafficSplit{
		Present:     share.Present,
		TotalCalls:  share.TotalCalls,
		CheapCalls:  share.CheapCalls,
		TotalTokens: share.TotalTokens,
		CheapTokens: share.CheapTokens,
	}, nil
}

func narrateThreadSeenPath(homePath string) string {
	return filepath.Join(homePath, "projections", "narrate-thread-seen.json")
}

func readNarrateThreadSeen(homePath string) (map[string]narrate.ThreadSeen, error) {
	out := map[string]narrate.ThreadSeen{}
	data, err := os.ReadFile(narrateThreadSeenPath(homePath))
	if os.IsNotExist(err) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal(data, &out); err != nil {
		// sidecar loss degrades honestly: everything reads `new` once (spec §5).
		return nil, err
	}
	return out, nil
}

func writeNarrateThreadSeen(homePath string, seen map[string]narrate.ThreadSeen) error {
	path := narrateThreadSeenPath(homePath)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(seen, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

// printNarrateText renders the script as terminal prose (spec §7): movement
// beats in scene order, the standing summary line, the quiet block when
// applicable, and a trailing conservation line.
func printNarrateText(script narrate.Script) {
	narrate.PrintChanges(script.Changes)
	for _, beat := range script.Beats {
		fmt.Printf("[%s] %s\n", beat.Voice, narrate.PlainText(beat.Body))
	}
	if s := strings.TrimSpace(script.Standing.Summary); s != "" {
		fmt.Println(narrate.PlainText(s))
	}
	if script.Quiet != nil {
		fmt.Printf("· %s (%d folded, %s)\n", narrate.PlainText(script.Quiet.Reason), script.Quiet.FoldedCount, script.Quiet.Since)
	}
	fmt.Printf("narrated %d of %d · folded %d · residue %d\n",
		script.Counts.Narrated, script.Counts.TotalMembers, script.Counts.Folded, script.Counts.Residue)
}

func loadNarrateReceipts(ctx context.Context, homePath string, limit int) (narrate.ReceiptRead, error) {
	store, err := eventstore.Open(homePath)
	if err != nil {
		return narrate.ReceiptRead{}, err
	}
	entries, err := store.Scan(eventstore.ScanOptions{Prefixes: []string{"rec_"}, RegularOnly: true, RecentSegments: 2})
	if err != nil {
		return narrate.ReceiptRead{}, err
	}
	type datedReceipt struct {
		summary narrate.ReceiptSummary
		at      time.Time
	}
	var result narrate.ReceiptRead
	var summaries []datedReceipt
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return narrate.ReceiptRead{}, err
		}
		record, err := entry.Read()
		if err != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("read receipt %s: %v", entry.ID, err))
			continue
		}
		var rec envelope.Receipt
		if err := json.Unmarshal(record.Bytes, &rec); err != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("decode receipt %s: %v", entry.ID, err))
			continue
		}
		if rec.MoveType == "" || rec.IDs.WorkID == "" || rec.Privacy == "secret" {
			continue
		}
		at, err := time.Parse(time.RFC3339, rec.CreatedAt)
		if err != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("date receipt %s: %v", entry.ID, err))
			continue
		}
		summary := narrate.ReceiptSummary{ReceiptID: entry.ID, WorkID: rec.IDs.WorkID,
			MoveType: rec.MoveType, CreatedAt: rec.CreatedAt, Applied: rec.EffectiveChanged(), Summary: rec.StateDelta.Summary}
		if !summary.Applied {
			summary.Reason = summary.Summary
		}
		summaries = append(summaries, datedReceipt{summary: summary, at: at})
	}
	sort.Slice(summaries, func(i, j int) bool {
		a, b := summaries[i], summaries[j]
		if a.at.Equal(b.at) {
			return a.summary.ReceiptID < b.summary.ReceiptID
		}
		return a.at.After(b.at)
	})
	for _, row := range summaries[:min(len(summaries), limit)] {
		result.Items = append(result.Items, row.summary)
	}
	return result, nil
}
