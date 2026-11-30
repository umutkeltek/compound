package product

import (
	"encoding/json"
	"strings"
	"testing"
)

func lensVersion(date, label string) growthLensChangeIn {
	return growthLensChangeIn{date: date, kind: "version", label: label, source: growthLensFromSales}
}

func lensRunSeries(end string, before, after float64) growthLensSeries {
	s := lensSeriesFor(end)
	s.sellsNothing = false
	lensDays(s.paid, "2026-10-01", 28, 1, before)
	for d := "2026-10-01"; d <= "2026-11-30"; d = growthLensShift(d, 1) {
		s.paid[d] = after
	}
	lensDays(s.downloads, "2026-11-30", 120, 0, 10)
	return s
}

func TestGrowthLensRunJudgesThreeReleasesAsOne(t *testing.T) {
	s := lensRunSeries("2026-11-27", 1, 2)
	found := []growthLensChangeIn{
		lensVersion("2026-10-01", "2.0"), lensVersion("2026-10-10", "2.1"), lensVersion("2026-10-20", "2.2"),
		lensChange("2026-10-25", "store_card", "New keywords"), lensChange("2026-09-03", "app", "Onboarding"),
		lensChange("2026-09-02", "price", "$9.99"), lensChange("2026-11-19", "ads", "Later campaign"),
	}
	runs := growthLensRuns("product:example-plan", found, s, "2026-08-01")
	if len(runs) != 1 {
		t.Fatalf("runs = %+v, want one run of three releases", runs)
	}
	r := runs[0]
	if r.FirstDate != "2026-10-01" || r.LastDate != "2026-10-20" || r.Versions != 3 || r.FirstLabel != "2.0" || r.LastLabel != "2.2" || r.StillGoing || r.Metric != "paid" || r.WindowDays != 28 {
		t.Fatalf("run = %+v", r)
	}
	if r.Before.Start != "2026-09-03" || r.Before.End != "2026-09-30" || r.Before.Days != 28 || r.Before.Events != 28 {
		t.Fatalf("before = %+v, want the 28 days before the first release", r.Before)
	}
	if r.After.Start != "2026-10-22" || r.After.End != "2026-11-18" || r.After.Days != 28 || r.After.Events != 56 {
		t.Fatalf("after = %+v, want the 28 days from 2 days after the last release", r.After)
	}
	if r.Verdict != growthLensUp || !lensNear(r.PValue, 0.0029853231844472294) {
		t.Fatalf("verdict %s p %v, want up at the exact two-sided p of 56 of 84 at one half (0.002985)", r.Verdict, r.PValue)
	}
	if !lensNear(r.PaidPer100Before, 10) || !lensNear(r.PaidPer100After, 20) {
		t.Fatalf("paid per 100 %v / %v", r.PaidPer100Before, r.PaidPer100After)
	}
	if strings.Join(r.AlsoInside, ",") != "Onboarding,New keywords" {
		t.Fatalf("also_inside = %v, want the changes from before.start to after.end only", r.AlsoInside)
	}
	want := "3 releases from Oct 1 to Oct 20, taken together: 2.0 paid a day in the 28 days after the last one, 1.0 in the 28 days before the first one. Clearly up. Also in these weeks: Onboarding (Sep 3), New keywords (Oct 25)."
	if r.Sentence != want {
		t.Fatalf("sentence\n%q\nwant\n%q", r.Sentence, want)
	}
}

