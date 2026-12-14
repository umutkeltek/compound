package product

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func init() {
	engagement := struct{ key, name string }{"app_store_discovery_and_engagement_standard", "App Store Discovery and Engagement Standard"}
	ascFunnelCellSource["gets"] = struct{ key, name, population string }{engagement.key, engagement.name, "published_get_tap_counts"}
	ascFunnelCellSource["search_impressions"] = struct{ key, name, population string }{engagement.key, engagement.name, "published_search_impression_counts"}
	ascFunnelCellSource["search_gets"] = struct{ key, name, population string }{engagement.key, engagement.name, "published_search_get_tap_counts"}
	ascFunnelCellSource["search_first_time_downloads"] = struct{ key, name, population string }{"app_downloads_standard", "App Downloads Standard", "published_search_first_time_download_counts"}
}

func lensDays(m map[string]float64, end string, from, to int, v float64) {
	for off := from; off >= to; off-- {
		m[growthLensShift(end, -off)] = v
	}
}

func lensSeriesFor(end string) growthLensSeries {
	paid := map[string]float64{}
	return growthLensSeries{downloads: map[string]float64{}, paid: paid, buyersNet: paid, refunds: map[string]float64{},
		impressions: map[string]float64{}, pageViews: map[string]float64{}, end: end, asOf: end, sellsNothing: true}
}

func lensNear(got *float64, want float64) bool {
	return got != nil && math.Abs(*got-want) <= math.Abs(want)*0.002+1e-12
}

func TestGrowthLensBinomialMatchesHandValues(t *testing.T) {
	cases := []struct {
		k, n int
		p    float64
		want float64
	}{
		{0, 10, 0.5, 2.0 / 1024},
		{5, 10, 0.5, 1},
		{3, 3, 0.2, 0.008},
		{1, 3, 0.2, 0.488},
		{0, 3, 0.2, 1},
		{42, 56, 0.5, 0.00023444586091919684},
		{18, 32, 0.5, 0.5966148958541453},
		{40, 68, 10.0 / 24, 0.004584067994979421},
		{0, 0, 0.5, 1},
	}
	for _, c := range cases {
		if got := growthBinomTwoSided(c.k, c.n, c.p); math.Abs(got-c.want) > 1e-9*math.Max(1, c.want) && math.Abs(got-c.want)/c.want > 1e-9 {
			t.Fatalf("binom(%d, %d, %v) = %v, want %v", c.k, c.n, c.p, got, c.want)
		}
	}
}

func lensChange(date, kind, label string) growthLensChangeIn {
	return growthLensChangeIn{date: date, kind: kind, label: label, source: growthLensFromLog}
}

