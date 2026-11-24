package routeevidence

import "fmt"

// CostSummary is the priced-versus-matched split for one set of route rows.
// A missing price is not a zero, and a true zero stays inside the priced count.
type CostSummary struct {
	TotalMicros int64
	Priced      int
	Matched     int
	Actual      int
	Estimated   int
}

// SummarizeCost averages only rows with a measured price.
func SummarizeCost(rows []Evidence) CostSummary {
	var summary CostSummary
	for _, row := range rows {
		summary.Matched++
		micros, known, source := row.PricedCost()
		if !known {
			continue
		}
		summary.Priced++
		summary.TotalMicros += micros
		switch source {
		case codecCostActual:
			summary.Actual++
		case codecCostEstimated:
			summary.Estimated++
		}
	}
	return summary
}

const (
	codecCostActual    = "actual"
	codecCostEstimated = "estimated"
)

// MeanUSD is the mean of priced rows, in dollars. It is nil when no row was priced.
func (s CostSummary) MeanUSD() *float64 {
	if s.Priced == 0 {
		return nil
	}
	mean := (float64(s.TotalMicros) / float64(s.Priced)) / 1_000_000
	return &mean
}

// SupportsSuperiority is true only when every matched row has a price.
// Coverage of one priced row out of two cannot support a cost-superiority claim.
func (s CostSummary) SupportsSuperiority() bool {
	return CostCoverageSupportsSuperiority(s.Priced, s.Matched)
}

// CostCoverageSupportsSuperiority reports whether priced/matched is complete.
func CostCoverageSupportsSuperiority(priced, matched int) bool {
	return matched > 0 && priced == matched
}

// Window names the coverage the mean used.
func (s CostSummary) Window(prefix string) string {
	if prefix == "" {
		prefix = "ledger:full"
	}
	return fmt.Sprintf("%s priced=%d/%d actual=%d estimated=%d", prefix, s.Priced, s.Matched, s.Actual, s.Estimated)
}
