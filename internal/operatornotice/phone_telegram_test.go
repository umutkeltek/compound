package operatornotice

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"compound/internal/work"
)

func TestTelegramGrantAuthorizesOnlyExactRecipientListAndAdapter(t *testing.T) {
	h := seedHeldHome(t)
	store, err := work.Open(h)
	if err != nil {
		t.Fatal(err)
	}
	parent, err := store.Create(work.CreateInput{Owner: "agent", State: "ready", SuccessPredicate: "Issue a fixture question"}, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Claim(parent.ID, "agent", fixedNow); err != nil {
		t.Fatal(err)
	}
	question := PhoneQuestion{ItemID: "inbox_one", Question: "Issue the fixture?", Yes: "Issue it.", No: "Do nothing.", Reason: "cannot-undo", Deadline: fixedNow.Add(time.Hour).Format(time.RFC3339)}
	listed, err := phoneStage(h, parent.ID, "agent", question, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	question.ItemID, question.Phone = "unlisted", true
	if _, err := phoneStage(h, parent.ID, "agent", question, fixedNow); err != nil {
		t.Fatal(err)
	}
	files := t.TempDir()
	sender := []byte("fixture sender")
	adapter, scopePath := filepath.Join(files, "sender"), filepath.Join(files, "scope.json")
	write := func(path string, data []byte) {
		t.Helper()
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(adapter, sender)
	scope := telegramPhoneScope{SchemaVersion: telegramScopeListed, ChatID: "42", AdapterDigest: fmt.Sprintf("%x", sha256.Sum256(sender)), ItemIDs: []string{"inbox_one"}}
	writeScope := func() {
		t.Helper()
		body, err := json.Marshal(scope)
		if err != nil {
			t.Fatal(err)
		}
		write(scopePath, body)
	}
	writeScope()
	route, err := loadTelegramPhoneRoute(scopePath, adapter, "inbox_one", fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := phoneTakeForRoute(h, &route, fixedNow); err == nil {
		t.Fatal("issued without standing grant")
	}
	grant := fmt.Sprintf("standing_grants:\n  - id: exact_telegram\n    capability: %s\n    mutation_class: external_side_effect\n    reversibility: irreversible\n    blast_radius: local\n    destination: %q\n", telegramPhoneCapability, route.destination)
	write(filepath.Join(h, "config", "policy.yaml"), []byte(grant))
	if _, err := phoneTake(h, fixedNow); err == nil {
		t.Fatal("grant allowed an unscoped send")
	}
	if _, err := loadTelegramPhoneRoute(scopePath, adapter, "unlisted", fixedNow); err == nil {
		t.Fatal("scope allowed an unlisted item")
	}
	write(adapter, []byte("different sender"))
	if _, err := loadTelegramPhoneRoute(scopePath, adapter, "inbox_one", fixedNow); err == nil {
		t.Fatal("scope accepted a changed adapter")
	}
	write(adapter, sender)
	scope.ChatID = "43"
	writeScope()
	wrong, err := loadTelegramPhoneRoute(scopePath, adapter, "inbox_one", fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := phoneTakeForRoute(h, &wrong, fixedNow); err == nil {
		t.Fatal("grant allowed a different chat")
	}
	issued, err := phoneTakeForRoute(h, &route, fixedNow)
	if err != nil || issued.ID != listed.ID || issued.Status != "issued" {
		t.Fatalf("exact scope issue = %+v, %v", issued, err)
	}
}

// A staged-question scope (v0.2) covers any question staged on the return
// queue, for one chat and one sender, until its end. Both the scope end and
// the grant end refuse once the clock passes them.
func TestTelegramStagedScopeCoversAnyStagedQuestionUntilItsEnd(t *testing.T) {
	h := seedHeldHome(t)
	store, err := work.Open(h)
	if err != nil {
		t.Fatal(err)
	}
	parent, err := store.Create(work.CreateInput{Owner: "agent", State: "ready", SuccessPredicate: "Issue a fixture question"}, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Claim(parent.ID, "agent", fixedNow); err != nil {
		t.Fatal(err)
	}
	// The question outlives the grant so only the grant end can refuse it.
	question := PhoneQuestion{ItemID: "staged_later", Question: "Issue the fixture?", Yes: "Issue it.", No: "Do nothing.", Reason: "cannot-undo", Deadline: "2027-01-02T00:00:00Z"}
	staged, err := phoneStage(h, parent.ID, "agent", question, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	files := t.TempDir()
	sender := []byte("fixture sender")
	adapter, scopePath := filepath.Join(files, "sender"), filepath.Join(files, "scope.json")
	if err := os.WriteFile(adapter, sender, 0o600); err != nil {
		t.Fatal(err)
	}
	writeScope := func(scope telegramPhoneScope) {
		t.Helper()
		body, err := json.Marshal(scope)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(scopePath, body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	scope := telegramPhoneScope{SchemaVersion: telegramScopeStaged, ChatID: "42", AdapterDigest: fmt.Sprintf("%x", sha256.Sum256(sender)), NotAfter: "2026-12-30T23:59:00Z"}
	writeScope(telegramPhoneScope{SchemaVersion: telegramScopeStaged, ChatID: "42", AdapterDigest: scope.AdapterDigest, NotAfter: scope.NotAfter, ItemIDs: []string{"staged_later"}})
	if _, err := loadTelegramPhoneRoute(scopePath, adapter, "staged_later", fixedNow); err == nil {
		t.Fatal("a staged scope accepted an item list")
	}
	writeScope(telegramPhoneScope{SchemaVersion: telegramScopeStaged, ChatID: "42", AdapterDigest: scope.AdapterDigest})
	if _, err := loadTelegramPhoneRoute(scopePath, adapter, "staged_later", fixedNow); err == nil {
		t.Fatal("a staged scope without an end was accepted")
	}
	writeScope(scope)
	route, err := loadTelegramPhoneRoute(scopePath, adapter, "staged_later", fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	grant := fmt.Sprintf("standing_grants:\n  - id: staged_telegram\n    capability: %s\n    mutation_class: external_side_effect\n    reversibility: irreversible\n    blast_radius: local\n    destination: %q\n    expires_at: \"2026-12-30T23:59:00Z\"\n", telegramPhoneCapability, route.destination)
	if err := os.WriteFile(filepath.Join(h, "config", "policy.yaml"), []byte(grant), 0o600); err != nil {
		t.Fatal(err)
	}
	if view, _ := phoneTake(h, fixedNow); view.ID != "" {
		t.Fatalf("staged grant allowed an unscoped send: %+v", view)
	}
	notStaged, err := loadTelegramPhoneRoute(scopePath, adapter, "never_staged", fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if view, err := phoneTakeForRoute(h, &notStaged, fixedNow); err != nil || view.ID != "" {
		t.Fatalf("an unstaged item produced %+v, %v", view, err)
	}

	pastEnd := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	if _, err := loadTelegramPhoneRoute(scopePath, adapter, "staged_later", pastEnd); err == nil {
		t.Fatal("the scope issued after its end")
	}
	// A longer scope cannot outlive the grant: policy refuses past its end.
	longer := scope
	longer.NotAfter = "2027-01-31T00:00:00Z"
	writeScope(longer)
	longRoute, err := loadTelegramPhoneRoute(scopePath, adapter, "staged_later", pastEnd)
	if err != nil {
		t.Fatal(err)
	}
	longGrant := fmt.Sprintf("standing_grants:\n  - id: staged_telegram\n    capability: %s\n    mutation_class: external_side_effect\n    reversibility: irreversible\n    blast_radius: local\n    destination: %q\n    expires_at: \"2026-12-30T23:59:00Z\"\n", telegramPhoneCapability, longRoute.destination)
	if err := os.WriteFile(filepath.Join(h, "config", "policy.yaml"), []byte(longGrant), 0o600); err != nil {
		t.Fatal(err)
	}
	if view, err := phoneTakeForRoute(h, &longRoute, pastEnd); err == nil || view.ID != "" {
		t.Fatalf("an expired grant issued %+v, %v", view, err)
	}

	writeScope(scope)
	if err := os.WriteFile(filepath.Join(h, "config", "policy.yaml"), []byte(grant), 0o600); err != nil {
		t.Fatal(err)
	}
	issued, err := phoneTakeForRoute(h, &route, fixedNow)
	if err != nil || issued.ID != staged.ID || issued.Status != "issued" || issued.Line != staged.Line {
		t.Fatalf("staged scope issue = %+v, %v", issued, err)
	}
}

// A reply that is not a clean yes or no gets one reminder through the same
// grant and pinned sender. A second reminder, a changed line, a question not
// yet issued and a missing grant all refuse.
func TestTelegramNudgeSendsOneReminderUnderTheSameGrant(t *testing.T) {
	h := seedHeldHome(t)
	store, err := work.Open(h)
	if err != nil {
		t.Fatal(err)
	}
	parent, err := store.Create(work.CreateInput{Owner: "agent", State: "ready", SuccessPredicate: "Issue a fixture question"}, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Claim(parent.ID, "agent", fixedNow); err != nil {
		t.Fatal(err)
	}
	staged, err := phoneStage(h, parent.ID, "agent", PhoneQuestion{ItemID: "nudge_item", Question: "Issue the fixture?", Yes: "Issue it.", No: "Do nothing.", Reason: "cannot-undo", Deadline: fixedNow.Add(time.Hour).Format(time.RFC3339)}, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	files := t.TempDir()
	sender := []byte("fixture sender")
	adapter, scopePath := filepath.Join(files, "sender"), filepath.Join(files, "scope.json")
	body, err := json.Marshal(telegramPhoneScope{SchemaVersion: telegramScopeStaged, ChatID: "42", AdapterDigest: fmt.Sprintf("%x", sha256.Sum256(sender)), NotAfter: "2026-12-30T23:59:00Z"})
	if err != nil {
		t.Fatal(err)
	}
	for path, data := range map[string][]byte{adapter: sender, scopePath: body} {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := phoneNudge(h, scopePath, adapter, staged.ID, "77", staged.Line, fixedNow); err == nil {
		t.Fatal("reminded about a question that was never issued")
	}
	route, err := loadTelegramPhoneRoute(scopePath, adapter, "nudge_item", fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	grant := fmt.Sprintf("standing_grants:\n  - id: staged_telegram\n    capability: %s\n    mutation_class: external_side_effect\n    reversibility: irreversible\n    blast_radius: local\n    destination: %q\n    expires_at: \"2026-12-30T23:59:00Z\"\n", telegramPhoneCapability, route.destination)
	if err := os.WriteFile(filepath.Join(h, "config", "policy.yaml"), []byte(grant), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := phoneTakeForRoute(h, &route, fixedNow); err != nil {
		t.Fatal(err)
	}
	if _, err := phoneNudge(h, scopePath, adapter, staged.ID, "77", staged.Line+" changed", fixedNow); err == nil {
		t.Fatal("reminded for a changed line")
	}
	if err := os.WriteFile(filepath.Join(h, "config", "policy.yaml"), []byte("standing_grants: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := phoneNudge(h, scopePath, adapter, staged.ID, "77", staged.Line, fixedNow); err == nil {
		t.Fatal("reminded without the grant")
	}
	if err := os.WriteFile(filepath.Join(h, "config", "policy.yaml"), []byte(grant), 0o600); err != nil {
		t.Fatal(err)
	}
	hint, err := phoneNudge(h, scopePath, adapter, staged.ID, "77", staged.Line, fixedNow)
	if err != nil || hint != TelegramReplyFormatHint {
		t.Fatalf("first reminder = %q, %v", hint, err)
	}
	if _, err := phoneNudge(h, scopePath, adapter, staged.ID, "78", staged.Line, fixedNow); err == nil {
		t.Fatal("a second reminder was allowed")
	}
	views, err := ReadPhoneQuestions(h, fixedNow)
	if err != nil || len(views) != 1 || views[0].Status != "issued" || views[0].Answer != "" {
		t.Fatalf("a reminder changed the question: %+v, %v", views, err)
	}
}
