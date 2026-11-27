package mem

import (
	"strings"
	"testing"

	"compound/internal/candidates"
)

const (
	guardEntity    = "service:lantern-gateway"
	guardPredicate = "host_access_path"
)

func guardCand(obj, page, trace, claimType string) Candidate {
	q := map[string]string{"source": "knowledge_page"}
	if page != "" {
		q["page_id"] = page
	}
	return Candidate{Entity: guardEntity, Predicate: guardPredicate, Object: obj, ObservationDate: "2026-07-13T00:00:00Z", Confidence: 0.9, Derivation: "deterministic", ClaimType: claimType, Qualifiers: q, PromotionBasis: candidates.BasisCuratedPage, SourceTraceRef: trace, SnippetHash: "sha256:" + trace + obj}
}

func guardPromote(t *testing.T, s *Store, c Candidate, operator bool) AdjudicateResult {
	t.Helper()
	captured, err := s.Capture([]Candidate{c}, t0)
	if err != nil || len(captured) != 1 {
		t.Fatalf("capture %q: %v", c.Object, err)
	}
	var res AdjudicateResult
	if operator {
		res, err = s.AdjudicateAsOperator(captured[0].ID, "promote", "", "operator:example", t0)
	} else {
		res, err = s.Adjudicate(captured[0].ID, "promote", "", t0)
	}
	if err != nil {
		t.Fatalf("promote %q: %v", c.Object, err)
	}
	return res
}

func guardCurrent(t *testing.T, s *Store) string {
	t.Helper()
	got, err := s.Recall(guardEntity, RecallOpts{})
	if err != nil {
		t.Fatal(err)
	}
	var objects []string
	for _, c := range got.Claims {
		if c.Predicate == guardPredicate {
			objects = append(objects, c.Object)
		}
	}
	return strings.Join(objects, "|")
}

func assertParked(t *testing.T, res AdjudicateResult, reason string) {
	t.Helper()
	if res.Verdict != candidates.Park || res.Claim != nil || res.Candidate.State != "parked" {
		t.Fatalf("want parked, got verdict %q claim %v state %q", res.Verdict, res.Claim, res.Candidate.State)
	}
	if !strings.HasPrefix(res.Candidate.Reason, reason+":") || !strings.HasPrefix(res.Note, reason+":") {
		t.Fatalf("want reason %s, got candidate reason %q note %q", reason, res.Candidate.Reason, res.Note)
	}
}

func assertReplaced(t *testing.T, res AdjudicateResult, prior AdjudicateResult) {
	t.Helper()
	if res.Claim == nil || prior.Claim == nil || res.Superseded != prior.Claim.ID {
		t.Fatalf("want a replacement of %v, got verdict %q note %q superseded %q", prior.Claim, res.Verdict, res.Note, res.Superseded)
	}
}

func TestSlotGuardParksSecondValueFromTheSamePage(t *testing.T) {
	s := newStore(t)
	first := guardPromote(t, s, guardCand("gateway-a reached by jump host", "page-ops", "ev_ops_rev1", "architecture"), false)
	second := guardPromote(t, s, guardCand("gateway-b keyless root shell", "page-ops", "ev_ops_rev1", "architecture"), false)
	assertParked(t, second, SlotGuardSameSourceCollision)
	if first.Claim == nil || guardCurrent(t, s) != "gateway-a reached by jump host" {
		t.Fatalf("current must stay the first value, got %q", guardCurrent(t, s))
	}
}

func TestSlotGuardParksSameEvidenceWithoutPageID(t *testing.T) {
	s := newStore(t)
	guardPromote(t, s, guardCand("gateway-a reached by jump host", "", "ev_shared_import", "architecture"), false)
	second := guardPromote(t, s, guardCand("gateway-b keyless root shell", "", "ev_shared_import", "architecture"), false)
	assertParked(t, second, SlotGuardSameSourceCollision)
}

func TestSlotGuardParksAutomaticFlipBack(t *testing.T) {
	s := newStore(t)
	x := guardPromote(t, s, guardCand("gateway-a reached by jump host", "page-one", "ev_one", "architecture"), false)
	y := guardPromote(t, s, guardCand("gateway-b keyless root shell", "page-two", "ev_two", "architecture"), false)
	assertReplaced(t, y, x)
	back := guardPromote(t, s, guardCand("gateway-a reached by jump host", "page-three", "ev_three", "architecture"), false)
	assertParked(t, back, SlotGuardFlipBack)
	if guardCurrent(t, s) != "gateway-b keyless root shell" {
		t.Fatalf("current must stay the second value, got %q", guardCurrent(t, s))
	}
}

func TestSlotGuardNeverParksAnOperatorPromote(t *testing.T) {
	s := newStore(t)
	x := guardPromote(t, s, guardCand("gateway-a reached by jump host", "page-one", "ev_one", "architecture"), false)
	y := guardPromote(t, s, guardCand("gateway-b keyless root shell", "page-two", "ev_two", "architecture"), false)
	back := guardPromote(t, s, guardCand("gateway-a reached by jump host", "page-three", "ev_three", "architecture"), true)
	assertReplaced(t, back, y)
	same := guardPromote(t, s, guardCand("gateway-c behind the vpn", "page-three", "ev_three", "architecture"), true)
	assertReplaced(t, same, back)
	if x.Claim == nil || guardCurrent(t, s) != "gateway-c behind the vpn" {
		t.Fatalf("operator promotes replace as today, got %q", guardCurrent(t, s))
	}
}

func TestSlotGuardLeavesStatusRowsFlipping(t *testing.T) {
	s := newStore(t)
	a := guardPromote(t, s, guardCand("clean", "page-git", "ev_git", ClaimTypeStatus), false)
	b := guardPromote(t, s, guardCand("dirty", "page-git", "ev_git", ClaimTypeStatus), false)
	assertReplaced(t, b, a)
	c := guardPromote(t, s, guardCand("clean", "page-git", "ev_git_rev2", ClaimTypeStatus), false)
	assertReplaced(t, c, b)
}

func TestSlotGuardLetsANewValueFromANewSourceReplace(t *testing.T) {
	s := newStore(t)
	x := guardPromote(t, s, guardCand("gateway-a reached by jump host", "page-one", "ev_one", "architecture"), false)
	y := guardPromote(t, s, guardCand("gateway-b keyless root shell", "page-two", "ev_two", "architecture"), false)
	assertReplaced(t, y, x)
	z := guardPromote(t, s, guardCand("gateway-c behind the vpn", "page-three", "ev_three", "architecture"), false)
	assertReplaced(t, z, y)
	if guardCurrent(t, s) != "gateway-c behind the vpn" {
		t.Fatalf("got %q", guardCurrent(t, s))
	}
}
