package work

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func heldPhoneWork(t *testing.T) (*Store, string) {
	t.Helper()
	s := newStore(t)
	w, err := s.Create(CreateInput{Owner: "lane-ag", SuccessPredicate: "held until the operator answers"}, fixedNow)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := s.Advance(w.ID, AdvanceInput{To: "held", Actor: "lane:asker"}, fixedNow); err != nil {
		t.Fatalf("hold: %v", err)
	}
	return s, w.ID
}

func installAnswer(t *testing.T, answer OperatorAnswer, err error) *[]string {
	t.Helper()
	var calls []string
	previous := OperatorAnswerVerifier
	OperatorAnswerVerifier = func(homePath, questionID, deviceScope string) (OperatorAnswer, error) {
		calls = append(calls, questionID+"|"+deviceScope)
		return answer, err
	}
	t.Cleanup(func() { OperatorAnswerVerifier = previous })
	return &calls
}

func TestPhoneAnswerYesReleasesItsOwnHeldWorkOnce(t *testing.T) {
	s, id := heldPhoneWork(t)
	calls := installAnswer(t, OperatorAnswer{QuestionID: "rq_one", ItemID: id, Answer: "yes", Route: "device:dev_a"}, nil)
	in := AdvanceInput{To: "ready", Actor: "lane:agent", PhoneAnswer: "rq_one", DeviceScope: "/scope.json"}
	released, err := s.Advance(id, in, fixedNow.Add(time.Minute))
	if err != nil {
		t.Fatalf("a verified yes must release the hold: %v", err)
	}
	if released.State != "ready" || !slices.Contains(released.EvidenceRefs, "phone_answer:rq_one") || !slices.Contains(released.EvidenceRefs, "phone_answer_route:device:dev_a") {
		t.Fatalf("release must name the answer on the work: %+v", released)
	}
	if len(*calls) != 1 || (*calls)[0] != "rq_one|/scope.json" {
		t.Fatalf("verifier calls: %v", *calls)
	}
	_, events, err := s.Show(id)
	if err != nil {
		t.Fatal(err)
	}
	last := events[len(events)-1]
	if last.From != "held" || last.To != "ready" || last.By != "lane:agent" || !slices.Contains(last.Attached, "phone_answer:rq_one") || !strings.Contains(last.Note, "rq_one") {
		t.Fatalf("release event must carry the answer: %+v", last)
	}
	if _, err := s.Advance(id, AdvanceInput{To: "held", Actor: "lane:agent"}, fixedNow.Add(2*time.Minute)); err != nil {
		t.Fatalf("re-hold: %v", err)
	}
	if _, err := s.Advance(id, in, fixedNow.Add(3*time.Minute)); err == nil || !strings.Contains(err.Error(), "already") {
		t.Fatalf("one answer must release only once: %v", err)
	}
}

func TestPhoneAnswerRefusesWhatTheAnswerDoesNotSay(t *testing.T) {
	for _, tc := range []struct {
		name   string
		answer OperatorAnswer
		err    error
		in     AdvanceInput
		want   string
	}{
		{"no keeps the hold", OperatorAnswer{QuestionID: "rq_one", Answer: "no"}, nil, AdvanceInput{To: "ready", PhoneAnswer: "rq_one"}, "only yes"},
		{"another item", OperatorAnswer{QuestionID: "rq_one", ItemID: "work_other", Answer: "yes"}, nil, AdvanceInput{To: "ready", PhoneAnswer: "rq_one"}, "work_other"},
		{"another question", OperatorAnswer{QuestionID: "rq_two", Answer: "yes"}, nil, AdvanceInput{To: "ready", PhoneAnswer: "rq_one"}, "rq_two"},
		{"same state", OperatorAnswer{QuestionID: "rq_one", Answer: "yes"}, nil, AdvanceInput{To: "held", PhoneAnswer: "rq_one"}, "only yes"},
		{"unverified", OperatorAnswer{}, errors.New("signature does not verify"), AdvanceInput{To: "ready", PhoneAnswer: "rq_one"}, "signature does not verify"},
		{"scope without answer", OperatorAnswer{}, nil, AdvanceInput{To: "ready", DeviceScope: "/scope.json"}, "--phone-answer"},
		{"no answer at all", OperatorAnswer{}, nil, AdvanceInput{To: "ready"}, "requires operator provenance"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, id := heldPhoneWork(t)
			if tc.answer.ItemID == "" {
				tc.answer.ItemID = id
			}
			installAnswer(t, tc.answer, tc.err)
			tc.in.Actor = "lane:agent"
			if _, err := s.Advance(id, tc.in, fixedNow.Add(time.Minute)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want refusal containing %q, got %v", tc.want, err)
			}
			if w, err := s.Get(id); err != nil || w.State != "held" {
				t.Fatalf("refused release must leave the work held: %+v %v", w, err)
			}
		})
	}
}

func TestPhoneAnswerFailsClosedWithoutVerifierOrHold(t *testing.T) {
	s, id := heldPhoneWork(t)
	previous := OperatorAnswerVerifier
	OperatorAnswerVerifier = nil
	t.Cleanup(func() { OperatorAnswerVerifier = previous })
	if _, err := s.Advance(id, AdvanceInput{To: "ready", Actor: "lane:agent", PhoneAnswer: "rq_one"}, fixedNow.Add(time.Minute)); err == nil || !strings.Contains(err.Error(), "verifier") {
		t.Fatalf("a missing verifier must refuse: %v", err)
	}
	ready, err := s.Create(CreateInput{Owner: "lane-ag", SuccessPredicate: "never held"}, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	installAnswer(t, OperatorAnswer{QuestionID: "rq_one", ItemID: ready.ID, Answer: "yes"}, nil)
	if _, err := s.Advance(ready.ID, AdvanceInput{To: "ready", Actor: "lane:agent", PhoneAnswer: "rq_one"}, fixedNow.Add(time.Minute)); err == nil || !strings.Contains(err.Error(), "held") {
		t.Fatalf("a phone answer applies to held work only: %v", err)
	}
}

func TestPhoneAnswerFieldsKeepOlderAdvanceRequestIdentity(t *testing.T) {
	body, err := json.Marshal(AdvanceInput{To: "ready", Actor: "lane:agent"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "PhoneAnswer") || strings.Contains(string(body), "DeviceScope") {
		t.Fatalf("empty phone fields must not change the request hash of older advances: %s", body)
	}
}
