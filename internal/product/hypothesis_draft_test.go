package product

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"compound/internal/candidates"
	"compound/internal/mem"
)

func harnessDraftHome(t *testing.T, signals ...Signal) string {
	t.Helper()
	home := t.TempDir()
	ledgerDir := filepath.Join(home, "ledger")
	if err := os.MkdirAll(ledgerDir, 0o755); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(home, "ledger", "product-signals.jsonl")
	lines := []string{}
	for _, s := range signals {
		s.ProductID = "product:alpha-app"
		if strings.TrimSpace(s.ID) == "" {
			s.ID = "sig_" + filepath.Base(home)
		}
		if strings.TrimSpace(s.ObservedAt) == "" {
			s.ObservedAt = "2026-08-01T00:00:00Z"
		}
		if strings.TrimSpace(s.MetricName) == "" {
			s.MetricName = "app_store_connect_iap_units"
		}
		body, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, string(body))
	}
	if err := os.WriteFile(logPath, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return home
}

func TestHypothesisDraftProducesCandidateAcceptedByBuildHypothesisPlan(t *testing.T) {
	home := harnessDraftHome(t,
		Signal{ID: "sig_a", ObservedAt: "2026-08-01T00:00:00Z", MetricName: "app_store_connect_iap_units", ChangeEvent: "Pro IAP price step"},
		Signal{ID: "sig_b", ObservedAt: "2026-08-08T00:00:00Z", MetricName: "app_store_connect_iap_units", ChangeEvent: "Pro IAP price step"},
	)
	id, err := MintHypothesisDraftCandidate(home,
		"product:alpha-app",
		"Pro IAP price step",
		[]string{"app_store_connect_iap_units"},
		[]string{"sig_a", "sig_b"},
		[]string{"product_loop:alpha-app"},
		tProduct,
	)
	if err != nil {
		t.Fatalf("MintHypothesisDraftCandidate: %v", err)
	}
	if !strings.HasPrefix(id, "hyp_draft_") {
		t.Fatalf("candidate id must use the hyp_draft_ prefix, got %q", id)
	}
	if _, err := HypothesisApprove(home, HypothesisApproveInput{
		CandidateID:    id,
		ExpectedEffect: "IAP units should rise after the Pro price step",
		ReviewedBy:     "test-operator",
	}, tProduct); err != nil {
		t.Fatalf("HypothesisApprove on a fresh draft: %v", err)
	}
	plan, err := BuildHypothesisPlan(home, id, "", tProduct)
	if err != nil {
		t.Fatalf("BuildHypothesisPlan must accept an approved draft: %v", err)
	}
	if plan.ProductID != "product:alpha-app" || plan.ChangeEvent != "Pro IAP price step" {
		t.Fatalf("plan must carry the draft inputs: %+v", plan)
	}
	if !strings.HasPrefix(plan.ObservationWindow, "2026-08-01") || !strings.Contains(plan.ObservationWindow, "2026-08-08") {
		t.Fatalf("observation_window must span the signal dates, got %q", plan.ObservationWindow)
	}
}

func TestHypothesisDraftNeverInventsExpectedEffect(t *testing.T) {
	home := harnessDraftHome(t,
		Signal{ID: "sig_x", ObservedAt: "2026-08-01T00:00:00Z", MetricName: "app_store_connect_iap_units", ChangeEvent: "Pro IAP price step"},
	)
	id, err := MintHypothesisDraftCandidate(home,
		"product:alpha-app",
		"Pro IAP price step",
		[]string{"app_store_connect_iap_units"},
		[]string{"sig_x"},
		nil,
		tProduct,
	)
	if err != nil {
		t.Fatalf("MintHypothesisDraftCandidate: %v", err)
	}
	got, err := ReadHypothesisDraftCandidate(home, id)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got.ExpectedEffect, "OPERATOR MUST WRITE") {
		t.Fatalf("draft must carry the placeholder, got %q", got.ExpectedEffect)
	}
	if got.ExpectedEffect != fmtPlace("OPERATOR MUST WRITE: what should %s do after %s?", "app_store_connect_iap_units", "Pro IAP price step") {
		t.Fatalf("unexpected placeholder shape: %q", got.ExpectedEffect)
	}
	numbers := regexp.MustCompile(`\b\d+(\.\d+)?%?\b`)
	if numbers.MatchString(got.ExpectedEffect) {
		t.Fatalf("draft must not invent a number, got %q", got.ExpectedEffect)
	}
}

