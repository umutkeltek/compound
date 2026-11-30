package product

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

var pdlaw2AsOf = time.Date(2026, time.October, 20, 15, 0, 0, 0, time.UTC)

const pdlaw2WindowDays = 7

type pdlaw2Counts struct {
	impressions, clicks, conversions float64
	rows                             int
}

func pdlaw2CountsOf(t AdsTotals) pdlaw2Counts {
	return pdlaw2Counts{t.Impressions, t.Clicks, t.Conversions, t.Rows}
}

func (a pdlaw2Counts) plus(b pdlaw2Counts) pdlaw2Counts {
	return pdlaw2Counts{a.impressions + b.impressions, a.clicks + b.clicks, a.conversions + b.conversions, a.rows + b.rows}
}

func pdlaw2Buckets(t AdsTotals) map[string]float64 {
	out := map[string]float64{}
	switch {
	case t.MixedCurrency:
		for code, v := range t.SpendByCurrency {
			out[code] += v
		}
	case t.Currency != "":
		out[t.Currency] += t.Spend
	case t.RowsUnknownCurrency > 0:
		out[adsCurrencyUnknown] += t.SpendUnknownCurrency
	}
	for code, v := range out {
		if v == 0 {
			delete(out, code)
		}
	}
	return out
}

func pdlaw2RowBuckets(rows []AdRow) map[string]float64 {
	out := map[string]float64{}
	for _, r := range rows {
		switch {
		case r.Currency != "":
			out[r.Currency] += r.Spend
		case r.Spend != 0 || r.Revenue != 0:
			out[adsCurrencyUnknown] += r.Spend
		}
	}
	for code, v := range out {
		if v == 0 {
			delete(out, code)
		}
	}
	return out
}

func pdlaw2AddBuckets(into, from map[string]float64) {
	for code, v := range from {
		into[code] += v
	}
}

func pdlaw2RowCounts(rows []AdRow) pdlaw2Counts {
	var out pdlaw2Counts
	for _, r := range rows {
		out = out.plus(pdlaw2Counts{r.Impressions, r.Clicks, r.Conversions, 1})
	}
	return out
}

func pdlaw2ProjectionRows(c *pdlawCase) []AdRow {
	seen := map[string]bool{}
	var rows []AdRow
	for i := c.intN(12); i > 0; i-- {
		r := AdRow{
			SchemaVersion: AdsRowSchemaVersion,
			ID:            "adrow_law2_" + strconv.Itoa(i),
			Platform:      c.pick("apple_search_ads", "google_ads", "other"),
			ProductID:     c.pick("product:alpha", "product:beta"),
			Account:       c.pick("", "acct-a"),
			CampaignID:    c.pick("camp-1", "camp-2"),
			CampaignName:  "Campaign",
			Date:          pdlawDay(c.pickInt(0, 0, 1, 2, 3, 4, 5, 6, 7, 8, 13, 14, 20)),
			Currency:      c.pick("", "USD", "USD", "EUR"),
			Spend:         c.pickFloat(0, 0, 1.5, 12, 100.25),
			Impressions:   c.pickFloat(0, 0, 10, 2500),
			Clicks:        c.pickFloat(0, 1, 40),
			Conversions:   c.pickFloat(0, 2),
		}
		if c.coin() {
			r.Revenue, r.HasRevenue = c.pickFloat(0, 7.5), true
		}
		key := adRowIdentity(r)
		if seen[key] {
			continue
		}
		seen[key] = true
		rows = append(rows, r)
	}
	return rows
}

func pdlaw2WriteLedger(t *testing.T, home string, rows []AdRow) {
	t.Helper()
	var b strings.Builder
	for _, r := range rows {
		line, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(append(line, '\n'))
	}
	pdlawWrite(t, adsRowsLog(home), []byte(b.String()))
}

