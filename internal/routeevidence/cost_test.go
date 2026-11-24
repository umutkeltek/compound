package routeevidence

import "testing"

func TestMissingPriceIsNotZeroInTheMean(t *testing.T) {
	known := true
	dollar := Evidence{CostMicros: 1_000_000, CostKnown: &known, CostSource: codecCostActual}
	missing := Evidence{}
	summary := SummarizeCost([]Evidence{dollar, missing})
	mean := summary.MeanUSD()
	if mean == nil || *mean != 1 {
		t.Fatalf("mean = %v, want $1", mean)
	}
	if summary.Priced != 1 || summary.Matched != 2 || summary.Actual != 1 || summary.Estimated != 0 {
		t.Fatalf("coverage = %+v, want priced 1/2 actual 1 estimated 0", summary)
	}
	if summary.SupportsSuperiority() {
		t.Fatal("coverage 1/2 supported a cost-superiority claim")
	}
	if got := summary.Window("ledger:full"); got != "ledger:full priced=1/2 actual=1 estimated=0" {
		t.Fatalf("window = %q", got)
	}

	zero := Evidence{CostMicros: 0, CostKnown: &known, CostSource: codecCostActual}
	withZero := SummarizeCost([]Evidence{dollar, zero})
	zeroMean := withZero.MeanUSD()
	if zeroMean == nil || *zeroMean != 0.5 || !withZero.SupportsSuperiority() {
		t.Fatalf("priced zero = %+v mean %v", withZero, zeroMean)
	}

	legacy := Evidence{CostMicros: 1_000_000}
	legacySummary := SummarizeCost([]Evidence{legacy, Evidence{CostMicros: 0}})
	legacyMean := legacySummary.MeanUSD()
	if legacyMean == nil || *legacyMean != 1 || legacySummary.Priced != 1 {
		t.Fatalf("legacy positive cost = %+v mean %v", legacySummary, legacyMean)
	}
}
