package director

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"compound/internal/decisions"
	"compound/internal/mem"
	"compound/internal/policy"
	autonomyproof "compound/internal/routeevidence/autonomy"
)

const directorApplyGrantScope = "director-apply"

type resolvedApplyGrant struct {
	DecisionID string
	ClaimID    string
	ReviewedBy string
	GrantRef   string
}

type resolvedAutonomyGrant struct {
	Proof autonomyproof.GrantSnapshot
}

func HasActiveAutonomyGrant(homePath, class string) (bool, error) {
	_, ok, err := resolveAutonomyGrant(homePath, class)
	return ok, err
}

func resolveAutonomyGrant(homePath, class string) (resolvedAutonomyGrant, bool, error) {
	store, err := mem.Open(homePath)
	if err != nil {
		return resolvedAutonomyGrant{}, false, err
	}
	claims, err := store.AllCurrentOperationalDecisions()
	if err != nil {
		return resolvedAutonomyGrant{}, false, err
	}
	class = strings.TrimSpace(class)
	var matches []mem.Claim
	for _, claim := range decisions.AuthoritativeActiveDecisions(claims, decisions.KindGrant) {
		lifecycle := decisions.LifecycleFromClaim(claim)
		if lifecycle.Scope != decisions.AutonomyGrantScope || lifecycle.AutoAdmitClass != class {
			continue
		}
		if strings.TrimSpace(lifecycle.ReviewedBy) == "" {
			return resolvedAutonomyGrant{}, false, fmt.Errorf("autonomy grant %q has no reviewed_by provenance", lifecycle.ID)
		}
		if lifecycle.MinTerminalSamples <= 0 || lifecycle.MinWindowDays <= 0 || lifecycle.MaxFailures < 0 || lifecycle.MaxFailures >= lifecycle.MinTerminalSamples {
			return resolvedAutonomyGrant{}, false, fmt.Errorf("autonomy grant %q has an incomplete or unsafe threshold", lifecycle.ID)
		}
		matches = append(matches, claim)
	}
	if len(matches) == 0 {
		return resolvedAutonomyGrant{}, false, nil
	}
	if len(matches) != 1 {
		return resolvedAutonomyGrant{}, false, fmt.Errorf("autonomy grant for class %q is ambiguous: %d active records", class, len(matches))
	}
	claim := matches[0]
	lifecycle := decisions.LifecycleFromClaim(claim)
	return resolvedAutonomyGrant{Proof: autonomyproof.GrantSnapshot{
		DecisionID:         lifecycle.ID,
		ClaimID:            claim.ID,
		GrantRef:           "grant:" + lifecycle.ID,
		ClaimRef:           "claim:" + claim.ID,
		ReviewedBy:         lifecycle.ReviewedBy,
		Class:              lifecycle.AutoAdmitClass,
		MinTerminalSamples: lifecycle.MinTerminalSamples,
		MinWindowDays:      lifecycle.MinWindowDays,
		MaxFailures:        lifecycle.MaxFailures,
	}}, true, nil
}

func resolveApplyGrant(homePath string, now time.Time) (resolvedApplyGrant, error) {
	store, err := mem.Open(homePath)
	if err != nil {
		return resolvedApplyGrant{}, err
	}
	claims, err := store.AllCurrentOperationalDecisions()
	if err != nil {
		return resolvedApplyGrant{}, err
	}
	active := decisions.ActiveDecisions(claims, decisions.KindGrant)
	var candidates []mem.Claim
	for _, c := range active {
		l := decisions.LifecycleFromClaim(c)
		if l.Scope != directorApplyGrantScope {
			continue
		}
		if !policy.HasOperatorProvenance(l.ReviewedBy) {
			continue
		}
		candidates = append(candidates, c)
	}
	if len(candidates) == 0 {
		return resolvedApplyGrant{}, fmt.Errorf(
			"director --apply refused: no active grant record for scope %q "+
				"(record one: `compound decisions record --kind grant --scope %s --reviewed-by <operator>`)",
			directorApplyGrantScope, directorApplyGrantScope)
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].Seq < candidates[j].Seq })
	latest := candidates[len(candidates)-1]
	l := decisions.LifecycleFromClaim(latest)
	return resolvedApplyGrant{
		DecisionID: l.ID,
		ClaimID:    latest.ID,
		ReviewedBy: l.ReviewedBy,
		GrantRef:   "grant:" + l.ID,
	}, nil
}
