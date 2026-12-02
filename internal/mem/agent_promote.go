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
// At least two independent judges from DIFFERENT canonical providers each said
// promote with confidence >= AgentPromoteMinConfidence, carried in a verdict
// file the door reads itself (agent_promote_file.go). Free --judge flags are
// refused: a flag is not evidence, and one provider under two spellings used
// to count as two. The canonicalised judges and the verdict file's hash are
// stamped on the candidate and on the claim (qualifiers), so an audit can
// re-check every agent promote. Agent-written lessons keep their own door
// (WriteLesson): a lesson with why, how, date and evidence promotes on write.
//
// WHAT AN AGENT PROMOTE NEVER DOES
// ================================
//   - It never replaces a current claim. When the candidate's slot already
//     holds a different current claim, the candidate parks with a reason that
//     names the claim, for the next agent to settle.
//   - It never promotes a decision-typed candidate. Decisions are the
//     operator's recorded words and enter through `compound decisions record`.
//   - It never promotes status: the status rule holds on this door too.
//   - It never promotes a candidate that contradicts one of his current
//     decisions: the verdict file must answer the contradiction question for
//     every relevant decision, and naming one parks the candidate.

import (
	"fmt"
	"sort"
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
	// agentPromoteRefMaxBytes bounds the evidence ref (a verdict file path).
	agentPromoteRefMaxBytes = 400
)

// AgentJudge is one judge's promote verdict, as the door read it from the
// verdict file. Provider is the CANONICAL provider key (see
// CanonicalJudgeProvider), so one provider under two spellings counts once.
type AgentJudge struct {
	Provider   string  `json:"provider"`
	Model      string  `json:"model"`
	Confidence float64 `json:"confidence"`
}

// AgentPromoteBasis is the measured basis an agent cites to promote.
type AgentPromoteBasis struct {
	Rule string `json:"rule"`
	// Judges is filled by the door from the verdict file, never from CLI
	// flags: the file is the evidence, the flags are refused.
	Judges []AgentJudge `json:"judges,omitempty"`
	// Ref is the verdict file path the door read.
	Ref string `json:"ref,omitempty"`
	// FileHash is the sha256 of the verdict file bytes, recorded so the
	// decision can be audited (and undone) later.
	FileHash string `json:"file_hash,omitempty"`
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
// with the rule, the judges, the verdict file hash and the agent who promoted
// it. The candidate's own basis is replaced: the agent rule is why it
// promoted.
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
	if hash := strings.TrimSpace(basis.FileHash); hash != "" {
		c.Qualifiers[agentPromoteFileHashKey] = hash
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
		return "the candidate claims the user confirmed it; that needs the user's confirmation evidence, not judges"
	}
	switch NormalizeClaimValue(c.ClaimType) {
	case "decision":
		return "decision-typed claims are the user's recorded words; an agent never promotes one (record the user's words with `compound decisions record --kind ruling`)"
	case ClaimTypeStatus:
		return ErrStatusNeverPromotes.Error()
	}
	return ""
}

// AdjudicateAgentPromote is the agent promote door. The actor must not carry
// operator provenance (an operator promote needs no judges) and the basis
// must point at a verdict file the door validates itself (candidate id,
// current content hash, two promote verdicts at the bar from different
// canonical providers, each naming model and time). The result is one of:
// promoted (agent provenance, rule, canonical judges and file hash stamped),
// parked (a contradiction with his current decisions, a decision-typed or
// status candidate, with the reason), or refused (an invalid basis changes
// nothing).
func (s *Store) AdjudicateAgentPromote(candID, workID, actor, reason string, basis AgentPromoteBasis, now time.Time) (AdjudicateResult, error) {
	actor = strings.TrimSpace(actor)
	if actor == "" {
		return AdjudicateResult{}, fmt.Errorf("agent promote needs --by <agent actor>")
	}
	if policy.HasOperatorProvenance(actor) {
		return AdjudicateResult{}, fmt.Errorf("agent promote: %q has operator provenance; an operator promote needs no judges", actor)
	}
	if len(basis.Judges) > 0 {
		return AdjudicateResult{}, fmt.Errorf("agent promote: judges come from the verdict file, never from --judge flags")
	}
	c, err := s.getCandidate(candID)
	if err != nil {
		return AdjudicateResult{}, err
	}
	file, fileHash, judges, err := LoadAgentPromoteVerdictFile(s.home, basis.Ref, candID, c)
	if err != nil {
		return AdjudicateResult{}, err
	}
	claims, err := s.AllCurrent()
	if err != nil {
		return AdjudicateResult{}, err
	}
	if why := agentPromoteContradictionReason(claims, c, file); why != "" {
		return s.adjudicate(candID, candidates.Park, workID, now, false, "", actor, "agent promote parked: "+why)
	}
	if why := agentPromoteRefusal(c); why != "" {
		return s.adjudicate(candID, candidates.Park, workID, now, false, "", actor, "agent promote parked: "+why)
	}
	basis.Judges = judges
	basis.FileHash = fileHash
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