func pdlaw2Window() (string, string, string) {
	end := time.Date(pdlaw2AsOf.Year(), pdlaw2AsOf.Month(), pdlaw2AsOf.Day(), 0, 0, 0, 0, time.UTC)
	start := end.AddDate(0, 0, -(pdlaw2WindowDays - 1))
	cutoff := end.Add(-adsDefaultStaleAfter)
	return start.Format("2006-01-02"), end.Format("2006-01-02"), cutoff.Format("2006-01-02")
}

func pdlaw2Project(c *pdlawCase, home, product, platform string) AdsProjection {
	proj, err := LoadAdsProjection(home, AdsProjectionOptions{AsOf: pdlaw2AsOf, WindowDays: pdlaw2WindowDays, ProductID: product, Platform: platform})
	if err != nil {
		c.fatalf("projection product=%q platform=%q failed: %v", product, platform, err)
	}
	return proj
}

func pdlaw2CheckPart(c *pdlawCase, rows []AdRow, what string, part AdsTotals, partRows []AdRow, daily []AdsDailyPoint) {
	c.t.Helper()
	if got, want := pdlaw2CountsOf(part), pdlaw2RowCounts(partRows); got != want {
		c.fatalf("rows %s: %s counts %+v; its rows add to %+v", pdlawJSON(c.t, rows), what, got, want)
	}
	if got, want := pdlaw2Buckets(part), pdlaw2RowBuckets(partRows); !reflect.DeepEqual(got, want) {
		c.fatalf("rows %s: %s carries spend %v labelled %q (mixed=%t, by currency %v); its rows hold %v per currency: no currency is ever added to another", pdlawJSON(c.t, rows), what, part.Spend, part.Currency, part.MixedCurrency, got, want)
	}
	if code := part.Currency; code != "" && code != adsCurrencyMixed {
		for _, r := range partRows {
			if r.Currency != code && (r.Spend != 0 || r.Revenue != 0) {
				c.fatalf("rows %s: %s is labelled %q yet holds money of row %+v", pdlawJSON(c.t, rows), what, code, r)
			}
		}
	}
	if daily == nil {
		return
	}
	if len(daily) != pdlaw2WindowDays {
		c.fatalf("%s has %d daily points; want %d", what, len(daily), pdlaw2WindowDays)
	}
	byDate := make(map[string][]AdRow)
	currencies := make(map[string]bool)
	for _, r := range partRows {
		byDate[r.Date] = append(byDate[r.Date], r)
		if r.Currency != "" || r.Spend != 0 || r.Revenue != 0 {
			currencies[r.Currency] = true
		}
	}
	showSpend := len(currencies) == 1 && !currencies[""]
	for i, p := range daily {
		date := pdlawDay(pdlaw2WindowDays - 1 - i)
		if p.Date != date {
			c.fatalf("%s daily point %d has date %s; want %s", what, i, p.Date, date)
		}
		want := pdlaw2RowCounts(byDate[date])
		if p.Impressions != want.impressions || p.Clicks != want.clicks || p.Conversions != want.conversions {
			c.fatalf("%s on %s has counts (%v, %v, %v); rows %s add to (%v, %v, %v)", what, date, p.Impressions, p.Clicks, p.Conversions, pdlawJSON(c.t, byDate[date]), want.impressions, want.clicks, want.conversions)
		}
		if showSpend {
			spend := 0.0
			for _, r := range byDate[date] {
				spend += r.Spend
			}
			if p.Spend == nil || *p.Spend != spend {
				c.fatalf("%s on %s has spend %s; want %v from that day's rows", what, date, pdlawJSON(c.t, p.Spend), spend)
			}
		} else if p.Spend != nil {
			c.fatalf("%s on %s has spend %v with no single resolved currency in the window", what, date, *p.Spend)
		}
	}
}

func pdlaw2OlderGenerations(c *pdlawCase, rows []AdRow) []AdRow {
	var ledger []AdRow
	for i, r := range rows {
		if c.intN(3) == 0 {
			old := r
			old.ID = "adrow_law2_old_" + strconv.Itoa(i)
			old.Spend, old.Impressions, old.Clicks = r.Spend+50, r.Impressions+7, r.Clicks+3
			old.Contributions, old.RevenueContributions = 0, 0
			ledger = append(ledger, old)
		}
	}
	return append(ledger, rows...)
}