func TestHypothesisDraftIsIdempotent(t *testing.T) {
	home := harnessDraftHome(t,
		Signal{ID: "sig_idem", ObservedAt: "2026-08-01T00:00:00Z", MetricName: "iap_units", ChangeEvent: "Pro IAP price step"},
	)
	first, err := MintHypothesisDraftCandidate(home,
		"product:alpha-app", "Pro IAP price step",
		[]string{"iap_units"}, []string{"sig_idem"},
		[]string{"product_loop:idem"}, tProduct,
	)
	if err != nil {
		t.Fatal(err)
	}
	firstBytes := readCandidate(t, home, first)
	second, err := MintHypothesisDraftCandidate(home,
		"product:alpha-app", "Pro IAP price step",
		[]string{"iap_units"}, []string{"sig_idem"},
		[]string{"product_loop:idem"}, tProduct.AddDate(0, 0, 1),
	)
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatalf("idempotent id required, got %q vs %q", first, second)
	}
	secondBytes := readCandidate(t, home, second)
	if string(firstBytes) != string(secondBytes) {
		t.Fatalf("idempotent record required, first=%s second=%s", firstBytes, secondBytes)
	}
}

func TestHypothesisDraftSkipsProductWithOpenOrParkedHypothesis(t *testing.T) {
	home := harnessDraftHome(t,
		Signal{ID: "sig_y", ObservedAt: "2026-08-01T00:00:00Z", MetricName: "iap_units", ChangeEvent: "Pro IAP price step"},
	)
	first, err := MintHypothesisDraftCandidate(home,
		"product:alpha-app", "Pro IAP price step",
		[]string{"iap_units"}, []string{"sig_y"},
		nil, tProduct,
	)
	if err != nil {
		t.Fatal(err)
	}
	pokeHypothesisCandidate(t, home, first, func(c *HypothesisCandidate) {
		c.ExpectedEffect = "OPERATOR-ALREADY-FILLED-XYZ"
	})
	second, err := MintHypothesisDraftCandidate(home,
		"product:alpha-app", "Pro IAP price step",
		[]string{"iap_units"}, []string{"sig_y"},
		nil, tProduct,
	)
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatalf("must reuse the parked hypothesis id, got %q vs %q", first, second)
	}
	got := readCandidate(t, home, first)
	if !strings.Contains(string(got), "OPERATOR-ALREADY-FILLED-XYZ") {
		t.Fatalf("the existing hypothesis must NOT be overwritten by the draft: %s", got)
	}
}

func TestHypothesisDraftProducesOnePerSignalEvidenceRef(t *testing.T) {
	home := harnessDraftHome(t,
		Signal{ID: "sig_one", ObservedAt: "2026-08-01T00:00:00Z", MetricName: "iap_units", ChangeEvent: "Pro IAP price step"},
		Signal{ID: "sig_two", ObservedAt: "2026-08-02T00:00:00Z", MetricName: "iap_units", ChangeEvent: "Pro IAP price step"},
	)
	id, err := MintHypothesisDraftCandidate(home,
		"product:alpha-app", "Pro IAP price step",
		[]string{"iap_units"}, []string{"sig_one", "sig_two"},
		[]string{"product_loop:alpha-app"}, tProduct,
	)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ReadHypothesisDraftCandidate(home, id)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{
		"product_signal:sig_one": false,
		"product_signal:sig_two": false,
		"product_loop:alpha-app": false,
	}
	for _, ref := range got.EvidenceRefs {
		if _, ok := want[ref]; ok {
			want[ref] = true
		}
	}
	for ref, seen := range want {
		if !seen {
			t.Fatalf("evidence_refs missing %q in %v", ref, got.EvidenceRefs)
		}
	}
}

