package capgraph

import "testing"

func TestEvaluationDoesNotRankAnOffer(t *testing.T) {
	nodes := []Node{
		{ID: "skill:pricing", Kind: "skill", Name: "Pricing", Triggers: []string{"pricing"}, Weight: 1},
		{ID: "eval:pricing", Kind: "eval", Name: "Pricing evaluation", Triggers: []string{"pricing"}, Weight: 1, EvidenceOnly: true},
	}
	tokens := map[string]bool{"pricing": true}
	bonus := func(kind string, confidence float64) float64 {
		t.Helper()
		scores, _ := evidenceMatchedOwnerBonuses(nodes, []Edge{{
			Kind: kind, From: "skill:pricing", To: "eval:pricing", Confidence: confidence,
		}}, tokens)
		return scores["skill:pricing"]
	}
	if got := bonus(EdValidatedBy, 0.8); got <= 0 {
		t.Fatalf("validated score did not lift the offer: %v", got)
	}
	if got := bonus(EdValidatedBy, -0.4); got != 0 {
		t.Fatalf("negative validation lifted the offer: %v", got)
	}
	if got := bonus(EdValidatedBy, 0); got != 0 {
		t.Fatalf("missing validation score lifted the offer: %v", got)
	}
	if got := bonus(EdEvaluatedBy, 1); got != 0 {
		t.Fatalf("evaluation alone lifted the offer: %v", got)
	}
}
