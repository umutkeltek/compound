package product

import (
	"bytes"
	"math"
)

var growthLensSourceIDs = [5]string{"search", "browse", "web", "apps", "other"}

var growthLensSourcePrefixes = [5]string{"search", "browse", "web_referrer", "app_referrer", "other_source"}

var growthLensSplitTotals = [3]string{"impressions", "product_page_views", "first_time_downloads"}

var growthLensSplitSuffixes = [3]string{"impressions", "page_views", "first_time_downloads"}

var growthLensSplitPopulations = [3]string{"impression_counts", "product_page_view_counts", "first_time_download_counts"}

type growthLensSplit struct {
	cells      [5][3]float64
	searchGets *float64
}

type growthLensSplitRow struct {
	SearchPageViews               *float64 `json:"search_page_views"`
	BrowseImpressions             *float64 `json:"browse_impressions"`
	BrowsePageViews               *float64 `json:"browse_page_views"`
	BrowseFirstTimeDownloads      *float64 `json:"browse_first_time_downloads"`
	WebReferrerImpressions        *float64 `json:"web_referrer_impressions"`
	WebReferrerPageViews          *float64 `json:"web_referrer_page_views"`
	WebReferrerFirstTimeDownloads *float64 `json:"web_referrer_first_time_downloads"`
	AppReferrerImpressions        *float64 `json:"app_referrer_impressions"`
	AppReferrerPageViews          *float64 `json:"app_referrer_page_views"`
	AppReferrerFirstTimeDownloads *float64 `json:"app_referrer_first_time_downloads"`
	OtherSourceImpressions        *float64 `json:"other_source_impressions"`
	OtherSourcePageViews          *float64 `json:"other_source_page_views"`
	OtherSourceFirstTimeDownloads *float64 `json:"other_source_first_time_downloads"`
}

func (r *growthLensFunnelRow) splitCells() [5][3]*float64 {
	return [5][3]*float64{
		{r.SearchImpressions, r.SearchPageViews, r.SearchFirstTimeDownloads},
		{r.BrowseImpressions, r.BrowsePageViews, r.BrowseFirstTimeDownloads},
		{r.WebReferrerImpressions, r.WebReferrerPageViews, r.WebReferrerFirstTimeDownloads},
		{r.AppReferrerImpressions, r.AppReferrerPageViews, r.AppReferrerFirstTimeDownloads},
		{r.OtherSourceImpressions, r.OtherSourcePageViews, r.OtherSourceFirstTimeDownloads},
	}
}

func growthLensSplitContract(i, j int, v *float64) ascFunnelMetricContract {
	base, name := "app_store_discovery_and_engagement", "App Store Discovery and Engagement"
	if j == 2 {
		base, name = "app_downloads", "App Downloads"
	}
	return ascFunnelMetricContract{Population: "published_" + growthLensSourcePrefixes[i] + "_" + growthLensSplitPopulations[j], ReportBase: base, ReportName: name,
		Value: func(ascFunnelSeriesRow) *float64 { return v }}
}

func growthLensSplitValue(r *growthLensFunnelRow, cell string, contract ascFunnelMetricContract, totalKey string) (float64, bool) {
	if v, err := ascFunnelObservedValue(r.ascFunnelSeriesRow, cell, contract); err == nil {
		return v, true
	}
	e, ok := r.MetricEvidence[cell]
	if !ok || contract.Value(r.ascFunnelSeriesRow) != nil || e.Status != "unknown" || !bytes.Equal(bytes.TrimSpace(e.Reason), []byte(`"missing_metric"`)) ||
		e.Population != contract.Population || e.SourceReportKey == "" || e.SourceReportKey != totalKey {
		return 0, false
	}
	return 0, true
}

func growthLensSplitOf(r *growthLensFunnelRow) *growthLensSplit {
	var totals [3]float64
	var keys [3]string
	for j, total := range growthLensSplitTotals {
		contract, ok := growthLensCellContract(total, r)
		if !ok {
			return nil
		}
		v, err := ascFunnelObservedValue(r.ascFunnelSeriesRow, total, contract)
		if err != nil {
			return nil
		}
		totals[j], keys[j] = v, r.MetricEvidence[total].SourceReportKey
	}
	out := &growthLensSplit{}
	cells := r.splitCells()
	for j := range growthLensSplitTotals {
		sum := 0.0
		for i, prefix := range growthLensSourcePrefixes {
			v, ok := growthLensSplitValue(r, prefix+"_"+growthLensSplitSuffixes[j], growthLensSplitContract(i, j, cells[i][j]), keys[j])
			if !ok {
				return nil
			}
			out.cells[i][j] = v
			sum += v
		}
		if math.Abs(sum-totals[j]) > 1e-6 {
			return nil
		}
	}
	gets, _ := growthLensCellContract("gets", r)
	search, _ := growthLensCellContract("search_gets", r)
	if _, err := ascFunnelObservedValue(r.ascFunnelSeriesRow, "gets", gets); err == nil {
		if v, ok := growthLensSplitValue(r, "search_gets", search, r.MetricEvidence["gets"].SourceReportKey); ok {
			out.searchGets = &v
		}
	}
	return out
}

