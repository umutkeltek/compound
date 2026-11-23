package mem

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"compound/internal/candidates"
)

const testAgent = "claude_code:memory-judge"

func twoJudges() AgentPromoteBasis {
	return AgentPromoteBasis{Ref: "verdicts.jsonl", Judges: []AgentJudge{
		{Provider: "provider-a", Model: "model-a", Confidence: 0.9},
		{Provider: "provider-b", Model: "model-b", Confidence: 0.85},
	}}
}

func captureCurated(t *testing.T, s *Store, entity, predicate, object, claimType string) Candidate {
	t.Helper()
	seed := cand(entity, predicate, object, "")
	seed.PromotionBasis = candidates.BasisCuratedPage
	seed.ClaimType = claimType
	got, err := s.Capture([]Candidate{seed}, t0)
	if err != nil || len(got) != 1 {
		t.Fatalf("capture %q = %+v, err=%v", object, got, err)
	}
	return got[0]
}

func TestAgentPromoteBasisNeedsTwoProvidersAtTheBar(t *testing.T) {
	for _, tc := range []struct {
		name   string
		judges []AgentJudge
		ok     bool
	}{
		{"two providers at the bar", twoJudges().Judges, true},
		{"one provider twice is one judge", []AgentJudge{{"provider-a", "model-a", 0.95}, {"provider-a", "model-a2", 0.95}}, false},
		{"second judge under the bar", []AgentJudge{{"provider-a", "model-a", 0.95}, {"provider-b", "model-b", 0.79}}, false},
		{"one judge", []AgentJudge{{"provider-a", "model-a", 0.99}}, false},
		{"no judges", nil, false},
	} {
		err := AgentPromoteBasis{Judges: tc.judges}.Check()
		if (err == nil) != tc.ok {
			t.Fatalf("%s: Check() err=%v, want ok=%v", tc.name, err, tc.ok)
		}
	}
	for raw, ok := range map[string]bool{"provider-a/model-a=0.9": true, "model-a=0.9": false, "provider-a/=0.9": false, "provider-a/model-a=1.2": false, "provider-a/model-a": false} {
		if _, err := ParseAgentJudge(raw); (err == nil) != ok {
			t.Fatalf("ParseAgentJudge(%q) err=%v, want ok=%v", raw, err, ok)
		}
	}
}

