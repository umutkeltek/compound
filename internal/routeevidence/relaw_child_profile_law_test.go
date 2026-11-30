package routeevidence

import (
	"math"
	"strings"
	"testing"
)

func relawBudgetFields(b ExecutionBudget) []int {
	return []int{b.MaxRequests, b.MaxInputTokens, b.MaxOutputTokens, b.MaxDurationSeconds, b.MaxParallelism}
}

func relawTameBudget(c *relawCase, ceiling ExecutionBudget, allowZero bool) ExecutionBudget {
	nudge := func(v int) int {
		if allowZero && c.chance(6) {
			return 0
		}
		return c.pickInt(v, max(v/2, 1), max(v-1, 1))
	}
	usd := *ceiling.MaxUSD
	if c.coin() {
		usd /= 2
	}
	return ExecutionBudget{
		MaxRequests:        nudge(ceiling.MaxRequests),
		MaxInputTokens:     nudge(ceiling.MaxInputTokens),
		MaxOutputTokens:    nudge(ceiling.MaxOutputTokens),
		MaxDurationSeconds: nudge(ceiling.MaxDurationSeconds),
		MaxParallelism:     nudge(ceiling.MaxParallelism),
		MaxUSD:             &usd,
	}
}

func relawUSDWithin(value, ceiling *float64) bool {
	return value != nil && ceiling != nil && !math.IsNaN(*value) && !math.IsInf(*value, 0) && *value >= 0 && *value <= *ceiling
}

func relawBudgetWithin(value, ceiling ExecutionBudget) bool {
	v, c := relawBudgetFields(value), relawBudgetFields(ceiling)
	for i := range v {
		if v[i] <= 0 || v[i] > c[i] {
			return false
		}
	}
	return relawUSDWithin(value.MaxUSD, ceiling.MaxUSD)
}

func relawInherit(requested, remaining ExecutionBudget) ExecutionBudget {
	pick := func(v, r int) int {
		if v == 0 {
			return r
		}
		return v
	}
	out := ExecutionBudget{
		MaxRequests:        pick(requested.MaxRequests, remaining.MaxRequests),
		MaxInputTokens:     pick(requested.MaxInputTokens, remaining.MaxInputTokens),
		MaxOutputTokens:    pick(requested.MaxOutputTokens, remaining.MaxOutputTokens),
		MaxDurationSeconds: pick(requested.MaxDurationSeconds, remaining.MaxDurationSeconds),
		MaxParallelism:     pick(requested.MaxParallelism, remaining.MaxParallelism),
		MaxUSD:             requested.MaxUSD,
	}
	if out.MaxUSD == nil {
		out.MaxUSD = remaining.MaxUSD
	}
	return out
}