func TestGrowthLensRunStillGoingOrEnded(t *testing.T) {
	found := []growthLensChangeIn{lensVersion("2026-10-01", "2.0"), lensVersion("2026-10-10", "2.1"), lensVersion("2026-10-20", "2.2")}

	going := growthLensRuns("product:example-plan", found, lensRunSeries("2026-11-02", 1, 1), "2026-08-01")
	if len(going) != 1 || !going[0].StillGoing {
		t.Fatalf("a last release 13 days before the data end is still going: %+v", going)
	}
	if g := going[0]; g.After.Start != "2026-10-06" || g.After.End != "2026-11-02" || g.After.Days != 28 || g.Verdict != growthLensNoChange || !lensNear(g.PValue, 1) {
		t.Fatalf("still going after = %+v verdict %s p %v, want the newest 28 final days", g.After, g.Verdict, g.PValue)
	}
	if !strings.Contains(going[0].Sentence, "1.0 paid a day in the last 28 days, 1.0 in the 28 days before the first one. No clear change.") {
		t.Fatalf("still going sentence %q", going[0].Sentence)
	}

	ended := growthLensRuns("product:example-plan", found, lensRunSeries("2026-11-03", 1, 1), "2026-08-01")
	if len(ended) != 1 || ended[0].StillGoing {
		t.Fatalf("a last release 14 days before the data end has ended: %+v", ended)
	}
	if e := ended[0]; e.After.Start != "2026-10-22" || e.After.End != "2026-11-03" || e.After.Days != 13 || !strings.HasSuffix(e.Sentence, "No clear change yet.") {
		t.Fatalf("ended after = %+v sentence %q, want 2 days after the last release clipped at the data end", e.After, e.Sentence)
	}

	young := []growthLensChangeIn{lensVersion("2026-11-01", "3.0"), lensVersion("2026-11-05", "3.1")}
	recent := growthLensRuns("product:example-plan", young, lensRunSeries("2026-11-10", 1, 1), "2026-08-01")
	if len(recent) != 1 || recent[0].After.Start != "2026-11-03" || recent[0].Before.End != "2026-10-31" || recent[0].After.Days != 8 {
		t.Fatalf("a young run = %+v, want after to start 2 days after the first release so before and after never share days", recent)
	}
	early := growthLensRuns("product:example-plan", young, lensRunSeries("2026-11-08", 1, 1), "2026-08-01")
	if len(early) != 1 || early[0].Verdict != growthLensTooEarly || early[0].PValue != nil || early[0].After.Days != 6 {
		t.Fatalf("6 after-days = %+v, want too early", early)
	}
	if !strings.Contains(early[0].Sentence, "too early to tell; 6 of the 7 days needed") {
		t.Fatalf("too early sentence %q", early[0].Sentence)
	}
}

func TestGrowthLensRunsNeedTwoReleasesAndSplitOnAGap(t *testing.T) {
	s := lensRunSeries("2026-11-30", 0.1, 0.1)
	s.sellsNothing = true
	s.downloads = map[string]float64{}
	lensDays(s.downloads, "2026-11-30", 120, 0, 0.1)
	found := []growthLensChangeIn{
		lensVersion("2026-09-01", "1.0"),
		lensVersion("2026-09-21", "1.1"), lensVersion("2026-09-30", "1.2"),
		lensVersion("2026-10-14", "1.3"), lensVersion("2026-10-20", "1.4"),
		{date: "2026-10-27", kind: "version", label: "1.3", source: growthLensFromLog},
		lensVersion("2026-11-20", "1.5"),
		lensVersion("2026-12-05", "1.6"),
	}
	runs := growthLensRuns("product:example-free", found, s, "2026-08-01")
	if len(runs) != 2 {
		t.Fatalf("runs = %+v, want two: a single release is not a run and a 14-day gap splits", runs)
	}
	if runs[0].FirstDate != "2026-10-14" || runs[0].LastDate != "2026-10-20" || runs[0].Versions != 2 || runs[1].FirstDate != "2026-09-21" || runs[1].LastDate != "2026-09-30" {
		t.Fatalf("runs = %+v, want Oct 14-20 then Sep 21-30, newest first, the repeated 1.3 ignored", runs)
	}
	if runs[0].Metric != "downloads" || runs[0].Verdict != growthLensTooFew || runs[0].PValue != nil || !strings.Contains(runs[0].Sentence, "Too few downloads to tell.") {
		t.Fatalf("an app that sells nothing is read on downloads: %+v", runs[0])
	}
	if late := growthLensRuns("product:example-free", found, s, "2026-10-01"); len(late) != 1 || late[0].FirstDate != "2026-10-14" {
		t.Fatalf("a run that ended before the series window = %+v, want it left out", late)
	}
	if single := growthLensRuns("product:example-free", found[:1], s, "2026-08-01"); len(single) != 0 || single == nil {
		t.Fatalf("one release = %+v, want an empty list", single)
	}
}

func TestGrowthLensAdsCountryFromTheCampaignName(t *testing.T) {
	for name, want := range map[string]string{
		"Example US — Search Results": "US", "Example UK — Search": "GB", "Example GB Brand": "GB",
		"Example Brand — Search": "", "EU Example": "", "Example DEX": "", "Example us search": "", "ZZ Example CA": "CA",
	} {
		if got := growthLensAdsCountry(name); got != want {
			t.Fatalf("country of %q = %q, want %q", name, got, want)
		}
	}
}

func lensCountrySales(appID, day string, countries map[string][3]float64, extra map[string]any) string {
	dl, paid, proceeds := map[string]float64{}, map[string]float64{}, map[string]float64{}
	for code, v := range countries {
		dl[code], paid[code], proceeds[code] = v[0], v[1], v[2]
	}
	row := map[string]any{"first_downloads": 5, "paid_units": 1, "refund_units": 0, "units": 6,
		"country_first_downloads": dl, "country_paid": paid, "country_proceeds_usd": proceeds}
	for k, v := range extra {
		row[k] = v
	}
	return lensSalesRow(appID, day, row)
}

