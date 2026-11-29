package panel

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"time"

	"compound/internal/envelope"
	"compound/internal/runattempt"
	"compound/internal/work"
)

type panelApplyCheckpoint struct {
	RunAttemptID string           `json:"run_attempt_id"`
	Close        *work.CloseInput `json:"close,omitempty"`
}

func panelApplyWorkID(runID string, generation uint64) string {
	return "work_panel_" + targetDigest(runID+":"+strconv.FormatUint(generation, 10))
}

func panelApplyWorkInput(run Run, proofRefs []string) work.CreateInput {
	return work.CreateInput{
		WorkID:           run.WorkID,
		Owner:            "compound panel",
		Actor:            panelApplyActor,
		SuccessPredicate: fmt.Sprintf("panel apply run %s target_kind %s records governed adjudication results", run.ID, run.TargetKind),
		DesiredOutcome:   fmt.Sprintf("Apply recorded panel verdicts for %s", run.ID),
		NonGoals:         []string{"call live models", "mutate owner files outside COMPOUND_HOME"},
		EvidenceRefs:     proofRefs,
		Risk:             "tier1",
		Privacy:          "private",
	}
}

func panelApplyNeedsRecovery(run Run) bool {
	return run.ApplyCheckpoint != nil || (run.WorkID != "" &&
		(run.Status == "running" || (run.Status == "applied" && (run.ReceiptID == "" || run.TransitionID == ""))))
}

func panelLatestAction(w envelope.WorkEnvelope) string {
	if len(w.ActionIntentIDs) == 0 {
		return ""
	}
	return w.ActionIntentIDs[len(w.ActionIntentIDs)-1]
}

func recoverPanelApply(homePath string, store *Store, run *Run, now func() time.Time) (bool, error) {
	if run.ApplyCheckpoint != nil && (run.ApplyGeneration == 0 ||
		run.WorkID != panelApplyWorkID(run.ID, run.ApplyGeneration) ||
		!runattempt.Valid(run.ApplyCheckpoint.RunAttemptID)) {
		return false, fmt.Errorf("panel apply checkpoint does not bind the current run generation")
	}
	works, err := work.Open(homePath)
	if err != nil {
		return false, err
	}
	current, err := works.Get(run.WorkID)
	if errors.Is(err, os.ErrNotExist) && run.ApplyCheckpoint != nil && run.ApplyCheckpoint.Close == nil {
		return false, restorePanelVerdicts(store, run)
	}
	if err != nil {
		return false, err
	}
	input := panelApplyWorkInput(*run, nil)
	if current.ID != run.WorkID || current.Owner != input.Owner || current.SuccessPredicate != input.SuccessPredicate ||
		current.DesiredOutcome != input.DesiredOutcome || !slices.Contains(current.EvidenceRefs, store.runPath(run.ID)) {
		return false, fmt.Errorf("work %s is not an apply generation for panel run %s", run.WorkID, run.ID)
	}
	if run.ApplyCheckpoint != nil && run.ApplyCheckpoint.Close != nil {
		return true, finishPanelApplyClose(homePath, store, works, run, now)
	}
	if current.State == "completed" {
		return true, restorePanelClose(homePath, store, works, run, current, now)
	}
	if !envelope.IsTerminalWorkState(current.State) {
		if err := stopInterruptedPanelAttempt(homePath, *run, current, now()); err != nil {
			return false, err
		}
		outcome := "failed"
		switch current.State {
		case "ready", "claimed":
			outcome = "cancelled"
		case "running", "verifying", "blocked":
		default:
			return false, fmt.Errorf("panel apply work %s is %s and needs owner reconciliation", run.WorkID, current.State)
		}
		if _, err := works.Close(run.WorkID, work.CloseInput{
			Outcome: outcome, MoveType: "audit_only", Actor: panelApplyActor,
			ExpectedWorkState: current.State, ExpectedPolicyDecisionID: current.PolicyDecisionID,
			ExpectedActionIntentID: panelLatestAction(current),
			Summary:                "Closed interrupted panel apply; a new attempt checks current target state",
			ProofRefs:              []string{store.runPath(run.ID)},
		}, now().UTC()); err != nil {
			return false, fmt.Errorf("close interrupted panel apply %s: %w", run.WorkID, err)
		}
	}
	return false, restorePanelVerdicts(store, run)
}

