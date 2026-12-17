package work

import (
	"fmt"
	"slices"
	"strings"

	"compound/internal/envelope"
)

type OperatorAnswer struct {
	QuestionID string
	ItemID     string
	Answer     string
	Route      string
	LineSHA256 string
}

var OperatorAnswerVerifier func(homePath, questionID, deviceScope string) (OperatorAnswer, error)

func PhoneAnswerRef(questionID string) string {
	return "phone_answer:" + strings.TrimSpace(questionID)
}

func phoneAnswerAllows(answer, from, to string) bool {
	return answer == "yes" && from == "held" && to == "ready"
}

func (s *Store) heldReleaseGate(w envelope.WorkEnvelope, to, actor, questionID, deviceScope string) ([]string, error) {
	questionID = strings.TrimSpace(questionID)
	if questionID == "" {
		if strings.TrimSpace(deviceScope) != "" {
			return nil, fmt.Errorf("--device-scope is only read with --phone-answer")
		}
		return nil, heldReleaseOperatorError(w.State, to, actor)
	}
	if w.State != "held" {
		return nil, fmt.Errorf("--phone-answer releases held work only; %s is %s", w.ID, w.State)
	}
	if OperatorAnswerVerifier == nil {
		return nil, fmt.Errorf("phone answer %s: no answer verifier is installed", questionID)
	}
	answer, err := OperatorAnswerVerifier(s.home, questionID, strings.TrimSpace(deviceScope))
	if err != nil {
		return nil, fmt.Errorf("phone answer %s does not verify: %w", questionID, err)
	}
	if answer.QuestionID != questionID {
		return nil, fmt.Errorf("phone answer %s resolved to question %s", questionID, answer.QuestionID)
	}
	if answer.ItemID != w.ID {
		return nil, fmt.Errorf("phone answer %s is about %s, not %s", questionID, answer.ItemID, w.ID)
	}
	if !phoneAnswerAllows(answer.Answer, w.State, to) {
		return nil, fmt.Errorf("phone answer %s says %q; only yes releases held -> ready, and only once", questionID, answer.Answer)
	}
	ref := PhoneAnswerRef(questionID)
	if slices.Contains(w.EvidenceRefs, ref) {
		return nil, fmt.Errorf("phone answer %s already released %s once", questionID, w.ID)
	}
	return []string{ref, "phone_answer_route:" + answer.Route}, nil
}

func phoneReleaseNote(refs []string) string {
	if len(refs) == 0 {
		return ""
	}
	return "released by operator answer yes (" + strings.Join(refs, ", ") + ")"
}

func (s *Store) RecordedAction(workID, actionIntentID string) (envelope.ActionIntent, error) {
	var ai envelope.ActionIntent
	w, err := s.Get(workID)
	if err != nil {
		return ai, err
	}
	if !slices.Contains(w.ActionIntentIDs, actionIntentID) {
		return ai, fmt.Errorf("action %s is not recorded on %s", actionIntentID, workID)
	}
	if err := s.readEventJSON(actionIntentID, &ai); err != nil {
		return ai, err
	}
	if ai.ID != actionIntentID || ai.IDs.WorkID != workID {
		return envelope.ActionIntent{}, fmt.Errorf("action %s does not belong to %s", actionIntentID, workID)
	}
	return ai, nil
}
