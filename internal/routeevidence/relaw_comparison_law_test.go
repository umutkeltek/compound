package routeevidence

import (
	"encoding/json"
	"fmt"
	"testing"
)

func relawSealComparison(in RouteComparisonInput) RouteComparisonInput {
	in.verification = &comparisonVerification{}
	in.verification.seal = comparisonInputSeal(in)
	return in
}

func relawComparisonReview(c *relawCase, id string, route Target) RouteOutcomeReview {
	known := true
	cost := int64(c.pickInt(0, 0, 150, 9000))
	review := RouteOutcomeReview{
		ID:                  "review-" + id,
		RouteEvidenceID:     "route-" + id,
		ReceiptID:           "receipt-" + id,
		RouteStatus:         c.pick("completed", "ok", "Succeeded"),
		SelectedTarget:      route,
		ReceiptOutcome:      "completed",
		ReceiptStateChanged: true,
		Usage:               Usage{TotalTokens: c.pickInt(1, 900)},
		CostMicros:          cost,
		CostKnown:           &known,
		LatencyMS:           int64(c.pickInt(0, 80)),
	}
	if cost > 0 && c.coin() {
		review.CostKnown = nil
	}
	return review
}

func relawComparisonInputGen(c *relawCase) RouteComparisonInput {
	incumbent := Target{Provider: "fixture-incumbent", Model: "model-i", Protocol: "openai-chat"}
	candidate := Target{Provider: "fixture-candidate", Model: c.pick("model-c", "model-i"), Protocol: "openai-chat"}
	in := RouteComparisonInput{
		DecisionID:     c.pick("decision-a", " decision-b "),
		IncumbentRoute: incumbent,
		CandidateRoute: candidate,
		MinRepetitions: c.pickInt(0, 1, 2),
		CreatedAt:      "2026-03-14T09:30:00Z",
	}
	reps := max(in.MinRepetitions, 1)
	next := 0
	for k, n := 0, 1+c.rng.IntN(3); k < n; k++ {
		caseID := fmt.Sprintf("case-%d", k)
		pinned := RouteComparisonCaseInput{CaseID: caseID}
		for r := 0; r < reps+c.rng.IntN(2); r++ {
			next++
			pinned.Incumbent = append(pinned.Incumbent, relawComparisonReview(c, fmt.Sprintf("i%d", next), incumbent))
			next++
			pinned.Candidate = append(pinned.Candidate, relawComparisonReview(c, fmt.Sprintf("c%d", next), candidate))
		}
		in.Cases = append(in.Cases, pinned)
		if c.coin() {
			in.CriticalCases = append(in.CriticalCases, c.pick(caseID, " "+caseID))
		}
	}
	return in
}

func relawComparisonFault(c *relawCase, in *RouteComparisonInput) string {
	pickCase := func() *RouteComparisonCaseInput { return &in.Cases[c.rng.IntN(len(in.Cases))] }
	pickRun := func() *RouteOutcomeReview {
		pinned := pickCase()
		if c.coin() {
			return &pinned.Incumbent[c.rng.IntN(len(pinned.Incumbent))]
		}
		return &pinned.Candidate[c.rng.IntN(len(pinned.Candidate))]
	}
	switch c.rng.IntN(16) {
	case 0:
		src := pickRun()
		dst := pickCase()
		copied := *src
		which := c.rng.IntN(4)
		if which != 0 && which != 3 {
			copied.ID = "review-fresh"
		}
		if which != 1 && which != 3 {
			copied.RouteEvidenceID = "route-fresh"
		}
		if which != 2 && which != 3 {
			copied.ReceiptID = "receipt-fresh"
		}
		if c.coin() {
			copied.SelectedTarget = in.IncumbentRoute
			dst.Incumbent = append(dst.Incumbent, copied)
		} else {
			copied.SelectedTarget = in.CandidateRoute
			dst.Candidate = append(dst.Candidate, copied)
		}
		return "a copied execution identity"
	case 1:
		run := pickRun()
		run.SelectedTarget = Target{Provider: "fixture-elsewhere", Model: "model-x", Protocol: "openai-chat"}
		return "a run from another route"
	case 2:
		pinned := pickCase()
		pinned.Incumbent, pinned.Candidate = pinned.Candidate, pinned.Incumbent
		return "sides swapped"
	case 3:
		in.CriticalCases = append(in.CriticalCases, "case-missing")
		return "a declared critical case with no runs"
	case 4:
		pickRun().ReceiptOutcome = c.pick("failed", "blocked", "no_op", "cancelled", "", "done")
		return "a non-completed receipt"
	case 5:
		pickRun().Usage.TotalTokens = c.pickInt(0, -1)
		return "missing usage"
	case 6:
		run := pickRun()
		unknown := false
		if c.coin() {
			run.CostKnown = &unknown
		} else {
			run.CostKnown, run.CostMicros = nil, 0
		}
		return "unpriced run"
	case 7:
		pickRun().RouteStatus = c.pick("failed", "", "error")
		return "a failed route"
	case 8:
		pickRun().ReceiptID = ""
		return "a run without receipt"
	case 9:
		pinned := pickCase()
		for i := range pinned.Candidate {
			pinned.Candidate[i].ReceiptStateChanged = false
		}
		return "the candidate never changed state"
	case 10:
		in.DecisionID = c.pick("", "   ")
		return "no decision identity"
	case 11:
		in.CandidateRoute = in.IncumbentRoute
		return "identical routes"
	case 12:
		in.IncumbentRoute.Protocol = ""
		return "incomplete route identity"
	case 13:
		pinned := pickCase()
		in.MinRepetitions = max(len(pinned.Incumbent), len(pinned.Candidate)) + 1
		return "fewer distinct executions than required"
	case 14:
		pinned := pickCase()
		if c.coin() {
			pinned.Candidate = nil
		} else {
			pinned.Incumbent = nil
		}
		return "a one-sided case"
	default:
		in.Cases = append(in.Cases, RouteComparisonCaseInput{CaseID: c.pick("", " ")})
		return "a case without identity"
	}
}

