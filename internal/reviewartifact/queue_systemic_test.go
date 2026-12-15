package reviewartifact

import (
	"testing"
	"time"
)

func systemicReviewItem(area, groupKey, id string, actions ...Action) QueueItem {
	return QueueItem{
		Area:      area,
		ID:        id,
		Status:    "review_required",
		Readiness: "needs_review",
		GroupKey:  groupKey,
		Actions:   actions,
	}
}

func TestSystemicBlockerAbsentWhenGroupHasValidBundle(t *testing.T) {
	signed := validReviewAuthorityAction(t, time.Date(2026, 7, 17, 9, 0, 0, 0, time.UTC), "compound://policy/effective")
	report := QueueReport{Items: []QueueItem{
		systemicReviewItem("owner-alpha", "owner-alpha|a", "item_a", signed),
	}}
	Recount(&report)

	if len(report.Groups) != 1 || report.Groups[0].SafeBatchAction == nil || report.Groups[0].TerminalReason != "" {
		t.Fatalf("valid bundle should expose a group action: %+v", report.Groups)
	}
	if got := groupConsoleBlockedReason(report.Groups[0]); got != "" {
		t.Fatalf("signed, current, allowed group must not be blocked: %q", got)
	}
	if report.SystemicBlocker != nil {
		t.Fatalf("one actionable group must not surface a systemic blocker: %+v", report.SystemicBlocker)
	}
}

func TestSystemicBlockerPreservesInvalidAuthorityReason(t *testing.T) {
	signed := validReviewAuthorityAction(t, time.Date(2026, 7, 17, 9, 0, 0, 0, time.UTC), "compound://policy/effective")
	partial := cloneReviewAuthorityAction(signed)
	partial.PolicyDecision = nil

	report := QueueReport{Items: []QueueItem{
		systemicReviewItem("owner-beta", "owner-beta|b", "item_b", partial),
	}}
	Recount(&report)

	group := report.Groups[0]
	if group.SafeBatchAction != nil {
		t.Fatalf("partial authority bundle must not expose a batch action: %+v", group.SafeBatchAction)
	}
	const wantTerminal = "owner authority bundle is incomplete or invalid; review item details before acting"
	if group.TerminalReason != wantTerminal {
		t.Fatalf("queueGroupAction must preserve the exact blocked reason: %q", group.TerminalReason)
	}
	if got := groupConsoleBlockedReason(group); got != systemicNoAuthorityReason {
		t.Fatalf("a partial bundle parses to nothing on the console: %q", got)
	}
}

func TestSystemicBlockerPopulatedWhenAllGroupsShareOneReason(t *testing.T) {
	legacy := Action{ID: "owner_action", Label: "Apply", Command: "compound owner apply", Argv: []string{"compound", "owner", "apply"}}
	report := QueueReport{Items: []QueueItem{
		systemicReviewItem("owner-a", "owner-a|1", "item_1", legacy),
		systemicReviewItem("owner-b", "owner-b|2", "item_2", legacy),
		systemicReviewItem("owner-c", "owner-c|3", "item_3", legacy),
	}}
	Recount(&report)

	if len(report.Groups) != 3 {
		t.Fatalf("want 3 groups: %+v", report.Groups)
	}
	if report.SystemicBlocker == nil {
		t.Fatal("all groups blocked for one reason must surface a systemic blocker")
	}
	if report.SystemicBlocker.Reason != systemicNoAuthorityReason || report.SystemicBlocker.AffectedGroupCount != 3 {
		t.Fatalf("bad systemic blocker: %+v", report.SystemicBlocker)
	}
	for _, group := range report.Groups {
		if group.SafeBatchAction == nil {
			t.Fatalf("legacy action must remain exposed for non-authority consumers: %+v", group)
		}
	}
}

func TestSystemicBlockerAbsentWhenReasonsDiffer(t *testing.T) {
	signed := validReviewAuthorityAction(t, time.Date(2026, 7, 17, 9, 0, 0, 0, time.UTC), "compound://policy/effective")
	legacy := Action{ID: "owner_action", Label: "Apply", Command: "compound owner apply", Argv: []string{"compound", "owner", "apply"}}
	report := QueueReport{Items: []QueueItem{
		systemicReviewItem("owner-a", "owner-a|1", "item_1", signed),
		systemicReviewItem("owner-b", "owner-b|2", "item_2", legacy),
	}}
	Recount(&report)

	if len(report.Groups) != 2 {
		t.Fatalf("want 2 groups: %+v", report.Groups)
	}
	reasons := map[string]bool{
		groupConsoleBlockedReason(report.Groups[0]): true,
		groupConsoleBlockedReason(report.Groups[1]): true,
	}
	if !reasons[""] || !reasons[systemicNoAuthorityReason] {
		t.Fatalf("fixture must mix an actionable group with a blocked one: %v", reasons)
	}
	if report.SystemicBlocker != nil {
		t.Fatalf("a mix of actionable and blocked groups must not collapse to one banner: %+v", report.SystemicBlocker)
	}
}
