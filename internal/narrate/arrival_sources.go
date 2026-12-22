package narrate

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"compound/internal/candidates"
	"compound/internal/decisions"
	"compound/internal/envelope"
	"compound/internal/finding"
	"compound/internal/mem"
	"compound/internal/observation"
	"compound/internal/product"
	"compound/internal/reviewartifact"
	"compound/internal/reviewqueue"
	"compound/internal/work"
)

type narrateArrivals struct {
	items  []Arrival
	issues []SourceIssue
}

type narrateArrivalSource struct {
	name string
	load func(context.Context) (narrateArrivals, error)
}

func narrateArrivalSources(homePath string, now time.Time) []narrateArrivalSource {
	return []narrateArrivalSource{
		{"agent findings and your words", func(context.Context) (narrateArrivals, error) { return loadNarrateFindings(homePath) }},
		{"collected mail", func(context.Context) (narrateArrivals, error) { return loadNarrateMail(homePath, now) }},
		{"App Store numbers", func(context.Context) (narrateArrivals, error) { return loadNarrateStoreNumbers(homePath) }},
		{"job alarms", func(ctx context.Context) (narrateArrivals, error) { return loadNarrateAlarms(ctx, homePath, now) }},
	}
}

func narrateArrival(id, source, stamp, summary string, refs ...string) Arrival {
	at, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		at, _ = time.Parse(time.DateOnly, stamp)
	}
	return Arrival{ID: id, Source: source, ArrivedAt: at, Summary: summary, Refs: refs}
}

func loadNarrateFindings(homePath string) (narrateArrivals, error) {
	found, warnings, err := finding.ListRecorded(homePath)
	var result narrateArrivals
	for _, f := range found {
		if f.Privacy == "secret" || f.Visibility == "sealed" {
			continue
		}
		row := narrateArrival(f.ID, "Agent finding", f.CreatedAt, "", "finding://"+f.ID)
		row.Fold = true
		summary := f.Body
		if f.Knowledge != nil && f.Knowledge.By == finding.ByOperator && f.Knowledge.Quote != "" {
			row.Source = "Your words"
			row.quote = f.Knowledge.Quote
			row.Refs = append(row.Refs, f.Knowledge.Source)
			summary = row.quote
			row.Fold = false
		} else if f.Knowledge != nil {
			switch f.Knowledge.Kind {
			case finding.KindSuggestion, finding.KindCommitment:
				row.Fold = false
			}
		}
		if !row.Fold {
			row.Summary = reviewartifact.ShortLabel(summary, 150)
		}
		result.items = append(result.items, row)
	}
	if len(warnings) > 0 {
		result.issues = append(result.issues, SourceIssue{Source: "agent findings and your words", Reason: "some files could not be read", Detail: warnings[0]})
	}
	return result, err
}

var gmailMessageURL = regexp.MustCompile(`^https://mail\.google\.com/mail/(?:u/[0-9]+/)?#(?:inbox|all|sent)/[A-Za-z0-9_-]+$`)

func loadNarrateMail(homePath string, now time.Time) (narrateArrivals, error) {
	report, err := observation.LoadSourceIntakeProjection(homePath, now, 0)
	var result narrateArrivals
	seen := make(map[string]int)
	for _, row := range report.Rows {
		if row.SourceKind != "inbox" || row.ObservationKind != "support_message" || row.Privacy == "secret" {
			continue
		}
		var refs []string
		for _, ref := range row.EvidenceRefs {
			if strings.HasPrefix(ref, "gmail:") || strings.HasPrefix(ref, "inbox:gmail-msg-") || strings.HasPrefix(ref, "mail:") || gmailMessageURL.MatchString(ref) {
				refs = append(refs, ref)
			}
		}
		refs = append(refs, row.AppliedIDs...)
		summary := reviewartifact.FirstNonEmpty(row.Title, "Support message for "+narrateAppName(row.SubjectID))
		item := narrateArrival(row.ObservationID, "Mail",
			reviewartifact.FirstNonEmpty(row.SourceCapturedAt, row.ObservedAt, row.GeneratedAt), summary, refs...)
		item.Fold = true
		if i, ok := seen[row.ObservationID]; ok {
			prior := &result.items[i]
			prior.Refs = append(prior.Refs, item.Refs...)
			if !item.ArrivedAt.IsZero() && (prior.ArrivedAt.IsZero() || item.ArrivedAt.Before(prior.ArrivedAt)) {
				prior.ArrivedAt = item.ArrivedAt
			}
			continue
		}
		seen[row.ObservationID] = len(result.items)
		result.items = append(result.items, item)
	}
	return result, err
}

func loadNarrateStoreNumbers(homePath string) (narrateArrivals, error) {
	signals, err := product.LoadProductSignals(homePath, "")
	var result narrateArrivals
	for _, s := range signals {
		switch s.Surface {
		case "app_store", "app-store-page", "app-store-search", "app_store_search":
			summary := fmt.Sprintf("%s · %s · %g", narrateAppName(s.ProductID), strings.ReplaceAll(s.MetricName, "_", " "), s.After)
			row := narrateArrival(s.ID, "App Store", reviewartifact.FirstNonEmpty(s.RecordedAt, s.ObservedAt), summary)
			row.Informational = true
			result.items = append(result.items, row)
		}
	}
	return result, err
}

func narrateAppName(productID string) string {
	return strings.ReplaceAll(strings.TrimPrefix(productID, "product:"), "-", " ")
}

