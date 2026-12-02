package work

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"compound/internal/envelope"
	"compound/internal/landlease"
	"compound/internal/runattempt"
)

func parsePresubmitHolder(holder string) (attemptID, workID, actor string, ok bool) {
	parts := strings.SplitN(holder, ":", 5)
	if len(parts) != 5 || parts[0] != "proof" || parts[1] != "presubmit" ||
		!runattempt.Valid(parts[2]) || !strings.HasPrefix(parts[3], "work_") || strings.TrimSpace(parts[4]) == "" {
		return "", "", "", false
	}
	return parts[2], parts[3], parts[4], true
}

func presubmitHolderRecoveryHint(holder string) string {
	attemptID, workID, actor, ok := parsePresubmitHolder(holder)
	if !ok {
		return ""
	}
	return fmt.Sprintf(
		"noncertifying presubmit holder of run %s for Work %s (actor %s); recover it first with: compound proof-check %s %s --work %s --actor %q --reason \"<why>\"; if %s is already closed failed or cancelled, run it as yourself and add --recovery-work <your active Work>",
		attemptID, workID, actor, PresubmitRecoveryFlag, attemptID, workID, actor, workID,
	)
}

var (
	closeGuardSlotReadTries   = 20
	closeGuardSlotReadPause   = 50 * time.Millisecond
	closeGuardSlotReadStarted func()
)

func (s *Store) refuseCloseWithPresubmitHolder(w envelope.WorkEnvelope, now time.Time) error {
	if closeGuardSlotReadStarted != nil {
		closeGuardSlotReadStarted()
	}
	var statuses []landlease.ProofClassStatus
	var err error
	for try := 1; ; try++ {
		statuses, err = landlease.ProofResourceStatusesNonBlocking(s.home, now)
		if !errors.Is(err, landlease.ErrStatusBusy) || try >= closeGuardSlotReadTries {
			break
		}
		time.Sleep(closeGuardSlotReadPause)
	}
	if err != nil {
		if !s.mayHoldPresubmitSlot(w) {
			return nil
		}
		if errors.Is(err, landlease.ErrStatusBusy) {
			return fmt.Errorf("cannot close %s yet: a proof slot is busy and its presubmit holder cannot be checked (%v); nothing changed, run the same close again", w.ID, err)
		}
		return fmt.Errorf("cannot close %s: read proof slots for its presubmit holder: %w", w.ID, err)
	}
	for _, row := range statuses {
		_, heldWorkID, _, ok := parsePresubmitHolder(row.Status.Holder)
		if ok && heldWorkID == w.ID {
			return s.presubmitHolderCloseRefusal(w.ID, row.Status)
		}
	}
	return nil
}

func (s *Store) mayHoldPresubmitSlot(w envelope.WorkEnvelope) bool {
	for _, id := range w.RunAttemptIDs {
		attempt, err := s.runAttempts().Get(id)
		if err != nil || attempt.Harness == "proof-check-presubmit" {
			return true
		}
	}
	attempts, err := s.runAttempts().ForWork(w.ID)
	if err != nil {
		return true
	}
	for _, attempt := range attempts {
		if attempt.Harness == "proof-check-presubmit" {
			return true
		}
	}
	return false
}

func (s *Store) presubmitHolderCloseRefusal(workID string, status landlease.StatusResult) error {
	attemptID, _, _, _ := parsePresubmitHolder(status.Holder)
	state := "live"
	if status.IsExpired {
		state = "expired"
	}
	stuck := ""
	attempt, err := s.runAttempts().Get(attemptID)
	var journal PresubmitExecutionResult
	if err == nil {
		journal, err = s.readPresubmitExecution(attemptID)
	}
	switch {
	case err != nil:
		stuck = fmt.Sprintf("its run's saved record cannot be read (%v)", err)
	case journal.ContainmentUncertain:
		stuck = "its run's record says its processes may have escaped containment"
	default:
		if _, groupErr := validatePresubmitRecoveryGroups(attempt, journal); groupErr != nil {
			stuck = groupErr.Error()
		}
	}
	if stuck != "" {
		return fmt.Errorf("cannot close %s: a proof slot still holds its %s presubmit holder %q, and %s; both recovery commands refuse such a holder, so it needs separate exact manual recovery by an operator once its processes are confirmed gone", workID, state, status.Holder, stuck)
	}
	return fmt.Errorf("cannot close %s: a proof slot still holds its %s %s; a running presubmit releases its own holder when it ends", workID, state, presubmitHolderRecoveryHint(status.Holder))
}
