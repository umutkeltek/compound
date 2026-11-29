package work

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"compound/internal/envelope"
)

type advanceLeaseUpdate struct {
	Before Lease `json:"before"`
	After  Lease `json:"after"`
}

var advanceBeforeLeaseCommit = func() {}

func advanceInputSHA256(in AdvanceInput) (string, error) {
	if a := in.autoAdmission; a != nil {
		return canonicalEnvelopeSHA256(struct {
			Kind, Actor, EligibilityRef, Note string
		}{"auto-admit", autoAdmitActor(a.By), strings.TrimSpace(a.EligibilityRef), strings.TrimSpace(a.Note)})
	}
	in.Actor = strings.TrimSpace(in.Actor)
	if in.Actor == "" {
		in.Actor = "codex"
	}
	return canonicalEnvelopeSHA256(struct {
		AdvanceInput
		ProofManifest bool
		ProofAdoption bool
		ProofReview   bool
	}{in, in.proofManifestAdmission, in.proofAdoptionAdmission, in.proofReviewAdmission})
}

func checkAdvanceReplay(event Event, in *AdvanceInput, legacy *bool) error {
	if in == nil {
		return nil
	}
	if event.AdvanceRequestSHA256 == "" {
		if event.LeaseUpdate != nil {
			return fmt.Errorf("pending lease change lacks an advance request identity")
		}
		*legacy = true
		return nil
	}
	digest, err := advanceInputSHA256(*in)
	if err != nil {
		return err
	}
	if digest != event.AdvanceRequestSHA256 {
		return fmt.Errorf("pending advance for %s belongs to a different request; retry the original advance", event.WorkID)
	}
	return nil
}

func (s *Store) fencePendingAdvance(id string) error {
	_, err := os.Lstat(s.advancePendingPath(id))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("work %s has a pending advance; retry the original advance before another mutation", id)
}

func (s *Store) finishAdvanceLease(event Event, w envelope.WorkEnvelope) error {
	update := event.LeaseUpdate
	if update == nil {
		return nil
	}
	before, after := update.Before, update.After
	if before.WorkID != w.ID || after.WorkID != w.ID || before.ClaimAt != after.ClaimAt || before.WorkSHA256 != after.WorkSHA256 || before.By == "" || after.By == "" || (before.By != after.By && (after.By != event.By || event.From == event.To)) {
		return fmt.Errorf("invalid lease change for %s", w.ID)
	}
	current, err := s.readLease(w.ID)
	if err != nil {
		return err
	}
	if current == after {
		return nil
	}
	if current != before {
		return fmt.Errorf("work %s lease changed since advance admission", w.ID)
	}
	return s.publishClaimJSON(s.leasePath(w.ID), &after)
}

func (s *Store) finishPublishedLeaseAdvance(w envelope.WorkEnvelope, in AdvanceInput) (envelope.WorkEnvelope, bool, error) {
	var pending envelope.WorkEnvelope
	err := s.readJSON(s.advancePendingPath(w.ID), &pending)
	if errors.Is(err, os.ErrNotExist) {
		return w, false, nil
	}
	if err != nil {
		return w, false, err
	}
	currentHash, err := workEnvelopeSHA256(w)
	if err != nil {
		return w, false, err
	}
	pendingHash, err := workEnvelopeSHA256(pending)
	if err != nil || pendingHash != currentHash {
		return w, false, err
	}
	return s.recoverPendingAdvance(w, in.To, in.NonSourceDelivery, &in)
}
