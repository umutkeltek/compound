package operatornotice

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"compound/internal/work"
)

func TestPhoneQuestionOfAClosedJobIsNeitherOpenNorSent(t *testing.T) {
	homePath := seedHeldHome(t)
	store, err := work.Open(homePath)
	if err != nil {
		t.Fatal(err)
	}
	stage := func(item string) (string, PhoneView) {
		w, err := store.Create(work.CreateInput{Owner: "agent", State: "ready", SuccessPredicate: "Ask " + item}, fixedNow)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.Claim(w.ID, "agent", fixedNow); err != nil {
			t.Fatal(err)
		}
		q := PhoneQuestion{
			ItemID: item, Question: "Accept " + item + "?", Yes: "Accept it.", No: "Keep it blocked.",
			Deadline: fixedNow.Add(time.Hour).Format(time.RFC3339), Phone: true, Reason: "his-hands",
		}
		v, err := phoneStage(homePath, w.ID, "agent", q, fixedNow)
		if err != nil {
			t.Fatal(err)
		}
		return w.ID, v
	}
	closedWork, closedQ := stage("closed_first")
	_, openQ := stage("open_second")
	if _, err := store.Close(closedWork, work.CloseInput{Actor: "agent", Outcome: "cancelled", MoveType: "audit_only", Summary: "closed before the answer"}, fixedNow); err != nil {
		t.Fatal(err)
	}
	views, err := ReadPhoneQuestions(homePath, fixedNow)
	if err != nil || len(views) != 2 {
		t.Fatalf("views = %+v %v", views, err)
	}
	status := map[string]string{}
	for _, v := range views {
		status[v.ID] = v.Status
	}
	if status[closedQ.ID] != "job_closed" || status[openQ.ID] != "open" {
		t.Fatalf("statuses = %v", status)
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
	issued, err := phoneTake(homePath, fixedNow.Add(time.Minute))
	if err != nil || issued.ID != openQ.ID {
		t.Fatalf("take = %+v %v, want %s", issued, err, openQ.ID)
	}
}
