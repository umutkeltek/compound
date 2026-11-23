package mem

// agent_promote.go — an agent promotes a memory candidate under a measured
// rule, so no memory decision waits for the operator.
//
// WHY THIS EXISTS
// ===============
// Every earlier memory loop stopped at one step: a candidate waited for the
// operator's yes. The operator ruled that memory is automatic: agents promote
// under a measured rule, the promote records agent provenance, every promote
// has an undo that one command reverses, and a contradiction parks for the
// next agent instead of reaching him.
//
// THE RULE
// ========
// At least two independent judges from DIFFERENT providers each said promote
// with confidence >= AgentPromoteMinConfidence. The judges are stamped on the
// candidate and on the claim (qualifiers), so an audit can re-check every
// agent promote. Agent-written lessons keep their own door (WriteLesson): a
// lesson with why, how, date and evidence promotes on write.
//
// WHAT AN AGENT PROMOTE NEVER DOES
// ================================
//   - It never replaces a current claim. When the candidate's slot already
//     holds a different current claim, the candidate parks with a reason that
//     names the claim, for the next agent to settle.
//   - It never promotes a decision-typed candidate. Decisions are the
//     operator's recorded words and enter through `compound decisions record`.
//   - It never promotes status: the status rule holds on this door too.

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"compound/internal/candidates"
	"compound/internal/policy"
)

const (
	// BasisAgentTwoJudge is the promotion basis an agent promote stamps on
	// the claim. Like BasisLessonOnWrite it is deliberately NOT in
	// candidates.PromotionBases: only the agent promote door mints it, after
	// the two-judge rule passed.
	BasisAgentTwoJudge = "agent_two_judge"
	// AgentPromoteMinConfidence is the lowest judge confidence the rule
	// accepts. Measured: two judges from different providers agreeing at
	// this level reached precision 0.958 on the 2026-11-03 calibration set.
	AgentPromoteMinConfidence = 0.8
	// AgentPromoteRule names the rule in the stamps.
	AgentPromoteRule = "two_judges_different_providers_min_0.8"

	agentPromoteRuleKey   = "agent_promote_rule"
	agentPromoteJudgesKey = "agent_promote_judges"
	agentPromoteRefKey    = "agent_promote_ref"
	agentPromotedByKey    = "agent_promoted_by"
	agentPromoteUndoKey   = "agent_promote_undone_by"
	agentPromoteUndoWhy   = "agent_promote_undo_reason"
	agentPromoteUndoOn    = "agent_promote_undone_on"
	// agentPromoteJudgeMaxBytes bounds one judge's provider/model text.
	agentPromoteJudgeMaxBytes = 120
	// agentPromoteRefMaxBytes bounds the evidence ref (a verdict file).
	agentPromoteRefMaxBytes = 400
)

// AgentJudge is one judge's promote verdict.
type AgentJudge struct {
	Provider   string  `json:"provider"`
	Model      string  `json:"model"`
	Confidence float64 `json:"confidence"`
}

// AgentPromoteBasis is the measured basis an agent cites to promote.
type AgentPromoteBasis struct {
	Rule   string       `json:"rule"`
	Judges []AgentJudge `json:"judges"`
	// Ref points at the verdicts the judges wrote (a file or report id).
	Ref string `json:"ref,omitempty"`
}

// ParseAgentJudge reads one --judge value: "<provider>/<model>=<confidence>".
// The provider is the part before the first slash; it is what makes two
// judges independent, so it must be present.
func ParseAgentJudge(raw string) (AgentJudge, error) {
	raw = strings.TrimSpace(raw)
	name, conf, ok := strings.Cut(raw, "=")
	if !ok {
		return AgentJudge{}, fmt.Errorf("judge %q: want <provider>/<model>=<confidence>", raw)
	}
	name = strings.TrimSpace(name)
	provider, model, ok := strings.Cut(name, "/")
	provider, model = strings.TrimSpace(provider), strings.TrimSpace(model)
	if !ok || provider == "" || model == "" {
		return AgentJudge{}, fmt.Errorf("judge %q: want <provider>/<model>=<confidence> (the provider makes judges independent)", raw)
	}
	if len(name) > agentPromoteJudgeMaxBytes {
		return AgentJudge{}, fmt.Errorf("judge %q: name longer than %d bytes", raw, agentPromoteJudgeMaxBytes)
	}
	value, err := strconv.ParseFloat(strings.TrimSpace(conf), 64)
	if err != nil || value < 0 || value > 1 {
		return AgentJudge{}, fmt.Errorf("judge %q: confidence must be a number from 0 to 1", raw)
	}
	return AgentJudge{Provider: strings.ToLower(provider), Model: model, Confidence: value}, nil
}