func pdlaw2CheckProjection(c *pdlawCase, rows []AdRow) {
	t := c.t
	home := t.TempDir()
	pdlaw2WriteLedger(t, home, pdlaw2OlderGenerations(c, rows))
	start, end, cutoff := pdlaw2Window()
	var window []AdRow
	for _, r := range rows {
		if r.Date >= start && r.Date <= end {
			window = append(window, r)
		}
	}
	proj := pdlaw2Project(c, home, "", "")
	pdlaw2CheckPart(c, rows, "the whole window", proj.Totals, window, nil)

	type partition struct {
		name  string
		parts map[string]AdsTotals
	}
	platforms, products, campaigns := map[string]AdsTotals{}, map[string]AdsTotals{}, map[string]AdsTotals{}
	for _, v := range proj.Platforms {
		platforms[v.Platform] = v.Totals
		var mine []AdRow
		for _, r := range window {
			if r.Platform == v.Platform {
				mine = append(mine, r)
			}
		}
		pdlaw2CheckPart(c, rows, "platform "+v.Platform, v.Totals, mine, v.Daily)
		active, total := map[string]bool{}, map[string]bool{}
		for _, r := range rows {
			if r.Platform != v.Platform {
				continue
			}
			key := r.ProductID + "|" + r.Account + "|" + r.CampaignID
			total[key] = true
			if (r.Spend > 0 || r.Impressions > 0) && r.Date >= cutoff {
				active[key] = true
			}
		}
		if v.CampaignsActive != len(active) || v.CampaignsTotal != len(total) {
			c.fatalf("rows %s: platform %s counts %d of %d campaigns active; want %d of %d (active means spend or impressions on or after %s)", pdlawJSON(t, rows), v.Platform, v.CampaignsActive, v.CampaignsTotal, len(active), len(total), cutoff)
		}
	}
	for _, v := range proj.Products {
		products[v.ProductID] = v.Totals
		var mine []AdRow
		byPlatform := 0.0
		for _, r := range window {
			if r.ProductID == v.ProductID {
				mine = append(mine, r)
			}
		}
		for _, share := range v.ByPlatform {
			if share.Spend != nil {
				byPlatform += *share.Spend
			}
		}
		if !v.Totals.MixedCurrency && v.Totals.RowsUnknownCurrency == 0 && byPlatform != v.Totals.Spend {
			c.fatalf("rows %s: product %s platform shares add to %v; its total is %v", pdlawJSON(t, rows), v.ProductID, byPlatform, v.Totals.Spend)
		}
		pdlaw2CheckPart(c, rows, "product "+v.ProductID, v.Totals, mine, v.Daily)
	}
	activeCampaigns := 0
	for _, v := range proj.Campaigns {
		key := v.Platform + "|" + v.ProductID + "|" + v.Account + "|" + v.CampaignID
		campaigns[key] = v.Totals
		var mine []AdRow
		for _, r := range window {
			if r.Platform+"|"+r.ProductID+"|"+r.Account+"|"+r.CampaignID == key {
				mine = append(mine, r)
			}
		}
		pdlaw2CheckPart(c, rows, "campaign "+key, v.Totals, mine, v.Daily)
	}
	for _, key := range pdlawSortedKeys(func() map[string]bool {
		out := map[string]bool{}
		for _, r := range rows {
			out[r.Platform+"|"+r.ProductID+"|"+r.Account+"|"+r.CampaignID] = true
		}
		return out
	}()) {
		ran := false
		for _, r := range rows {
			if r.Platform+"|"+r.ProductID+"|"+r.Account+"|"+r.CampaignID == key && (r.Spend > 0 || r.Impressions > 0) && r.Date >= cutoff {
				ran = true
			}
		}
		if ran {
			activeCampaigns++
		}
	}
	if proj.Counts.CampaignsActive != activeCampaigns {
		c.fatalf("rows %s: %d campaigns read active; want %d", pdlawJSON(t, rows), proj.Counts.CampaignsActive, activeCampaigns)
	}
	for _, p := range []partition{{"platforms", platforms}, {"products", products}, {"campaigns", campaigns}} {
		var counts pdlaw2Counts
		buckets := map[string]float64{}
		for _, part := range p.parts {
			counts = counts.plus(pdlaw2CountsOf(part))
			pdlaw2AddBuckets(buckets, pdlaw2Buckets(part))
		}
		if counts != pdlaw2CountsOf(proj.Totals) {
			c.fatalf("rows %s: the %s add to counts %+v; the whole is %+v", pdlawJSON(t, rows), p.name, counts, pdlaw2CountsOf(proj.Totals))
		}
		if !reflect.DeepEqual(buckets, pdlaw2Buckets(proj.Totals)) && !(len(buckets) == 0 && len(pdlaw2Buckets(proj.Totals)) == 0) {
			c.fatalf("rows %s: the %s add to %v per currency; the whole holds %v", pdlawJSON(t, rows), p.name, buckets, pdlaw2Buckets(proj.Totals))
		}
	}
	for _, product := range []string{"product:alpha", "product:beta"} {
		filtered := pdlaw2Project(c, home, product, "")
		if want, ok := products[product]; ok && !reflect.DeepEqual(filtered.Totals, want) {
			c.fatalf("rows %s: the projection filtered to %s totals %+v; its part of the whole is %+v", pdlawJSON(t, rows), product, filtered.Totals, want)
		}
		var mine []AdRow
		for _, r := range window {
			if r.ProductID == product {
				mine = append(mine, r)
			}
		}
		pdlaw2CheckPart(c, rows, "the projection filtered to "+product, filtered.Totals, mine, nil)
	}
	for _, platform := range []string{"apple_search_ads", "google_ads", "other"} {
		filtered := pdlaw2Project(c, home, "", platform)
		if !reflect.DeepEqual(filtered.Totals, platforms[platform]) {
			c.fatalf("rows %s: the projection filtered to %s totals %+v; its part of the whole is %+v", pdlawJSON(t, rows), platform, filtered.Totals, platforms[platform])
		}
	}
}