func TestGrowthLensVerdicts(t *testing.T) {
	day := "2026-11-01"
	price := lensChange(day, "price", "$14.99")
	evaluate := func(s growthLensSeries, extra ...growthLensChangeIn) GrowthLensChange {
		all := append([]growthLensChangeIn{price}, extra...)
		return growthLensEvaluate("product:example-plan", price, all, 0, s)
	}
	paid := func(end string, before, after float64, afterDays int) growthLensSeries {
		s := lensSeriesFor(end)
		lensDays(s.paid, day, 14, 1, before)
		for i := 0; i < afterDays; i++ {
			s.paid[growthLensShift(day, i)] = after
		}
		lensDays(s.downloads, day, 14, -20, 10)
		return s
	}

	up := evaluate(paid("2026-11-30", 1, 3, 14))
	if up.Verdict != growthLensUp || up.Before.Days != 14 || up.After.Days != 14 || up.Before.Events != 14 || up.After.Events != 42 || !lensNear(up.PValue, 0.000234) {
		t.Fatalf("up = %+v, want up at p 0.000234 from 14 then 42 paid", up)
	}
	if up.Before.Start != "2026-10-18" || up.Before.End != "2026-10-31" || up.After.Start != day || up.After.End != "2026-11-14" || up.SettleDays != 0 || up.Metric != "paid" {
		t.Fatalf("up windows %+v / %+v settle %d metric %s", up.Before, up.After, up.SettleDays, up.Metric)
	}
	if !lensNear(up.PaidPer100Before, 10) || !lensNear(up.PaidPer100After, 30) || up.Before.PerDay != 1 || up.After.PerDay != 3 {
		t.Fatalf("up rates %+v per100 %v/%v", up, *up.PaidPer100Before, *up.PaidPer100After)
	}
	if !strings.Contains(up.Sentence, "Price $14.99 (Nov 1): 3.0 paid a day in the 14 days after, 1.0 in the 14 days before. Clearly up.") {
		t.Fatalf("up sentence %q", up.Sentence)
	}

	down := evaluate(paid("2026-11-30", 3, 1, 14))
	if down.Verdict != growthLensDown || !lensNear(down.PValue, 0.000234) || !strings.HasSuffix(down.Sentence, "Clearly down.") {
		t.Fatalf("down = %+v", down)
	}

	none := evaluate(paid("2026-11-30", 1, 18.0/14, 14))
	if none.Verdict != growthLensNoChange || !lensNear(none.PValue, 0.597) || !strings.HasSuffix(none.Sentence, "No clear change.") {
		t.Fatalf("no change = %+v, want p 0.597", none)
	}

	short := evaluate(paid("2026-11-10", 2, 4, 14))
	if short.After.Days != 10 || short.After.End != "2026-11-10" || short.Verdict != growthLensUp || !lensNear(short.PValue, 0.00458) {
		t.Fatalf("clipped after = %+v, want 10 days and p 0.00458 with p0 = 10/24", short)
	}
	quiet := evaluate(paid("2026-11-10", 2, 2.4, 14))
	if quiet.Verdict != growthLensNoChange || !strings.HasSuffix(quiet.Sentence, "No clear change yet.") {
		t.Fatalf("clipped no change = %+v", quiet)
	}

	few := evaluate(paid("2026-11-30", 0.25, 0.25, 14))
	if few.Verdict != growthLensTooFew || few.PValue != nil || few.Before.Events+few.After.Events >= 10 || !strings.HasSuffix(few.Sentence, "Too few sales to tell.") {
		t.Fatalf("too few = %+v", few)
	}

	early := evaluate(paid("2026-11-06", 1, 3, 14))
	if early.Verdict != growthLensTooEarly || early.After.Days != 6 || early.ReadyOn != "2026-11-07" || early.PValue != nil {
		t.Fatalf("too early = %+v, want 6 after days ready on Nov 7", early)
	}
	if !strings.Contains(early.Sentence, "6 of the 7 days") || !strings.Contains(early.Sentence, "Nov 7") {
		t.Fatalf("too early sentence %q", early.Sentence)
	}
	none7 := evaluate(paid("2026-10-30", 1, 3, 14))
	if none7.Verdict != growthLensTooEarly || none7.After.End != "" || none7.After.Days != 0 || none7.Before.End != "2026-10-30" {
		t.Fatalf("after window before the data end = %+v", none7)
	}

	mixed := evaluate(paid("2026-11-30", 1, 3, 14), lensChange("2026-10-25", "store_page", "New screenshots"), lensChange("2026-12-20", "ads", "Later campaign"))
	if mixed.Verdict != growthLensConfounded || len(mixed.Overlaps) != 1 || mixed.Overlaps[0] != "New screenshots" || !lensNear(mixed.PValue, 0.000234) {
		t.Fatalf("confounded = %+v, want the store page change only and numbers kept", mixed)
	}
	if !strings.Contains(mixed.Sentence, "Another change came in the same weeks (New screenshots)") {
		t.Fatalf("confounded sentence %q", mixed.Sentence)
	}
	afterWindow := evaluate(paid("2026-11-30", 1, 3, 14), lensChange("2026-11-14", "app", "Onboarding"))
	if afterWindow.Verdict != growthLensConfounded {
		t.Fatalf("a change on the last after day must confound: %+v", afterWindow)
	}
	outside := evaluate(paid("2026-11-30", 1, 3, 14), lensChange("2026-11-15", "app", "Onboarding"), lensChange("2026-10-17", "ads", "Old"))
	if outside.Verdict != growthLensUp || len(outside.Overlaps) != 0 {
		t.Fatalf("changes outside before.start..after.end must not confound: %+v", outside)
	}
}

