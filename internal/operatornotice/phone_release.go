package operatornotice

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"compound/internal/envelope"
	"compound/internal/work"
)

func init() {
	work.OperatorAnswerVerifier = VerifyOperatorAnswer
}

func VerifyOperatorAnswer(homePath, questionID, deviceScope string) (work.OperatorAnswer, error) {
	entries, err := readReturnQueue(homePath)
	if err != nil {
		return work.OperatorAnswer{}, err
	}
	for _, e := range entries {
		if e.ID == questionID && e.Phone != nil {
			return verifyRecordedAnswer(homePath, e, deviceScope)
		}
	}
	return work.OperatorAnswer{}, fmt.Errorf("no phone question %s", questionID)
}

func verifyRecordedAnswer(homePath string, e ReturnQueueEntry, deviceScope string) (work.OperatorAnswer, error) {
	q := e.Phone
	line := sha256.Sum256([]byte(q.line(e.ID)))
	answer := work.OperatorAnswer{QuestionID: e.ID, ItemID: q.ItemID, Answer: q.Answer, Route: q.Route, LineSHA256: hex.EncodeToString(line[:])}
	switch {
	case e.Kind != "phone" || e.ID != ReturnQueueIDFor(q.ItemID, "phone"):
		return answer, fmt.Errorf("%s is not the phone question for %s", e.ID, q.ItemID)
	case q.Withdrawn != "":
		return answer, fmt.Errorf("the question was withdrawn")
	case q.Answer != "yes" && q.Answer != "no":
		return answer, fmt.Errorf("the question has no recorded yes or no")
	}
	store, err := work.OpenReadOnly(homePath)
	if err != nil {
		return answer, err
	}
	asker, err := store.Get(e.WorkID)
	if err != nil {
		return answer, fmt.Errorf("asking work %s: %w", e.WorkID, err)
	}
	if strings.HasPrefix(q.Route, "device:") {
		return answer, deviceAnswerRecorded(e, asker, deviceScope)
	}
	if q.Route != "" {
		return answer, fmt.Errorf("unknown answer route %q", q.Route)
	}
	if deviceScope != "" {
		return answer, fmt.Errorf("a reply answer is not read with a device scope")
	}
	answer.Route, err = replyAnswerRecorded(store, e, asker)
	return answer, err
}

func deviceAnswerRecorded(e ReturnQueueEntry, asker envelope.WorkEnvelope, scopePath string) error {
	if scopePath == "" {
		return fmt.Errorf("a device answer is read with --device-scope")
	}
	route, err := loadDevicePhoneRoute(scopePath)
	if err != nil {
		return err
	}
	if problem := deviceAnswerProblem(route, e); problem != "" {
		return fmt.Errorf("%s", problem)
	}
	created, err := time.Parse(time.RFC3339, e.At)
	if err != nil {
		return fmt.Errorf("invalid phone question creation time: %w", err)
	}
	q := e.Phone
	recorded := noticeActionID(e.WorkID, route.destination, deviceAnswerBody(route, e.ID, q, q.Answer, q.MessageID, q.SignedAt, q.Signature), created)
	if !slices.Contains(asker.ActionIntentIDs, recorded) {
		return fmt.Errorf("%s holds no policy-allowed record of this signed answer under this device scope", e.WorkID)
	}
	return nil
}

func replyAnswerRecorded(store *work.Store, e ReturnQueueEntry, asker envelope.WorkEnvelope) (string, error) {
	q := e.Phone
	issued, issuedErr := time.Parse(time.RFC3339, q.IssuedAt)
	answered, answeredErr := time.Parse(time.RFC3339, q.Answered)
	deadline, deadlineErr := time.Parse(time.RFC3339, q.Deadline)
	if !providerMessageID.MatchString(q.MessageID) || issuedErr != nil || answeredErr != nil || deadlineErr != nil || answered.Before(issued) || !answered.Before(deadline) {
		return "", fmt.Errorf("the recorded reply is outside the issued question's window")
	}
	route, recorded := "", false
	for _, id := range asker.ActionIntentIDs {
		if !strings.HasPrefix(id, "act_opnotice_") {
			continue
		}
		ai, err := store.RecordedAction(e.WorkID, id)
		if err != nil {
			continue
		}
		switch {
		case ai.Action == "issue_phone_question" && ai.Capability == telegramPhoneCapability && ai.Target.ID == e.ID:
			route = "telegram"
		case ai.Action == "issue_phone_question" && route == "" && ai.Capability == "operator_notice.phone" && ai.Preview == "issue_phone_question "+e.ID:
			route = phoneRoute
		case ai.Action == "record_phone_answer" && ai.Capability == "operator_notice.phone" && ai.Target.ID == e.ID && ai.Actor == q.Actor && ai.CreatedAt == q.Answered:
			recorded = true
		}
	}
	if route == "" || !recorded {
		return "", fmt.Errorf("%s holds no policy-allowed record that this question was sent and this reply recorded", e.WorkID)
	}
	return route, nil
}

type answerCheck struct {
	ID     string `json:"id"`
	ItemID string `json:"item_id,omitempty"`
	Answer string `json:"answer,omitempty"`
	Route  string `json:"answer_route,omitempty"`
	Result string `json:"result"`
	Reason string `json:"reason,omitempty"`
}

func runAnswerCheck(homePath, id, scopePath string, stdout, stderr io.Writer) int {
	answer, err := VerifyOperatorAnswer(homePath, id, scopePath)
	check := answerCheck{ID: id, ItemID: answer.ItemID, Answer: answer.Answer, Route: answer.Route, Result: "valid"}
	if err != nil {
		check.Result, check.Reason = "invalid", err.Error()
		writeJSON(stdout, stderr, check)
		return 1
	}
	return writeJSON(stdout, stderr, check)
}
