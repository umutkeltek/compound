package mem

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/candidates"
)

const testAgent = "claude_code:memory-judge"

// writeVerdictFile writes an agent-promote verdict file for candidate c with
// the given judges and decisions_checked, and returns its path.
func writeVerdictFile(t *testing.T, c Candidate, judges []map[string]any, checked []string) string {
	t.Helper()
	file := map[string]any{
		"schema_version":    1,
		"candidate":         c.ID,
		"content_sha256":    AgentPromoteContentHash(c),
		"decisions_checked": checked,
		"judges":            judges,
	}
	data, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "verdict-"+c.ID+".json")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func twoJudgeVerdicts() []map[string]any {
	return []map[string]any{
		{"provider": "zai", "model": "glm-5.3", "verdict": "promote", "confidence": 0.95, "contradicts": "", "at": "2026-11-23T10:00:00Z"},
		{"provider": "anthropic", "model": "opus-5.5", "verdict": "promote", "confidence": 0.9, "contradicts": "", "at": "2026-11-23T10:05:00Z"},
	}
}

func twoJudgeBasis(t *testing.T, c Candidate) AgentPromoteBasis {
	t.Helper()
	return AgentPromoteBasis{Ref: writeVerdictFile(t, c, twoJudgeVerdicts(), nil)}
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

// A candidate's promoted claim must stamp the canonicalised judges and the
// verdict file's hash, and one undo must reverse the promote.
func TestAgentPromoteStampsJudgesAndOneCommandUndoesIt(t *testing.T) {
	s := newStore(t)
	c := captureCurated(t, s, "compound", "brief_serves_notes", "the session brief serves matching notes", "architecture")
	basis := twoJudgeBasis(t, c)
	res, err := s.AdjudicateAgentPromote(c.ID, "", testAgent, "both judges agree", basis, t0)
	if err != nil {
		t.Fatalf("agent promote: %v", err)
	}
	if res.Claim == nil {
		t.Fatalf("agent promote minted no claim: %+v", res)
	}
	claim := *res.Claim
	if claim.PromotionBasis != BasisAgentTwoJudge || claim.Qualifiers[agentPromotedByKey] != testAgent ||
		claim.Qualifiers[agentPromoteJudgesKey] != "anthropic/opus-5.5=0.90,zai/glm-5.3=0.95" || claim.Qualifiers[agentPromoteRuleKey] != AgentPromoteRule {
		t.Fatalf("claim stamps = basis %q qualifiers %v", claim.PromotionBasis, claim.Qualifiers)
	}
	if hash := claim.Qualifiers[agentPromoteFileHashKey]; len(hash) != 64 {
		t.Fatalf("claim must stamp the verdict file sha256, got %q", hash)
	}
	got, err := s.getCandidate(c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != "promoted" || got.AdjudicationProvenance != AdjudicationProvenanceAgent || got.AdjudicatedBy != testAgent || got.AgentPromoteBasis == nil {
		t.Fatalf("candidate after agent promote = state %q provenance %q by %q basis %v", got.State, got.AdjudicationProvenance, got.AdjudicatedBy, got.AgentPromoteBasis)
	}
	if got.AgentPromoteBasis.FileHash != claim.Qualifiers[agentPromoteFileHashKey] || got.AgentPromoteBasis.Ref != basis.Ref {
		t.Fatalf("candidate basis must carry the file path and hash: %+v", got.AgentPromoteBasis)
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
	res, err := s.AdjudicateAgentPromote(rival.ID, "", testAgent, "", twoJudgeBasis(t, rival), t0.Add(time.Minute))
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
		res, err := s.AdjudicateAgentPromote(row.ID, "", testAgent, "", twoJudgeBasis(t, row), t0)
		if err != nil || res.Claim != nil {
			t.Fatalf("%s row: res=%+v err=%v", claimType, res, err)
		}
		if got, _ := s.getCandidate(row.ID); got.State != "parked" || !strings.HasPrefix(got.Reason, "agent promote parked: ") {
			t.Fatalf("%s row = state %q reason %q", claimType, got.State, got.Reason)
		}
	}
}

// Fabricated judge flags are refused: the door reads the verdict file, never
// the flags, and a refused promote changes nothing.
func TestAgentPromoteRefusesFabricatedJudgeFlags(t *testing.T) {
	s := newStore(t)
	c := captureCurated(t, s, "compound", "fake_judges", "flags are not evidence", "architecture")
	snapshot, _ := json.Marshal(mustCandidate(t, s, c.ID))

	// --judge flags (basis.Judges set without a file) refuse outright.
	flagBasis := AgentPromoteBasis{Judges: []AgentJudge{
		{Provider: "fakeA", Model: "m", Confidence: 0.95},
		{Provider: "fakeB", Model: "m", Confidence: 0.9},
	}}
	if _, err := s.AdjudicateAgentPromote(c.ID, "", testAgent, "", flagBasis, t0); err == nil || !strings.Contains(err.Error(), "never from --judge flags") {
		t.Fatalf("fabricated flags: err=%v", err)
	}

	// No ref at all refuses (the old free-text --judges-ref hole).
	if _, err := s.AdjudicateAgentPromote(c.ID, "", testAgent, "", AgentPromoteBasis{}, t0); err == nil || !strings.Contains(err.Error(), "--judges-ref") {
		t.Fatalf("missing verdict file: err=%v", err)
	}

	// A verdict file that names another candidate, or a hash that does not
	// match the candidate's current content, refuses too.
	wrongCandidate := captureCurated(t, s, "compound", "other_candidate", "not this one", "architecture")
	other := writeVerdictFile(t, wrongCandidate, twoJudgeVerdicts(), nil)
	if _, err := s.AdjudicateAgentPromote(c.ID, "", testAgent, "", AgentPromoteBasis{Ref: other}, t0); err == nil || !strings.Contains(err.Error(), "names candidate") {
		t.Fatalf("wrong candidate file: err=%v", err)
	}
	stale := map[string]any{
		"schema_version":    1,
		"candidate":         c.ID,
		"content_sha256":    "0000000000000000000000000000000000000000000000000000000000000000",
		"decisions_checked": []string{},
		"judges":            twoJudgeVerdicts(),
	}
	data, _ := json.Marshal(stale)
	stalePath := filepath.Join(t.TempDir(), "stale.json")
	if err := os.WriteFile(stalePath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AdjudicateAgentPromote(c.ID, "", testAgent, "", AgentPromoteBasis{Ref: stalePath}, t0); err == nil || !strings.Contains(err.Error(), "current content") {
		t.Fatalf("stale hash file: err=%v", err)
	}

	// As an operator actor, the door refuses too.
	if _, err := s.AdjudicateAgentPromote(c.ID, "", "operator:test", "", twoJudgeBasis(t, c), t0); err == nil {
		t.Fatalf("operator actor on the agent door must refuse")
	}
	if now, _ := json.Marshal(mustCandidate(t, s, c.ID)); string(now) != string(snapshot) {
		t.Fatalf("refused agent promote changed the candidate")
	}
}

// One provider under two spellings counts once: zai and z.ai are the same
// provider, so a file citing both refuses.
func TestAgentPromoteRefusesOneProviderTwoSpellings(t *testing.T) {
	s := newStore(t)
	c := captureCurated(t, s, "compound", "spellings", "zai and z.ai are one provider", "architecture")
	snapshot, _ := json.Marshal(mustCandidate(t, s, c.ID))
	judges := []map[string]any{
		{"provider": "zai", "model": "glm-5.3", "verdict": "promote", "confidence": 0.95, "contradicts": "", "at": "2026-11-23T10:00:00Z"},
		{"provider": "z.ai", "model": "glm-5.3", "verdict": "promote", "confidence": 0.9, "contradicts": "", "at": "2026-11-23T10:05:00Z"},
	}
	path := writeVerdictFile(t, c, judges, nil)
	_, err := s.AdjudicateAgentPromote(c.ID, "", testAgent, "", AgentPromoteBasis{Ref: path}, t0)
	if err == nil || !strings.Contains(err.Error(), "collapse to 1 provider") {
		t.Fatalf("two spellings: err=%v", err)
	}
	if now, _ := json.Marshal(mustCandidate(t, s, c.ID)); string(now) != string(snapshot) {
		t.Fatalf("refused same-provider promote changed the candidate")
	}
}

// A candidate that contradicts one of his decisions through a DIFFERENT
// predicate parks: the verdict file must answer the contradiction question
// for every relevant decision, and naming one parks.
func TestAgentPromoteParksUnansweredOrNamedContradiction(t *testing.T) {
	s := newStore(t)
	// His ruling, recorded as a decision claim.
	decision := captureCurated(t, s, "decision:launch-rule", "decided", "no launch limit for product launches", "decision")
	held, err := s.AdjudicateStamped(decision.ID, "promote", "", "operator:test", "", t0)
	if err != nil || held.Claim == nil {
		t.Fatalf("record decision: %+v %v", held, err)
	}
	decisionID := held.Claim.ID
	before, err := s.loadClaimsRaw()
	if err != nil {
		t.Fatal(err)
	}
	// The candidate contradicts the ruling but lives in a different slot.
	rival := captureCurated(t, s, "product:demo", "launch_limit", "two launches at a time", "constraint")
	if got := agentPromoteRelevantDecisions(currentClaims(t, s), rival); len(got) == 0 || got[0].ID != decisionID {
		t.Fatalf("the candidate must match the decision, got %+v", got)
	}

	// (a) The file carries no contradiction answer for the decision: park.
	unanswered := writeVerdictFile(t, rival, twoJudgeVerdicts(), nil)
	res, err := s.AdjudicateAgentPromote(rival.ID, "", testAgent, "", AgentPromoteBasis{Ref: unanswered}, t0)
	if err != nil || res.Claim != nil || res.Verdict != candidates.Park {
		t.Fatalf("unanswered contradiction: res=%+v err=%v", res, err)
	}
	if got, _ := s.getCandidate(rival.ID); got.State != "parked" || !strings.Contains(got.Reason, decisionID) || !strings.Contains(got.Reason, "no contradiction answer") {
		t.Fatalf("unanswered contradiction candidate = state %q reason %q", got.State, got.Reason)
	}
	after, _ := s.loadClaimsRaw()
	if len(after) != len(before) || !currentHas(t, s, decisionID) {
		t.Fatalf("unanswered contradiction changed the ledger")
	}

	// (b) A judge names the decision: park, whatever the other judge says.
	named := []map[string]any{
		{"provider": "zai", "model": "glm-5.3", "verdict": "promote", "confidence": 0.95, "contradicts": decisionID, "at": "2026-11-23T10:00:00Z"},
		{"provider": "anthropic", "model": "opus-5.5", "verdict": "promote", "confidence": 0.9, "contradicts": "", "at": "2026-11-23T10:05:00Z"},
	}
	namedPath := writeVerdictFile(t, rival, named, []string{decisionID})
	res, err = s.AdjudicateAgentPromote(rival.ID, "", testAgent, "", AgentPromoteBasis{Ref: namedPath}, t0)
	if err != nil || res.Claim != nil || res.Verdict != candidates.Park {
		t.Fatalf("named contradiction: res=%+v err=%v", res, err)
	}
	if got, _ := s.getCandidate(rival.ID); got.State != "parked" || !strings.Contains(got.Reason, decisionID) || !strings.Contains(got.Reason, "name contradicted") {
		t.Fatalf("named contradiction candidate = state %q reason %q", got.State, got.Reason)
	}

	// (c) The file answers for the decision and names none: promote.
	answered := writeVerdictFile(t, rival, twoJudgeVerdicts(), []string{decisionID})
	res, err = s.AdjudicateAgentPromote(rival.ID, "", testAgent, "", AgentPromoteBasis{Ref: answered}, t0)
	if err != nil || res.Claim == nil {
		t.Fatalf("answered contradiction must promote: res=%+v err=%v", res, err)
	}
}

func currentClaims(t *testing.T, s *Store) []Claim {
	t.Helper()
	claims, err := s.AllCurrent()
	if err != nil {
		t.Fatal(err)
	}
	return claims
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
