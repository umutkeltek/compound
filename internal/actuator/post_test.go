package actuator

import (
	"compound/internal/product"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/candidates"
	"compound/internal/policy"
)

func appendSignal(t *testing.T, home string, sig map[string]any) {
	t.Helper()
	dir := filepath.Join(home, "ledger")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(sig)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(dir, "product-signals.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.Write(append(data, '\n')); err != nil {
		t.Fatal(err)
	}
}

func TestPostRejectsMissingWorkBeforeStaging(t *testing.T) {
	home := t.TempDir()

	result, err := Post(home, PostInput{
		WorkID:    "work_missing",
		ProductID: "product:demo",
		Channel:   "distribution",
		Surface:   "x",
		Content:   "must never be staged",
		Metric:    "synthetic_signups",
		Window:    "7d",
	}, policy.DefaultConfig(), testNow)

	if err == nil || !strings.Contains(err.Error(), "work_missing") || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("missing work must fail with a named not-found error, result=%+v err=%v", result, err)
	}
	if result.Executed || result.Held || result.PostPath != "" || result.ReceiptRef != "" ||
		result.TransitionRef != "" || result.HypothesisID != "" || result.SignalCheckID != "" {
		t.Fatalf("missing work must not return proof-like actuator state: %+v", result)
	}
	for _, path := range []string{
		filepath.Join(home, "actuator"),
		filepath.Join(home, "artifacts"),
		filepath.Join(home, candidates.InboxDir(candidates.ProductHypothesis)),
	} {
		if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
			t.Fatalf("missing work must not stage actuator state at %s, stat err=%v", path, statErr)
		}
	}
}

