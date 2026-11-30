package product

import (
	"strconv"
	"testing"
	"time"
)

type pdlawAdFold struct {
	named        map[string]float64
	spend        float64
	impressions  float64
	clicks       float64
	conversions  float64
	revenue      float64
	hasRevenue   bool
	unknownRows  int
	unknownSpend float64
	covered      float64
	days         map[string]bool
}

func pdlawFoldAds(rows []AdRow) pdlawAdFold {
	f := pdlawAdFold{named: map[string]float64{}, days: map[string]bool{}}
	for _, r := range rows {
		shares, sold := r.Contributions, r.RevenueContributions
		if shares < 1 {
			shares, sold = 1, 0
			if r.HasRevenue {
				sold = 1
			}
		}
		f.spend += r.Spend
		f.impressions += r.Impressions
		f.clicks += r.Clicks
		f.conversions += r.Conversions
		f.covered += float64(sold) / float64(shares)
		if sold > 0 {
			f.hasRevenue = true
			f.revenue += r.Revenue
		}
		switch {
		case r.Currency != "":
			f.named[r.Currency] += r.Spend
		case r.Spend != 0 || r.Revenue != 0:
			f.unknownRows++
			f.unknownSpend += r.Spend
		}
		f.days[r.Date] = true
	}
	return f
}

func (f pdlawAdFold) label() (currency string, mixed, one bool) {
	codes := pdlawSortedKeys(f.named)
	switch {
	case len(codes) == 0:
	case len(codes) == 1 && f.unknownRows == 0:
		currency = codes[0]
	default:
		currency, mixed = "MIXED", true
	}
	return currency, mixed, !mixed && f.unknownRows == 0
}

func (f pdlawAdFold) coverage(rows int) float64 {
	if rows == 0 {
		return 0
	}
	return f.covered / float64(rows)
}

func pdlawAdRow(c *pdlawCase, i int) AdRow {
	row := AdRow{
		ID:          "adrow_law_" + strconv.Itoa(i),
		Platform:    c.pick("plat-a", "plat-b"),
		ProductID:   c.pick("product:alpha", "product:beta"),
		Account:     c.pick("", "acct-a", "acct-b"),
		CampaignID:  c.pick("camp-1", "camp-2"),
		Date:        pdlawDay(c.intN(8)),
		Currency:    c.pick("", "", "USD", "USD", "EUR", "JPY"),
		Spend:       c.pickFloat(0, 0, 0.5, 12.5, 100, 900),
		Impressions: c.pickFloat(0, 1, 40, 2500),
		Clicks:      c.pickFloat(0, 0, 1, 40),
		Conversions: c.pickFloat(0, 0, 2, 7),
	}
	sold := c.coin()
	if !c.coin() {
		row.Contributions = c.pickInt(1, 2, 3, 4, 500)
		row.RevenueContributions = c.intN(row.Contributions + 1)
		sold = row.RevenueContributions > 0
	}
	row.HasRevenue = sold
	if sold {
		row.Revenue = c.pickFloat(0, 15.5, 200)
	}
	return row
}

func pdlawAdRows(c *pdlawCase) []AdRow {
	rows := make([]AdRow, c.intN(8))
	for i := range rows {
		rows[i] = pdlawAdRow(c, i)
	}
	return rows
}

func pdlawAdsTotalsBoundaries() [][]AdRow {
	usd := func(spend float64, shares, sold int) AdRow {
		return AdRow{Platform: "plat-a", ProductID: "product:alpha", CampaignID: "camp-1", Date: pdlawDay(0), Currency: "USD", Spend: spend, Impressions: 100, Clicks: 10, Conversions: 2, Revenue: 50, HasRevenue: sold > 0, Contributions: shares, RevenueContributions: sold}
	}
	bare := func(currency string, spend float64) AdRow {
		return AdRow{Platform: "plat-a", ProductID: "product:alpha", CampaignID: "camp-1", Date: pdlawDay(1), Currency: currency, Spend: spend, Impressions: 100, Clicks: 10, Conversions: 2, Revenue: 50, HasRevenue: true}
	}
	return [][]AdRow{
		{},
		{{Platform: "plat-a", CampaignID: "camp-1", Date: pdlawDay(0)}},
		{usd(100, 1, 1)},
		{usd(100, 1, 1), usd(200, 1, 1)},
		{usd(100, 1, 1), bare("EUR", 200)},
		{usd(100, 1, 1), bare("", 900)},
		{bare("", 900), usd(100, 1, 1)},
		{bare("", 900), bare("", 100)},
		{usd(100, 2, 1)},
		{usd(100, 2, 1), usd(100, 1, 1)},
		{usd(100, 0, 0)},
		{usd(100, 0, 0), usd(100, 1, 1)},
		{usd(0, 1, 1)},
		{bare("", 0)},
		{bare("", 0), usd(100, 1, 1)},
		{bare("JPY", 300), bare("JPY", 400)},
		{usd(100, 1000, 999)},
		{usd(100, 1, 1), usd(100, 400, 399)},
		{usd(100, 1000, 1000), usd(100, 1, 1)},
	}
}

