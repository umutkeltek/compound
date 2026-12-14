package envelope

import (
	"encoding/json"
	"strings"
	"testing"
)

const legacyReceiptCanonicalJSON = `{"schema_version":"compound.receipt.v0.1","id":"rec_legacy_shape","created_at":"2026-06-28T00:00:00Z","producer":{"kind":"cli","name":"compound","version":""},"ids":{},"scope":{},"authority":{"source_class":"runtime","status":"current"},"privacy":"private","risk":"tier1","evidence_refs":[],"uncertainty":{"level":"known"},"outcome":"completed","move_type":"outward_delta","state_delta":{"changed":true,"summary":"","files_changed":null,"artifacts":null,"verification":null},"cost":{"model_calls":null,"tokens":null,"usd_actual":null,"usd_estimated":null,"human_minutes":null},"skills":{"used":null,"missed":null,"candidate":null},"memory":{"candidates":null,"promoted":null,"parked":null},"next":{"suggested_work":null},"proof_refs":["check:proof"]}`

func receiptWithCapabilityClass(class string) string {
	b, _ := json.Marshal(class)
	return strings.Replace(legacyReceiptCanonicalJSON, `"proof_refs":`, `"capability_class":`+string(b)+`,"proof_refs":`, 1)
}

func TestReceiptCapabilityClassRoundTripsAndLegacyStaysByteStable(t *testing.T) {
	var rec Receipt
	if err := json.Unmarshal([]byte(receiptWithCapabilityClass("build-implement")), &rec); err != nil {
		t.Fatalf("decode receipt with capability_class: %v", err)
	}
	if err := rec.Validate(); err != nil {
		t.Fatalf("receipt with a well-formed capability_class must validate: %v", err)
	}
	out, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `"capability_class":"build-implement"`) {
		t.Fatalf("capability_class lost on re-encode:\n%s", out)
	}
	if err := RoundTrip(&rec); err != nil {
		t.Fatalf("receipt-with-capability_class round-trip: %v", err)
	}

	var legacy Receipt
	if err := json.Unmarshal([]byte(legacyReceiptCanonicalJSON), &legacy); err != nil {
		t.Fatalf("decode legacy receipt: %v", err)
	}
	if err := legacy.Validate(); err != nil {
		t.Fatalf("legacy receipt without capability_class must remain valid: %v", err)
	}
	legacyOut, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if string(legacyOut) != legacyReceiptCanonicalJSON {
		t.Fatalf("legacy receipt is not byte-stable after round-trip:\n got %s\nwant %s", legacyOut, legacyReceiptCanonicalJSON)
	}
}

func TestReceiptCapabilityClassShapeIsValidated(t *testing.T) {
	valid := []string{"build-implement", "judge-critique", "certify", "a", "x1", strings.Repeat("a", 64)}
	for _, class := range valid {
		var rec Receipt
		if err := json.Unmarshal([]byte(receiptWithCapabilityClass(class)), &rec); err != nil {
			t.Fatalf("decode %q: %v", class, err)
		}
		if err := rec.Validate(); err != nil {
			t.Errorf("capability_class %q should validate: %v", class, err)
		}
	}
	invalid := []string{"Build-Implement", "build implement", "build_implement", "build.implement", "lane/x", " build-implement", strings.Repeat("a", 65)}
	for _, class := range invalid {
		var rec Receipt
		if err := json.Unmarshal([]byte(receiptWithCapabilityClass(class)), &rec); err != nil {
			t.Fatalf("decode %q: %v", class, err)
		}
		err := rec.Validate()
		if err == nil || !strings.Contains(err.Error(), "capability_class") {
			t.Errorf("capability_class %q should be rejected naming the field, got %v", class, err)
		}
	}
}
