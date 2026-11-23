package main

import (
	"reflect"
	"testing"

	"compound/internal/attention"
	"compound/internal/operatornotice"
)

func TestAttentionCountsExactOpenPhoneItemsWithoutDroppingOthers(t *testing.T) {
	group := attention.Group{
		Key: "work", Band: attention.BandNeedsYou, Source: attention.SourceWorkbench,
		Count: 3, ItemIDs: []string{"first", "second", "third"}, OperatorSummary: "Three held items.",
	}
	report := attention.Report{
		Counts: attention.Counts{NeedsYou: 3, NeedsYouGroups: 1, BlockedOnYou: 3},
		Groups: []attention.Group{group}, Top: &group,
	}
	questions := []operatornotice.PhoneView{
		{ID: "rq_1", ItemID: "first", Status: "open", Line: "Exact first question?"},
		{ID: "rq_2", ItemID: "second", Status: "issued", Line: "Exact second question?"},
		{ID: "rq_3", ItemID: "third", Status: "defaulted", Line: "Expired question?"},
		{ID: "rq_4", ItemID: "closed", Status: "open", Line: "Already closed question?"},
	}
	presentAttentionPhoneQuestions(&report, questions)
	if report.Counts.NeedsYou != 3 || report.Counts.ActionableNow != 2 || report.Counts.NeedsYouGroups != 3 {
		t.Fatalf("unexpected counts: %+v", report.Counts)
	}
	for i, id := range group.ItemIDs {
		if !reflect.DeepEqual(report.Groups[i].ItemIDs, []string{id}) {
			t.Fatalf("lost source identity %q: %+v", id, report.Groups)
		}
	}
	if report.Top.PhoneQuestionID != "rq_1" || report.Groups[1].OperatorSummary != questions[1].Line || report.Groups[2].PhoneQuestionID != "" {
		t.Fatalf("wrong active questions: %+v", report.Groups)
	}
}

// The remainder of a group whose items moved to phone lines keeps its next
// step as copy-only. A one-click batch on the original membership must not
// become one click on the narrower set, and must not count as actionable.
func TestAttentionPhoneRemainderKeepsCopyOnlyNextStep(t *testing.T) {
	group := attention.Group{
		Key: "reviews", Band: attention.BandNeedsYou, Source: attention.SourceReviews,
		Count: 2, ItemIDs: []string{"asked", "left"}, OperatorSummary: "Two review items.",
		Action: &attention.Action{ID: "batch", Label: "Approve all", Argv: []string{"compound", "reviews", "approve"}, Kind: attention.ActionBatch},
	}
	report := attention.Report{
		Counts: attention.Counts{NeedsYou: 2, NeedsYouGroups: 1, ActionableNow: 1},
		Groups: []attention.Group{group}, Top: &group,
	}
	presentAttentionPhoneQuestions(&report, []operatornotice.PhoneView{{ID: "rq_1", ItemID: "asked", Status: "open", Line: "Exact question?"}})
	if len(report.Groups) != 2 || report.Counts.ActionableNow != 1 {
		t.Fatalf("unexpected groups or counts: %+v %+v", report.Groups, report.Counts)
	}
	rest := report.Groups[1]
	if !reflect.DeepEqual(rest.ItemIDs, []string{"left"}) || rest.Action == nil {
		t.Fatalf("remainder lost its next step: %+v", rest)
	}
	if rest.Action.ID != "batch" || rest.Action.Kind != attention.ActionCopyOnly || !rest.Action.RequiresConfirmation ||
		!reflect.DeepEqual(rest.Action.Argv, []string{"compound", "reviews", "approve"}) {
		t.Fatalf("remainder action = %+v", rest.Action)
	}
	if group.Action.Kind != attention.ActionBatch {
		t.Fatalf("source action was mutated: %+v", group.Action)
	}
}