func pdlawCheckAdsTotals(c *pdlawCase, rows []AdRow) {
	got := adsTotals(rows)
	f := pdlawFoldAds(rows)
	currency, mixed, one := f.label()
	coverage := f.coverage(len(rows))
	roas := f.hasRevenue && f.spend > 0 && coverage >= 1 && one
	cpm, cpc, cpa := one && f.impressions > 0, one && f.clicks > 0, one && f.conversions > 0
	ctr := f.impressions > 0
	var buckets map[string]float64
	if mixed {
		buckets = map[string]float64{}
		for code, spend := range f.named {
			buckets[code] = spend
		}
		if f.unknownRows > 0 {
			buckets["UNKNOWN"] = f.unknownSpend
		}
	}
	if got.Currency != currency || got.MixedCurrency != mixed || got.RowsUnknownCurrency != f.unknownRows || got.SpendUnknownCurrency != f.unknownSpend || pdlawJSON(c.t, got.SpendByCurrency) != pdlawJSON(c.t, buckets) {
		c.fatalf("rows %s label their money %q mixed=%t unknown=%d/%v buckets=%s; want %q mixed=%t unknown=%d/%v buckets=%s: a named code never covers money that named none", pdlawJSON(c.t, rows), got.Currency, got.MixedCurrency, got.RowsUnknownCurrency, got.SpendUnknownCurrency, pdlawJSON(c.t, got.SpendByCurrency), currency, mixed, f.unknownRows, f.unknownSpend, pdlawJSON(c.t, buckets))
	}
	if got.Spend != f.spend || got.Impressions != f.impressions || got.Clicks != f.clicks || got.Conversions != f.conversions || got.Revenue != f.revenue || got.HasRevenue != f.hasRevenue || got.Days != len(f.days) || got.Rows != len(rows) {
		c.fatalf("rows %s summed to %+v; want spend=%v impressions=%v clicks=%v conversions=%v revenue=%v has_revenue=%t days=%d rows=%d", pdlawJSON(c.t, rows), got, f.spend, f.impressions, f.clicks, f.conversions, f.revenue, f.hasRevenue, len(f.days), len(rows))
	}
	if got.RevenueCoverage != coverage {
		c.fatalf("rows %s read revenue coverage %v; want %v: coverage is the share of report contributions that carried revenue, so a partly covered row never reads complete", pdlawJSON(c.t, rows), got.RevenueCoverage, coverage)
	}
	if adsSpendIsOneCurrency(got) != one || adsROASIsComplete(got) != roas {
		c.fatalf("rows %s read one-currency=%t roas-complete=%t; want %t and %t", pdlawJSON(c.t, rows), adsSpendIsOneCurrency(got), adsROASIsComplete(got), one, roas)
	}
	pdlawCheckAdsRatio(c, rows, "ctr", got.CTR, ctr, f.clicks/f.impressions)
	pdlawCheckAdsRatio(c, rows, "cpm", got.CPM, cpm, f.spend/f.impressions*1000)
	pdlawCheckAdsRatio(c, rows, "cpc", got.CPC, cpc, f.spend/f.clicks)
	pdlawCheckAdsRatio(c, rows, "cpa", got.CPA, cpa, f.spend/f.conversions)
	pdlawCheckAdsRatio(c, rows, "roas", got.ROAS, roas, f.revenue/f.spend)
}

func pdlawCheckAdsRatio(c *pdlawCase, rows []AdRow, name string, got float64, proven bool, want float64) {
	sum := adsTotals(rows)
	switch {
	case got != 0 && !proven:
		c.fatalf("rows %s print %s=%v; the rows prove no such figure (one resolved currency=%t, full revenue coverage=%t)", pdlawJSON(c.t, rows), name, got, adsSpendIsOneCurrency(sum), sum.RevenueCoverage >= 1)
	case proven && got != want:
		c.fatalf("rows %s print %s=%v; want %v", pdlawJSON(c.t, rows), name, got, want)
	}
}