func TestHypothesisDraftFallsBackWhenSignalsMissingObservedAt(t *testing.T) {
	home := harnessDraftHome(t)
	id, err := MintHypothesisDraftCandidate(home,
		"product:alpha-app", "Pro IAP price step",
		[]string{"iap_units"}, []string{"sig_missing"}, nil, tProduct,
	)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ReadHypothesisDraftCandidate(home, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.ObservationWindow != HypothesisDraftScopePlaceholder {
		t.Fatalf("expected fallback observation_window %q, got %q", HypothesisDraftScopePlaceholder, got.ObservationWindow)
	}
	if _, err := HypothesisApprove(home, HypothesisApproveInput{
		CandidateID:    id,
		ExpectedEffect: "IAP units should rise after the Pro price step",
		ReviewedBy:     "test-operator",
	}, tProduct); err != nil {
		t.Fatalf("HypothesisApprove on a windowless draft: %v", err)
	}
	if _, err := BuildHypothesisPlan(home, id, "", tProduct); err != nil {
		t.Fatalf("BuildHypothesisPlan must still accept a windowless draft once approved: %v", err)
	}
}

func readCandidate(t *testing.T, home, id string) []byte {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(home, candidates.InboxDir(candidates.ProductHypothesis), id+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func pokeHypothesisCandidate(t *testing.T, home, id string, mutate func(*HypothesisCandidate)) {
	t.Helper()
	body := readCandidate(t, home, id)
	var c HypothesisCandidate
	if err := json.Unmarshal(body, &c); err != nil {
		t.Fatal(err)
	}
	mutate(&c)
	out, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, candidates.InboxDir(candidates.ProductHypothesis), id+".json"), append(out, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

func fmtPlace(format, metric, event string) string {
	b := []byte{}
	i := 0
	for k := 0; k < len(format); k++ {
		c := format[k]
		if c == '%' && i < 2 && k+1 < len(format) {
			next := format[k+1]
			switch next {
			case 's':
				if i == 0 {
					b = append(b, metric...)
				} else {
					b = append(b, event...)
				}
				i++
				k++
				continue
			}
		}
		b = append(b, c)
	}
	return string(b)
}

var _ = mem.Open

var _ time.Time = tProduct

func TestMintHypothesisDraftCandidateReturnsExistingCandidateID(t *testing.T) {
	home := t.TempDir()
	productID := "product:synth-notes"
	changeEvent := "v2.4 ships the new onboarding screen"
	existingID := "hyp_from_review_abcdef123456"
	existing := HypothesisCandidate{
		SchemaVersion:     ProductHypothesisCandidate,
		ID:                existingID,
		Kind:              string(candidates.ProductHypothesis),
		ProductID:         productID,
		ChangeEvent:       changeEvent,
		ExpectedEffect:    "another source minted this equivalent hypothesis first",
		Metrics:           []string{"synthetic_first_time_downloads"},
		ObservationWindow: "28d",
		Result:            "unknown",
		NextAction:        "awaiting review",
		Verdict:           candidates.Park,
		CreatedAt:         tProduct.Format(time.RFC3339),
	}
	if err := writeHypothesisCandidate(home, existing); err != nil {
		t.Fatal(err)
	}

	id, err := MintHypothesisDraftCandidate(home, productID, changeEvent, []string{"synthetic_first_time_downloads"}, nil, nil, tProduct)
	if err != nil {
		t.Fatalf("MintHypothesisDraftCandidate: %v", err)
	}
	if id != existingID {
		t.Fatalf("dedupe returned id %q, want the ACTUAL existing candidate id %q", id, existingID)
	}
	hyps, err := loadHypotheses(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(hyps) != 1 || hyps[0].ID != existingID {
		t.Fatalf("dedupe must not write a second candidate, got %d records", len(hyps))
	}
}
