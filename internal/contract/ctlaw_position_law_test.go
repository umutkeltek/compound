package contract

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"compound/internal/envelope"
	"compound/internal/mem"
)

func TestLaw_FoldedPosition_PreservesSlotStanceAndDispute(t *testing.T) {
	c := ctlawStart(t)
	home, cwd := c.dir(), c.dir()
	t.Setenv("COMPOUND_HOME", home)
	in := Input{Harness: "codex", Cwd: cwd, Task: "review fixtures", RepoKind: "control-plane"}
	base := Pack(in, DefaultPolicy(), fixedNow)

	for trial := 0; trial < c.cases(40); trial++ {
		var snapshot runtimeSnapshot
		want := map[string]envelope.ActivePosition{}
		for i := range 3 {
			entity := fmt.Sprintf("fixture%d", c.rng.IntN(100))
			slot := fmt.Sprintf("%s::retention::slot-%d", entity, i)
			if trial%4 == 0 && i == 0 {
				slot = ""
			}
			status := []string{"active", "  Contested ", "contested"}[i]
			claimType := []string{"status", "constraint"}[(trial+i)%2]
			evidence := []string{"artifact://fixture", "compound://workbench?rev=fixture"}
			if trial%3 == 1 {
				evidence = append(evidence, "  compound://workbench ")
			}
			n := []int{179, 180, 181, 1 + c.rng.IntN(400)}[(i+trial)%4]
			stance := strings.Repeat("x", n-1) + "z"
			claim := mem.Claim{
				ID: fmt.Sprintf("claim_fixture_%d", i), Entity: entity, Object: stance,
				ClaimType: claimType, Seq: int64(1 + c.rng.IntN(200)), EvidenceRefs: evidence,
			}
			position := mem.Position{
				ID: slot, Entity: entity, Topic: "retention", Predicate: "posture",
				ActiveObject: stance, Status: status, ActiveClaimID: claim.ID,
			}
			chain := 1
			if links := (trial + i) % 4; links > 0 {
				for link := range links {
					position.ClaimChain = append(position.ClaimChain, fmt.Sprintf("claim_fixture_%d_%d", i, link))
				}
				chain = links
			}
			active := activePositionFromFold(position, claim)
			id := slot
			if slot == "" {
				id = entity + "::retention"
			}
			ref := "position://" + id
			disputed := i != 0
			if active.Ref != ref || active.Stance != stance || active.Contested != disputed ||
				active.ChainLength != chain || active.SinceSeq != claim.Seq {
				c.fail("trial %d: folded %s (%d bytes, contested=%t) became %+v", trial, ref, n, disputed, active)
			}
			head := id + " [predicate=posture, claim_type=" + claimType + "] → "
			tail := fmt.Sprintf(" (since-seq %d, chain-length %d)", claim.Seq, chain)
			if disputed {
				tail += " [contested]"
			}
			short := stance
			if n > 180 {
				short = stance[:177] + "..."
			}
			if active.Line != head+short+tail {
				c.fail("trial %d: position %s of %d stance bytes rendered %q; want whole slot and metadata with a %d-byte stance fragment", trial, ref, n, active.Line, len(short))
			}

			reason := currentStatePositionFreshnessExclusionReason(ref, claim)
			if stale := trial%3 == 1 && claimType == "status"; (reason != "") != stale || (stale && !strings.Contains(reason, claim.ID)) {
				c.fail("trial %d: freshness reason for %s with %s evidence %v was %q; want excluded=%t", trial, ref, claimType, evidence, reason, stale)
			}
			scopeTokens := map[string]bool{"retention": trial%2 == 0}
			if got := unservedPositionExclusionReason(position, nil, scopeTokens); (got != "") != (disputed && trial%2 == 0) {
				c.fail("trial %d: unserved position %s disputed=%t in scope=%t gave %q", trial, ref, disputed, trial%2 == 0, got)
			}
			if reason != "" {
				snapshot.excludedPositionRefs = append(snapshot.excludedPositionRefs, envelope.ExcludedRef{Ref: ref, Reason: reason})
				continue
			}
			snapshot.positionRefs = append(snapshot.positionRefs, contextPositionRef{Ref: active.Ref, Position: active, Line: active.Line, Confidence: 0.9})
			want[ref] = active
		}
		pack := projectRuntimePack(base, in, snapshot)
		if len(pack.ActivePositions) != len(want) {
			c.fail("trial %d: served %d active positions, want %d", trial, len(pack.ActivePositions), len(want))
		}
		for _, active := range pack.ActivePositions {
			if expected := want[active.Ref]; active != expected {
				c.fail("trial %d: position %s lost data in the served projection", trial, active.Ref)
			}
			status := "current"
			if active.Contested {
				status = "disputed"
			}
			row, reported := includedRefByName(pack, active.Ref)
			if !reported || row.Status != status || !slices.Contains(pack.ActiveMemory, active.Ref) || !strings.Contains(pack.SummaryMD, active.Line) {
				c.fail("trial %d: position %s served with status=%q, want %q and matching memory ref and summary", trial, active.Ref, row.Status, status)
			}
			delete(want, active.Ref)
		}
		for _, exclusion := range snapshot.excludedPositionRefs {
			if !slices.Contains(pack.Excluded, exclusion) || slices.Contains(pack.ActiveMemory, exclusion.Ref) {
				c.fail("trial %d: excluded position %s became current or invisible", trial, exclusion.Ref)
			}
		}
	}
}
