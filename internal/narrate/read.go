package narrate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"compound/internal/attention"
	"compound/internal/envelope"
	"compound/internal/product"
	"compound/internal/reviewartifact"
	"compound/internal/work"
)

const (
	narrateSourceTimeout = 5500 * time.Millisecond
	narrateBoardTimeout  = 2 * time.Second
)

type narrateRead struct {
	applied bool
	issue   *SourceIssue
}

func startNarrateRead[T any](ctx context.Context, name string, timeout time.Duration, load func(context.Context) (T, error), apply func(T)) func() narrateRead {
	type result struct {
		value T
		err   error
	}
	sourceCtx, cancel := context.WithTimeout(ctx, timeout)
	done := make(chan result, 1)
	go func() {
		started := time.Now()
		value, err := load(sourceCtx)
		if os.Getenv("COMPOUND_PROFILE_NARRATE") == "1" {
			fmt.Fprintf(os.Stderr, "[NARRATE] %s: %s\n", name, time.Since(started))
		}
		if deadlineErr := sourceCtx.Err(); deadlineErr != nil {
			err = deadlineErr
		}
		done <- result{value, err}
	}()
	return func() narrateRead {
		defer cancel()
		var read result
		select {
		case read = <-done:
		case <-sourceCtx.Done():
			select {
			case read = <-done:
			default:
				read.err = sourceCtx.Err()
			}
		}
		if read.err == nil {
			apply(read.value)
			return narrateRead{applied: true}
		}
		issue := &SourceIssue{Source: name, Reason: "could not read", Detail: read.err.Error()}
		if errors.Is(read.err, context.DeadlineExceeded) {
			issue.Reason = "timed out"
			issue.Detail = ""
		}
		return narrateRead{issue: issue}
	}
}

func narrateLoader[T any](ctx context.Context, name string, load func() (T, error), apply func(T)) func() narrateRead {
	return startNarrateRead(ctx, name, narrateSourceTimeout, func(context.Context) (T, error) { return load() }, apply)
}

type ScriptReaders struct {
	Reviews   func(context.Context) (reviewartifact.QueueReport, error)
	Cursor    func() (LastLook, error)
	ClaimSeq  func() (int64, error)
	Seen      func() (map[string]ThreadSeen, error)
	Traffic   func() (TrafficSplit, error)
	Injection func() (*InjectionLegibility, error)
	Receipts  func(context.Context, int) (ReceiptRead, error)
}

type ReceiptRead struct {
	Items    []ReceiptSummary
	Warnings []string
}

type activeNarrateWorks struct {
	store    *work.Store
	rows     []envelope.WorkEnvelope
	warnings []string
}

type LastLook struct {
	At  time.Time
	Seq int64
}

