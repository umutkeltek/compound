package reviewqueue

import (
	"fmt"
	"reflect"
	"time"

	"compound/internal/envelope"
	"compound/internal/reviewartifact"
	"compound/internal/work"
)

// An agent can decline to act on an internal proposal. The owner action stays
// available after undo and remains the only way to change its target.
func CanAgentPark(item reviewartifact.QueueItem, groupAction *reviewartifact.Action) bool {
	if item.Status != "review_required" || item.Resolution != nil {
		return false
	}
	if groupAction != nil && (len(item.Actions) != 1 || !reflect.DeepEqual(*groupAction, item.Actions[0])) {
		return false
	}
	switch item.Area {
	case "capability-lifecycle-proposals":
		if len(item.Actions) != 3 {
			return false
		}
		want := map[string]bool{"open_work": true, "defer": true, "reject": true}
		for _, action := range item.Actions {
			if !want[action.ID] {
				return false
			}
			delete(want, action.ID)
		}
		return true
	case "harness-edit-proposals":
		return len(item.Actions) == 1 && item.Actions[0].ID == "harness-edit.whitelist"
	case "route-promotions":
		return len(item.Actions) == 1 && (item.Actions[0].ID == "route_promotion_authority_review" || item.Actions[0].ID == "route_promotion_record")
	// The owner action stays the only way to accept a candidate ruling or to
	// approve a hypothesis. Parking records only that an agent read the
	// evidence and declines to act on it.
	case "decision-candidates":
		return len(item.Actions) == 1 && item.Actions[0].ID == "plan_decision_candidate_review"
	case "product-hypotheses":
		return len(item.Actions) == 1 && item.Actions[0].ID == "product_hypothesis_approve"
	default:
		return false
	}
}

func AuthorizeAgentPark(homePath, workID, actor string, item reviewartifact.QueueItem, revision, reason string, now time.Time) error {
	store, err := work.Open(homePath)
	if err != nil {
		return err
	}
	intent := envelope.ActionIntent{
		Header: envelope.Header{
			SchemaVersion: envelope.SVActionIntent,
			ID:            reviewartifact.ID("act_", workID, item.ID, revision, reason, now.UTC().Format(time.RFC3339Nano)),
			CreatedAt:     now.UTC().Format(time.RFC3339),
			Producer:      envelope.Producer{Kind: "cli", Name: "compound"},
			IDs:           envelope.IDs{WorkID: workID},
			Authority:     envelope.Authority{SourceClass: "runtime", Status: "current"},
			Privacy:       "private",
			Risk:          "tier1",
			Uncertainty:   envelope.Uncertainty{Level: "known"},
		},
		Actor: actor, Capability: "review.internal_proposal", Action: "park_internal_proposal",
		Target:        envelope.ActionTarget{Kind: "review_item", ID: item.ID},
		MutationClass: "local_reversible", Reversibility: "easy", BlastRadius: "local",
		Preview:      "Keep the current owner state and park review " + item.ID,
		RollbackPlan: "compound reviews resolve --item " + item.ID + " --undo --reason '<why>'",
	}
	record, err := store.EvaluateAndRecordAction(workID, intent, now)
	if err != nil {
		return err
	}
	if !record.Recorded {
		return fmt.Errorf("parking %s refused by policy %s (%s)", item.ID, record.Decision.ID, record.Decision.Outcome)
	}
	return nil
}