func growthLensSplitSources(src *GrowthLensSources, cells map[string][]growthLensCells, from, to string) {
	var sum [5][3]float64
	gets := growthPtr(0)
	days := map[string]bool{}
	for d, list := range cells {
		if d < from || d > to {
			continue
		}
		for _, c := range list {
			if c.split == nil {
				continue
			}
			for i := range sum {
				for j := range sum[i] {
					sum[i][j] += c.split.cells[i][j]
				}
			}
			if gets != nil && c.split.searchGets != nil {
				*gets += *c.split.searchGets
			} else {
				gets = nil
			}
			days[d] = true
		}
	}
	if len(days) == 0 {
		return
	}
	src.split, src.days, src.DaysReported, src.searchGets = true, days, len(days), gets
	src.Rows = growthLensSplitRows(sum, gets)
}

func growthLensSplitRows(sum [5][3]float64, gets *float64) []GrowthLensSourceRow {
	rows := []GrowthLensSourceRow{}
	for i, id := range growthLensSourceIDs {
		r := GrowthLensSourceRow{ID: id, Impressions: growthRound(sum[i][0]), PageViews: growthPtr(sum[i][1]), Downloads: growthRound(sum[i][2])}
		if i == 0 && gets != nil {
			r.Gets = growthPtr(*gets)
		}
		if r.Impressions == 0 && *r.PageViews == 0 && r.Downloads == 0 && (r.Gets == nil || *r.Gets == 0) {
			continue
		}
		rows = append(rows, r)
	}
	return rows
}

func growthLensSourcesSum(lenses []*GrowthFunnelLens) *GrowthLensSources {
	var with []*GrowthLensSources
	split := true
	for _, l := range lenses {
		if l.Sources != nil {
			with = append(with, l.Sources)
			split = split && l.Sources.split
		}
	}
	if len(with) == 0 {
		return nil
	}
	out := &GrowthLensSources{days: map[string]bool{}}
	if split {
		index := map[string]int{}
		for i, id := range growthLensSourceIDs {
			index[id] = i
		}
		var sum [5][3]float64
		gets := growthPtr(0)
		for _, s := range with {
			for d := range s.days {
				out.days[d] = true
			}
			for _, r := range s.Rows {
				i := index[r.ID]
				sum[i][0] += r.Impressions
				sum[i][2] += r.Downloads
				if r.PageViews != nil {
					sum[i][1] += *r.PageViews
				}
			}
			if gets != nil && s.searchGets != nil {
				*gets += *s.searchGets
			} else {
				gets = nil
			}
		}
		out.split, out.DaysReported, out.searchGets, out.Rows = true, len(out.days), gets, growthLensSplitRows(sum, gets)
		return out
	}
	var search, other GrowthLensSourceRow
	var gets [2]float64
	found := map[string]bool{}
	for _, s := range with {
		for d := range s.v1Days {
			out.days[d] = true
		}
		for _, r := range s.v1Rows {
			row, k := &search, 0
			if r.ID == "other" {
				row, k = &other, 1
			}
			found[r.ID] = true
			row.Impressions += r.Impressions
			row.Downloads += r.Downloads
			if r.Gets != nil {
				gets[k] += *r.Gets
			}
		}
	}
	if len(out.days) == 0 && len(found) == 0 {
		return nil
	}
	out.DaysReported = len(out.days)
	for k, r := range []GrowthLensSourceRow{search, other} {
		id := growthLensSourceIDs[0]
		if k == 1 {
			id = "other"
		}
		if found[id] {
			out.Rows = append(out.Rows, GrowthLensSourceRow{ID: id, Impressions: growthRound(r.Impressions), Gets: growthPtr(gets[k]), Downloads: growthRound(r.Downloads)})
		}
	}
	out.v1Rows, out.v1Days = out.Rows, out.days
	return out
}
