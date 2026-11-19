package work

import (
	"fmt"
	"slices"

	"compound/internal/authority/gitrepository"
	"compound/internal/envelope"
)

// VerifiedRetirementForClosure resolves the original records and proves an exact
// completed removal before the review adapter may accept an additional decision.
func (s *Store) VerifiedRetirementForClosure(workID, actionID, ref string) (gitrepository.RetirementDelivery, error) {
	var empty gitrepository.RetirementDelivery
	w, err := s.Get(workID)
	if err != nil {
		return empty, err
	}
	if (w.State != "verifying" && w.State != "completed") || !slices.Contains(w.ActionIntentIDs, actionID) {
		return empty, fmt.Errorf("closure review needs the verifying or completed owner of the exact action")
	}
	var original envelope.ActionIntent
	if err := s.readEventJSON(actionID, &original); err != nil {
		return empty, err
	}
	if err := s.validateRetirementDeliveryEvidence(w, original, ref); err != nil {
		return empty, err
	}
	evidence, d, err := s.capturedRetirement(workID, ref)
	if err != nil {
		return empty, err
	}
	if evidence.FailedOutcome != nil || d.Result.ActionIntentID != actionID {
		return empty, fmt.Errorf("closure review requires the completed original removal")
	}
	return d, nil
}

func (s *Store) retirementClosureAuthority(workID, actor string, request ActionDeliveryRequest) (string, error) {
	if request.Kind != envelope.DeliveryWorktreeRetirement {
		return "", fmt.Errorf("non-source delivery binding requires explicit operator provenance")
	}
	evidence, d, err := s.capturedRetirement(workID, request.EvidenceRef)
	if err != nil {
		return "", err
	}
	if evidence.FailedOutcome != nil || d.Result.ActionIntentID != request.ActionIntentID {
		return "", fmt.Errorf("retirement closure authority covers only the exact completed action")
	}
	if d.Authorization.Decision == gitrepository.AuthorizeRetirementAndClose {
		if actor != d.Plan.OwnerProof.LeaseHolder {
			return "", fmt.Errorf("combined retirement closure is bound to its original holder")
		}
		return d.Authorization.AuthorizationDigest, nil
	}
	path, err := d.ClosureReviewPath(s.home)
	if err != nil {
		return "", err
	}
	body, err := readDeliveryCaptureFile(path, privateDeliveryMetadataLimit)
	if err != nil {
		return "", fmt.Errorf("non-source delivery binding requires explicit operator provenance: closure review: %w", err)
	}
	var review gitrepository.RetirementClosureReview
	if err := decodeDeliveryCapture(body, &review); err != nil {
		return "", err
	}
	if err := review.Validate(d.ClosureSubject(request.EvidenceRef)); err != nil {
		return "", err
	}
	if actor != d.Plan.OwnerProof.LeaseHolder && actor != review.BindingActor {
		return "", fmt.Errorf("actor is outside the closure review")
	}
	return "sha256:" + gitrepository.DigestRetirementHex(body), nil
}