func TestLaw_AdsProjection_WholeIsTheSumOfItsPartsPerCurrency(t *testing.T) {
	c := pdlawStart(t)
	usd := func(platform, product, day string, spend float64) AdRow {
		return AdRow{ID: "adrow_b_" + platform + product + day, Platform: platform, ProductID: product, CampaignID: "camp-1", Date: day, Currency: "USD", Spend: spend, Impressions: 10}
	}
	eur := usd("google_ads", "product:alpha", pdlawDay(1), 100)
	eur.Currency = "EUR"
	bare := usd("other", "product:beta", pdlawDay(2), 900)
	bare.Currency = ""
	quiet := usd("google_ads", "product:beta", pdlawDay(0), 0)
	quiet.Impressions = 0
	for _, rows := range [][]AdRow{
		nil,
		{usd("apple_search_ads", "product:alpha", pdlawDay(0), 100)},
		{usd("apple_search_ads", "product:alpha", pdlawDay(0), 100), eur},
		{usd("apple_search_ads", "product:alpha", pdlawDay(0), 100), bare},
		{usd("apple_search_ads", "product:alpha", pdlawDay(6), 100), usd("apple_search_ads", "product:alpha", pdlawDay(7), 50)},
		{quiet, usd("google_ads", "product:beta", pdlawDay(3), 5)},
		{usd("google_ads", "product:beta", pdlawDay(4), 5)},
	} {
		pdlaw2CheckProjection(c, rows)
	}
	for i := 0; i < c.iterations(150); i++ {
		pdlaw2CheckProjection(c, pdlaw2ProjectionRows(c))
	}
}
