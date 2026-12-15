package gitrepository

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

func WorktreeRetirementEvidenceRefs(plan WorktreeRetirementPlan) []string {
	refs := []string{
		"worktree-retirement-plan:" + plan.ID + ":" + plan.PlanDigest,
		"work:" + plan.OwnerProof.WorkID,
		"work:" + plan.SourceProof.WorkID,
		plan.SourceProof.CommitArtifactRef,
		plan.SourceProof.LandCheckEvidenceRef,
		plan.SourceProof.LandCheckFileDigest,
		"repo-fingerprint:" + plan.RepositoryFingerprint,
	}
	refs = append(refs, plan.RecoveryRefs...)
	return sortedRetirementRefs(refs)
}

func WorktreeRetirementApplyProofRefs(plan WorktreeRetirementPlan, report WorktreeRetirementReviewReport) []string {
	refs := WorktreeRetirementEvidenceRefs(plan)
	refs = append(refs, report.SourceDigest, report.AuthorizationDigest, "worktree-retirement-review:"+report.ID)
	return sortedRetirementRefs(refs)
}

func sortedRetirementRefs(values []string) []string {
	seen := map[string]bool{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			seen[value] = true
		}
	}
	out := make([]string, 0, len(seen))
	for value := range seen {
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}

func WorktreeRetirementOutcomeProofRefs(plan WorktreeRetirementPlan, report WorktreeRetirementReviewReport, result WorktreeRetirementResult) []string {
	return sortedRetirementRefs(append(WorktreeRetirementApplyProofRefs(plan, report), result.RecoveryStoreRefs...))
}

func RetirementRecoveryStorePaths(plan WorktreeRetirementPlan, storeRefs []string) (map[string]string, error) {
	want := map[string]bool{}
	for _, proof := range plan.RecoveryProofs {
		want[proof.Digest] = true
	}
	paths := map[string]string{}
	if len(storeRefs) == 0 {
		return paths, nil
	}
	for _, ref := range storeRefs {
		rest, ok := strings.CutPrefix(ref, "sha256-file:")
		hexDigest, path, found := strings.Cut(rest, ":")
		if !ok || !found || !ValidRetirementHex(hexDigest, 64) || !filepath.IsAbs(path) || filepath.Clean(path) != path ||
			filepath.Base(path) != hexDigest+".bundle" || !strings.HasSuffix(filepath.Dir(path), string(filepath.Separator)+filepath.Join("recovery", "bundles", "sha256")) {
			return nil, fmt.Errorf("retirement recovery store ref %q is not an exact stored copy", ref)
		}
		digest := "sha256:" + hexDigest
		if !want[digest] || paths[digest] != "" {
			return nil, fmt.Errorf("retirement recovery store ref %q does not match one sealed recovery proof", ref)
		}
		paths[digest] = path
	}
	if len(paths) != len(want) {
		return nil, fmt.Errorf("retirement recovery store refs do not cover every sealed recovery proof")
	}
	return paths, nil
}
