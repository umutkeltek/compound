package operatornotice

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/work"
)

func phoneReasonHome(t *testing.T) (string, string) {
	t.Helper()
	homePath := seedHeldHome(t)
	store, err := work.Open(homePath)
	if err != nil {
		t.Fatal(err)
	}
	parent, err := store.Create(work.CreateInput{Owner: "agent", State: "ready", SuccessPredicate: "Ask the operator only what is the operator's"}, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Claim(parent.ID, "agent", fixedNow); err != nil {
		t.Fatal(err)
	}
	return homePath, parent.ID
}

func reasonQuestion(item, reason string) PhoneQuestion {
	return PhoneQuestion{
		ItemID: item, Question: "Pick the new screenshot?", Yes: "Use the new one.", No: "Keep the old one.",
		Deadline: fixedNow.Add(time.Hour).Format(time.RFC3339), Phone: true, Reason: reason,
	}
}

func TestPhoneStageRefusesAQuestionWithoutAReasonThatIsTheOperators(t *testing.T) {
	homePath, workID := phoneReasonHome(t)
	for _, reason := range []string{"", "other", "Money", " money", "his name"} {
		_, err := phoneStage(homePath, workID, "agent", reasonQuestion("no_reason", reason), fixedNow)
		if err == nil {
			t.Fatalf("reason %q: question staged", reason)
		}
		for _, want := range []string{`needs "reason"`, "money", "cannot-undo", "his-name", "his-hands",
			"take the default", "blind pick by a second model family", "reason and the undo in the row", "daily report"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("reason %q: refusal does not say %q:\n%v", reason, want, err)
			}
		}
	}
	views, err := ReadPhoneQuestions(homePath, fixedNow)
	if err != nil || len(views) != 0 {
		t.Fatalf("refused questions reached the queue: %+v %v", views, err)
	}

	spec := filepath.Join(t.TempDir(), "q.json")
	body, _ := json.Marshal(reasonQuestion("cli_no_reason", ""))
	if err := os.WriteFile(spec, body, 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := runPhoneCLI(homePath, []string{"stage", workID, "agent", spec}, &stdout, &stderr, fixedNow); code != 1 ||
		!strings.Contains(stderr.String(), "blind pick by a second model family") || stdout.Len() != 0 {
		t.Fatalf("stage without reason: exit %d stdout %q stderr %q", code, &stdout, &stderr)
	}
}

func TestPhoneStageAcceptsEachReasonThatIsTheOperatorsAndKeepsIt(t *testing.T) {
	homePath, workID := phoneReasonHome(t)
	for reason := range PhoneReasons {
		view, err := phoneStage(homePath, workID, "agent", reasonQuestion("reason_"+strings.ReplaceAll(reason, "-", "_"), reason), fixedNow)
		if err != nil || view.Status != "open" {
			t.Fatalf("reason %q: %+v %v", reason, view, err)
		}
	}
	entries, err := readReturnQueue(homePath)
	if err != nil {
		t.Fatal(err)
	}
	kept := map[string]bool{}
	for _, e := range entries {
		if e.Phone != nil {
			kept[e.Phone.Reason] = true
			if strings.Contains(e.Phone.line(e.ID), e.Phone.Reason) {
				t.Fatalf("reason leaked into the phone line: %s", e.Phone.line(e.ID))
			}
		}
	}
	if len(kept) != 4 || !kept["money"] || !kept["cannot-undo"] || !kept["his-name"] || !kept["his-hands"] {
		t.Fatalf("stored reasons = %v", kept)
	}
}

func TestPhoneQuestionQueuedBeforeTheReasonRuleStays(t *testing.T) {
	homePath, workID := phoneReasonHome(t)
	q := reasonQuestion("queued_before", "")
	q.Actor = "agent"
	id := ReturnQueueIDFor(q.ItemID, "phone")
	entry := ReturnQueueEntry{ID: id, At: fixedNow.UTC().Format(time.RFC3339), Kind: "phone", WorkID: workID,
		Summary: q.Question, Status: ReturnQueueQueued, Phone: &q}
	if err := withReturnQueueLock(homePath, func() error { return writeReturnQueue(homePath, []ReturnQueueEntry{entry}) }); err != nil {
		t.Fatal(err)
	}
	const grant = `standing_grants:
  - id: test_operator_phone
    capability: operator_notice.phone
    mutation_class: external_side_effect
    reversibility_ceiling: irreversible
    blast_radius: local
    destination: operator-direct
`
	if err := os.WriteFile(filepath.Join(homePath, "config", "policy.yaml"), []byte(grant), 0o600); err != nil {
		t.Fatal(err)
	}
	now := fixedNow.Add(time.Minute)
	issued, err := phoneTake(homePath, now)
	if err != nil || issued.ID != id || issued.Status != "issued" {
		t.Fatalf("old question was not issued: %+v %v", issued, err)
	}
	answered, err := phoneAnswer(homePath, id, "yes", "41", issued.Line, now)
	if err != nil || answered.Answer != "yes" {
		t.Fatalf("old question was not answered: %+v %v", answered, err)
	}
}