func TestPostStagesAndOpensLoop(t *testing.T) {
	home := t.TempDir()
	createKnownActuatorWork(t, home, "work_1")
	cfg := policy.DefaultConfig()
	res, err := Post(home, PostInput{
		WorkID:    "work_1",
		ProductID: "product:demo",
		Channel:   "distribution",
		Surface:   "x",
		Content:   "Ship your agent work that compounds.",
		Metric:    "posthog_signups",
		Window:    "7d",
	}, cfg, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Executed || res.Held {
		t.Fatalf("expected executed, got %+v", res)
	}
	if res.ReceiptRef == "" || res.TransitionRef == "" {
		t.Fatal("expected receipt + transition from the governed staging")
	}
	if _, err := os.Stat(res.PostPath); err != nil {
		t.Fatalf("staged post artifact missing: %v", err)
	}
	if res.HypothesisID == "" {
		t.Fatal("expected a minted observation hypothesis")
	}
	// The hypothesis must be readable from the candidates inbox (where the product loop reads).
	hypPath := filepath.Join(home, candidates.InboxDir(candidates.ProductHypothesis), res.HypothesisID+".json")
	if _, err := os.Stat(hypPath); err != nil {
		t.Fatalf("minted hypothesis not found at %s: %v", hypPath, err)
	}
}

func TestPostHoldsWhenBudgetExhausted(t *testing.T) {
	home := t.TempDir()
	createKnownActuatorWork(t, home, "work_1")
	cfg := policy.DefaultConfig()
	ledger := OpenLedger(home)
	budget := BudgetEnvelope{
		SchemaVersion: BudgetSchemaVersion, ID: "budget_product-demo", ProductID: "product:demo",
		CreatedAt: testNow.Format(time.RFC3339),
		Channels:  []ChannelLimits{{Channel: "distribution", WindowHours: 24, MaxActions: 1}},
	}
	if err := ledger.SaveBudget(budget); err != nil {
		t.Fatal(err)
	}
	in := PostInput{WorkID: "work_1", ProductID: "product:demo", Channel: "distribution", Surface: "x", Content: "one", Metric: "posthog_signups"}
	// First post spends the single allowed action.
	if _, err := Post(home, in, cfg, testNow); err != nil {
		t.Fatal(err)
	}
	// Second post must be HELD by the budget, not executed.
	in.Content = "two"
	res, err := Post(home, in, cfg, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Held {
		t.Fatalf("expected second post to be HELD by budget; got %+v", res)
	}
}

func TestObserveClosureOpenThenClosed(t *testing.T) {
	home := t.TempDir()
	createKnownActuatorWork(t, home, "work_1")
	cfg := policy.DefaultConfig()
	if _, err := Post(home, PostInput{
		WorkID: "work_1", ProductID: "product:demo", Channel: "distribution",
		Surface: "x", Content: "hello world", Metric: "posthog_signups", Window: "7d",
	}, cfg, testNow); err != nil {
		t.Fatal(err)
	}

	// Before any signal: the observation is OPEN.
	status, err := ObserveClosure(home, "product:demo", testNow)
	if err != nil {
		t.Fatal(err)
	}
	if len(status) != 1 || status[0].State != "open" {
		t.Fatalf("expected 1 open observation, got %+v", status)
	}

	// The world responds: a matching ProductSignal arrives on the metric.
	appendSignal(t, home, map[string]any{
		"id": "sig_demo_1", "product_id": "product:demo", "surface": "x",
		"change_event": "signup spike after post", "metric_name": "posthog_signups",
		"before": 5.0, "after": 12.0, "window": "7d", "confidence": 0.8,
		"evidence_refs": []string{"posthog:export:1"}, "observed_at": testNow.Add(24 * time.Hour).Format(time.RFC3339),
	})

	// After the signal: the loop CLOSED, with the observed delta attached.
	status, err = ObserveClosure(home, "product:demo", testNow)
	if err != nil {
		t.Fatal(err)
	}
	if len(status) != 1 {
		t.Fatalf("expected 1 observation, got %+v", status)
	}
	if status[0].State != "signal_received" {
		t.Fatalf("expected signal_received, got %s", status[0].State)
	}
	if status[0].MatchedSignalID != "sig_demo_1" || status[0].After != 12.0 {
		t.Fatalf("expected matched signal with delta, got %+v", status[0])
	}
}

func TestObserveClosureExpiresAfterWindow(t *testing.T) {
	home := t.TempDir()
	createKnownActuatorWork(t, home, "work_1")
	cfg := policy.DefaultConfig()
	if _, err := Post(home, PostInput{
		WorkID: "work_1", ProductID: "product:demo", Channel: "distribution",
		Surface: "x", Content: "unanswered move", Metric: "posthog_signups", Window: "7d",
	}, cfg, testNow); err != nil {
		t.Fatal(err)
	}

	// Still inside the 7d window: OPEN.
	status, err := ObserveClosure(home, "product:demo", testNow.Add(2*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(status) != 1 || status[0].State != "open" || status[0].Expired {
		t.Fatalf("expected open inside window, got %+v", status)
	}

	// Past the window with no signal: EXPIRED — surfaced as debt, not forgotten.
	status, err = ObserveClosure(home, "product:demo", testNow.Add(8*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(status) != 1 || status[0].State != "expired" || !status[0].Expired {
		t.Fatalf("expected expired after window, got %+v", status)
	}
}

func TestObserveClosureLateSignalStillCloses(t *testing.T) {
	home := t.TempDir()
	createKnownActuatorWork(t, home, "work_1")
	cfg := policy.DefaultConfig()
	if _, err := Post(home, PostInput{
		WorkID: "work_1", ProductID: "product:demo", Channel: "distribution",
		Surface: "x", Content: "late responder", Metric: "posthog_signups", Window: "7d",
	}, cfg, testNow); err != nil {
		t.Fatal(err)
	}
	// A signal that lands AFTER the window must still close the loop.
	appendSignal(t, home, map[string]any{
		"id": "sig_late", "product_id": "product:demo", "surface": "x",
		"change_event": "late signup bump", "metric_name": "posthog_signups",
		"before": 5.0, "after": 9.0, "window": "7d", "confidence": 0.6,
		"evidence_refs": []string{"posthog:export:late"}, "observed_at": testNow.Add(9 * 24 * time.Hour).Format(time.RFC3339),
	})
	status, err := ObserveClosure(home, "product:demo", testNow.Add(10*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(status) != 1 || status[0].State != "signal_received" || status[0].Expired {
		t.Fatalf("expected late signal to close, got %+v", status)
	}
	if status[0].MatchedSignalID != "sig_late" {
		t.Fatalf("expected sig_late matched, got %+v", status[0])
	}
}

// A post-dispatch settlement failure must retain the staged post, feedback
// evidence, non-green result, and durable reservation. The accounting seam
// isolates this from a pre-admission write failure.
func TestPostSurfacesConsumptionRecordFailure(t *testing.T) {
	home := t.TempDir()
	createKnownActuatorWork(t, home, "work_rec")
	original := recordPostConsumption
	recordPostConsumption = func(*Ledger, Consumption) error { return errors.New("consumption sink unavailable") }
	t.Cleanup(func() { recordPostConsumption = original })

	res, err := Post(home, PostInput{
		WorkID:    "work_rec",
		ProductID: "product:demo",
		Channel:   "distribution",
		Surface:   "x",
		Content:   "Ship your agent work that compounds.",
		Metric:    "posthog_signups",
		Window:    "7d",
	}, policy.DefaultConfig(), testNow)

	if err == nil {
		t.Fatal("a failed consumption record must surface as an error, not be silently discarded")
	}
	if !strings.Contains(err.Error(), "consumption") {
		t.Fatalf("error must name the consumption-record failure, got: %v", err)
	}
	if !res.Executed {
		t.Fatalf("the post DID stage + receipt; result must report Executed=true: %+v", res)
	}
	if res.ReceiptRef == "" {
		t.Fatalf("expected a populated receipt ref (the post landed), got: %+v", res)
	}
	if !strings.Contains(err.Error(), res.ReceiptRef) {
		t.Fatalf("error must report the receipt id %q, got: %v", res.ReceiptRef, err)
	}
	if res.HypothesisID == "" {
		t.Fatalf("the feedback loop must still close (hypothesis minted) despite the record failure: %+v", res)
	}
	if _, statErr := os.Stat(res.PostPath); statErr != nil {
		t.Fatalf("the staged post must remain on disk (no rollback), got: %v", statErr)
	}
}

func TestWindowDuration(t *testing.T) {
	cases := map[string]time.Duration{
		"7d":  7 * 24 * time.Hour,
		"48h": 48 * time.Hour,
		"2w":  14 * 24 * time.Hour,
		"":    7 * 24 * time.Hour,
	}
	for in, want := range cases {
		if got := windowDuration(in); got != want {
			t.Errorf("windowDuration(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestPostPreservesStagedProofWhenObservationCannotSchedule(t *testing.T) {
	homePath := t.TempDir()
	createKnownActuatorWork(t, homePath, "work_post_observation")
	actuatorDir := filepath.Join(homePath, "actuator")
	if err := os.MkdirAll(actuatorDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(actuatorDir, "signal-checks"), []byte("blocked"), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := Post(homePath, PostInput{
		WorkID:    "work_post_observation",
		ProductID: "product:demo",
		Channel:   "distribution",
		Surface:   "feed",
		Content:   "An example release.",
	}, policy.DefaultConfig(), testNow)
	if err == nil || !strings.Contains(err.Error(), "observation incomplete") {
		t.Fatalf("expected incomplete observation: result=%+v err=%v", result, err)
	}
	if !result.Executed || result.ReceiptRef == "" || result.TransitionRef == "" || result.HypothesisID == "" || result.SignalCheckID != "" {
		t.Fatalf("staged effect and partial observation must be visible: %+v", result)
	}
	if _, err := os.Stat(result.PostPath); err != nil {
		t.Fatal(err)
	}
}

func TestObservationReplayPreservesAdjudicationAndDeadline(t *testing.T) {
	root := t.TempDir()
	in := ObservationInput{ProductID: "fixture", WorkID: "work_fixture", Metric: "engagement", Channel: "feed", Description: strings.Repeat("x", 80), ObservationUntil: testNow.Add(24 * time.Hour), Window: "24h", EvidenceRefs: []string{"receipt:first", "post:first"}}
	for _, legacy := range []bool{true, false} {
		home := filepath.Join(root, fmt.Sprint(legacy))
		if err := os.MkdirAll(home, 0o700); err != nil {
			t.Fatal(err)
		}
		if legacy {
			hyp := product.HypothesisCandidate{SchemaVersion: product.ProductHypothesisCandidate, ID: legacyObservationID(in), Kind: string(candidates.ProductHypothesis), ProductID: in.ProductID, Metrics: []string{in.Metric}, ObservationWindow: in.Window, EvidenceRefs: in.EvidenceRefs, CreatedAt: testNow.Format(time.RFC3339)}
			if err := candidates.WriteCandidate(home, candidates.ProductHypothesis, hyp.ID, hyp); err != nil {
				t.Fatal(err)
			}
		}
		id, err := MintObservation(home, in, testNow)
		if err != nil {
			t.Fatal(err)
		}
		if legacy && id != legacyObservationID(in) {
			t.Fatal("legacy move duplicated")
		}
		var hyp product.HypothesisCandidate
		if err := candidates.ReadCandidate(home, candidates.ProductHypothesis, id, &hyp); err != nil {
			t.Fatal(err)
		}
		hyp.Result = "confirmed"
		if err := candidates.WriteCandidate(home, candidates.ProductHypothesis, id, hyp); err != nil {
			t.Fatal(err)
		}
		later := in
		later.ObservationUntil = in.ObservationUntil.Add(24 * time.Hour)
		if again, err := MintObservation(home, later, testNow.Add(24*time.Hour)); err != nil || again != id {
			t.Fatalf("replay %s, %v", again, err)
		}
		if err := candidates.ReadCandidate(home, candidates.ProductHypothesis, id, &hyp); err != nil || hyp.Result != "confirmed" {
			t.Fatalf("lost adjudication: %+v %v", hyp, err)
		}
		checks, err := ListPendingSignalChecks(home, in.ProductID)
		if err != nil || len(checks) != 1 || checks[0].ObservationUntil != in.ObservationUntil.Format(time.RFC3339) {
			t.Fatalf("deadline changed: %+v %v", checks, err)
		}
		other := in
		other.EvidenceRefs = []string{"receipt:second", "post:second"}
		if second, err := MintObservation(home, other, testNow); err != nil || second == id {
			t.Fatalf("different posts collided: %s %v", second, err)
		}
	}
}