// Check reports whether the basis satisfies the rule: two or more judges at
// or above AgentPromoteMinConfidence, from at least two different providers.
// Judges below the bar are not counted; one provider twice is one judge.
func (b AgentPromoteBasis) Check() error {
	if len(b.Ref) > agentPromoteRefMaxBytes {
		return fmt.Errorf("agent promote: judges ref longer than %d bytes", agentPromoteRefMaxBytes)
	}
	providers := map[string]bool{}
	for _, j := range b.Judges {
		if strings.TrimSpace(j.Provider) == "" || strings.TrimSpace(j.Model) == "" {
			return fmt.Errorf("agent promote: every judge needs a provider and a model")
		}
		if j.Confidence >= AgentPromoteMinConfidence {
			providers[strings.ToLower(strings.TrimSpace(j.Provider))] = true
		}
	}
	if len(providers) < 2 {
		return fmt.Errorf("agent promote needs two judges from different providers, each at confidence >= %.1f (got %d qualifying provider(s)); otherwise park it for the next agent", AgentPromoteMinConfidence, len(providers))
	}
	return nil
}

func (b AgentPromoteBasis) judgesText() string {
	parts := make([]string, 0, len(b.Judges))
	for _, j := range b.Judges {
		parts = append(parts, fmt.Sprintf("%s/%s=%.2f", j.Provider, j.Model, j.Confidence))
	}
	sort.Strings(parts)
	return strings.Join(parts, ",")
}

// stampAgentPromotion marks the candidate (and so the claim minted from it)
// with the rule, the judges and the agent who promoted it. The candidate's
// own basis is replaced: the agent rule is why it promoted.
func stampAgentPromotion(c *Candidate, basis AgentPromoteBasis, actor string) {
	c.Qualifiers = cloneStringMap(c.Qualifiers)
	if c.Qualifiers == nil {
		c.Qualifiers = map[string]string{}
	}
	c.Qualifiers[agentPromoteRuleKey] = AgentPromoteRule
	c.Qualifiers[agentPromoteJudgesKey] = basis.judgesText()
	c.Qualifiers[agentPromotedByKey] = actor
	if ref := strings.TrimSpace(basis.Ref); ref != "" {
		c.Qualifiers[agentPromoteRefKey] = ref
	}
	c.PromotionBasis = BasisAgentTwoJudge
	stored := basis
	stored.Rule = AgentPromoteRule
	c.AgentPromoteBasis = &stored
}

// agentPromoteRefusal is the park reason for a candidate the agent door must
// not promote even with a passing basis. Empty means the door may promote.
func agentPromoteRefusal(c Candidate) string {
	if c.PromotionBasis == candidates.BasisExplicitConfirmation {
		return "the candidate claims the operator confirmed it; that needs his confirmation evidence, not judges"
	}
	switch NormalizeClaimValue(c.ClaimType) {
	case "decision":
		return "decision-typed claims are the operator's recorded words; an agent never promotes one (record his words with `compound decisions record --kind ruling`)"
	case ClaimTypeStatus:
		return ErrStatusNeverPromotes.Error()
	}
	return ""
}

// AdjudicateAgentPromote is the agent promote door. The actor must not carry
// operator provenance (an operator promote needs no basis) and the basis must
// pass Check. The result is one of: promoted (agent provenance, rule and
// judges stamped), parked (contradiction or a decision-typed candidate, with
// the reason), or rejected as a duplicate of the current claim.
func (s *Store) AdjudicateAgentPromote(candID, workID, actor, reason string, basis AgentPromoteBasis, now time.Time) (AdjudicateResult, error) {
	actor = strings.TrimSpace(actor)
	if actor == "" {
		return AdjudicateResult{}, fmt.Errorf("agent promote needs --by <agent actor>")
	}
	if policy.HasOperatorProvenance(actor) {
		return AdjudicateResult{}, fmt.Errorf("agent promote: %q has operator provenance; an operator promote needs no judges", actor)
	}
	if err := basis.Check(); err != nil {
		return AdjudicateResult{}, err
	}
	c, err := s.getCandidate(candID)
	if err != nil {
		return AdjudicateResult{}, err
	}
	if why := agentPromoteRefusal(c); why != "" {
		return s.adjudicate(candID, candidates.Park, workID, now, false, "", actor, "agent promote parked: "+why)
	}
	return s.adjudicateWithFrozenBasis(candID, candidates.Promote, workID, now, false, "", actor, reason, nil, &basis)
}

