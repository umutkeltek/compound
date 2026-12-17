package reviewqueue

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/home"
	"compound/internal/reviewartifact"
	"compound/internal/work"
)

var phoneAnswerNow = time.Date(2026, 12, 13, 3, 0, 0, 0, time.UTC)

func phoneReviewItem(t *testing.T, payload map[string]any) (string, reviewartifact.QueueItem) {
	t.Helper()
	homePath := filepath.Join(t.TempDir(), ".compound")
	if err := home.Init(homePath, "test", phoneAnswerNow); err != nil {
		t.Fatal(err)
	}
	payload["id"], payload["status"] = "review_item_x", "review_required"
	if _, err := reviewartifact.Write(homePath, "public-scan-review", "review_item_x", payload, " ", "# Review\n"); err != nil {
		t.Fatal(err)
	}
	return homePath, queuedPhoneItem(t, homePath)
}

func queuedPhoneItem(t *testing.T, homePath string) reviewartifact.QueueItem {
	t.Helper()
	report, err := reviewartifact.Queue(homePath, reviewartifact.QueueOptions{Area: "public-scan-review"}, phoneAnswerNow)
	if err != nil || len(report.Items) != 1 {
		t.Fatalf("queue: %+v %v", report.Items, err)
	}
	return report.Items[0]
}

func answerWith(t *testing.T, answer work.OperatorAnswer, err error) {
	t.Helper()
	previous := work.OperatorAnswerVerifier
	work.OperatorAnswerVerifier = func(homePath, questionID, deviceScope string) (work.OperatorAnswer, error) {
		return answer, err
	}
	t.Cleanup(func() { work.OperatorAnswerVerifier = previous })
}

func TestPhoneYesResolvesOnlyTheReviewThatNamesItOnce(t *testing.T) {
	homePath, item := phoneReviewItem(t, map[string]any{"phone_id": "rq_q", "phone_line_sha256": "line_hash"})
	answerWith(t, work.OperatorAnswer{QuestionID: "rq_q", ItemID: "review_item_x", Answer: "yes", Route: "device:dev_a", LineSHA256: "line_hash"}, nil)
	asked := reviewartifact.ResolutionInput{Decision: "reviewed", Reason: "answered yes on the phone", Actor: "operator"}
	input, err := AuthorizePhoneAnswer(homePath, item, "rq_q", "/scope.json", asked)
	if err != nil || input.Actor != "phone-answer:rq_q" || !strings.HasPrefix(input.OnceReceiptID, "rec_") || input.Reason != asked.Reason {
		t.Fatalf("a verified yes naming this review must authorize reviewed under its own name: %+v %v", input, err)
	}
	if _, err := reviewartifact.ResolveQueueItem(homePath, item, input, phoneAnswerNow); err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if _, err := reviewartifact.UndoQueueItem(homePath, queuedPhoneItem(t, homePath), reviewartifact.UndoResolutionInput{Reason: "new facts", Actor: "operator"}, phoneAnswerNow.Add(time.Minute)); err != nil {
		t.Fatalf("undo: %v", err)
	}
	reopened := queuedPhoneItem(t, homePath)
	again, err := AuthorizePhoneAnswer(homePath, reopened, "rq_q", "/scope.json", asked)
	if err != nil || again.OnceReceiptID != input.OnceReceiptID {
		t.Fatalf("authorization itself is stateless: %+v %v", again, err)
	}
	if _, err := reviewartifact.ResolveQueueItem(homePath, reopened, again, phoneAnswerNow.Add(2*time.Minute)); err == nil || !strings.Contains(err.Error(), "already used") {
		t.Fatalf("one yes must resolve the review once: %v", err)
	}
}

func TestPhoneAnswerRefusesWhatItDoesNotApprove(t *testing.T) {
	yes := work.OperatorAnswer{QuestionID: "rq_q", ItemID: "review_item_x", Answer: "yes", LineSHA256: "line_hash"}
	named := map[string]any{"phone_id": "rq_q", "phone_line_sha256": "line_hash"}
	for _, tc := range []struct {
		name     string
		payload  map[string]any
		answer   work.OperatorAnswer
		err      error
		decision string
		want     string
	}{
		{"parked", named, yes, nil, "parked", "reviewed only"},
		{"no", named, work.OperatorAnswer{QuestionID: "rq_q", ItemID: "review_item_x", Answer: "no", LineSHA256: "line_hash"}, nil, "reviewed", "only yes"},
		{"another item", named, work.OperatorAnswer{QuestionID: "rq_q", ItemID: "review_other", Answer: "yes", LineSHA256: "line_hash"}, nil, "reviewed", "review_other"},
		{"another question", named, work.OperatorAnswer{QuestionID: "rq_other", ItemID: "review_item_x", Answer: "yes"}, nil, "reviewed", "rq_other"},
		{"review names no question", map[string]any{}, yes, nil, "reviewed", "does not name"},
		{"review names another question", map[string]any{"phone_id": "rq_z"}, yes, nil, "reviewed", "does not name"},
		{"other wording", map[string]any{"phone_id": "rq_q", "phone_line_sha256": "other_hash"}, yes, nil, "reviewed", "wording"},
		{"unverified", named, work.OperatorAnswer{}, errors.New("signature does not verify"), "reviewed", "signature does not verify"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			homePath, item := phoneReviewItem(t, tc.payload)
			answerWith(t, tc.answer, tc.err)
			if _, err := AuthorizePhoneAnswer(homePath, item, "rq_q", "", reviewartifact.ResolutionInput{Decision: tc.decision, Reason: "r", Actor: "operator"}); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want refusal containing %q, got %v", tc.want, err)
			}
		})
	}
	homePath, item := phoneReviewItem(t, named)
	previous := work.OperatorAnswerVerifier
	work.OperatorAnswerVerifier = nil
	t.Cleanup(func() { work.OperatorAnswerVerifier = previous })
	if _, err := AuthorizePhoneAnswer(homePath, item, "rq_q", "", reviewartifact.ResolutionInput{Decision: "reviewed"}); err == nil || !strings.Contains(err.Error(), "verifier") {
		t.Fatalf("a missing verifier must refuse: %v", err)
	}
}
