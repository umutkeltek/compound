package reviewqueue

import (
	"testing"

	"compound/internal/reviewartifact"
)

// Agent parking is decline-only and limited to named areas whose only open
// step is the ordinary owner action. Any other action, area or state refuses.
func TestCanAgentParkNamesOnlyDeclineSafeAreas(t *testing.T) {
	item := func(area string, actions ...string) reviewartifact.QueueItem {
		out := reviewartifact.QueueItem{ID: "fixture", Area: area, Status: "review_required"}
		for _, id := range actions {
			out.Actions = append(out.Actions, reviewartifact.Action{ID: id})
		}
		return out
	}
	for _, tc := range []struct {
		name string
		item reviewartifact.QueueItem
		want bool
	}{
		{"decision candidate review", item("decision-candidates", "plan_decision_candidate_review"), true},
		{"product hypothesis approval", item("product-hypotheses", "product_hypothesis_approve"), true},
		{"route authority review", item("route-promotions", "route_promotion_authority_review"), true},
		{"decision candidate with a second action", item("decision-candidates", "plan_decision_candidate_review", "accept"), false},
		{"product hypothesis with another action", item("product-hypotheses", "product_hypothesis_verdict"), false},
		{"unlisted area", item("app-store-review", "plan_decision_candidate_review"), false},
	} {
		if got := CanAgentPark(tc.item, nil); got != tc.want {
			t.Errorf("%s: CanAgentPark = %v, want %v", tc.name, got, tc.want)
		}
	}
	resolved := item("product-hypotheses", "product_hypothesis_approve")
	resolved.Resolution = &reviewartifact.ReviewResolution{}
	if CanAgentPark(resolved, nil) {
		t.Error("a resolved item was parkable")
	}
	open := item("decision-candidates", "plan_decision_candidate_review")
	if CanAgentPark(open, &reviewartifact.Action{ID: "batch_accept"}) {
		t.Error("a differing group action was parkable")
	}
}