// An agent promote fills an empty slot, stamps agent provenance and the
// judges on candidate and claim, and one undo retires the claim and parks the
// candidate again. A second undo, or an undo of an operator promote, refuses.
func TestAgentPromoteStampsJudgesAndOneCommandUndoesIt(t *testing.T) {
	s := newStore(t)
	c := captureCurated(t, s, "compound", "brief_serves_notes", "the session brief serves matching notes", "architecture")
	res, err := s.AdjudicateAgentPromote(c.ID, "", testAgent, "both judges agree", twoJudges(), t0)
	if err != nil {
		t.Fatalf("agent promote: %v", err)
	}
	if res.Claim == nil {
		t.Fatalf("agent promote minted no claim: %+v", res)
	}
	claim := *res.Claim
	if claim.PromotionBasis != BasisAgentTwoJudge || claim.Qualifiers[agentPromotedByKey] != testAgent ||
		claim.Qualifiers[agentPromoteJudgesKey] != "provider-a/model-a=0.90,provider-b/model-b=0.85" || claim.Qualifiers[agentPromoteRuleKey] != AgentPromoteRule {
		t.Fatalf("claim stamps = basis %q qualifiers %v", claim.PromotionBasis, claim.Qualifiers)
	}
	got, err := s.getCandidate(c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != "promoted" || got.AdjudicationProvenance != AdjudicationProvenanceAgent || got.AdjudicatedBy != testAgent || got.AgentPromoteBasis == nil {
		t.Fatalf("candidate after agent promote = state %q provenance %q by %q basis %v", got.State, got.AdjudicationProvenance, got.AdjudicatedBy, got.AgentPromoteBasis)
	}
	if !currentHas(t, s, claim.ID) {
		t.Fatalf("promoted claim %s is not current", claim.ID)
	}

	undo, err := s.UndoAgentPromote(c.ID, "", testAgent, "sample audit found it is a doc copy", t0.Add(time.Minute))
	if err != nil {
		t.Fatalf("undo: %v", err)
	}
	if undo.Undone.ID != claim.ID || undo.Retired.Visibility != "retired" || undo.Retired.Supersedes != claim.ID {
		t.Fatalf("undo receipt = %+v", undo)
	}
	if currentHas(t, s, claim.ID) || currentHas(t, s, undo.Retired.ID) {
		t.Fatalf("undone claim still current")
	}
	got, _ = s.getCandidate(c.ID)
	if got.State != "parked" || !strings.HasPrefix(got.Reason, "undo of agent promote "+claim.ID) || got.AgentPromoteBasis != nil {
		t.Fatalf("candidate after undo = state %q reason %q basis %v", got.State, got.Reason, got.AgentPromoteBasis)
	}
	if _, err := s.UndoAgentPromote(c.ID, "", testAgent, "again", t0.Add(2*time.Minute)); err == nil {
		t.Fatalf("second undo must refuse")
	}

	op := captureCurated(t, s, "compound", "operator_rule", "operator promoted this", "architecture")
	if _, err := s.AdjudicateStamped(op.ID, "promote", "", "operator:test", "", t0); err != nil {
		t.Fatalf("operator promote: %v", err)
	}
	if _, err := s.UndoAgentPromote(op.ID, "", testAgent, "agent tries to undo an operator promote", t0); err == nil || !strings.Contains(err.Error(), "not promoted by an agent") {
		t.Fatalf("undo of an operator promote: err=%v", err)
	}
}

// A contradiction never replaces the current claim and never reaches the
// operator: the candidate parks for the next agent with the claim named, and
// the ledger is unchanged. Decision-typed and status rows park too.
func TestAgentPromoteParksContradictionsAndDecisions(t *testing.T) {
	s := newStore(t)
	first := captureCurated(t, s, "product:demo", "launch_limit", "two launches at a time", "constraint")
	held, err := s.AdjudicateStamped(first.ID, "promote", "", "operator:test", "", t0)
	if err != nil || held.Claim == nil {
		t.Fatalf("operator promote: %+v %v", held, err)
	}
	before, err := s.loadClaimsRaw()
	if err != nil {
		t.Fatal(err)
	}
	rival := captureCurated(t, s, "product:demo", "launch_limit", "no launch limit", "constraint")
	res, err := s.AdjudicateAgentPromote(rival.ID, "", testAgent, "", twoJudges(), t0.Add(time.Minute))
	if err != nil {
		t.Fatalf("contradiction must park, not fail: %v", err)
	}
	if res.Claim != nil || res.Verdict != candidates.Park {
		t.Fatalf("contradiction result = %+v", res)
	}
	got, _ := s.getCandidate(rival.ID)
	if got.State != "parked" || !strings.Contains(got.Reason, held.Claim.ID) || got.AdjudicationProvenance != AdjudicationProvenanceAgent {
		t.Fatalf("contradiction candidate = state %q reason %q provenance %q", got.State, got.Reason, got.AdjudicationProvenance)
	}
	after, _ := s.loadClaimsRaw()
	if len(after) != len(before) || !currentHas(t, s, held.Claim.ID) {
		t.Fatalf("contradiction changed the ledger: %d -> %d claims", len(before), len(after))
	}

	for _, claimType := range []string{"decision", ClaimTypeStatus} {
		row := captureCurated(t, s, "compound", "typed_"+claimType, "a "+claimType+" row", claimType)
		res, err := s.AdjudicateAgentPromote(row.ID, "", testAgent, "", twoJudges(), t0)
		if err != nil || res.Claim != nil {
			t.Fatalf("%s row: res=%+v err=%v", claimType, res, err)
		}
		if got, _ := s.getCandidate(row.ID); got.State != "parked" || !strings.HasPrefix(got.Reason, "agent promote parked: ") {
			t.Fatalf("%s row = state %q reason %q", claimType, got.State, got.Reason)
		}
	}

	// Without a passing basis, or as an operator, nothing changes.
	plain := captureCurated(t, s, "compound", "weak", "one judge only", "architecture")
	snapshot, _ := json.Marshal(mustCandidate(t, s, plain.ID))
	one := AgentPromoteBasis{Judges: []AgentJudge{{"provider-a", "model-a", 0.99}}}
	if _, err := s.AdjudicateAgentPromote(plain.ID, "", testAgent, "", one, t0); err == nil {
		t.Fatalf("one judge must refuse")
	}
	if _, err := s.AdjudicateAgentPromote(plain.ID, "", "operator:test", "", twoJudges(), t0); err == nil {
		t.Fatalf("operator actor on the agent door must refuse")
	}
	if now, _ := json.Marshal(mustCandidate(t, s, plain.ID)); string(now) != string(snapshot) {
		t.Fatalf("refused agent promote changed the candidate")
	}
}

func mustCandidate(t *testing.T, s *Store, id string) Candidate {
	t.Helper()
	c, err := s.getCandidate(id)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func currentHas(t *testing.T, s *Store, claimID string) bool {
	t.Helper()
	claims, err := s.AllCurrent()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range claims {
		if c.ID == claimID {
			return true
		}
	}
	return false
}
