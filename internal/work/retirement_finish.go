package work

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"compound/internal/authority/gitrepository"
	"compound/internal/envelope"
)

// FinishReviewedRetirement uses the ordinary capture, guarded advances, and terminal
// close. Recovery starts here, never at the Git mutator. Every intermediate write
// either reserves an exact predecessor or replays the already recorded action.
func (s *Store) FinishReviewedRetirement(plan gitrepository.WorktreeRetirementPlan, authorization gitrepository.WorktreeRetirementReviewReport, result gitrepository.WorktreeRetirementResult, actor, evidenceRef string, now time.Time) (CloseResult, error) {
	var empty CloseResult
	workID := plan.OwnerProof.WorkID
	if actor != plan.OwnerProof.LeaseHolder || result.Actor != actor || result.Status != "completed" || result.PlanID != plan.ID || result.AuthorizationDigest != authorization.AuthorizationDigest {
		return empty, fmt.Errorf("finish requires the exact completed retirement and its original holder")
	}
	w, err := s.Get(workID)
	if err != nil {
		return empty, err
	}
	// A terminal event may already be durable while lease release is pending.
	// Submit the identical guarded close input to the owner of that transaction.
	pending, present, err := s.loadClosePending(workID)
	if err != nil {
		return empty, err
	}
	if present {
		for _, b := range pending.SourceWork.NonSourceDelivery {
			if b.ActionIntentID == result.ActionIntentID && b.Kind == envelope.DeliveryWorktreeRetirement && b.RetirementClosureAuthority != "" && (evidenceRef == "" || evidenceRef == b.EvidenceRef) {
				return s.replayRetirementClose(pending, actor, plan.ID, result.ReceiptID, b.EvidenceRef, now)
			}
		}
		return empty, fmt.Errorf("pending close does not match the retirement")
	}
	if w.State == "running" {
		if authorization.Decision != gitrepository.AuthorizeRetirementAndClose {
			return empty, fmt.Errorf("automatic capture requires a combined review and its original running generation")
		}
		readbackID := idFor("act_", "retirement-delivery-readback", workID, "finish-"+result.ID)
		var capture NonSourceDeliveryCaptureResult
		if latestActionIntentID(w) == readbackID {
			capture, err = s.recoverRetirementCapture(w, readbackID, result.ActionIntentID, actor)
			if err != nil {
				return empty, err
			}
		} else {
			if evidenceRef != "" {
				return empty, fmt.Errorf("no completed capture in the running generation")
			}
			capture, err = s.CaptureWorktreeRetirementDelivery(workID, WorktreeRetirementDeliveryCaptureRequest{
				SchemaVersion: WorktreeRetirementDeliveryCaptureSchema, CaptureID: "finish-" + result.ID,
				PlanPath: authorization.PlanPath, ReviewReportPath: authorization.ReviewPath, ResultPath: result.ResultPath,
				ExpectedWorkState: "running", ExpectedPolicyDecisionID: result.PolicyDecisionID, ExpectedActionIntentID: result.ActionIntentID,
			}, actor, now)
			if err != nil {
				return empty, err
			}
		}
		if evidenceRef != "" && evidenceRef != capture.Delivery.EvidenceRef {
			return empty, fmt.Errorf("requested manifest does not match the completed capture")
		}
		ref, err := s.retirementClosureAuthority(workID, actor, capture.Delivery)
		if err != nil {
			return empty, err
		}
		if ref != authorization.AuthorizationDigest || capture.Delivery.ActionIntentID != result.ActionIntentID {
			return empty, fmt.Errorf("captured closure differs from reviewed retirement")
		}
		w, err = s.Get(workID)
		if err != nil {
			return empty, err
		}
		if w.State != "running" || latestActionIntentID(w) != capture.ActionID {
			return empty, fmt.Errorf("work changed after capture; re-read before finishing")
		}
		evidenceRef = capture.Delivery.EvidenceRef
		w, err = s.Advance(workID, AdvanceInput{Actor: actor, To: "verifying", ArtifactID: evidenceRef, VerificationID: result.ReceiptID,
			ExpectedWorkState: "running", ExpectedPolicyDecisionID: w.PolicyDecisionID, ExpectedActionIntentID: capture.ActionID}, now)
		if err != nil {
			return empty, err
		}
	}
	if w.State != "verifying" && w.State != "completed" {
		return empty, fmt.Errorf("cannot finish retirement from %s", w.State)
	}
	var bound bool
	for _, binding := range w.NonSourceDelivery {
		if binding.ActionIntentID == result.ActionIntentID {
			if binding.Kind != envelope.DeliveryWorktreeRetirement || (evidenceRef != "" && evidenceRef != binding.EvidenceRef) {
				return empty, fmt.Errorf("conflicting retirement binding")
			}
			bound = true
			evidenceRef = binding.EvidenceRef
		}
	}
	if evidenceRef == "" {
		// The transition to verifying attaches the removal receipt and one manifest.
		_, events, err := s.Show(workID)
		if err != nil {
			return empty, err
		}
		for _, event := range events {
			if event.From != "running" || event.To != "verifying" || !slices.Contains(event.Attached, result.ReceiptID) {
				continue
			}
			for _, id := range event.Attached {
				if strings.HasPrefix(id, "artifact:sha256:") {
					if evidenceRef != "" && evidenceRef != id {
						return empty, fmt.Errorf("ambiguous retirement capture")
					}
					evidenceRef = id
				}
			}
		}
	}
	request := ActionDeliveryRequest{ActionIntentID: result.ActionIntentID, Kind: envelope.DeliveryWorktreeRetirement, EvidenceRef: evidenceRef}
	if _, err := s.retirementClosureAuthority(workID, actor, request); err != nil {
		return empty, err
	}
	actual, err := s.VerifiedRetirementForClosure(workID, result.ActionIntentID, evidenceRef)
	if err != nil {
		return empty, err
	}
	if actual.Result.ResultDigest != result.ResultDigest || actual.Plan.PlanDigest != plan.PlanDigest {
		return empty, fmt.Errorf("capture belongs to a different retirement")
	}
	if !bound {
		if w.State != "verifying" {
			return empty, fmt.Errorf("terminal record has no exact retirement binding")
		}
		w, err = s.Advance(workID, AdvanceInput{Actor: actor, To: w.State, ExpectedWorkState: w.State,
			ExpectedPolicyDecisionID: w.PolicyDecisionID, ExpectedActionIntentID: latestActionIntentID(w), NonSourceDelivery: &request}, now)
		if err != nil {
			return empty, err
		}
	}
	return s.Close(workID, retirementCloseInput(w, actor, plan.ID, result.ReceiptID, evidenceRef), now)
}
func retirementCloseInput(w envelope.WorkEnvelope, actor, planID, receiptID, evidenceRef string) CloseInput {
	return CloseInput{Actor: actor, Outcome: "completed", MoveType: "control_plane_repair", Changed: true,
		Summary: "Retired the reviewed checkout and verified recovery for " + planID, ProofRefs: []string{evidenceRef, receiptID},
		ExpectedWorkState: w.State, ExpectedPolicyDecisionID: w.PolicyDecisionID, ExpectedActionIntentID: latestActionIntentID(w)}
}