func pdlawCheckAdsTotalsMonotone(c *pdlawCase, rows []AdRow) {
	whole := adsTotals(rows)
	for cut := 1; cut < len(rows); cut++ {
		part := adsTotals(rows[:cut])
		switch {
		case !adsSpendIsOneCurrency(part) && adsSpendIsOneCurrency(whole):
			c.fatalf("rows %s: the first %d leave the spend unresolved, yet adding the rest resolved it", pdlawJSON(c.t, rows), cut)
		case part.RevenueCoverage < 1 && whole.RevenueCoverage >= 1:
			c.fatalf("rows %s: the first %d are not fully covered by revenue, yet adding the rest completed the coverage", pdlawJSON(c.t, rows), cut)
		case part.RowsUnknownCurrency > whole.RowsUnknownCurrency:
			c.fatalf("rows %s: adding rows lowered the count of rows that name no currency", pdlawJSON(c.t, rows))
		}
	}
}

func pdlawCheckAdsDaily(c *pdlawCase, rows []AdRow) {
	start := time.Date(2026, time.October, 18, 0, 0, 0, 0, time.UTC)
	days := 1 + c.intN(6)
	points := adsDaily(rows, start, days)
	inWindow := func(r AdRow) bool {
		return r.Date >= start.Format("2006-01-02") && r.Date <= start.AddDate(0, 0, days-1).Format("2006-01-02")
	}
	var windowRows []AdRow
	for _, r := range rows {
		if inWindow(r) {
			windowRows = append(windowRows, r)
		}
	}
	window := pdlawFoldAds(windowRows)
	currency, _, one := window.label()
	printable := currency != "" && one
	if len(points) != days {
		c.fatalf("the daily series has %d points for a %d-day window", len(points), days)
	}
	for i, p := range points {
		if p.Date != start.AddDate(0, 0, i).Format("2006-01-02") {
			c.fatalf("daily point %d is dated %s; want %s", i, p.Date, start.AddDate(0, 0, i).Format("2006-01-02"))
		}
		var dayRows []AdRow
		for _, r := range rows {
			if r.Date == p.Date {
				dayRows = append(dayRows, r)
			}
		}
		day := pdlawFoldAds(dayRows)
		revenueProven := printable && (len(dayRows) == 0 || day.coverage(len(dayRows)) == 1)
		switch {
		case (p.Spend != nil) != printable:
			c.fatalf("rows %s: day %s prints spend=%v; money is printed only when the window is one resolved currency (label %q, one=%t)", pdlawJSON(c.t, rows), p.Date, p.Spend, currency, one)
		case p.Spend != nil && *p.Spend != day.spend:
			c.fatalf("rows %s: day %s prints spend %v; want %v", pdlawJSON(c.t, rows), p.Date, *p.Spend, day.spend)
		case (p.Revenue != nil) != revenueProven:
			c.fatalf("rows %s: day %s prints revenue=%v over %d row(s) with coverage %v; revenue is printed only when the window is one resolved currency and the day is fully covered", pdlawJSON(c.t, rows), p.Date, p.Revenue, len(dayRows), day.coverage(len(dayRows)))
		case p.Revenue != nil && *p.Revenue != day.revenue:
			c.fatalf("rows %s: day %s prints revenue %v; want %v", pdlawJSON(c.t, rows), p.Date, *p.Revenue, day.revenue)
		case p.Currency != currency:
			c.fatalf("rows %s: day %s is labelled %q; want the window's label %q", pdlawJSON(c.t, rows), p.Date, p.Currency, currency)
		case p.Impressions != day.impressions || p.Clicks != day.clicks || p.Conversions != day.conversions:
			c.fatalf("rows %s: day %s counts %v/%v/%v; want %v/%v/%v", pdlawJSON(c.t, rows), p.Date, p.Impressions, p.Clicks, p.Conversions, day.impressions, day.clicks, day.conversions)
		}
	}
}

func TestLaw_AdsTotals_ClaimOnlyWhatTheRowsProve(t *testing.T) {
	c := pdlawStart(t)
	for _, rows := range pdlawAdsTotalsBoundaries() {
		pdlawCheckAdsTotals(c, rows)
		pdlawCheckAdsTotalsMonotone(c, rows)
		pdlawCheckAdsDaily(c, rows)
	}
	for i := 0; i < c.iterations(5000); i++ {
		rows := pdlawAdRows(c)
		pdlawCheckAdsTotals(c, rows)
		pdlawCheckAdsTotalsMonotone(c, rows)
		pdlawCheckAdsDaily(c, rows)
	}
}