func lensRatingsFile(t *testing.T, home, appID, day, body string) {
	t.Helper()
	writeHomeFile(t, home, growthLensRatingsRel+"/"+day+"/ratings-"+appID+"-"+day+".json", body)
}

func lensRatingsBody(appID, day string, count float64, avg any, fronts any) string {
	b, _ := json.Marshal(map[string]any{"schema_version": growthLensRatingsSchema, "date": day, "asc_app_id": appID,
		"rating_count": count, "average_rating": avg, "by_storefront": fronts})
	return string(b)
}

func TestGrowthFunnelLensAdsAndRatings(t *testing.T) {
	home := t.TempDir()
	registerExampleApps(t, home, map[string]string{"product:example-plan": "900000071", "product:example-ledger": "900000072"})
	var sales, index []string
	for off := 60; off >= 1; off-- {
		day := growthDay(off)
		versions := map[string]float64{"1.0": 3}
		if off <= 20 {
			versions["1.1"] = 1
		}
		if off <= 12 {
			versions["1.2"] = 1
		}
		sales = append(sales,
			lensCountrySales("900000071", day, map[string][3]float64{"US": {2, 1, 7}, "CA": {0.5, 0.2, 2}, "DE": {1, 0.05, 1}, "GB": {2, 0.5, 5}}, map[string]any{"versions": versions}),
			lensCountrySales("900000072", day, map[string][3]float64{"US": {1, 0.1, 0.8}}, nil))
		index = append(index, salesIndexLine(day, "reported", 2))
	}
	writeASCSeries(t, home, sales...)
	writeASCDaysIndex(t, home, index...)
	ad := func(product, id, name, currency string, spend, installs, taps, impressions float64) AdRow {
		return AdRow{ProductID: product, CampaignID: id, CampaignName: name, Date: growthDay(0), Currency: currency, Spend: spend, Conversions: installs, Clicks: taps, Impressions: impressions, Account: "acct"}
	}
	rows := []AdRow{
		ad("product:example-plan", "c-us", "Example US — Search Results", "USD", 30, 10, 20, 400),
		ad("product:example-plan", "c-us", "Example US — Search Results", "USD", 20, 10, 10, 300),
		ad("product:example-plan", "c-us", "Example US — Search Results", "USD", 999, 99, 99, 999),
		ad("product:example-plan", "c-us2", "Example US — Discovery", "USD", 0, 4, 9, 90),
		ad("product:example-plan", "c-ca", "Example CA — Search Results", "USD", 10, 3, 5, 50),
		ad("product:example-plan", "c-de", "Example DE — Search Results", "USD", 8, 2, 4, 40),
		ad("product:example-plan", "c-gb", "Example UK — Search Results", "EUR", 12, 6, 8, 80),
		ad("product:example-plan", "c-br", "Example Brand — Search", "USD", 5, 1, 2, 20),
		ad("product:example-plan", "c-zero", "Example US — Paused", "USD", 0, 0, 3, 30),
		ad("product:example-ledger", "c-l-us", "Example US — Search Results", "USD", 25, 5, 7, 70),
	}
	for i, day := range []int{5, 6, 40, 5, 5, 5, 5, 5, 5, 5} {
		rows[i].Date = growthDay(day)
	}
	writeGrowthAds(t, home, rows...)

	lensRatingsFile(t, home, "900000071", growthDay(3), lensRatingsBody("900000071", growthDay(3), 10, 4.0, []map[string]any{{"country": "US", "average": 4.5, "count": 6}, {"country": "DE", "average": 3.25, "count": 4}}))
	lensRatingsFile(t, home, "900000071", growthDay(2), lensRatingsBody("900000071", growthDay(2), 12, 4.254, []map[string]any{
		{"country": "US", "average": 4.6, "count": 5}, {"country": "DE", "average": 3.8, "count": 6}, {"country": "FR", "average": nil, "count": 0}, {"country": "GB", "average": 5, "count": 1}}))
	lensRatingsFile(t, home, "900000071", growthDay(1), lensRatingsBody("900000071", growthDay(1), 13, 4.3, "not a list"))
	lensRatingsFile(t, home, "900000071", growthDay(4), `{"schema_version": "compound.asc_ratings_summary.v1", "rating_count": `)
	lensRatingsFile(t, home, "900000071", growthDay(-1), lensRatingsBody("900000071", growthDay(-1), 20, 4.9, []any{}))
	writeHomeFile(t, home, growthLensRatingsRel+"/"+growthDay(2)+"/ratings-900000071.json", `{"schema_version": "compound.asc_ratings_summary.v1", "rating_count": 99, "by_storefront": []}`)

	g := buildGrowthT(t, home, growthOpts())
	plan := growthApp(t, g, "product:example-plan").FunnelLens
	if plan == nil || plan.Ads == nil {
		t.Fatalf("plan lens %+v, want ads", plan)
	}
	if plan.Ads.WindowStart != plan.WindowStart || plan.Ads.WindowEnd != plan.WindowEnd {
		t.Fatalf("ads window %s..%s, want the funnel window %s..%s", plan.Ads.WindowStart, plan.Ads.WindowEnd, plan.WindowStart, plan.WindowEnd)
	}
	byName := map[string]GrowthLensAdsRow{}
	order := []string{}
	for _, r := range plan.Ads.Rows {
		byName[r.Campaign] = r
		order = append(order, r.Campaign)
	}
	if strings.Join(order, "|") != "Example US — Search Results|Example CA — Search Results|Example DE — Search Results|Example Brand — Search|Example US — Discovery|Example UK — Search Results" {
		t.Fatalf("ads rows %v, want spend desc with unknown USD spend last and the campaign with no spend and no installs left out", order)
	}
	us := byName["Example US — Search Results"]
	if us.ProductID != "product:example-plan" || us.Country != "US" || !lensNear(us.SpendUSD, 50) || us.Installs != 20 || us.Taps != 30 || us.Impressions != 700 {
		t.Fatalf("US row = %+v, want the two window days summed and the day outside left out", us)
	}
	if !lensNear(us.CountryDownloads, 60) || !lensNear(us.CountryPaid, 30) || !lensNear(us.CountryProceedsUSD, 210) || !lensNear(us.PaidPer100Downloads, 50) {
		t.Fatalf("US country numbers = %+v", us)
	}
	if !lensNear(us.EstPaidFromAds, 10) || !lensNear(us.EstProceedsUSD, 70) || !lensNear(us.ReturnPerDollar, 1.4) || us.WhyNot != "" {
		t.Fatalf("US estimate = %+v, want 20 x 30/60 = 10 paid, 10 x 210/30 = 70 dollars, 70/50 = 1.4", us)
	}
	free := byName["Example US — Discovery"]
	if !lensNear(free.SpendUSD, 0) || !lensNear(free.EstProceedsUSD, 14) || free.ReturnPerDollar != nil || free.WhyNot != "no spend" {
		t.Fatalf("no spend row = %+v", free)
	}
	ca := byName["Example CA — Search Results"]
	if ca.EstPaidFromAds != nil || ca.EstProceedsUSD != nil || ca.ReturnPerDollar != nil || !lensNear(ca.CountryDownloads, 15) || ca.WhyNot != "fewer than 30 new downloads in CA" {
		t.Fatalf("CA row = %+v", ca)
	}
	de := byName["Example DE — Search Results"]
	if de.EstPaidFromAds != nil || !lensNear(de.CountryDownloads, 30) || !lensNear(de.CountryPaid, 1.5) || de.WhyNot != "fewer than 3 payments in DE" {
		t.Fatalf("DE row = %+v", de)
	}
	gb := byName["Example UK — Search Results"]
	if gb.Country != "GB" || gb.SpendUSD != nil || !lensNear(gb.EstPaidFromAds, 1.5) || !lensNear(gb.EstProceedsUSD, 15) || gb.ReturnPerDollar != nil || gb.WhyNot != "spend is not in US dollars" {
		t.Fatalf("GB row = %+v, want UK read as GB and euro spend kept out of dollars", gb)
	}
	brand := byName["Example Brand — Search"]
	if brand.Country != "" || brand.CountryDownloads != nil || brand.EstPaidFromAds != nil || brand.WhyNot != "no country in the campaign name" {
		t.Fatalf("brand row = %+v", brand)
	}
	tot := plan.Ads.Total
	if tot.SpendUSD != nil || tot.Installs != 36 || !lensNear(tot.EstProceedsUSD, 99) || !lensNear(tot.ReturnPerDollar, 1.4) {
		t.Fatalf("plan total = %+v, want no USD spend total beside euro spend, 36 installs, 70+14+15 estimated, 70/50 back", tot)
	}
	ledger := growthApp(t, g, "product:example-ledger").FunnelLens
	if ledger == nil || ledger.Ads == nil || len(ledger.Ads.Rows) != 1 || !lensNear(ledger.Ads.Total.SpendUSD, 25) || !lensNear(ledger.Ads.Rows[0].ReturnPerDollar, 0.16) {
		t.Fatalf("ledger ads = %+v, want 5 x 3/30 = 0.5 paid, 0.5 x 24/3 = 4 dollars on 25", ledger.Ads)
	}

	all := g.FunnelBoard.Lens
	if all == nil || all.Ads == nil || len(all.Ads.Rows) != 7 || all.Ads.Rows[1].ProductID != "product:example-ledger" {
		t.Fatalf("portfolio ads = %+v, want both apps' rows by spend", all.Ads)
	}
	if pt := all.Ads.Total; pt.SpendUSD != nil || pt.Installs != 41 || !lensNear(pt.EstProceedsUSD, 103) || !lensNear(pt.ReturnPerDollar, 0.99) {
		t.Fatalf("portfolio total = %+v, want 41 installs, 103 estimated, (70+4)/(50+25) back", pt)
	}

	rt := plan.Ratings
	if rt == nil {
		t.Fatal("plan has no ratings")
	}
	if rt.Date != growthDay(2) || rt.Since != growthDay(3) || rt.Count != 12 || !lensNear(rt.Average, 4.25) {
		t.Fatalf("ratings = %+v, want the newest good file (day 1 does not parse, a later day is past as-of)", rt)
	}
	countries := []string{}
	for _, c := range rt.ByCountry {
		countries = append(countries, c.Country)
	}
	if strings.Join(countries, ",") != "DE,US,GB" || rt.ByCountry[0].Count != 6 || !lensNear(rt.ByCountry[0].Average, 3.8) {
		t.Fatalf("by_country = %+v, want counts above zero, most first", rt.ByCountry)
	}
	if len(rt.Daily) != 2 || rt.Daily[0].Date != growthDay(3) || rt.Daily[0].Count != 10 || !lensNear(rt.Daily[0].Average, 4) || rt.Daily[1].Count != 12 {
		t.Fatalf("daily = %+v, want one row per good file, oldest first", rt.Daily)
	}
	if growthApp(t, g, "product:example-ledger").FunnelLens.Ratings != nil {
		t.Fatal("an app with no ratings file must have null ratings")
	}
	if all.Ratings != nil {
		t.Fatalf("funnel_board.lens.ratings = %+v, want null", all.Ratings)
	}
	if len(plan.Runs) != 1 || plan.Runs[0].FirstLabel != "1.1" || plan.Runs[0].LastLabel != "1.2" || len(all.Runs) != 1 || all.Runs[0].ProductID != "product:example-plan" {
		t.Fatalf("runs plan %+v board %+v, want the 1.1 and 1.2 releases 8 days apart as one run", plan.Runs, all.Runs)
	}

	raw, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"runs":null`) || strings.Contains(string(raw), `"by_country":null`) || strings.Contains(string(raw), `"also_inside":null`) || !strings.Contains(string(raw), `"ratings":null`) {
		t.Fatal("lists must be [] and a missing ratings null")
	}
}

func TestGrowthLensNeedsSevenDaysBefore(t *testing.T) {
	short := GrowthLensSpan{Start: "2026-11-03", End: "2026-11-05", Days: 3, Events: 60}
	after := GrowthLensSpan{Start: "2026-11-08", End: "2026-12-05", Days: 28, Events: 30}
	if p, v := growthLensJudge(short, after); v != growthLensTooFew || p != nil {
		t.Fatalf("3 days before a change judged %q (p %v), want too few: a launch spike is not a baseline", v, p)
	}
	week := GrowthLensSpan{Start: "2026-10-29", End: "2026-11-04", Days: 7, Events: 60}
	if _, v := growthLensJudge(week, after); v != growthLensDown {
		t.Fatalf("7 days before with a clear drop judged %q, want down", v)
	}
	ch := GrowthLensChange{Kind: "version", Label: "1.0.2", Date: "2026-11-06", Metric: "paid", WindowDays: 14, Before: short, After: after, Verdict: growthLensTooFew}
	if s := growthLensChangeSentence(ch); !strings.Contains(s, "Only 3 days with numbers before it, too few to compare.") {
		t.Fatalf("sentence %q does not say why", s)
	}
	run := GrowthLensRun{Versions: 3, FirstDate: "2026-11-06", LastDate: "2026-11-12", Metric: "paid", WindowDays: 28, Before: short, After: after, Verdict: growthLensTooFew}
	if s := growthLensRunSentence(run, nil); !strings.Contains(s, "Only 3 days with numbers before the first one, too few to compare.") {
		t.Fatalf("run sentence %q does not say why", s)
	}
}
