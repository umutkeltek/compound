package product

import (
	"testing"

	"compound/internal/reviewartifact"
)

func TestProductQueueBillsEveryTerminalWord(t *testing.T) {
	for _, status := range []string{"ok", "applied", "resolved", "accepted", "recorded", "candidate_recorded", "completed"} {
		t.Run("review_"+status, func(t *testing.T) {
			item := &reviewartifact.QueueItem{Area: productReviewArea, ID: "review_" + status, Status: status}
			annotateProductReviewItem(item)
			if item.Readiness != "no_action" {
				t.Fatalf("product review annotator: status %q Readiness = %q, want no_action: a terminal review is finished work, not a missing draft (next_action=%q)", status, item.Readiness, item.NextAction)
			}
		})
		t.Run("action_"+status, func(t *testing.T) {
			item := &reviewartifact.QueueItem{Area: ProductActionReviewArea, ID: "action_" + status, Status: status}
			annotateProductActionReviewItem(item)
			if item.Readiness != "no_action" {
				t.Fatalf("product action review annotator: status %q Readiness = %q, want no_action: a terminal review is finished work, not a missing draft (next_action=%q)", status, item.Readiness, item.NextAction)
			}
		})
	}
}