func TestGrowthLensMetricAndSettleFollowTheKind(t *testing.T) {
	s := lensSeriesFor("2026-11-30")
	lensDays(s.downloads, "2026-11-01", 20, -25, 5)
	version := growthLensEvaluate("product:example-free", lensChange("2026-11-01", "version", "2.0"), nil, -1, s)
	if version.Metric != "downloads" || version.SettleDays != 2 || version.After.Start != "2026-11-03" {
		t.Fatalf("version on an app that sells nothing = %+v, want downloads after 2 settle days", version)
	}
	s.paid["2026-10-20"] = 1
	s.sellsNothing = false
	if v := growthLensEvaluate("product:example-plan", lensChange("2026-11-01", "version", "2.0"), nil, -1, s); v.Metric != "paid" {
		t.Fatalf("version on a selling app reads %s, want paid", v.Metric)
	}
	card := growthLensEvaluate("product:example-plan", lensChange("2026-11-01", "store_card", "New keywords"), nil, -1, s)
	if card.Metric != "downloads" || card.SettleDays != 2 || !strings.HasPrefix(card.Sentence, "Store card: New keywords (Nov 1): 5.0 downloads a day") {
		t.Fatalf("store card = %+v", card)
	}
	ads := growthLensEvaluate("product:example-plan", lensChange("2026-11-01", "ads", "Search campaign"), nil, -1, s)
	if ads.Metric != "downloads" || ads.SettleDays != 0 || ads.After.Start != "2026-11-01" {
		t.Fatalf("ads = %+v", ads)
	}
}

func TestGrowthLensAlertsFireAndStayQuiet(t *testing.T) {
	end := "2026-11-27"
	alertKinds := func(alerts []GrowthLensAlert) map[string]GrowthLensAlert {
		out := map[string]GrowthLensAlert{}
		for _, a := range alerts {
			out[a.Kind] = a
		}
		return out
	}

	s := lensSeriesFor(end)
	lensDays(s.downloads, end, 34, 7, 10)
	lensDays(s.downloads, end, 6, 0, 2)
	lensDays(s.paid, end, 34, 7, 2)
	lensDays(s.paid, end, 6, 0, 0)
	lensDays(s.refunds, end, 34, 1, 0)
	s.refunds[end] = 3
	lensDays(s.impressions, end, 34, 7, 100)
	lensDays(s.impressions, end, 6, 0, 20)
	alerts, checks := growthLensAlerts("product:example-plan", s)
	got := alertKinds(alerts)
	dl, ok := got["downloads_fell"]
	if !ok || dl.Observed != 14 || dl.Expected != 70 || dl.Severity != growthLensHigh || dl.Date != end || !lensNear(dl.PValue, 8.602e-14) {
		t.Fatalf("downloads_fell = %+v (ok %v)", dl, ok)
	}
	if dl.Sentence != "Downloads fell: 14 in the 7 days to Nov 27, against about 70 expected from the 4 weeks before." {
		t.Fatalf("downloads sentence %q", dl.Sentence)
	}
	if p, ok := got["paid_fell"]; !ok || p.Observed != 0 || p.Expected != 14 || p.Severity != growthLensHigh || !lensNear(p.PValue, 5.795e-06) {
		t.Fatalf("paid_fell = %+v (ok %v)", p, ok)
	}
	if r, ok := got["refunds_jumped"]; !ok || r.Observed != 3 || r.Expected != 0 || r.Severity != growthLensHigh || !lensNear(r.PValue, 0.008) {
		t.Fatalf("refunds_jumped = %+v (ok %v), want p 0.008 = (7/35)^3", r, ok)
	}
	if v, ok := got["views_fell"]; !ok || v.Observed != 140 || v.Expected != 700 || !strings.HasPrefix(v.Sentence, "App Store views fell: 140 in the 7 days to Nov 27") {
		t.Fatalf("views_fell = %+v (ok %v)", v, ok)
	}
	if _, ok := got["downloads_stopped"]; ok {
		t.Fatalf("downloads still came in, stopped must not fire: %+v", got["downloads_stopped"])
	}
	if len(checks) != 5 {
		t.Fatalf("checks = %+v, want all five", checks)
	}
	for i, id := range growthLensCheckIDs {
		if checks[i].ID != id || !checks[i].Ran || checks[i].WhyNot != "" {
			t.Fatalf("check %d = %+v, want %s ran", i, checks[i], id)
		}
	}
	if alerts[len(alerts)-1].Severity == growthLensHigh && alerts[0].Severity == growthLensWatch {
		t.Fatalf("alerts not sorted by severity: %+v", alerts)
	}

	calm := lensSeriesFor(end)
	lensDays(calm.downloads, end, 34, 7, 10)
	lensDays(calm.downloads, end, 6, 0, 9)
	lensDays(calm.paid, end, 34, 7, 0.5)
	lensDays(calm.paid, end, 6, 0, 0)
	lensDays(calm.refunds, end, 34, 7, 0)
	calm.refunds[end] = 2
	lensDays(calm.impressions, end, 34, 7, 10)
	lensDays(calm.impressions, end, 6, 0, 0)
	alerts, _ = growthLensAlerts("product:example-plan", calm)
	if len(alerts) != 0 {
		t.Fatalf("calm app raised %+v: downloads held, paid and views expected too few, 2 refunds in one reported day stay under 3", alerts)
	}

	stopped := lensSeriesFor(end)
	lensDays(stopped.downloads, end, 34, 7, 4)
	lensDays(stopped.downloads, end, 6, 3, 4)
	lensDays(stopped.downloads, end, 2, 0, 0)
	alerts, _ = growthLensAlerts("product:example-plan", stopped)
	st, ok := alertKinds(alerts)["downloads_stopped"]
	if !ok || st.Severity != growthLensHigh || st.Expected != 12 || st.Observed != 0 || st.PValue != nil || st.Date != end {
		t.Fatalf("downloads_stopped = %+v (ok %v)", st, ok)
	}
	if alerts[0].Kind != "downloads_stopped" && alerts[0].Severity != growthLensHigh {
		t.Fatalf("high alerts come first: %+v", alerts)
	}
	slow := lensSeriesFor(end)
	lensDays(slow.downloads, end, 34, 3, 1)
	lensDays(slow.downloads, end, 2, 0, 0)
	alerts, _ = growthLensAlerts("product:example-plan", slow)
	if _, ok := alertKinds(alerts)["downloads_stopped"]; ok {
		t.Fatalf("1 download a day is under the 2 a day the stopped check needs: %+v", alerts)
	}
	gap := lensSeriesFor(end)
	lensDays(gap.downloads, end, 34, 3, 4)
	gap.downloads[end] = 0
	_, checks = growthLensAlerts("product:example-plan", gap)
	if checks[4].Ran || checks[4].WhyNot != "the last 3 days are not all reported" {
		t.Fatalf("stopped check with unreported days = %+v", checks[4])
	}

	young := lensSeriesFor(end)
	lensDays(young.downloads, end, 26, 0, 10)
	lensDays(young.paid, end, 26, 0, 1)
	lensDays(young.refunds, end, 26, 0, 0)
	alerts, checks = growthLensAlerts("product:example-plan", young)
	if len(alerts) != 0 {
		t.Fatalf("an app with 20 days of history raised %+v", alerts)
	}
	for _, c := range checks {
		want := "fewer than 21 days of history"
		if c.ID == "views" {
			want = "no data yet"
		}
		if c.Ran || c.WhyNot != want {
			t.Fatalf("check %+v, want not run: %s", c, want)
		}
	}
	enough := lensSeriesFor(end)
	lensDays(enough.downloads, end, 27, 0, 10)
	_, checks = growthLensAlerts("product:example-plan", enough)
	if !checks[0].Ran {
		t.Fatalf("21 days of history before the last 7 must run the check: %+v", checks[0])
	}
}