func loadNarrateAlarms(ctx context.Context, homePath string, now time.Time) (narrateArrivals, error) {
	report, err := reviewqueue.JobHealthQueue(ctx, homePath, now)
	if err != nil {
		return narrateArrivals{}, err
	}
	var result narrateArrivals
	for _, item := range report.Items {
		if item.CreatedAt == "" || item.OperatorSummary == "" {
			continue
		}
		row := narrateArrival(item.ID, "Alarm", item.CreatedAt, item.OperatorSummary, item.JSONPath)
		if item.Resolution != nil {
			resolution := item.Resolution
			row.Decisions = []Outcome{{ID: resolution.ID, Summary: reviewartifact.FirstNonEmpty(resolution.Reason, resolution.Decision)}}

		}
		result.items = append(result.items, row)
	}
	return result, nil
}

type indexedWork struct {
	outcomes map[string][]Outcome
	warnings []string
}

func loadNarrateWorkOutcomes(ctx context.Context, homePath string, archivesSince time.Time) (indexedWork, error) {
	store, err := work.OpenReadOnly(homePath)
	if err != nil {
		return indexedWork{}, err
	}
	works, warnings, err := store.ArchivedWorksSince(ctx, archivesSince)
	if err != nil {
		return indexedWork{}, err
	}
	return indexNarrateWork(works, warnings), nil
}

func indexNarrateWork(works []envelope.WorkEnvelope, warnings []string) indexedWork {
	out := make(map[string][]Outcome)
	for _, item := range works {
		result := Outcome{ID: item.ID, Summary: item.SuccessPredicate, State: item.State}
		if item.Privacy == "secret" {
			result.ID = ""
			result.Summary = "Private work exists"
		}
		refs := append([]string{item.ID}, item.EvidenceRefs...)
		refs = append(refs, item.MemoryCandidateIDs...)
		refs = append(refs, item.ArtifactIDs...)
		refs = append(refs, item.VerificationIDs...)
		refs = append(refs, findingRefPattern.FindAllString(item.SuccessPredicate, -1)...)
		refs = append(refs, findingRefPattern.FindAllString(item.DesiredOutcome, -1)...)
		for _, ref := range refs {
			out[narrateRef(ref)] = append(out[narrateRef(ref)], result)
		}
	}
	return indexedWork{outcomes: out, warnings: warnings}
}

var findingRefPattern = regexp.MustCompile(`\bfind_[0-9a-f]{12}\b`)

func loadNarrateDecisionOutcomes(homePath string) (map[string][]Outcome, error) {
	store, err := mem.OpenScan(homePath)
	if err != nil {
		return nil, err
	}
	claims, err := store.AllCurrent()
	if err != nil {
		return nil, err
	}
	out := make(map[string][]Outcome)
	for _, claim := range decisions.AllActiveDecisions(claims) {
		result := Outcome{ID: decisions.CanonicalRef(claim), Summary: claim.Object}
		if claim.Visibility == "sealed" {
			result = Outcome{Summary: "Private decision exists"}
		}
		for _, ref := range claim.EvidenceRefs {
			key := narrateRef(ref)
			out[key] = append(out[key], result)
		}
	}
	return out, nil
}

func narrateRef(ref string) string {
	if strings.HasPrefix(ref, "candidate://") {
		kind, id, ok := strings.Cut(strings.TrimPrefix(ref, "candidate://"), "/")
		if ok && candidates.Known(candidates.Kind(kind)) && !strings.Contains(id, "/") {
			return id
		}
	}
	for _, prefix := range []string{"finding://", "finding:", "source-observation:", "observation:"} {
		if value, ok := strings.CutPrefix(ref, prefix); ok {
			return value
		}
	}
	return ref
}

var narrateIDs = regexp.MustCompile(`(?i)\b(?:(?:decision|finding|candidate|work|receipt)://[^\s),;]+|(?:work|rec|tr|act|pol|claim|find|ctx|jhp|review|srcobs|ratt|sig|src_cand)_[0-9a-f]{8,}|DEC-[0-9]+)\b`)

func PlainText(value string) string {
	return strings.Join(strings.Fields(narrateIDs.ReplaceAllString(value, "")), " ")
}

func PrintChanges(changes *Changes) {
	if changes == nil {
		return
	}
	fmt.Printf("What arrived since %s\n", time.Unix(changes.Since.Unix(), 0).Format("2 Jan 15:04 MST"))
	for _, issue := range changes.Skipped {
		fmt.Printf("%s · %s.\n", issue.Source, issue.Reason)
	}
	c := changes.Counts
	fmt.Printf("%d arrived · %d from the backlog · %d with action · %d with nothing yet · %d folded\n",
		c.TotalArrived, c.Backlog, c.WithAction, c.NothingYet, c.Folded)
	if c.Unknown > 0 {
		fmt.Printf("%d outcomes could not be checked.\n", c.Unknown)
	}
	for _, issue := range changes.Partial {
		fmt.Printf("%s · %s.\n", issue.Source, issue.Reason)
	}
	if c.TotalArrived+c.Backlog == 0 && !changes.ArrivalsPartial {
		fmt.Println("No new items in the sources read.")
	}
	for _, row := range changes.Items {
		outcomes := make([]string, 0, len(row.Work)+len(row.Decisions))
		for _, work := range row.Work {
			outcomes = append(outcomes, fmt.Sprintf("Work %s (%s)", PlainText(work.Summary), work.State))
		}
		for _, decision := range row.Decisions {
			outcomes = append(outcomes, "Decision "+PlainText(decision.Summary))
		}
		outcome := row.Status
		if len(outcomes) > 0 {
			outcome = strings.Join(outcomes, " · ")
			if row.Status != "action recorded" {
				outcome += " · " + row.Status
			}
		}
		age := ""
		if row.Overdue {
			age = "Over 24h · "
		}
		fmt.Printf("%s%s · %s — %s\n", age, row.Source, PlainText(row.Summary), outcome)
	}
}