// AgentPromoteUndoResult is the receipt of one undo.
type AgentPromoteUndoResult struct {
	Candidate    Candidate `json:"candidate"`
	Retired      Claim     `json:"retired"`
	Undone       Claim     `json:"undone"`
	TransitionID string    `json:"transition_id"`
}

// UndoAgentPromote reverses one agent promote: the promoted claim gets a
// retired version (it leaves recall, the chain keeps it as history) and the
// candidate returns to parked with the undo recorded in its reason. Only an
// agent promote has this undo; an operator promote stays his.
func (s *Store) UndoAgentPromote(candID, workID, actor, reason string, now time.Time) (AgentPromoteUndoResult, error) {
	actor, reason = strings.TrimSpace(actor), oneLine(reason)
	var res AgentPromoteUndoResult
	if actor == "" {
		return res, fmt.Errorf("undo needs --by <actor>")
	}
	if reason == "" {
		return res, fmt.Errorf("undo needs --reason (why the promote was wrong)")
	}
	now = now.UTC()
	err := s.withLock(func() error {
		c, err := s.getCandidate(candID)
		if err != nil {
			return err
		}
		if c.State != "promoted" {
			return fmt.Errorf("candidate %s is %q, not promoted; nothing to undo", candID, c.State)
		}
		if c.AgentPromoteBasis == nil || c.PromotionBasis != BasisAgentTwoJudge {
			return fmt.Errorf("candidate %s was not promoted by an agent; only an agent promote has this undo", candID)
		}
		claims, err := s.loadClaimsRaw()
		if err != nil {
			return err
		}
		var head Claim
		replaced := map[string]bool{}
		for _, claim := range claims {
			if claim.Supersedes != "" {
				replaced[claim.Supersedes] = true
			}
		}
		for _, claim := range claims {
			if claim.PromotionBasis == BasisAgentTwoJudge && oneOf(c.ID, claim.EvidenceRefs) && !replaced[claim.ID] {
				head = claim
			}
		}
		if head.ID == "" {
			return fmt.Errorf("candidate %s: its promoted claim has changed since the promote; undo it with the claim's own door", candID)
		}
		next, err := s.appendClaimVersionLocked(head, now, func(n *Claim) {
			n.Qualifiers = copyQualifiers(n.Qualifiers)
			n.Qualifiers[agentPromoteUndoKey] = actor
			n.Qualifiers[agentPromoteUndoWhy] = reason
			n.Qualifiers[agentPromoteUndoOn] = now.Format("2006-01-02")
			n.Visibility = "retired"
		})
		if err != nil {
			return err
		}
		transition := s.memoryTransition(next, head, true, workID, now)
		transition.StateDelta = fmt.Sprintf("agent promote undone: %s.%s (%s -> retired %s): %s", next.Entity, next.Predicate, head.ID, next.ID, reason)
		transition.EvidenceRefs = uniqueStrings(append(append([]string(nil), next.EvidenceRefs...), "agent-promote-undo-by:"+actor))
		transition.Projections.Typed[0].Role = "rejected"
		if err := transition.Validate(); err != nil {
			return fmt.Errorf("undo transition invalid: %w", err)
		}
		if err := s.writePromotionTransition(&transition); err != nil {
			return err
		}
		c.State = "parked"
		c.AgentPromoteBasis = nil
		c.AdjudicationOperationKey = ""
		stampAdjudication(&c, actor, "undo of agent promote "+head.ID+": "+reason, now)
		if err := s.writeAdjudicatedCandidate(c.ID, &c); err != nil {
			return err
		}
		res = AgentPromoteUndoResult{Candidate: c, Retired: next, Undone: head, TransitionID: transition.ID}
		return nil
	})
	return res, err
}