func stopInterruptedPanelAttempt(homePath string, run Run, current envelope.WorkEnvelope, now time.Time) error {
	if run.ApplyCheckpoint == nil || slices.Contains(current.RunAttemptIDs, run.ApplyCheckpoint.RunAttemptID) {
		return nil
	}
	store := runattempt.Open(homePath)
	attempt, err := store.Get(run.ApplyCheckpoint.RunAttemptID)
	if errors.Is(err, runattempt.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if attempt.WorkID != current.ID || attempt.Actor != panelApplyActor || attempt.Harness != runattempt.HarnessPlaceholder {
		return fmt.Errorf("reserved panel attempt %s does not belong to work %s", attempt.ID, current.ID)
	}
	if runattempt.IsTerminal(attempt.Status) {
		return nil
	}
	if attempt.Status != runattempt.StatusPending || attempt.Launch != nil || attempt.ActionIntentID != "" {
		return fmt.Errorf("unattached panel attempt %s has execution evidence; reconcile before retrying", attempt.ID)
	}
	_, err = store.CompleteWithReason(attempt.ID, runattempt.StatusAbandoned, "panel apply interrupted before running admission", now.UTC())
	return err
}

func restorePanelVerdicts(store *Store, run *Run) error {
	run.Status = "verdicts_recorded"
	run.ApplyCheckpoint = nil
	return store.SaveRun(*run)
}

var closePanelApplyWork = func(store *work.Store, workID string, input work.CloseInput, now time.Time) (work.CloseResult, error) {
	return store.Close(workID, input, now)
}

func finishPanelApplyClose(homePath string, store *Store, works *work.Store, run *Run, now func() time.Time) error {
	checkpoint := run.ApplyCheckpoint
	input := *checkpoint.Close
	if input.Actor != panelApplyActor || input.Outcome != "completed" || input.Steal ||
		input.ExpectedWorkState != "verifying" || len(input.RunAttemptTerminalizations) != 1 ||
		input.RunAttemptTerminalizations[0].Owner != runattempt.TerminalizationOwnerPanelApply ||
		input.RunAttemptTerminalizations[0].RunAttemptID != checkpoint.RunAttemptID ||
		!slices.Contains(input.ProofRefs, store.runPath(run.ID)) {
		return fmt.Errorf("panel apply %s has an invalid close checkpoint", run.ID)
	}
	current, err := works.Get(run.WorkID)
	if err != nil {
		return err
	}
	if current.State == "completed" {
		return restorePanelClose(homePath, store, works, run, current, now)
	}
	closed, err := closePanelApplyWork(works, run.WorkID, input, now().UTC())
	if err != nil {
		return err
	}
	if err := completePanelApplyAttempt(homePath, checkpoint.RunAttemptID, input.ProofRefs, closed.Receipt.ID, closed.Transition.ID, now().UTC()); err != nil {
		return err
	}
	return savePanelApplied(store, run, closed.Receipt.ID, closed.Transition.ID)
}

func restorePanelClose(homePath string, store *Store, works *work.Store, run *Run, current envelope.WorkEnvelope, now func() time.Time) error {
	attempts := runattempt.Open(homePath)
	for _, id := range current.RunAttemptIDs {
		attempt, err := attempts.Get(id)
		if err != nil {
			return err
		}
		if attempt.TerminalizationIntent == nil || attempt.TerminalizationIntent.Owner != runattempt.TerminalizationOwnerPanelApply {
			continue
		}
		if attempt.WorkID != current.ID || attempt.Actor != panelApplyActor ||
			attempt.TerminalizationIntent.TransitionID != current.IDs.TransitionID {
			return fmt.Errorf("panel attempt %s belongs to another apply close generation", id)
		}
		if err := completePanelApplyAttempt(homePath, id, panelApplyProofRefs(*run, store.runPath(run.ID)),
			attempt.TerminalizationIntent.ReceiptID, attempt.TerminalizationIntent.TransitionID, now().UTC()); err != nil {
			return err
		}
	}
	report, err := works.ReconcileRunAttemptsForTerminalWork(run.WorkID, now().UTC())
	if err != nil {
		return err
	}
	if report.Status != "ok" || report.ReceiptID == "" || report.TransitionID == "" {
		return fmt.Errorf("panel apply close %s requires owner reconciliation: %+v", run.WorkID, report.Issues)
	}
	return savePanelApplied(store, run, report.ReceiptID, report.TransitionID)
}

func completePanelApplyAttempt(homePath, id string, priorProof []string, receiptID, transitionID string, now time.Time) error {
	store := runattempt.Open(homePath)
	current, err := store.Get(id)
	if err != nil {
		return err
	}
	intent := current.TerminalizationIntent
	if intent == nil || intent.Owner != runattempt.TerminalizationOwnerPanelApply ||
		intent.ReceiptID != receiptID || intent.TransitionID != transitionID {
		return fmt.Errorf("panel run attempt %s has no exact prepared terminalization", id)
	}
	if runattempt.IsTerminal(current.Status) {
		if current.Status != intent.TargetStatus || current.TerminalizationReceiptID != receiptID ||
			current.TerminalizationTransitionID != transitionID ||
			!slices.Contains(current.ProofRefs, receiptID) || !slices.Contains(current.ProofRefs, transitionID) {
			return fmt.Errorf("terminal panel run attempt %s does not carry its exact close proof", id)
		}
		return nil
	}
	proof := append(append([]string(nil), priorProof...), receiptID, transitionID)
	if _, err := store.SetProofRefs(id, proof); err != nil {
		return err
	}
	_, err = store.CompletePreparedTerminalization(id, *intent, now)
	return err
}

func savePanelApplied(store *Store, run *Run, receiptID, transitionID string) error {
	applied := *run
	applied.Status = "applied"
	applied.StoppedReason = ""
	applied.ApplyCheckpoint = nil
	applied.ReceiptID, applied.TransitionID = receiptID, transitionID
	if err := store.SaveRun(applied); err != nil {
		return err
	}
	*run = applied
	return nil
}
