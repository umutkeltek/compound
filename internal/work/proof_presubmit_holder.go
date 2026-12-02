package work

import (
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

func (s *Store) refuseCloseWithPresubmitHolder(w envelope.WorkEnvelope, now time.Time) error {
	ranPresubmit := false
	for _, id := range w.RunAttemptIDs {
		attempt, err := s.runAttempts().Get(id)
		if err != nil || attempt.Harness == "proof-check-presubmit" {
			ranPresubmit = true
			break
		}
	}
	if !ranPresubmit {
		return nil
	}
	statuses, err := landlease.ProofResourceStatuses(s.home, now)
	if err != nil {
		return fmt.Errorf("cannot close %s: read proof slots for its presubmit holder: %w", w.ID, err)
	}
	for _, row := range statuses {
		_, heldWorkID, _, ok := parsePresubmitHolder(row.Status.Holder)
		if !ok || heldWorkID != w.ID {
			continue
		}
		state := "live"
		if row.Status.IsExpired {
			state = "expired"
		}
		return fmt.Errorf("cannot close %s: a proof slot still holds its %s %s; a running presubmit releases its own holder when it ends", w.ID, state, presubmitHolderRecoveryHint(row.Status.Holder))
	}
	return nil
}
