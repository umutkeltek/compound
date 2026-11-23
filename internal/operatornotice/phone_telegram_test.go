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
	question := PhoneQuestion{ItemID: "inbox_one", Question: "Issue the fixture?", Yes: "Issue it.", No: "Do nothing.", Deadline: fixedNow.Add(time.Hour).Format(time.RFC3339)}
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
	scope := telegramPhoneScope{"compound.telegram_phone_scope.v0.1", "42", fmt.Sprintf("%x", sha256.Sum256(sender)), []string{"inbox_one"}}
	writeScope := func() {
		t.Helper()
		body, err := json.Marshal(scope)
		if err != nil {
			t.Fatal(err)
		}
		write(scopePath, body)
	}
	writeScope()
	route, err := loadTelegramPhoneRoute(scopePath, adapter, "inbox_one")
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
	if _, err := loadTelegramPhoneRoute(scopePath, adapter, "unlisted"); err == nil {
		t.Fatal("scope allowed an unlisted item")
	}
	write(adapter, []byte("different sender"))
	if _, err := loadTelegramPhoneRoute(scopePath, adapter, "inbox_one"); err == nil {
		t.Fatal("scope accepted a changed adapter")
	}
	write(adapter, sender)
	scope.ChatID = "43"
	writeScope()
	wrong, err := loadTelegramPhoneRoute(scopePath, adapter, "inbox_one")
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
