package work

import (
	"fmt"
	"time"

	"compound/internal/envelope"
)

func (s *Store) leaseHolderAdvanceGate(w envelope.WorkEnvelope, actor string, in AdvanceInput, now time.Time) error {
	return s.prepareAdvanceLease(w, actor, "", &in, now)
}

func (s *Store) prepareAdvanceLease(w envelope.WorkEnvelope, actor, lane string, in *AdvanceInput, now time.Time) error {
	status := s.leaseHolderStatusFor(w.ID, actor, in.Steal, in.StealReason, "advance")
	if status.Err != nil {
		return status.Err
	}
	if status.Blocked {
		if err := s.recordLeaseHolderDeny(w, actor, status.Holder, status.Message, "work.advance", "advance_denied_not_lease_holder", now); err != nil {
			return err
		}
		return fmt.Errorf("cannot advance %s: %s", w.ID, status.Message)
	}
	if status.Stolen {
		in.priorLeaseHolder = status.Holder
	}
	transfer := status.Stolen && in.To != w.State
	if !transfer && lane == "" {
		return nil
	}
	before, err := s.readLease(w.ID)
	if err != nil {
		return fmt.Errorf("advance requires a live lease: %w", err)
	}
	after := before
	if transfer {
		after.By = actor
	}
	if lane != "" {
		after.LaneID = lane
	}
	if before != after {
		in.leaseUpdate = &advanceLeaseUpdate{Before: before, After: after}
	}
	return nil
}