func ReadScript(homePath string, mood Mood, recent int, now, since time.Time, readers ScriptReaders) (Result, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	if recent <= 0 {
		recent = 5
	}
	board := attention.Inputs{DraftPlaceholders: []string{product.HypothesisDraftExpectedEffectPlaceholderPrefix}}
	inputs := Inputs{Now: now, Changed: ChangedSet{FirstRun: true}}
	var cursor LastLook
	var arrivals []Arrival
	var issues, partial []SourceIssue
	addPartial := func(source string, warnings []string) {
		if len(warnings) > 0 {
			partial = append(partial, SourceIssue{Source: source, Reason: "some records could not be read", Detail: warnings[0]})
		}
	}
	var arrivalReads []func() narrateRead
	arrivalsPartial := false
	record := func(read narrateRead) bool {
		if read.issue != nil {
			issues = append(issues, *read.issue)
		}
		return read.applied
	}

	workOutcomes := make(map[string][]Outcome)
	var decisionOutcomes map[string][]Outcome
	workComplete := true
	applyWork := func(source string) func(indexedWork) {
		return func(value indexedWork) {
			for ref, rows := range value.outcomes {
				workOutcomes[ref] = append(workOutcomes[ref], rows...)
			}
			if len(value.warnings) > 0 {
				workComplete = false
				issues = append(issues, SourceIssue{Source: source, Reason: "some records could not be read", Detail: value.warnings[0]})
			}
		}
	}
	loadWorks := sync.OnceValues(func() (activeNarrateWorks, error) {
		store, err := work.OpenReadOnly(homePath)
		if err != nil {
			return activeNarrateWorks{}, err
		}
		rows, warnings, err := store.ListIntegrity()
		return activeNarrateWorks{store: store, rows: rows, warnings: warnings}, err
	})
	workRead := narrateLoader(ctx, "work outcomes", func() (indexedWork, error) {
		value, err := loadWorks()
		return indexNarrateWork(value.rows, value.warnings), err
	}, applyWork("work outcomes"))
	decisionRead := narrateLoader(ctx, "recorded decisions", func() (map[string][]Outcome, error) {
		return loadNarrateDecisionOutcomes(homePath)
	}, func(value map[string][]Outcome) { decisionOutcomes = value })

	reviews := startNarrateRead(ctx, "reviews", narrateBoardTimeout, readers.Reviews, func(value reviewartifact.QueueReport) {
		board.Reviews = &value
		if len(value.Warnings) > 0 {
			issues = append(issues, SourceIssue{Source: "reviews", Reason: "some files could not be read", Detail: value.Warnings[0]})
		}
	})
	loadBoard := sync.OnceValues(func() (work.WorkbenchReport, error) {
		value, err := loadWorks()
		if err != nil {
			return work.WorkbenchReport{}, err
		}
		return value.store.AttentionWorkbench(ctx, now, value.rows)
	})
	workbench := narrateLoader(ctx, "workbench", loadBoard, func(value work.WorkbenchReport) {
		board.Workbench = &value
		partial = append(partial, SourceIssue{Source: "workbench", Reason: "open work and operator cards only",
			Detail: "Use compound workbench for dispatch and delivery proof."})
		addPartial("workbench", value.Integrity)
	})
	executors := narrateLoader(ctx, "executor status", func() (work.ExecutorsProjection, error) {
		report, err := loadBoard()
		if err != nil {
			return work.ExecutorsProjection{}, fmt.Errorf("workbench unavailable: %w", err)
		}
		value, err := loadWorks()
		if err != nil {
			return work.ExecutorsProjection{}, err
		}
		return value.store.ExecutorsProjection(now, work.ExecutorsProjectionOptions{Workbench: &report})
	}, func(value work.ExecutorsProjection) { board.Executors = &value })
	var operator operatorOutcomes
	operatorRead := narrateLoader(ctx, "nightly reader outcomes", func() (operatorOutcomes, error) {
		return loadOperatorOutcomes(homePath)
	}, func(value operatorOutcomes) {
		operator = value
		addPartial("nightly reader outcomes", value.warnings)
	})
	receipts := startNarrateRead(ctx, "recent receipts", narrateSourceTimeout, func(ctx context.Context) (ReceiptRead, error) {
		return readers.Receipts(ctx, recent)
	}, func(value ReceiptRead) {
		inputs.Receipts = value.Items
		addPartial("recent receipts", value.Warnings)
	})
	cursorRead := narrateLoader(ctx, "last operator look", readers.Cursor, func(value LastLook) {
		cursor = value
		inputs.Changed.FirstRun = value.At.IsZero()
		inputs.Changed.LastSeenSeq = value.Seq
	})
	reads := []func() narrateRead{
		reviews, workbench, executors, receipts,
		narrateLoader(ctx, "claim history", readers.ClaimSeq,
			func(seq int64) { inputs.Changed.CurrentSeq = seq }),
		narrateLoader(ctx, "seen threads", readers.Seen,
			func(value map[string]ThreadSeen) { inputs.ThreadSeen = value }),
		narrateLoader(ctx, "model usage", readers.Traffic,
			func(value TrafficSplit) { inputs.Traffic = value }),
		narrateLoader(ctx, "latest agent context", readers.Injection,
			func(value *InjectionLegibility) { inputs.Injection = value }),
	}
	for _, source := range attention.SourceReaders(homePath, now) {
		reads = append(reads, narrateLoader(ctx, source.Name, func() (attention.Inputs, error) {
			var value attention.Inputs
			err := source.Load(&value)
			return value, err
		}, func(value attention.Inputs) {
			mergeNarrateAttention(&board, value)
			if value.MemoryProposals != nil {
				addPartial(source.Name, value.MemoryProposals.Warnings)
			}
		}))
	}
	for _, source := range narrateArrivalSources(homePath, now) {
		arrivalReads = append(arrivalReads, startNarrateRead(ctx, source.name, narrateSourceTimeout, source.load, func(value narrateArrivals) {
			for _, row := range value.items {
				if row.ArrivedAt.IsZero() {
					issues = append(issues, SourceIssue{Source: source.name, Reason: "some records have no usable date", Detail: row.ID})
					arrivalsPartial = true
					break
				}
			}
			arrivals = append(arrivals, value.items...)
			issues = append(issues, value.issues...)
			arrivalsPartial = arrivalsPartial || len(value.issues) > 0
		}))
	}

	record(cursorRead())
	since = arrivalSince(since, cursor.At, now)
	archiveSince := since
	if backlogSince := now.Add(-backlogWindow); backlogSince.Before(archiveSince) {
		archiveSince = backlogSince
	}
	archiveRead := startNarrateRead(ctx, "archived work outcomes", narrateSourceTimeout, func(ctx context.Context) (indexedWork, error) {
		return loadNarrateWorkOutcomes(ctx, homePath, archiveSince)
	}, applyWork("archived work outcomes"))

	workOK := record(workRead())
	archiveOK := record(archiveRead())
	decisionsOK := record(decisionRead())
	operatorOK := record(operatorRead())
	for _, wait := range reads {
		record(wait())
	}
	for _, wait := range arrivalReads {
		arrivalsPartial = !record(wait()) || arrivalsPartial
	}
	for i := range arrivals {
		arrivals[i].Work = append(arrivals[i].Work, operator.forArrival(arrivals[i])...)
		arrivals[i].outcomeUnknown = arrivals[i].quote != "" && (!operatorOK || len(operator.warnings) > 0)
	}
	inputs.Attention = attention.Build(board, now)
	inputs.Changes = BuildChanges(since, now, arrivals, workOutcomes, decisionOutcomes, !workOK || !workComplete || !archiveOK || !decisionsOK, issues)
	inputs.Changes.ArrivalsPartial = arrivalsPartial
	inputs.Changes.Partial = partial
	return Build(inputs, Options{Mood: mood})
}

func mergeNarrateAttention(board *attention.Inputs, value attention.Inputs) {
	switch {
	case value.Rules != nil:
		board.Rules = value.Rules
	case value.MemoryProposals != nil:
		board.MemoryProposals = value.MemoryProposals
	case value.ProductResults != nil:
		board.ProductResults = value.ProductResults
	case value.HookRequests != nil:
		board.HookRequests = value.HookRequests
	case value.DataSources != nil:
		board.DataSources = value.DataSources
	}
}