func TestLaw_ChildExecutionProfile_ChainsNeverExceedParentCeilings(t *testing.T) {
	c := relawStart(t)
	profiles := ListExecutionProfiles()
	harnesses := []string{"claude-code", "codex", "worker"}
	efforts := []string{"economy", "balanced", "deep", "max"}
	privacies := []string{"public", "private", "sensitive", "secret"}
	derived := 0
	for i := 0; i < c.iterations(400); i++ {
		profile := profiles[c.rng.IntN(len(profiles))]
		parent, err := ResolveExecutionProfile(ExecutionProfileIntent{
			ProfileID:       profile.ID,
			ClientHarnessID: c.pick(append(harnesses, "")...),
			TransportID:     c.pick("native", "switchback", ""),
			SemanticEffort:  c.pick(append(efforts, "")...),
			PrivacyCeiling:  c.pick(append(privacies, "")...),
		})
		if err != nil {
			continue
		}
		var trace []string
		for depth := 0; depth < 3; depth++ {
			tame := c.coin()
			r := relawTameBudget(c, parent.Budget, false)
			remaining := &r
			child := ChildExecutionProfileIntent{
				ClientHarnessID:     c.pick(harnesses...),
				TransportID:         c.pick("native", "switchback"),
				SemanticEffort:      c.pick(efforts[:max(min(effortRank(parent.SemanticEffort), len(efforts)), 1)]...),
				PrivacyCeiling:      c.pick("", privacies[0], parent.PrivacyCeiling),
				OrchestrationPolicy: c.pick("standard", parent.OrchestrationPolicy),
				RemainingBudget:     remaining,
			}
			child.Budget = relawTameBudget(c, *remaining, true)
			if c.chance(4) {
				child.Budget = ExecutionBudget{}
			}
			if !tame {
				relawChildFault(c, &child, parent.Budget, harnesses, efforts, privacies)
				remaining = child.RemainingBudget
			}
			trace = append(trace, child.ClientHarnessID+"/"+child.TransportID+"/"+child.SemanticEffort+"/"+child.NativeEffort+"/"+child.PrivacyCeiling+"/"+child.OrchestrationPolicy)
			plan, err := DeriveChildExecutionProfile(parent, child)

			var mustRefuse []string
			if strings.TrimSpace(child.ClientHarnessID) == "" || strings.TrimSpace(child.TransportID) == "" {
				mustRefuse = append(mustRefuse, "selector not explicit")
			}
			if remaining == nil {
				mustRefuse = append(mustRefuse, "no remaining budget")
			} else {
				if !relawBudgetWithin(*remaining, parent.Budget) {
					mustRefuse = append(mustRefuse, "remaining budget above parent or not concrete")
				}
				if !relawBudgetWithin(relawInherit(child.Budget, *remaining), *remaining) {
					mustRefuse = append(mustRefuse, "child budget above remaining or not concrete")
				}
			}
			childPrivacy := child.PrivacyCeiling
			if strings.TrimSpace(childPrivacy) == "" {
				childPrivacy = parent.PrivacyCeiling
			}
			if privacyRank(childPrivacy) == 0 || privacyRank(childPrivacy) > privacyRank(parent.PrivacyCeiling) {
				mustRefuse = append(mustRefuse, "privacy ceiling widened or unknown")
			}
			if effortRank(child.SemanticEffort) > effortRank(parent.SemanticEffort) {
				mustRefuse = append(mustRefuse, "semantic effort above parent")
			}
			if parent.OrchestrationPolicy == "ultracode" && child.OrchestrationPolicy == "" {
				mustRefuse = append(mustRefuse, "ultracode inherited silently")
			}

			if err == nil && len(mustRefuse) > 0 {
				c.fatalf("iteration %d depth %d: derivation accepted although %v\n parent budget %+v usd=%v privacy=%s effort=%s\n trace %v", i, depth, mustRefuse, parent.Budget, *parent.Budget.MaxUSD, parent.PrivacyCeiling, parent.SemanticEffort, trace)
			}
			if err != nil {
				definition, _ := executionProfileDefinition(parent.ProfileID)
				mapped := translatedNativeEffort(definition, child.ClientHarnessID, child.SemanticEffort)
				withinNative := supportsNativeEffort(child.ClientHarnessID, mapped) && nativeEffortRank(mapped) <= nativeEffortRank(parent.NativeEffort.Requested)
				if tame && len(mustRefuse) == 0 && withinNative {
					c.fatalf("iteration %d depth %d: a derivation inside every ceiling was refused: %v\n parent budget %+v usd=%v\n remaining %+v usd=%v\n child %+v\n trace %v", i, depth, err, parent.Budget, *parent.Budget.MaxUSD, *remaining, *remaining.MaxUSD, child.Budget, trace)
				}
				break
			}
			derived++
			switch {
			case plan.ParentPlanID != parent.ID || plan.ProfileID != parent.ProfileID:
				c.fatalf("iteration %d depth %d: child lost its parent binding: parent=%s child.parent=%s", i, depth, parent.ID, plan.ParentPlanID)
			case plan.RemainingBudget == nil || !relawBudgetWithin(*plan.RemainingBudget, parent.Budget):
				c.fatalf("iteration %d depth %d: child remaining budget %+v is not within parent %+v", i, depth, plan.RemainingBudget, parent.Budget)
			case !relawBudgetWithin(plan.Budget, *plan.RemainingBudget):
				c.fatalf("iteration %d depth %d: child budget %+v is not within its remaining budget %+v", i, depth, plan.Budget, *plan.RemainingBudget)
			case privacyRank(plan.PrivacyCeiling) == 0 || privacyRank(plan.PrivacyCeiling) > privacyRank(parent.PrivacyCeiling):
				c.fatalf("iteration %d depth %d: child privacy %q widens parent %q", i, depth, plan.PrivacyCeiling, parent.PrivacyCeiling)
			case effortRank(plan.SemanticEffort) > effortRank(parent.SemanticEffort):
				c.fatalf("iteration %d depth %d: child effort %q exceeds parent %q", i, depth, plan.SemanticEffort, parent.SemanticEffort)
			case nativeEffortRank(plan.NativeEffort.Requested) == 0 || nativeEffortRank(plan.NativeEffort.Requested) > nativeEffortRank(parent.NativeEffort.Requested):
				c.fatalf("iteration %d depth %d: child native effort %q exceeds parent %q", i, depth, plan.NativeEffort.Requested, parent.NativeEffort.Requested)
			case plan.OrchestrationPolicy == "ultracode" && plan.ProfileID != "orchestration-ultracode":
				c.fatalf("iteration %d depth %d: ultracode outside its profile", i, depth)
			}
			again, err := DeriveChildExecutionProfile(parent, child)
			if err != nil || again.ID != plan.ID {
				c.fatalf("iteration %d depth %d: the same derivation gave a different plan: %v %s vs %s", i, depth, err, again.ID, plan.ID)
			}
			parent = plan
		}
	}
	if derived < 20 {
		c.fatalf("only %d derivations succeeded; the generator does not reach accepted children", derived)
	}
}

