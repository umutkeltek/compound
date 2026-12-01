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

func TestPhoneQueueEnforcesAuthorityAndReadsBackOneAnswer(t *testing.T) {
	homePath := seedHeldHome(t)
	store, err := work.Open(homePath)
	if err != nil {
		t.Fatal(err)
	}
	parent, err := store.Create(work.CreateInput{Owner: "agent", State: "ready", SuccessPredicate: "Record a phone decision"}, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Claim(parent.ID, "agent", fixedNow); err != nil {
		t.Fatal(err)
	}
	q := PhoneQuestion{
		ItemID: "review_first", Question: "Run the test again?", Yes: "Run one more test.", No: "Leave it as is.",
		Deadline: fixedNow.Add(time.Hour).Format(time.RFC3339), Phone: true, Reason: "his-hands",
	}
	first, err := phoneStage(homePath, parent.ID, "agent", q, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	q.ItemID = "review_second"
	second, err := phoneStage(homePath, parent.ID, "agent", q, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	q.ItemID, q.Phone = "listing_only", false
	q.Deadline = fixedNow.Add(2 * time.Hour).Format(time.RFC3339)
	if _, err := phoneStage(homePath, parent.ID, "agent", q, fixedNow); err != nil {
		t.Fatal(err)
	}
	if issued, err := phoneTake(homePath, fixedNow); err == nil || issued.ID != "" {
		t.Fatalf("ungranted send took a question: %+v %v", issued, err)
	}
	if _, err := phoneAnswer(homePath, first.ID, "yes", "31", first.Line, fixedNow); err == nil {
		t.Fatal("answer to unissued question accepted")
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
	if err != nil || issued.ID != first.ID || issued.Status != "issued" ||
		!strings.Contains(issued.Line, "No reply by 06 Aug 2026 13:00 UTC: Leave it as is.") {
		t.Fatalf("first issue = %+v, %v", issued, err)
	}
	if duplicate, err := phoneTake(homePath, now); err != nil || duplicate.ID != "" {
		t.Fatalf("second question issued while first open: %+v %v", duplicate, err)
	}
	if _, err := phoneAnswer(homePath, first.ID, "no", "31", second.Line, now); err == nil {
		t.Fatal("mismatched reply accepted")
	}
	answered, err := phoneAnswer(homePath, first.ID, "yes", "31", issued.Line, now)
	if err != nil || answered.Answer != "yes" || answered.Status != "answered" {
		t.Fatalf("answer = %+v %v", answered, err)
	}
	if _, err := phoneAnswer(homePath, first.ID, "yes", "31", issued.Line, now); err != nil {
		t.Fatalf("identical provider retry: %v", err)
	}
	if _, err := phoneAnswer(homePath, first.ID, "no", "32", issued.Line, now); err == nil {
		t.Fatal("second answer overwrote the first")
	}
	if issued, err := phoneTake(homePath, now); err != nil || issued.ID != second.ID {
		t.Fatalf("next question = %+v %v", issued, err)
	}
	views, err := ReadPhoneQuestions(homePath, fixedNow.Add(time.Hour))
	if err != nil || len(views) != 3 || views[0].Answer != "yes" || views[1].Status != "defaulted" || views[1].Answer != "no" {
		t.Fatalf("agent read-back after expiry = %+v %v", views, err)
	}
	if _, err := phoneAnswer(homePath, second.ID, "yes", "33", second.Line, fixedNow.Add(time.Hour)); err == nil {
		t.Fatal("late answer accepted")
	}
	var stdout, stderr bytes.Buffer
	if code := runReturnQueueCLI(homePath, []string{"list", "--json"}, &stdout, &stderr, fixedNow.Add(time.Hour)); code != 0 {
		t.Fatalf("legacy queue list exit %d: %s", code, &stderr)
	}
	var entries []ReturnQueueEntry
	if err := json.Unmarshal(stdout.Bytes(), &entries); err != nil || len(entries) != 3 {
		t.Fatalf("legacy queue list presents answered or expired questions as waiting: %s (%v)", &stdout, err)
	}
	statuses := map[string]string{}
	for _, entry := range entries {
		statuses[entry.ID] = entry.Status
	}
	if statuses[first.ID] != "answered" || statuses[second.ID] != "defaulted" {
		t.Fatalf("legacy queue list status = %+v", statuses)
	}
	if entry, err := phoneTake(homePath, fixedNow.Add(time.Hour)); err != nil || entry.ID != "" {
		t.Fatalf("display-only question became deliverable: %+v %v", entry, err)
	}
}