func lensSalesRow(appID, date string, fields map[string]any) string {
	row := map[string]any{"date": date, "apple_identifier": appID, "title": "Example", "final": true}
	for k, v := range fields {
		row[k] = v
	}
	line, _ := json.Marshal(row)
	return string(line)
}

func TestGrowthFunnelLensFromTheSeries(t *testing.T) {
	home := t.TempDir()
	registerExampleApps(t, home, map[string]string{"product:example-plan": "900000061", "product:example-ledger": "900000062", "product:example-quiet": "900000063"})
	var sales, index, analytics []string
	for off := 60; off >= 1; off-- {
		day := growthDay(off)
		versions := map[string]float64{"1.0": 5}
		if off <= 30 {
			versions = map[string]float64{"1.0": 1, "1.1": 6}
		}
		plan := map[string]any{"first_downloads": 4, "paid_units": 1, "refund_units": 0, "units": 5, "versions": versions,
			"country_first_downloads": map[string]float64{"US": 2, "DE": 1, "FR": 1}, "country_paid": map[string]float64{"US": 1},
			"country_proceeds_usd": map[string]float64{"US": 7}}
		switch {
		case off == 25:
		case off > 20:
			plan["us_prices"] = map[string]float64{"plan.unlock": 9.99}
		default:
			plan["us_prices"] = map[string]float64{"plan.unlock": 14.99}
		}
		if off == 12 {
			plan["country_first_downloads"] = map[string]float64{"US": 2, "DE": 1, "IT": 1}
			plan["country_paid"] = map[string]float64{"US": 1}
		}
		rows := 1
		sales = append(sales, lensSalesRow("900000061", day, plan))
		if off%2 == 0 {
			sales = append(sales, lensSalesRow("900000062", day, map[string]any{"first_downloads": 2, "paid_units": 0, "refund_units": 0, "units": 2,
				"versions": map[string]float64{"2.0": 2}, "country_first_downloads": map[string]float64{"US": 1, "GB": 1}, "country_paid": map[string]float64{}, "country_proceeds_usd": map[string]float64{}}))
			rows++
		}
		index = append(index, salesIndexLine(day, "reported", rows))
		cells := map[string]float64{"impressions": 100, "search_impressions": 70, "gets": 10, "search_gets": 6, "first_time_downloads": 4, "search_first_time_downloads": 3, "product_page_views": 20}
		if off == 5 {
			cells = map[string]float64{"impressions": 100, "product_page_views": 20}
		}
		if off == 6 {
			delete(cells, "search_impressions")
		}
		analytics = append(analytics, ascFunnelLine("900000061", day, cells, nil),
			ascFunnelLine("900000062", day, map[string]float64{"impressions": 50, "search_impressions": 40, "gets": 4, "search_gets": 4, "first_time_downloads": 2, "search_first_time_downloads": 1}, nil))
	}
	sales = append(sales, lensSalesRow("900000061", growthDay(0), map[string]any{"first_downloads": 99, "paid_units": 9, "refund_units": 0, "units": 108, "final": false,
		"versions": map[string]float64{"1.1": 9}, "us_prices": map[string]float64{"plan.unlock": 14.99}, "country_first_downloads": map[string]float64{"US": 99}}))
	writeASCSeries(t, home, sales...)
	writeASCDaysIndex(t, home, index...)
	writeASCFunnelSeries(t, home, analytics...)
	writeHomeFile(t, home, growthLensChangeLogRel, strings.Join([]string{
		`{"date":"` + growthDay(10) + `","app":"product:example-plan","kind":"store_page","label":"New screenshots","detail":"six new pictures"}`,
		`{"date":"` + growthDay(16) + `","app":"900000062","kind":"ads","label":"Search campaign"}`,
		`{"date":"` + growthDay(30) + `","app":"product:example-plan","kind":"version","label":"1.1"}`,
		`{"date":"` + growthDay(9) + `","app":"product:example-nobody","kind":"store_page","label":"Ghost"}`,
		`{"date":"` + growthDay(9) + `","app":"product:example-plan","kind":"rocket","label":"Unknown kind"}`,
		`{"date":"not-a-day","app":"product:example-plan","kind":"app","label":"Bad date"}`,
		`not json`,
	}, "\n")+"\n")

	g := buildGrowthT(t, home, growthOpts())
	plan := growthApp(t, g, "product:example-plan").FunnelLens
	if plan == nil {
		t.Fatal("plan has no funnel_lens")
	}
	if plan.WindowStart != growthDay(30) || plan.WindowEnd != growthDay(1) || plan.WindowStart != g.FunnelBoard.WindowStart || plan.WindowEnd != g.FunnelBoard.WindowEnd {
		t.Fatalf("lens window %s..%s, want the funnel window %s..%s", plan.WindowStart, plan.WindowEnd, g.FunnelBoard.WindowStart, g.FunnelBoard.WindowEnd)
	}

	type key struct{ kind, label string }
	changes := map[key]GrowthLensChange{}
	for _, c := range plan.Changes {
		changes[key{c.Kind, c.Label}] = c
	}
	if len(plan.Changes) != 3 {
		t.Fatalf("changes = %+v, want version 1.1, price $14.99 and the store page, the log's duplicate version dropped", plan.Changes)
	}
	version, price, page := changes[key{"version", "1.1"}], changes[key{"price", "$14.99"}], changes[key{"store_page", "New screenshots"}]
	if version.Date != growthDay(30) || version.Source != growthLensFromSales || version.ProductID != "product:example-plan" {
		t.Fatalf("version = %+v, want 1.1 from the Sales report on its first day", version)
	}
	if price.Date != growthDay(20) || price.Detail != "from $9.99" || price.Source != growthLensFromSales {
		t.Fatalf("price = %+v, want $14.99 from $9.99 on day 20 across the day without a price", price)
	}
	if page.Date != growthDay(10) || page.Source != growthLensFromLog || page.Detail != "six new pictures" || page.Metric != "downloads" {
		t.Fatalf("store page = %+v, want the change log line", page)
	}
	if plan.Changes[0].Kind != "store_page" || plan.Changes[2].Kind != "version" {
		t.Fatalf("changes not newest first: %+v", plan.Changes)
	}
	if price.Verdict != growthLensConfounded || strings.Join(price.Overlaps, ",") != "1.1,New screenshots" {
		t.Fatalf("price overlaps %v verdict %s, want the version before and the store page after", price.Overlaps, price.Verdict)
	}
	if price.Before.Days != 14 || price.Before.Events != 14 || price.After.Days != 14 || price.After.Events != 14 || !lensNear(price.PValue, 1) || !lensNear(price.PaidPer100Before, 25) {
		t.Fatalf("price numbers %+v / %+v p %v per100 %v", price.Before, price.After, price.PValue, price.PaidPer100Before)
	}
	if !strings.HasPrefix(price.Sentence, "Price $14.99, from $9.99 (") || !strings.Contains(price.Sentence, "Other changes came in the same weeks (1.1, New screenshots)") {
		t.Fatalf("price sentence %q", price.Sentence)
	}
	if version.After.Start != growthDay(28) || version.After.End != growthDay(15) || version.Metric != "paid" {
		t.Fatalf("version after window %+v metric %s", version.After, version.Metric)
	}

	src := plan.Sources
	if src == nil || src.DaysReported != 28 || len(src.Rows) != 2 {
		t.Fatalf("sources = %+v, want 28 days (day 5 lacks the search cells, day 6 its search impressions)", src)
	}
	if s, o := src.Rows[0], src.Rows[1]; s.ID != "search" || s.Impressions != 70*28 || !lensNear(s.Gets, 6*28) || s.Downloads != 3*28 ||
		o.ID != "other" || o.Impressions != 30*28 || !lensNear(o.Gets, 4*28) || o.Downloads != 28 {
		t.Fatalf("source rows = %+v", src.Rows)
	}

	ct := plan.Countries
	if ct == nil || len(ct.Rows) != 4 {
		t.Fatalf("countries = %+v", ct)
	}
	order := []string{}
	for _, r := range ct.Rows {
		order = append(order, r.Country)
	}
	if strings.Join(order, ",") != "US,DE,FR,IT" || ct.Rows[0].Downloads != 60 || ct.Rows[0].Paid != 30 || ct.Rows[0].ProceedsUSD != 210 || ct.Rows[2].Downloads != 29 || ct.Rows[3].Downloads != 1 {
		t.Fatalf("country rows = %+v", ct.Rows)
	}
	if ct.Total.Downloads != 120 || ct.Total.Paid != 30 || ct.Total.ProceedsUSD != 210 {
		t.Fatalf("country total = %+v", ct.Total)
	}

	if len(plan.Daily) != g.SeriesDays || plan.Daily[0].Date != growthDay(g.SeriesDays-1) || plan.Daily[len(plan.Daily)-1].Date != growthDay(0) {
		t.Fatalf("daily spans %s..%s with %d days, want %d days to as-of", plan.Daily[0].Date, plan.Daily[len(plan.Daily)-1].Date, len(plan.Daily), g.SeriesDays)
	}
	for i := 1; i < len(plan.Daily); i++ {
		if plan.Daily[i].Date != growthLensShift(plan.Daily[i-1].Date, 1) {
			t.Fatalf("daily is not one row per day at %d: %s after %s", i, plan.Daily[i].Date, plan.Daily[i-1].Date)
		}
	}
	last, first := plan.Daily[len(plan.Daily)-2], plan.Daily[len(plan.Daily)-1]
	if last.Date != growthDay(1) || !lensNear(last.Downloads, 4) || !lensNear(last.Paid, 1) || !lensNear(last.Impressions, 100) || !lensNear(last.PageViews, 20) {
		t.Fatalf("daily day 1 = %+v", last)
	}
	if first.Downloads != nil || first.Paid != nil || first.Impressions != nil {
		t.Fatalf("as-of has a row that is not final yet, want nulls: %+v", first)
	}
	if early := plan.Daily[0]; early.Downloads != nil || early.Impressions != nil {
		t.Fatalf("a day before the series started must stay null: %+v", early)
	}

	ledger := growthApp(t, g, "product:example-ledger").FunnelLens
	if ledger == nil {
		t.Fatal("ledger has no funnel_lens")
	}
	if len(ledger.Changes) != 1 || ledger.Changes[0].Kind != "ads" || ledger.Changes[0].Source != growthLensFromLog || ledger.Changes[0].ProductID != "product:example-ledger" {
		t.Fatalf("ledger changes = %+v, want the ads line found by its Apple id", ledger.Changes)
	}
	for _, d := range ledger.Daily {
		if d.Date == growthDay(3) && (d.Downloads == nil || *d.Downloads != 0) {
			t.Fatalf("an odd day the report covers without a ledger row is zero, got %+v", d)
		}
	}
	if growthApp(t, g, "product:example-quiet").FunnelLens != nil {
		t.Fatal("an app with no store data must have a null funnel_lens")
	}

	all := g.FunnelBoard.Lens
	if all == nil {
		t.Fatal("funnel_board has no lens")
	}
	if all.Sources == nil || all.Sources.DaysReported != 30 || all.Sources.Rows[0].Impressions != 70*28+40*30 || !lensNear(all.Sources.Rows[1].Gets, 4*28) {
		t.Fatalf("portfolio sources = %+v", all.Sources)
	}
	if all.Countries == nil || all.Countries.Rows[0].Country != "US" || all.Countries.Rows[0].Downloads != 75 || all.Countries.Total.Downloads != 150 {
		t.Fatalf("portfolio countries = %+v", all.Countries)
	}
	if len(all.Changes) != 4 || all.Changes[0].ProductID != "product:example-plan" {
		t.Fatalf("portfolio changes = %+v, want both apps' changes newest first", all.Changes)
	}
	for _, d := range all.Daily {
		if d.Date == growthDay(2) && !lensNear(d.Downloads, 6) {
			t.Fatalf("portfolio day 2 downloads %+v, want 4 + 2", d)
		}
		if d.Date == growthDay(1) && !lensNear(d.Downloads, 4) {
			t.Fatalf("portfolio day 1 downloads %+v, want 4 + 0", d)
		}
	}
	if len(all.Checks) != 5 || len(all.Daily) != g.SeriesDays {
		t.Fatalf("portfolio checks %+v daily %d", all.Checks, len(all.Daily))
	}

	raw, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"funnel_lens":null`) || !strings.Contains(string(raw), `"lens":{"window_start"`) || strings.Contains(string(raw), `"alerts":null`) || strings.Contains(string(raw), `"overlaps":null`) {
		t.Fatal("lens JSON must use null for a missing lens and [] for empty lists")
	}
}

func TestGrowthSalesNetBuyers(t *testing.T) {
	home := t.TempDir()
	const refund = "2026-12-05"
	const start = "2026-06-24"
	writeASCSeries(t, home,
		lensSalesRow("900000061", refund, map[string]any{"first_downloads": 1, "paid_units": 1, "refund_units": 1, "iap_units": 0, "buyers_net": 0,
			"country_first_downloads": map[string]int{"US": 1}, "country_paid": map[string]int{"US": 1}, "country_buyers_net": map[string]int{"US": 0}}),
		lensSalesRow("900000062", start, map[string]any{"first_downloads": 1, "paid_units": 1, "iap_units": 1, "subscription_paid_starts": 1, "refund_units": 0, "buyers_net": 1,
			"country_paid": map[string]int{"US": 1}, "country_buyers_net": map[string]int{"US": 1}}))
	rows, err := loadGrowthASCSalesSeries(home)
	if err != nil || len(rows) != 2 {
		t.Fatalf("sales rows: %v, %v", rows, err)
	}
	series := growthLensSeries{buyersNet: map[string]float64{refund: 0, start: 1}, paid: map[string]float64{refund: 1, start: 1}, downloads: map[string]float64{refund: 1, start: 1}}
	changes := growthLensCountriesOf(rows, series, []growthLensChangeIn{{country: "US"}})
	for _, row := range rows {
		want := series.paid[row.Date] - *row.RefundUnits
		ct := growthLensCountriesFrom(rows, row.Date, row.Date)
		daily, known := changes["US"].paid[row.Date]
		rate := growthLensPaidPer100(series, GrowthLensSpan{Start: row.Date, End: row.Date})
		if !lensNear(rate, 100*want) || row.BuyersNet == nil || *row.BuyersNet != want || ct == nil || len(ct.Rows) != 1 || ct.Rows[0].Paid != want || !known || daily != want {
			t.Fatalf("%s: net %v, countries %+v, daily %v, want %v", row.Date, row.BuyersNet, ct, daily, want)
		}
	}
}

func TestGrowthMainProductBuyersApartFromOtherProducts(t *testing.T) {
	home := t.TempDir()
	registerExampleApps(t, home, map[string]string{"product:example-plan": "900000071"})
	var sales, index []string
	for off := 30; off >= 1; off-- {
		day := growthDay(off)
		bySKU := map[string]float64{"plan.pro": 1}
		countries := map[string]float64{"US": 1}
		countryBySKU := map[string]map[string]float64{"plan.pro": {"US": 1}}
		if off <= 5 {
			bySKU["plan.oneexport"] = 2
			countries["DE"] = 2
			countryBySKU["plan.oneexport"] = map[string]float64{"DE": 2}
		}
		if off == 2 {
			bySKU["plan.gift.pro"] = 1
			countries["FR"] = 1
			countryBySKU["plan.gift.pro"] = map[string]float64{"FR": 1}
		}
		total := 0.0
		for _, v := range bySKU {
			total += v
		}
		sales = append(sales, lensSalesRow("900000071", day, map[string]any{"first_downloads": 10, "units": 10, "paid_units": total, "refund_units": 0, "buyers_net": total,
			"buyers_net_by_sku": bySKU, "country_first_downloads": map[string]float64{"US": 10}, "country_paid": countries, "country_buyers_net": countries,
			"country_buyers_net_by_sku": countryBySKU}))
		index = append(index, salesIndexLine(day, "reported", 1))
	}
	writeASCSeries(t, home, sales...)
	writeASCDaysIndex(t, home, index...)

	g := buildGrowthT(t, home, growthOpts())
	app := growthApp(t, g, "product:example-plan")
	var purchases *GrowthFunnelStage
	for i := range app.Funnel {
		if app.Funnel[i].ID == "purchases" {
			purchases = &app.Funnel[i]
		}
	}
	if purchases == nil || !lensNear(purchases.Value, 30) || !strings.Contains(purchases.Note, "plan.pro only") {
		t.Fatalf("purchases = %+v, want 30 buyers of plan.pro only", purchases)
	}
	if v := growthPoint(t, app.Series["buyers_net"], growthDay(2)); v == nil || *v != 4 {
		t.Fatalf("buyers_net on day 2 = %v, want 4 over every product", v)
	}
	lens := app.FunnelLens
	if lens == nil || lens.Buyers == nil {
		t.Fatal("no buyers in the funnel lens")
	}
	b := lens.Buyers
	if len(b.MainProducts) != 1 || b.MainProducts[0] != "plan.pro" || b.Main != 30 || b.Other != 11 || b.Total != 41 || b.Days != 30 || !lensNear(b.MainPer100, 10) {
		t.Fatalf("buyers = %+v, want plan.pro 30, other 11, all 41, 10 per 100", b)
	}
	want := map[string]float64{"plan.gift.pro": 1, "plan.oneexport": 10, "plan.pro": 30}
	if len(b.Products) != 3 {
		t.Fatalf("products = %+v", b.Products)
	}
	for _, p := range b.Products {
		if p.BuyersNet != want[p.ProductID] || p.Main != (p.ProductID == "plan.pro") {
			t.Fatalf("product %+v, want %v", p, want[p.ProductID])
		}
	}
	if lens.Countries == nil || lens.Countries.Total.Paid != 30 {
		t.Fatalf("countries = %+v, want 30 paid, all in the US", lens.Countries)
	}
	for _, c := range lens.Countries.Rows {
		if c.Paid != 0 && c.Country != "US" {
			t.Fatalf("country %+v counts another product as paid", c)
		}
	}
	for _, d := range lens.Daily {
		if d.Date == growthDay(2) && !lensNear(d.Paid, 1) {
			t.Fatalf("day 2 paid = %v, want 1 for plan.pro alone", d.Paid)
		}
	}
	boardPurchases := 0.0
	for _, tr := range g.FunnelBoard.All.Transitions {
		if tr.To == "purchases" {
			boardPurchases = tr.NTo
		}
	}
	if boardPurchases != 30 {
		t.Fatalf("board purchases = %v, want 30", boardPurchases)
	}
	var out strings.Builder
	RenderGrowthText(&out, g)
	line := "  buyers: " + growthDay(30) + " to " + growthDay(1) + ", plan.pro 30 (counted as purchases, 10 per 100 new downloads); other products plan.gift.pro 1, plan.oneexport 10; all products 41\n"
	if !strings.Contains(out.String(), line) {
		t.Fatalf("text lacks %q:\n%s", line, out.String())
	}
}
