package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"compound/internal/activity"
	"compound/internal/attention"
	"compound/internal/home"
	"compound/internal/hookplan"
	"compound/internal/operatornotice"
	"compound/internal/product"
	"compound/internal/work"
)

const attentionUsage = "usage: compound attention [--json] [--receipt-only-grade tidy] [--home P]"

func cmdAttention(args []string) {
	if hasUsageFlag(args) {
		fmt.Println(attentionUsage)
		return
	}
	jsonOut := false
	homeFlag := ""
	receiptOnlyGrade := ""
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--json":
			jsonOut = true
		case "--receipt-only-grade":
			if i+1 >= len(args) || args[i+1] != attention.RiskGradeTidy {
				fmt.Fprintln(os.Stderr, attentionUsage)
				os.Exit(2)
			}
			i++
			receiptOnlyGrade = attention.RiskGradeTidy
		case "--home":
			if i+1 >= len(args) || strings.TrimSpace(args[i+1]) == "" {
				fmt.Fprintln(os.Stderr, attentionUsage)
				os.Exit(2)
			}
			i++
			homeFlag = strings.TrimSpace(args[i])
		default:
			fmt.Fprintln(os.Stderr, attentionUsage)
			os.Exit(2)
		}
	}

	homePath, err := home.Resolve(homeFlag)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err, "(run `compound home init`)")
		os.Exit(1)
	}
	// Read-only by registry contract: attention inspects the ledger and must
	// not materialize work/ or events/ just by looking (see work.OpenReadOnly).
	store, err := work.OpenReadOnly(homePath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	now := time.Now()
	reviews, err := buildReviewQueueReport(homePath, "", false)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	// One Workbench build serves both consumers below. attention.Build never
	// reads Recent, so ExecutorsProjection's RecentLimit 8 is the binding
	// requirement; building twice (5 here, 8 inside the projection) walked
	// the whole event store twice per invocation.
	workbench, err := store.Workbench(now, work.WorkbenchOptions{RecentLimit: 8})
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	executors, err := store.ExecutorsProjection(now, work.ExecutorsProjectionOptions{Workbench: &workbench})
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	questions, err := operatornotice.ReadPhoneQuestions(homePath, now)
	if err != nil {
		fmt.Fprintln(os.Stderr, "warning: phone questions not read:", err)
	}
	report := attention.Build(attentionSources(attention.Inputs{
		Reviews:               &reviews,
		Workbench:             &workbench,
		Executors:             &executors,
		Activity:              activityAttentionInput(homePath, &workbench, now),
		Work:                  attentionWorkLookup{store: store},
		OperatorQuestionItems: askedPhoneItems(questions),
	}, homePath, now), now)
	questions = liveAttentionPhoneQuestions(report, questions)
	presentAttentionPhoneQuestions(&report, questions)
	if jsonOut {
		operatorAttention, err := hookplan.ReadOperatorAttention(hookplan.OperatorAttentionRequest{
			HomePath: homePath,
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
		payload := struct {
			attention.Report
			OperatorAttention hookplan.OperatorAttentionProjection `json:"operator_attention"`
			PhoneQuestions    []operatornotice.PhoneView           `json:"phone_questions"`
		}{
			Report:            report,
			OperatorAttention: operatorAttention,
			PhoneQuestions:    questions,
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", " ")
		if err := enc.Encode(payload); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
		return
	}
	for _, question := range questions {
		if question.Status != "open" && question.Status != "issued" {
			fmt.Printf("%s %s %s\n", question.ID, question.Status, question.Answer)
		}
	}
	if receiptOnlyGrade == "" {
		printAttentionText(report)
		return
	}
	printAttentionTextWithReceiptOnlyGrade(report, receiptOnlyGrade)
}

// askedPhoneItems names the items with an open or issued phone question.
func askedPhoneItems(questions []operatornotice.PhoneView) []string {
	var out []string
	for _, q := range questions {
		if q.Status == "open" || q.Status == "issued" {
			out = append(out, q.ItemID)
		}
	}
	return out
}

func liveAttentionPhoneQuestions(report attention.Report, questions []operatornotice.PhoneView) []operatornotice.PhoneView {
	live := map[string]bool{}
	for _, group := range report.Groups {
		if group.Band == attention.BandNeedsYou && group.Source != attention.SourceMemory {
			for _, id := range group.ItemIDs {
				live[id] = true
			}
		}
	}
	out := make([]operatornotice.PhoneView, 0, len(questions))
	for _, question := range questions {
		if live[question.ItemID] && question.Status != "withdrawn" {
			out = append(out, question)
		}
	}
	return out
}

// Present each open question at its source item's position. The source ID
// remains in the report even when the phone text replaces a batch summary.
func presentAttentionPhoneQuestions(report *attention.Report, questions []operatornotice.PhoneView) {
	open := make(map[string]operatornotice.PhoneView)
	for _, q := range questions {
		if q.Status == "open" || q.Status == "issued" {
			open[q.ItemID] = q
		}
	}
	if len(open) == 0 {
		return
	}
	groups := make([]attention.Group, 0, len(report.Groups))
	for _, group := range report.Groups {
		if group.Band != attention.BandNeedsYou || group.Source == attention.SourceMemory || group.Count != len(group.ItemIDs) {
			groups = append(groups, group)
			continue
		}
		left := make([]string, 0, group.Count)
		displayed := 0
		for _, id := range group.ItemIDs {
			q, ok := open[id]
			if !ok {
				left = append(left, id)
				continue
			}
			card := group
			card.Key += "|phone|" + q.ID
			card.PhoneQuestionID, card.OperatorSummary, card.OperatorUnlock = q.ID, q.Line, ""
			card.ItemIDs, card.Items = []string{id}, attentionItemsForIDs(group.Items, []string{id})
			card.Count, card.RecordCount, card.Action, card.NeedsWording = 1, 0, nil, false
			groups = append(groups, card)
			displayed++
		}
		if displayed == 0 {
			groups = append(groups, group)
			continue
		}
		report.Counts.ActionableNow += displayed
		report.Counts.NeedsYouGroups += displayed - 1
		if len(left) == 0 {
			if group.Action != nil && group.Action.Kind != attention.ActionCopyOnly {
				report.Counts.ActionableNow--
			}
			continue
		}
		group.Count, group.RecordCount, group.ItemIDs = len(left), 0, left
		group.Items = attentionItemsForIDs(group.Items, left)
		group.OperatorSummary = fmt.Sprintf("%d remaining items in %s need a decision.", group.Count, group.Area)
		group.OperatorUnlock = ""
		if group.Action != nil && group.Action.Kind != attention.ActionCopyOnly {
			report.Counts.ActionableNow--
		}
		// A one-click batch action belongs to its original membership, so the
		// remainder keeps it only as a copy-only next step that asks for
		// confirmation. It never runs on the narrower set by one click.
		if group.Action != nil {
			action := *group.Action
			action.Argv = append([]string{}, group.Action.Argv...)
			action.Kind, action.RequiresConfirmation = attention.ActionCopyOnly, true
			group.Action = &action
		}
		groups = append(groups, group)
		report.Counts.NeedsYouGroups++
	}
	report.Groups = groups
	if report.Top != nil && len(groups) > 0 {
		report.Top = &groups[0]
	}
}

func attentionItemsForIDs(items []attention.ItemRef, ids []string) []attention.ItemRef {
	var result []attention.ItemRef
	for _, item := range items {
		for _, id := range ids {
			if item.ID == id {
				result = append(result, item)
				break
			}
		}
	}
	return result
}

// attentionWorkLookup reads the current state of work an answer named,
// through the read-only work store.
type attentionWorkLookup struct{ store *work.Store }

func (l attentionWorkLookup) WorkState(workID string) (string, bool) {
	w, err := l.store.Get(workID)
	if err != nil {
		return "", false
	}
	return w.State, true
}

// attentionRules reads his standing grants the way the policy owner loads
// them (policy.yaml plus the installed registry) for the covered_by_rule
// band. A read failure warns and returns nil: nothing then leaves his list.
func attentionSources(in attention.Inputs, homePath string, now time.Time) attention.Inputs {
	in.DraftPlaceholders = []string{product.HypothesisDraftExpectedEffectPlaceholderPrefix}
	for _, source := range attention.SourceReaders(homePath, now) {
		if err := source.Load(&in); err != nil {
			fmt.Fprintf(os.Stderr, "warning: %s not read: %v\n", source.Name, err)
		}
	}
	if in.MemoryProposals != nil && len(in.MemoryProposals.Warnings) > 0 {
		fmt.Fprintf(os.Stderr, "warning: memory proposals partially read: %s\n", in.MemoryProposals.Warnings[0])
	}
	return in
}

// activityAttentionMaxAgeDays bounds how old the latest span day may be before the activity read
// yields nothing: a sensor that stopped draining weeks ago must not squat a stale block on the
// attention board. Staleness-gating over memory is the attention norm; freshness metadata alone
// would still rank a dead sensor's last day every morning.
const activityAttentionMaxAgeDays = 3

// activityAttentionInput is the decision-13 additive activity read: latest persisted span day ->
// activity.InferDay against the workbench's visible envelope/receipt timestamps ->
// attention.ActivityDayInput. Nil in every quiet case (no spans, stale spans, zero unaccounted
// blocks). A read error warns on stderr but never blocks the board — this input is enrichment; the
// attention projection is the product.
func activityAttentionInput(homePath string, workbench *work.WorkbenchReport, now time.Time) *attention.ActivityDayInput {
	day, ok, err := activity.LatestSpanDay(homePath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "warning: activity read skipped:", err)
		return nil
	}
	if !ok {
		return nil
	}
	dayStart, err := time.Parse("2006-01-02", day)
	if err != nil || now.UTC().Sub(dayStart) > time.Duration(activityAttentionMaxAgeDays)*24*time.Hour {
		return nil
	}
	spanFile, ok, err := activity.ReadSpanFile(homePath, day)
	if err != nil {
		fmt.Fprintln(os.Stderr, "warning: activity read skipped:", err)
		return nil
	}
	if !ok {
		return nil
	}
	inference := activity.InferDay(day, spanFile.Spans, workbenchWorkActivities(workbench))
	if len(inference.UnaccountedBlocks) == 0 {
		return nil
	}
	input := &attention.ActivityDayInput{
		Date:                inference.Date,
		GeneratedAt:         spanFile.GeneratedAt,
		TotalUnaccountedMin: inference.TotalUnaccountedMin,
	}
	for _, block := range inference.UnaccountedBlocks {
		input.UnaccountedBlocks = append(input.UnaccountedBlocks, attention.ActivityBlock{
			Start:       block.Start,
			End:         block.End,
			ActiveMin:   block.ActiveMin,
			DurationMin: block.DurationMin,
			CategoryMix: block.CategoryMix,
		})
	}
	return input
}

// workbenchWorkActivities extracts every envelope/receipt timestamp the workbench already renders —
// claim times plus run-observation and route-outcome times, across open AND recent items — as the
// reconciliation anchors an activity block is "accounted" against (decision 11: work activity for
// slice 1 = timestamps visible in work.WorkbenchReport).
func workbenchWorkActivities(report *work.WorkbenchReport) []activity.WorkActivity {
	if report == nil {
		return nil
	}
	var out []activity.WorkActivity
	add := func(ref, ts string) {
		at, ok := workTimestamp(ts)
		if !ok {
			return
		}
		out = append(out, activity.WorkActivity{Ref: ref, At: at})
	}
	items := make([]work.WorkbenchItem, 0, len(report.Open)+len(report.Recent))
	items = append(items, report.Open...)
	items = append(items, report.Recent...)
	for _, item := range items {
		add(item.WorkID, item.ClaimedAt)
		for _, obs := range item.RunObservations {
			add(item.WorkID+":"+obs.ID, obs.GeneratedAt)
		}
		for _, route := range item.RouteOutcomes {
			add(item.WorkID+":"+route.ID, route.CreatedAt)
		}
	}
	return out
}

// workTimestamp accepts both timestamp encodings the workbench renders: RFC3339 (run observations,
// route outcomes) and integer epoch values (lease claimed_at is epoch NANOSECONDS, not RFC3339 —
// grep-verified premise correction). Mirrors internal/work's unexported executorClaimedAtTime
// (executors.go:783), which is outside this slice's touch boundary.
func workTimestamp(value string) (time.Time, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, false
	}
	if parsed, err := time.Parse(time.RFC3339, value); err == nil {
		return parsed, true
	}
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	switch {
	case n > 1e16:
		return time.Unix(0, n), true
	case n > 1e13:
		return time.Unix(0, n*int64(time.Microsecond)), true
	case n > 1e11:
		return time.Unix(0, n*int64(time.Millisecond)), true
	default:
		return time.Unix(n, 0), true
	}
}

func printAttentionText(report attention.Report) {
	printAttentionTextWithReceiptOnlyGrade(report, "")
}

func printAttentionTextWithReceiptOnlyGrade(report attention.Report, receiptOnlyGrade string) {
	fmt.Printf("attention needs_you=%d groups=%d actionable_now=%d watching=%d blocked_on_you=%d fallback_groups=%d\n",
		report.Counts.NeedsYou,
		report.Counts.NeedsYouGroups,
		report.Counts.ActionableNow,
		report.Counts.Watching,
		report.Counts.BlockedOnYou,
		report.Counts.FallbackGroups,
	)
	if report.Totals.SetAside > 0 {
		fmt.Printf("set aside as not yours: %d (closed without you: %d, waiting on others: %d) — view with --json\n",
			report.Totals.SetAside,
			report.Totals.ClosedWithoutYou,
			report.Totals.SetAside-report.Totals.ClosedWithoutYou,
		)
	}
	if len(report.Answered) > 0 {
		back := 0
		for _, answer := range report.Answered {
			if answer.StillWaiting {
				back++
			}
		}
		fmt.Printf("answers on file: %d (back in your list: %d) — what came of each, with --json\n", len(report.Answered), back)
	}
	if report.Totals.CoveredByRule > 0 {
		fmt.Printf("covered by your standing rules, not counted: %d (nothing works them yet) — view with --json\n", report.Totals.CoveredByRule)
	}
	groups := report.Groups
	receiptOnlyCount := 0
	if receiptOnlyGrade != "" {
		groups = make([]attention.Group, 0, len(report.Groups))
		for _, group := range report.Groups {
			if group.Band == attention.BandNeedsYou && group.RiskGrade == receiptOnlyGrade {
				receiptOnlyCount += group.Count
				continue
			}
			groups = append(groups, group)
		}
	}
	if receiptOnlyCount > 0 {
		fmt.Printf("%d receipt-only (risk_grade %s) — still in the ledger; view with --json\n", receiptOnlyCount, receiptOnlyGrade)
	}
	limit := len(groups)
	if limit > 10 {
		limit = 10
	}
	for i := 0; i < limit; i++ {
		group := groups[i]
		if group.PhoneQuestionID != "" {
			fmt.Println(group.OperatorSummary)
			continue
		}
		fmt.Printf("- %s %.2f %s/%s count=%d %s",
			attention.Class(group),
			group.Leverage,
			group.Source,
			group.Area,
			group.Count,
			group.OperatorSummary,
		)
		if group.OperatorUnlock != "" {
			fmt.Printf(" unlock=%q", group.OperatorUnlock)
		}
		if group.Action != nil {
			fmt.Printf(" action=%s/%s", group.Action.Kind, group.Action.ID)
		}
		if group.TerminalReason != "" {
			fmt.Printf(" reason=%q", group.TerminalReason)
		}
		fmt.Println()
	}
}