func relawChildFault(c *relawCase, child *ChildExecutionProfileIntent, parentBudget ExecutionBudget, harnesses, efforts, privacies []string) {
	bump := func(b *ExecutionBudget, ceiling ExecutionBudget) {
		fields := []*int{&b.MaxRequests, &b.MaxInputTokens, &b.MaxOutputTokens, &b.MaxDurationSeconds, &b.MaxParallelism}
		ceilings := relawBudgetFields(ceiling)
		k := c.rng.IntN(len(fields) + 1)
		if k == len(fields) {
			switch c.rng.IntN(4) {
			case 0:
				v := *ceiling.MaxUSD + 0.01
				b.MaxUSD = &v
			case 1:
				v := math.NaN()
				b.MaxUSD = &v
			case 2:
				v := -0.01
				b.MaxUSD = &v
			default:
				v := math.Inf(1)
				b.MaxUSD = &v
			}
			return
		}
		*fields[k] = c.pickInt(ceilings[k]+1, -1, ceilings[k]*2)
	}
	switch c.rng.IntN(10) {
	case 0:
		child.ClientHarnessID = c.pick("", " ", "switchback", "Codex")
	case 1:
		child.TransportID = c.pick("", " ", "local", "satellite")
	case 2:
		child.SemanticEffort = c.pick(append(efforts, "", "turbo")...)
	case 3:
		child.NativeEffort = c.pick("low", "medium", "high", "xhigh", "max", "ultra", "turbo")
	case 4:
		child.PrivacyCeiling = c.pick(append(privacies, "Secret", " public ", "classified")...)
	case 5:
		child.OrchestrationPolicy = c.pick("", "ultracode", "direct", "swarm")
	case 6:
		child.RemainingBudget = nil
	case 7, 8:
		remaining := *child.RemainingBudget
		remaining.MaxUSD = cloneFloat64(remaining.MaxUSD)
		bump(&remaining, parentBudget)
		child.RemainingBudget = &remaining
	default:
		budget := relawInherit(child.Budget, *child.RemainingBudget)
		budget.MaxUSD = cloneFloat64(budget.MaxUSD)
		bump(&budget, *child.RemainingBudget)
		child.Budget = budget
	}
}
