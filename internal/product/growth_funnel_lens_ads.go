package product

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"golang.org/x/text/language"
)

const (
	growthLensAdsMinDownloads = 30
	growthLensAdsMinPaid      = 3
)

var growthLensAdsCodeRE = regexp.MustCompile(`\b[A-Z]{2}\b`)

type GrowthLensAds struct {
	WindowStart string             `json:"window_start"`
	WindowEnd   string             `json:"window_end"`
	Rows        []GrowthLensAdsRow `json:"rows"`
	Total       GrowthLensAdsTotal `json:"total"`
}

type GrowthLensAdsRow struct {
	ProductID           string   `json:"product_id"`
	Campaign            string   `json:"campaign"`
	Country             string   `json:"country"`
	SpendUSD            *float64 `json:"spend_usd"`
	Installs            float64  `json:"installs"`
	Taps                float64  `json:"taps"`
	Impressions         float64  `json:"impressions"`
	CountryDownloads    *float64 `json:"country_downloads"`
	CountryPaid         *float64 `json:"country_paid"`
	CountryProceedsUSD  *float64 `json:"country_proceeds_usd"`
	PaidPer100Downloads *float64 `json:"paid_per_100_downloads"`
	EstPaidFromAds      *float64 `json:"est_paid_from_ads"`
	EstProceedsUSD      *float64 `json:"est_proceeds_usd"`
	ReturnPerDollar     *float64 `json:"return_per_dollar"`
	WhyNot              string   `json:"why_not"`
}

type GrowthLensAdsTotal struct {
	SpendUSD        *float64 `json:"spend_usd"`
	Installs        float64  `json:"installs"`
	EstProceedsUSD  *float64 `json:"est_proceeds_usd"`
	ReturnPerDollar *float64 `json:"return_per_dollar"`
}

func growthLensAdsCountry(campaign string) string {
	for _, code := range growthLensAdsCodeRE.FindAllString(campaign, -1) {
		if code == "UK" {
			return "GB"
		}
		if r, err := language.ParseRegion(code); err == nil && r.IsCountry() && r.String() == code {
			return code
		}
	}
	return ""
}

func growthLensRounded(v float64, places int) *float64 {
	r := growthLensRound(v, places)
	return &r
}

func growthLensAdsFrom(productID string, rows []AdRow, countries *GrowthLensCountries, from, to string) *GrowthLensAds {
	groups := map[string][]AdRow{}
	for _, r := range rows {
		if r.Date < from || r.Date > to {
			continue
		}
		id := r.CampaignID
		if strings.TrimSpace(id) == "" {
			id = "name:" + r.CampaignName
		}
		key := r.Platform + "|" + r.Account + "|" + id
		groups[key] = append(groups[key], r)
	}
	byCountry := map[string]GrowthLensCountry{}
	if countries != nil {
		for _, c := range countries.Rows {
			byCountry[c.Country] = c
		}
	}
	var out []GrowthLensAdsRow
	for _, key := range growthSortedKeys(groups) {
		list := groups[key]
		t := adsTotals(list)
		if t.Spend == 0 && t.Conversions == 0 {
			continue
		}
		name, newest := "", ""
		for _, r := range list {
			if strings.TrimSpace(r.CampaignName) != "" && r.Date >= newest {
				name, newest = strings.TrimSpace(r.CampaignName), r.Date
			}
		}
		if name == "" {
			name = list[0].CampaignID
		}
		row := GrowthLensAdsRow{ProductID: productID, Campaign: name, Country: growthLensAdsCountry(name),
			Installs: growthRound(t.Conversions), Taps: growthRound(t.Clicks), Impressions: growthRound(t.Impressions)}
		if adsSpendIsOneCurrency(t) && (t.Currency == "USD" || t.Spend == 0) {
			row.SpendUSD = growthLensRounded(t.Spend, 2)
		}
		growthLensAdsEstimate(&row, byCountry, countries != nil)
		out = append(out, row)
	}
	if len(out) == 0 {
		return nil
	}
	return growthLensAdsOf(out, from, to)
}

func growthLensAdsEstimate(row *GrowthLensAdsRow, byCountry map[string]GrowthLensCountry, known bool) {
	if row.Country == "" {
		row.WhyNot = "no country in the campaign name"
		return
	}
	if !known {
		row.WhyNot = "no sales by country for this app"
		return
	}
	c := byCountry[row.Country]
	row.CountryDownloads, row.CountryPaid, row.CountryProceedsUSD = growthPtr(c.Downloads), growthPtr(c.Paid), growthLensRounded(c.ProceedsUSD, 2)
	if c.Downloads > 0 {
		row.PaidPer100Downloads = growthLensRounded(100*c.Paid/c.Downloads, 1)
	}
	switch {
	case c.Downloads < growthLensAdsMinDownloads:
		row.WhyNot = fmt.Sprintf("fewer than %d new downloads in %s", growthLensAdsMinDownloads, row.Country)
		return
	case c.Paid < growthLensAdsMinPaid:
		row.WhyNot = fmt.Sprintf("fewer than %d payments in %s", growthLensAdsMinPaid, row.Country)
		return
	}
	paid := row.Installs * c.Paid / c.Downloads
	proceeds := paid * c.ProceedsUSD / c.Paid
	row.EstPaidFromAds, row.EstProceedsUSD = growthLensRounded(paid, 1), growthLensRounded(proceeds, 2)
	switch {
	case row.SpendUSD == nil:
		row.WhyNot = "spend is not in US dollars"
	case *row.SpendUSD <= 0:
		row.WhyNot = "no spend"
	default:
		row.ReturnPerDollar = growthLensRounded(proceeds / *row.SpendUSD, 2)
	}
}

func growthLensAdsOf(rows []GrowthLensAdsRow, from, to string) *GrowthLensAds {
	if len(rows) == 0 {
		return nil
	}
	out := &GrowthLensAds{WindowStart: from, WindowEnd: to, Rows: append([]GrowthLensAdsRow{}, rows...)}
	sort.SliceStable(out.Rows, func(i, j int) bool {
		a, b := out.Rows[i], out.Rows[j]
		if (a.SpendUSD == nil) != (b.SpendUSD == nil) {
			return a.SpendUSD != nil
		}
		if a.SpendUSD != nil && *a.SpendUSD != *b.SpendUSD {
			return *a.SpendUSD > *b.SpendUSD
		}
		if a.Installs != b.Installs {
			return a.Installs > b.Installs
		}
		if a.ProductID != b.ProductID {
			return a.ProductID < b.ProductID
		}
		return a.Campaign < b.Campaign
	})
	spend, spendKnown := 0.0, true
	est, estAny := 0.0, false
	paidBack, spentOn := 0.0, 0.0
	for _, r := range out.Rows {
		out.Total.Installs += r.Installs
		if r.SpendUSD == nil {
			spendKnown = false
		} else {
			spend += *r.SpendUSD
		}
		if r.EstProceedsUSD != nil {
			est, estAny = est+*r.EstProceedsUSD, true
		}
		if r.ReturnPerDollar != nil {
			paidBack, spentOn = paidBack+*r.EstProceedsUSD, spentOn+*r.SpendUSD
		}
	}
	out.Total.Installs = growthRound(out.Total.Installs)
	if spendKnown {
		out.Total.SpendUSD = growthLensRounded(spend, 2)
	}
	if estAny {
		out.Total.EstProceedsUSD = growthLensRounded(est, 2)
	}
	if spentOn > 0 {
		out.Total.ReturnPerDollar = growthLensRounded(paidBack/spentOn, 2)
	}
	return out
}
