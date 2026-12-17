package reviewqueue

import (
	"encoding/json"
	"fmt"
	"strings"

	"compound/internal/home"
	"compound/internal/reviewartifact"
	"compound/internal/work"
)

func AuthorizePhoneAnswer(homePath string, item reviewartifact.QueueItem, questionID, deviceScope string, in reviewartifact.ResolutionInput) (reviewartifact.ResolutionInput, error) {
	questionID = strings.TrimSpace(questionID)
	if in.Decision != "reviewed" {
		return in, fmt.Errorf("a phone yes records reviewed only, not %q", in.Decision)
	}
	if work.OperatorAnswerVerifier == nil {
		return in, fmt.Errorf("phone answer %s: no answer verifier is installed", questionID)
	}
	answer, err := work.OperatorAnswerVerifier(homePath, questionID, strings.TrimSpace(deviceScope))
	if err != nil {
		return in, fmt.Errorf("phone answer %s does not verify: %w", questionID, err)
	}
	switch {
	case answer.QuestionID != questionID:
		return in, fmt.Errorf("phone answer %s resolved to question %s", questionID, answer.QuestionID)
	case answer.ItemID != item.ID:
		return in, fmt.Errorf("phone answer %s is about %s, not %s", questionID, answer.ItemID, item.ID)
	case answer.Answer != "yes":
		return in, fmt.Errorf("phone answer %s says %q; only yes records a review", questionID, answer.Answer)
	}
	body, err := home.ReadRootedRegularFile(homePath, item.JSONPath, "review item")
	if err != nil {
		return in, err
	}
	var named struct {
		PhoneID         string `json:"phone_id"`
		PhoneLineSHA256 string `json:"phone_line_sha256"`
	}
	if err := json.Unmarshal(body, &named); err != nil {
		return in, fmt.Errorf("review item %s: %w", item.ID, err)
	}
	if named.PhoneID != questionID {
		return in, fmt.Errorf("review item %s does not name phone question %s", item.ID, questionID)
	}
	if named.PhoneLineSHA256 != "" && named.PhoneLineSHA256 != answer.LineSHA256 {
		return in, fmt.Errorf("phone question %s no longer has the wording review item %s recorded", questionID, item.ID)
	}
	in.Actor, in.OnceReceiptID = "phone-answer:"+questionID, reviewartifact.ID("rec_", "phone-answer-use", questionID)
	return in, nil
}
