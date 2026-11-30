package product

import (
	"fmt"
	"sort"
	"strings"
)

const (
	growthLensRunGap    = 14
	growthLensRunWindow = 28
	growthLensRunSettle = 2
)

type GrowthLensRun struct {
	ProductID        string         `json:"product_id"`
	FirstDate        string         `json:"first_date"`
	LastDate         string         `json:"last_date"`
	Versions         int            `json:"versions"`
	FirstLabel       string         `json:"first_label"`
	LastLabel        string         `json:"last_label"`
	StillGoing       bool           `json:"still_going"`
	Metric           string         `json:"metric"`
	WindowDays       int            `json:"window_days"`
	Before           GrowthLensSpan `json:"before"`
	After            GrowthLensSpan `json:"after"`
	PaidPer100Before *float64       `json:"paid_per_100_before"`
	PaidPer100After  *float64       `json:"paid_per_100_after"`
	PValue           *float64       `json:"p_value"`
	Verdict          string         `json:"verdict"`
	AlsoInside       []string       `json:"also_inside"`
	Sentence         string         `json:"sentence"`
}

func growthLensDaysApart(from, to string) int {
	a, ok1 := parseGrowthDay(from)
	b, ok2 := parseGrowthDay(to)
	if !ok1 || !ok2 {
		return 0
	}
	return int(b.Sub(a).Hours() / 24)
}

func growthLensRuns(productID string, found []growthLensChangeIn, s growthLensSeries, from string) []GrowthLensRun {
	sorted := append([]growthLensChangeIn{}, found...)
	sort.SliceStable(sorted, func(i, j int) bool {
		a, b := sorted[i], sorted[j]
		if a.date != b.date {
			return a.date < b.date
		}
		if a.kind != b.kind {
			return a.kind < b.kind
		}
		return a.label < b.label
	})
	var releases []growthLensChangeIn
	seen := map[string]bool{}
	for _, ch := range sorted {
		if ch.kind != "version" || ch.date > s.asOf || seen[ch.label] {
			continue
		}
		seen[ch.label] = true
		releases = append(releases, ch)
	}
	out := []GrowthLensRun{}
	for i := 0; i < len(releases); {
		j := i
		for j+1 < len(releases) && growthLensDaysApart(releases[j].date, releases[j+1].date) < growthLensRunGap {
			j++
		}
		if j > i && releases[j].date >= from {
			out = append(out, growthLensRunOf(productID, releases[i:j+1], sorted, s))
		}
		i = j + 1
	}
	growthLensSortRuns(out)
	return out
}

func growthLensSortRuns(runs []GrowthLensRun) {
	sort.SliceStable(runs, func(i, j int) bool {
		a, b := runs[i], runs[j]
		if a.LastDate != b.LastDate {
			return a.LastDate > b.LastDate
		}
		if a.FirstDate != b.FirstDate {
			return a.FirstDate > b.FirstDate
		}
		return a.ProductID < b.ProductID
	})
}

func growthLensRunOf(productID string, releases, all []growthLensChangeIn, s growthLensSeries) GrowthLensRun {
	first, last := releases[0], releases[len(releases)-1]
	run := GrowthLensRun{ProductID: productID, FirstDate: first.date, LastDate: last.date, Versions: len(releases),
		FirstLabel: first.label, LastLabel: last.label, StillGoing: growthLensDaysApart(last.date, s.end) < growthLensRunGap,
		Metric: "paid", WindowDays: growthLensRunWindow, AlsoInside: []string{}}
	m := s.paid
	if s.sellsNothing {
		run.Metric, m = "downloads", s.downloads
	}
	run.Before = growthLensSpanOf(m, growthLensShift(first.date, -growthLensRunWindow), growthLensShift(first.date, -1), s.end)
	afterStart := growthLensShift(last.date, growthLensRunSettle)
	afterEnd := growthLensShift(afterStart, growthLensRunWindow-1)
	if run.StillGoing {
		afterStart, afterEnd = growthLensShift(s.end, -(growthLensRunWindow-1)), s.end
		if floor := growthLensShift(first.date, growthLensRunSettle); afterStart < floor {
			afterStart = floor
		}
	}
	run.After = growthLensSpanOf(m, afterStart, afterEnd, s.end)
	run.PaidPer100Before, run.PaidPer100After = growthLensPaidPer100(s, run.Before), growthLensPaidPer100(s, run.After)
	run.PValue, run.Verdict = growthLensJudge(run.Before, run.After)
	insideEnd := run.After.End
	if insideEnd < last.date {
		insideEnd = last.date
	}
	var also []string
	for _, o := range all {
		if o.kind == "version" || o.date < run.Before.Start || o.date > insideEnd || containsString(run.AlsoInside, o.label) {
			continue
		}
		run.AlsoInside = append(run.AlsoInside, o.label)
		also = append(also, fmt.Sprintf("%s (%s)", o.label, growthLensShort(o.date)))
	}
	run.Sentence = growthLensRunSentence(run, also)
	return run
}

func growthLensRunSentence(run GrowthLensRun, also []string) string {
	head := fmt.Sprintf("%d releases from %s to %s, taken together", run.Versions, growthLensShort(run.FirstDate), growthLensShort(run.LastDate))
	tail := ""
	if len(also) > 0 {
		tail = " Also in these weeks: " + strings.Join(also, ", ") + "."
	}
	if run.Verdict == growthLensTooEarly {
		return fmt.Sprintf("%s: too early to tell; %d of the %d days needed after them have final numbers.%s", head, run.After.Days, growthLensMinAfterDays, tail)
	}
	noun, many := "paid", "sales"
	if run.Metric == "downloads" {
		noun, many = "downloads", "downloads"
	}
	after := fmt.Sprintf("the %s after the last one", growthDays(run.After.Days))
	if run.StillGoing {
		after = "the last " + growthDays(run.After.Days)
	}
	nums := fmt.Sprintf("%s: %.1f %s a day in %s, %.1f in the %s before the first one.", head, run.After.PerDay, noun, after, run.Before.PerDay, growthDays(run.Before.Days))
	switch run.Verdict {
	case growthLensTooFew:
		if run.Before.Days < growthLensMinAfterDays {
			return fmt.Sprintf("%s Only %s with numbers before the first one, too few to compare.%s", nums, growthDays(run.Before.Days), tail)
		}
		return fmt.Sprintf("%s Too few %s to tell.%s", nums, many, tail)
	case growthLensUp:
		return nums + " Clearly up." + tail
	case growthLensDown:
		return nums + " Clearly down." + tail
	}
	if run.After.Days < run.WindowDays {
		return nums + " No clear change yet." + tail
	}
	return nums + " No clear change." + tail
}