func TestLaw_RouteComparison_RecommendsOnlyFromCleanDistinctMeasuredEvidence(t *testing.T) {
	c := relawStart(t)
	for _, shortSide := range []string{"incumbent", "candidate"} {
		for _, required := range []int{2, 3, 4} {
			in := relawComparisonInputGen(c)
			in.MinRepetitions = required
			for i := range in.Cases {
				pinned := &in.Cases[i]
				pinned.Incumbent, pinned.Candidate = nil, nil
				for j := 0; j < required; j++ {
					if shortSide != "incumbent" || i != 0 || j < required-1 {
						pinned.Incumbent = append(pinned.Incumbent, relawComparisonReview(c, fmt.Sprintf("i-%d-%d", i, j), in.IncumbentRoute))
					}
					if shortSide != "candidate" || i != 0 || j < required-1 {
						pinned.Candidate = append(pinned.Candidate, relawComparisonReview(c, fmt.Sprintf("c-%d-%d", i, j), in.CandidateRoute))
					}
				}
			}
			if got := BuildRouteComparison(relawSealComparison(in)); got.Assessment.RecommendReplacement {
				c.fatalf("comparison recommended with the %s one run below its minimum of %d", shortSide, required)
			}
		}
	}
	c = relawStart(t)
	recommended := 0
	for i := 0; i < c.iterations(800); i++ {
		in := relawComparisonInputGen(c)
		fault := ""
		if c.coin() {
			fault = relawComparisonFault(c, &in)
		}
		seal := c.pick("sealed", "sealed", "sealed", "tampered", "unsealed")
		switch seal {
		case "sealed":
			in = relawSealComparison(in)
		case "tampered":
			in = relawSealComparison(in)
			in.CreatedAt = "2026-03-14T09:31:00Z"
		}
		got := BuildRouteComparison(in)
		wantRecommend := fault == "" && seal == "sealed" && in.IncumbentRoute != in.CandidateRoute
		if got.Assessment.RecommendReplacement != wantRecommend {
			c.fatalf("iteration %d: fault=%q seal=%s gave recommend=%t class=%s, want recommend=%t\n reasons %v",
				i, fault, seal, got.Assessment.RecommendReplacement, got.Assessment.Class, wantRecommend, got.Assessment.BlockingReasons)
		}
		if got.Assessment.RecommendReplacement {
			recommended++
			if got.Assessment.EvidenceStatus != "owned_records_bound" || len(got.Assessment.BlockingReasons) != 0 || got.Assessment.CriticalRegressions != 0 {
				c.fatalf("iteration %d: a recommendation carries unverified or blocked evidence: %+v", i, got.Assessment)
			}
		}
		first, _ := json.Marshal(got)
		second, _ := json.Marshal(BuildRouteComparison(in))
		if string(first) != string(second) {
			c.fatalf("iteration %d: the same input gave two comparisons\n %s\n %s", i, first, second)
		}
	}
	if recommended == 0 {
		c.fatalf("no generated input was recommended; the acceptance side is untested")
	}
}