// The capture's native completion and action retain the exact manifest in custody.
// This replay never reopens the original files.
func (s *Store) recoverRetirementCapture(w envelope.WorkEnvelope, id, originalID, actor string) (NonSourceDeliveryCaptureResult, error) {
	var out NonSourceDeliveryCaptureResult
	done, exists, _, err := s.preflightReceiptedActionCompletion(w.ID, id)
	if err != nil {
		return out, err
	}
	if !exists || done.PolicyDecisionID != w.PolicyDecisionID {
		return out, fmt.Errorf("retirement capture has no exact completed generation")
	}
	var action envelope.ActionIntent
	var receipt envelope.Receipt
	if err := s.readEventJSON(id, &action); err != nil {
		return out, err
	}
	if err := s.readEventJSON(done.ReceiptID, &receipt); err != nil {
		return out, err
	}
	digest, err := exactReceiptedActionDigest(receipt)
	if err != nil || digest != done.ReceiptSHA256 || action.Actor != actor || action.IDs.WorkID != w.ID || action.Capability != "work.retirement-delivery" || !slices.Contains(action.EvidenceRefs, originalID) {
		return out, fmt.Errorf("retirement capture differs from its completed receipt")
	}
	for _, field := range action.EvidenceRefs {
		ref, found := strings.CutPrefix(field, "retirement-closure-capture:")
		if !found {
			continue
		}
		if out.ActionID != "" || !slices.Contains(receipt.ProofRefs, field) || !slices.Contains(receipt.ProofRefs, ref) {
			return out, fmt.Errorf("ambiguous or unauthenticated captured manifest")
		}
		out.ActionID = id
		out.Delivery = ActionDeliveryRequest{ActionIntentID: originalID, Kind: envelope.DeliveryWorktreeRetirement, EvidenceRef: ref}
	}
	if out.ActionID == "" {
		return out, fmt.Errorf("completed retirement capture lacks a manifest")
	}
	// Validate recovery bytes before the lifecycle transition, even on a retry.
	var original envelope.ActionIntent
	if err := s.readEventJSON(originalID, &original); err != nil {
		return out, err
	}
	return out, s.validateRetirementDeliveryEvidence(w, original, out.Delivery.EvidenceRef)
}

func (s *Store) replayRetirementClose(p closePending, actor, planID, receiptID, evidenceRef string, now time.Time) (CloseResult, error) {
	return s.Close(p.WorkID, retirementCloseInput(p.SourceWork, actor, planID, receiptID, evidenceRef), now)
}
