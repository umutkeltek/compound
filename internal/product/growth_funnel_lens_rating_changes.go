package product

import (
	"fmt"
	"math"
)

const growthLensFromRatings = "ratings"

type growthLensRatingFront struct {
	count   int
	average *float64
}

type growthLensCountrySeries struct {
	downloads, paid map[string]float64
}

func growthLensShownTenths(v float64) int { return int(math.Round(v * 10)) }

func growthLensRatingChanges(files map[string]map[string]growthLensRatingFile, ids []string, asOf string) []growthLensChangeIn {
	var out []growthLensChangeIn
	for _, id := range ids {
		prev := map[string]growthLensRatingFront{}
		for _, day := range growthSortedKeys(files[id]) {
			if day > asOf {
				continue
			}
			fronts := files[id][day].fronts
			for _, code := range growthSortedKeys(fronts) {
				cur := fronts[code]
				before, seen := prev[code]
				prev[code] = cur
				if !seen || cur.count < 1 || cur.average == nil {
					continue
				}
				shown := growthLensShownTenths(*cur.average)
				ch := growthLensChangeIn{date: day, kind: "rating", label: fmt.Sprintf("%.1f ★ in %s", float64(shown)/10, code), source: growthLensFromRatings, country: code}
				switch {
				case before.count == 0:
					ch.detail = "first rating"
				case before.average != nil && growthLensShownTenths(*before.average) != shown:
					ch.detail = fmt.Sprintf("from %.1f", float64(growthLensShownTenths(*before.average))/10)
				default:
					continue
				}
				out = append(out, ch)
			}
		}
	}
	return out
}

func growthLensCountriesOf(rows []growthSalesRow, s growthLensSeries, changes []growthLensChangeIn) map[string]growthLensCountrySeries {
	out := map[string]growthLensCountrySeries{}
	for _, ch := range changes {
		if _, done := out[ch.country]; ch.country == "" || done {
			continue
		}
		dl, pd := map[string]float64{}, map[string]float64{}
		blindDL, blindPD := map[string]bool{}, map[string]bool{}
		for _, r := range rows {
			if r.CountryDownloads == nil {
				blindDL[r.Date] = true
			} else {
				dl[r.Date] += r.CountryDownloads[ch.country]
			}
			if r.CountryBuyersNet == nil {
				blindPD[r.Date] = true
			} else {
				pd[r.Date] += r.CountryBuyersNet[ch.country]
			}
		}
		cs := growthLensCountrySeries{downloads: map[string]float64{}, paid: map[string]float64{}}
		for d := range s.downloads {
			if !blindDL[d] {
				cs.downloads[d] = dl[d]
			}
		}
		for d := range s.buyersNet {
			if !blindPD[d] {
				cs.paid[d] = pd[d]
			}
		}
		out[ch.country] = cs
	}
	return out
}
