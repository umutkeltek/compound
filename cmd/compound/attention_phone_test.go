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
