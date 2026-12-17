package reviewartifact

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/home"
)

func onceFixtureItem(t *testing.T, homePath string) QueueItem {
	t.Helper()
	report, err := Queue(homePath, QueueOptions{Area: "bench"}, resolutionTestNow)
	if err != nil || len(report.Items) != 1 {
		t.Fatalf("queue: %+v %v", report.Items, err)
	}
	return report.Items[0]
}

func TestResolveWithAOnceReceiptRefusesASecondUse(t *testing.T) {
	homePath := filepath.Join(t.TempDir(), ".compound")
	if err := home.Init(homePath, "test", resolutionTestNow); err != nil {
		t.Fatal(err)
	}
	if _, err := Write(homePath, "bench", "bench_once_fixture", map[string]any{"id": "bench_once_fixture", "status": "review_required"}, " ", "# Bench\n"); err != nil {
		t.Fatal(err)
	}
	input := ResolutionInput{Decision: "reviewed", Reason: "answered yes", Actor: "phone-answer:rq_once", OnceReceiptID: "act_not_a_receipt"}
	if _, err := ResolveQueueItem(homePath, onceFixtureItem(t, homePath), input, resolutionTestNow); err == nil || !strings.Contains(err.Error(), "rec_") {
		t.Fatalf("a once receipt id must be a receipt id: %v", err)
	}
	input.OnceReceiptID = "rec_once_fixture"
	result, err := ResolveQueueItem(homePath, onceFixtureItem(t, homePath), input, resolutionTestNow)
	if err != nil || result.ReceiptID != "rec_once_fixture" {
		t.Fatalf("first use: %+v %v", result, err)
	}
	if _, err := UndoQueueItem(homePath, onceFixtureItem(t, homePath), UndoResolutionInput{Reason: "new facts", Actor: "operator"}, resolutionTestNow.Add(time.Minute)); err != nil {
		t.Fatalf("undo: %v", err)
	}
	item := onceFixtureItem(t, homePath)
	if item.Resolution != nil {
		t.Fatalf("undo must reopen the item: %+v", item.Resolution)
	}
	if _, err := ResolveQueueItem(homePath, item, input, resolutionTestNow.Add(2*time.Minute)); err == nil || !strings.Contains(err.Error(), "already used") {
		t.Fatalf("the same answer must not resolve the item twice: %v", err)
	}
	input.OnceReceiptID = ""
	if _, err := ResolveQueueItem(homePath, item, input, resolutionTestNow.Add(3*time.Minute)); err != nil {
		t.Fatalf("an ordinary resolution keeps working: %v", err)
	}
}
