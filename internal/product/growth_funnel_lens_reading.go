package product

import (
	"fmt"
	"math"
	"sort"
)

const (
	growthLensReadDays     = 2 * growthLensWindow
	growthLensReadSkipDays = 3
	growthLensReadMinCount = 5
)

type GrowthLensReadable struct {
	WindowStart string                   `json:"window_start"`
	WindowEnd   string                   `json:"window_end"`
	Downloads   *GrowthLensReadableCount `json:"downloads"`
	Sales       *GrowthLensReadableCount `json:"sales"`
	Sentence    string                   `json:"sentence"`
}

type GrowthLensReadableCount struct {
	Per14Days float64 `json:"per_14_days"`
	Readable  bool    `json:"readable"`
	RiseTo    *int    `json:"rise_to"`
	FallTo    *int    `json:"fall_to"`
	RisePct   *int    `json:"rise_pct"`
	FallPct   *int    `json:"fall_pct"`
}

func growthLensReadingLimits(before float64) (int, *int, bool) {
	if before < growthLensReadMinCount {
		return 0, nil, false
	}
	b := int(math.RoundToEven(before))
	significant := func(a int) bool {
		n := a + b
		return n >= growthLensMinEvents && a != b && growthBinomTwoSided(a, n, 0.5) < growthLensAlpha
	}
	boundary := func(lo, hi int) int {
		for hi-lo > 1 || lo-hi > 1 {
			mid := (lo + hi) / 2
			if significant(mid) {
				hi = mid
			} else {
				lo = mid
			}
		}
		return hi
	}
	hi := b + max(10, int(math.Ceil(5*math.Sqrt(float64(b)))))
	for !significant(hi) {
		hi = b + 2*(hi-b)
	}
	up := boundary(b, hi)
	lo := max(0, growthLensMinEvents-b)
	if !significant(lo) {
		return up, nil, true
	}
	down := boundary(b, lo)
	return up, &down, true
}

func growthLensReadableCountOf(per14 float64, ok bool) *GrowthLensReadableCount {
	if !ok {
		return nil
	}
	out := &GrowthLensReadableCount{Per14Days: growthLensRound(per14, 1)}
	up, down, readable := growthLensReadingLimits(per14)
	if !readable {
		return out
	}
	b := math.RoundToEven(per14)
	pct := func(v float64) *int {
		p := int(math.RoundToEven(100 * v / b))
		return &p
	}
	out.Readable, out.RiseTo, out.RisePct = true, &up, pct(float64(up)-b)
	if down != nil {
		out.FallTo, out.FallPct = down, pct(b-float64(*down))
	}
	return out
}

func growthLensReadableFrom(daily []GrowthLensDay) *GrowthLensReadable {
	var days []GrowthLensDay
	for _, d := range daily {
		if d.Downloads != nil {
			days = append(days, d)
		}
	}
	sort.SliceStable(days, func(i, j int) bool { return days[i].Date < days[j].Date })
	out := &GrowthLensReadable{}
	if len(days) < growthLensReadDays+growthLensReadSkipDays {
		out.Sentence = "Fewer than 28 final days of downloads, so what a two-week reading can show is not known yet."
		return out
	}
	window := days[len(days)-growthLensReadDays-growthLensReadSkipDays : len(days)-growthLensReadSkipDays]
	for i := 1; i < len(window); i++ {
		if window[i].Date != growthLensShift(window[i-1].Date, 1) {
			out.Sentence = "Some of the last 28 final days have no downloads count, so what a two-week reading can show is not known yet."
			return out
		}
	}
	out.WindowStart, out.WindowEnd = window[0].Date, window[len(window)-1].Date
	sum := func(get func(GrowthLensDay) *float64) (float64, bool) {
		total := 0.0
		for _, d := range window {
			v := get(d)
			if v == nil || *v < 0 || math.IsNaN(*v) || math.IsInf(*v, 0) {
				return 0, false
			}
			total += *v
		}
		return total / 2, true
	}
	out.Downloads = growthLensReadableCountOf(sum(func(d GrowthLensDay) *float64 { return d.Downloads }))
	out.Sales = growthLensReadableCountOf(sum(func(d GrowthLensDay) *float64 { return d.Paid }))
	out.Sentence = growthLensReadableSentence(out.Downloads, out.Sales)
	return out
}

func growthLensReadableMove(c *GrowthLensReadableCount) string {
	if c.FallPct == nil {
		return fmt.Sprintf("only if they rise %d%% or more (no fall is large enough to show)", *c.RisePct)
	}
	return fmt.Sprintf("only if they rise %d%% or fall %d%%", *c.RisePct, *c.FallPct)
}

func growthLensReadableSentence(downloads, sales *GrowthLensReadableCount) string {
	if downloads == nil {
		return "Downloads are missing on some of the last 28 final days: this app is scored by the month."
	}
	if !downloads.Readable {
		if sales != nil && sales.Readable {
			return "Too few downloads for a two-week reading; sales can show a change " + growthLensReadableMove(sales) + "."
		}
		return "Too few downloads for a two-week reading: this app is scored by the month."
	}
	head := "A two-week reading can show downloads " + growthLensReadableMove(downloads)
	switch {
	case sales == nil:
		return head + "; sales are missing on some days, so sales are scored by the month."
	case !sales.Readable:
		return head + "; sales are too few to read in two weeks, so they are scored by the month."
	}
	return head + ", and sales " + growthLensReadableMove(sales) + "."
}
