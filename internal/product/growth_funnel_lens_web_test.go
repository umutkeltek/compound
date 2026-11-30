package product

import (
	"encoding/json"
	"strings"
	"testing"
)

func init() {
	engagement := struct{ key, name string }{"app_store_discovery_and_engagement_standard", "App Store Discovery and Engagement Standard"}
	for i, prefix := range growthLensSourcePrefixes {
		for j, suffix := range growthLensSplitSuffixes {
			key, name := engagement.key, engagement.name
			if j == 2 {
				key, name = "app_downloads_standard", "App Downloads Standard"
			}
			ascFunnelCellSource[prefix+"_"+suffix] = struct{ key, name, population string }{key, name, growthLensSplitContract(i, j, nil).Population}
		}
	}
}

func lensSplitLine(appID, date string, observed map[string]float64, missing []string, edit func(map[string]any)) string {
	row := map[string]any{"schema_version": ascFunnelRowSchemaV2, "asc_app_id": appID, "date": date}
	evidence, sources := map[string]any{}, map[string]any{}
	source := func(cell string) struct{ key, name, population string } {
		src := ascFunnelCellSource[cell]
		sources[src.key] = map[string]any{
			"report_id": "report-synthetic", "report_name": src.name, "instance_id": "instance-" + date,
			"processing_date": date, "granularity": "DAILY", "segment_inventory_complete": true,
			"expected_segment_ids": []string{"segment-1"},
			"segments":             []map[string]any{{"id": "segment-1", "sha256": strings.Repeat("c", 64), "byte_count": 10}},
		}
		return src
	}
	for cell, v := range observed {
		src := source(cell)
		row[cell] = v
		evidence[cell] = map[string]any{"status": "observed", "reason": nil, "population": src.population, "source_report_key": src.key, "matched_rows": 1}
	}
	for _, cell := range missing {
		src := source(cell)
		row[cell] = nil
		evidence[cell] = map[string]any{"status": "unknown", "reason": "missing_metric", "population": src.population, "source_report_key": src.key, "matched_rows": 0}
	}
	row["metric_evidence"], row["source_reports"] = evidence, sources
	if edit != nil {
		edit(row)
	}
	line, _ := json.Marshal(row)
	return string(line)
}

func lensSplitCells() (map[string]float64, []string) {
	return map[string]float64{
		"impressions": 100, "product_page_views": 20, "first_time_downloads": 8, "gets": 10, "search_gets": 6,
		"search_impressions": 60, "browse_impressions": 30, "web_referrer_impressions": 6, "app_referrer_impressions": 4,
		"search_page_views": 10, "browse_page_views": 5, "web_referrer_page_views": 3, "app_referrer_page_views": 2,
		"search_first_time_downloads": 4, "browse_first_time_downloads": 1, "web_referrer_first_time_downloads": 2, "other_source_first_time_downloads": 1,
	}, []string{"other_source_impressions", "other_source_page_views", "app_referrer_first_time_downloads"}
}

func lensGSC(id, product, metric, day string, v float64, site string) Signal {
	return Signal{ID: id, ProductID: product, MetricName: metric, After: v, Window: "snapshot " + day, ObservedAt: day + "T00:00:00Z",
		EvidenceRefs: []string{"gsc:search_analytics:" + day + ":" + site, "gsc:site:" + site}}
}

func TestGrowthFunnelLensSourceSplitAndWeb(t *testing.T) {
	home := t.TempDir()
	var extra []Signal
	for off := 40; off >= 1; off-- {
		site := "sc-domain:example.org"
		if off%2 == 0 {
			site = "https://Example.org/"
		}
		extra = append(extra, lensGSC("sig_gc"+growthDay(off), "product:example-plan", "gsc_clicks", growthDay(off), 3, site),
			lensGSC("sig_gi"+growthDay(off), "product:example-plan", "gsc_impressions", growthDay(off), 50, site))
	}
	registerExampleApps(t, home, map[string]string{"product:example-plan": "900000081", "product:example-ledger": "900000082", "product:example-quiet": "900000083", "product:example-solo": "900000084"}, extra...)
	var sales, index, analytics []string
	for off := 40; off >= 1; off-- {
		day := growthDay(off)
		sales = append(sales, lensSalesRow("900000081", day, map[string]any{"first_downloads": 8, "paid_units": 1, "refund_units": 0, "units": 9}),
			lensSalesRow("900000082", day, map[string]any{"first_downloads": 2, "paid_units": 0, "refund_units": 0, "units": 2}),
			lensSalesRow("900000083", day, map[string]any{"first_downloads": 1, "paid_units": 0, "refund_units": 0, "units": 1}),
			lensSalesRow("900000084", day, map[string]any{"first_downloads": 1, "paid_units": 0, "refund_units": 0, "units": 1}))
		index = append(index, salesIndexLine(day, "reported", 4))
		analytics = append(analytics, lensSplitLine("900000084", day, map[string]float64{"impressions": 5, "product_page_views": 1, "first_time_downloads": 1, "gets": 1, "search_gets": 1,
			"search_impressions": 5, "search_first_time_downloads": 1}, nil, nil))
		observed, missing := lensSplitCells()
		if off == 6 {
			missing = append(missing, "search_page_views")
			delete(observed, "search_page_views")
			observed["browse_page_views"] = 15
		}
		analytics = append(analytics, lensSplitLine("900000081", day, observed, missing, nil))
		ledger := map[string]float64{"impressions": 10, "product_page_views": 2, "first_time_downloads": 2, "gets": 1, "search_gets": 1,
			"search_impressions": 7, "search_first_time_downloads": 2}
		if off%2 == 0 {
			ledger = map[string]float64{"impressions": 10, "product_page_views": 2, "first_time_downloads": 2, "gets": 1, "search_gets": 1,
				"search_impressions": 7, "browse_impressions": 3, "search_page_views": 2, "web_referrer_first_time_downloads": 2}
			parts := []string{"other_source_impressions", "web_referrer_impressions", "app_referrer_impressions",
				"browse_page_views", "web_referrer_page_views", "app_referrer_page_views", "other_source_page_views",
				"search_first_time_downloads", "browse_first_time_downloads", "app_referrer_first_time_downloads", "other_source_first_time_downloads"}
			if off == 4 {
				delete(ledger, "gets")
				delete(ledger, "search_gets")
				parts = append(parts, "gets", "search_gets")
			}
			analytics = append(analytics, lensSplitLine("900000082", day, ledger, parts, nil))
		} else {
			analytics = append(analytics, lensSplitLine("900000082", day, ledger, nil, nil))
		}
	}
	writeASCSeries(t, home, sales...)
	writeASCDaysIndex(t, home, index...)
	writeASCFunnelSeries(t, home, analytics...)
	var ga4 []string
	for off := 40; off >= 1; off-- {
		ga4 = append(ga4, `{"property":"900","label":"example-plan","date":"`+growthDay(off)+`","pulled_at":"2026-11-01T00:00:00Z","sessions":99}`,
			`{"property":"900","label":"example-plan","date":"`+growthDay(off)+`","pulled_at":"2026-11-02T00:00:00Z","sessions":7}`,
			`{"property":"901","label":"example-planner","date":"`+growthDay(off)+`","pulled_at":"2026-11-02T00:00:00Z","sessions":1000}`)
	}
	ga4 = append(ga4, `{"property":"900","label":"example-plan","date":"`+growthDay(2)+`","pulled_at":"2026-10-01T00:00:00Z","sessions":5000}`, `not json`,
		`{"property":"900","label":"example-plan","date":"bad","sessions":5}`, `{"property":"900","label":"example-plan","date":"`+growthDay(3)+`","pulled_at":"2026-12-01T00:00:00Z","sessions":-1}`)
	writeHomeFile(t, home, growthLensGA4Rel, strings.Join(ga4, "\n")+"\n")

	g := buildGrowthT(t, home, growthOpts())
	plan := growthApp(t, g, "product:example-plan").FunnelLens
	if plan == nil || plan.Sources == nil {
		t.Fatalf("plan lens %+v, want sources", plan)
	}
	src := plan.Sources
	if src.DaysReported != 30 || len(src.Rows) != 5 {
		t.Fatalf("sources = %+v, want all 30 days split; day 6 lacks search page views in a complete report, which is zero", src)
	}
	want := []struct {
		id                     string
		impressions, views, dl float64
		gets                   float64
		hasGets                bool
	}{{"search", 60, 10, 4, 6, true}, {"browse", 30, 5, 1, 0, false}, {"web", 6, 3, 2, 0, false}, {"apps", 4, 2, 0, 0, false}, {"other", 0, 0, 1, 0, false}}
	for i, w := range want {
		r := src.Rows[i]
		views, dl, imp := w.views*30, w.dl*30, w.impressions*30
		if w.id == "search" {
			views = 10 * 29
		}
		if w.id == "browse" {
			views = 5*29 + 15
		}
		if r.ID != w.id || r.Impressions != imp || !lensNear(r.PageViews, views) || r.Downloads != dl {
			t.Fatalf("row %d = %+v (page views %v), want %s %v/%v/%v", i, r, *r.PageViews, w.id, imp, views, dl)
		}
		if w.hasGets != (r.Gets != nil) || (w.hasGets && !lensNear(r.Gets, w.gets*30)) {
			t.Fatalf("row %s gets %v, want search gets only", r.ID, r.Gets)
		}
	}

	ledger := growthApp(t, g, "product:example-ledger").FunnelLens
	ls := ledger.Sources
	if ls == nil || ls.DaysReported != 15 || len(ls.Rows) != 3 || ls.Rows[0].ID != "search" || ls.Rows[1].ID != "browse" || ls.Rows[2].ID != "web" {
		t.Fatalf("ledger sources = %+v, want the split over its 15 split days, sources with no numbers left out", ls)
	}
	if ls.Rows[0].Impressions != 7*15 || !lensNear(ls.Rows[0].PageViews, 2*15) || ls.Rows[0].Downloads != 0 || ls.Rows[0].Gets != nil || ls.Rows[2].Downloads != 2*15 {
		t.Fatalf("ledger rows = %+v, want search gets unknown: one split day has no Get taps published", ls.Rows)
	}
	solo := growthApp(t, g, "product:example-solo").FunnelLens.Sources
	if solo == nil || len(solo.Rows) != 2 || solo.Rows[1].ID != "other" || solo.DaysReported != 30 || solo.Rows[0].PageViews != nil {
		t.Fatalf("solo sources = %+v, want v1 search and other: no day has the split", solo)
	}

	all := g.FunnelBoard.Lens
	if all.Sources == nil || len(all.Sources.Rows) != 2 || all.Sources.Rows[0].ID != "search" || all.Sources.DaysReported != 30 || all.Sources.Rows[0].Impressions != 60*30+7*15+5*30 {
		t.Fatalf("portfolio sources = %+v, want the v1 shape for every app when one app has no split", all.Sources)
	}
	twoApps := growthLensSourcesSum([]*GrowthFunnelLens{plan, ledger})
	if twoApps == nil || len(twoApps.Rows) != 5 || twoApps.DaysReported != 30 || twoApps.Rows[0].Impressions != 60*30+7*15 || twoApps.Rows[0].Gets != nil || twoApps.Rows[4].ID != "other" {
		t.Fatalf("split apps summed = %+v, want the split shape, search gets unknown because one app does not know them", twoApps)
	}

	web := plan.Web
	if web == nil {
		t.Fatal("plan has no web funnel")
	}
	if strings.Join(web.Sites, ",") != "example.org" || web.WindowStart != plan.WindowStart || web.WindowEnd != plan.WindowEnd {
		t.Fatalf("web = %+v, want one site named plainly over the funnel window", web)
	}
	if !lensNear(web.GoogleClicks, 90) || !lensNear(web.GoogleImpressions, 1500) || !lensNear(web.SiteVisits, 30*7) {
		t.Fatalf("web google %v/%v visits %v, want 30 days x 3 clicks, 50 impressions and the newest pull's 7 visits", *web.GoogleClicks, *web.GoogleImpressions, *web.SiteVisits)
	}
	if !lensNear(web.StorePageViewsFromWeb, 3*30) || !lensNear(web.DownloadsFromWeb, 2*30) || web.DaysReported != 30 || web.Note != "" {
		t.Fatalf("web store numbers = %+v", web)
	}
	lw := ledger.Web
	if lw == nil || len(lw.Sites) != 0 || lw.GoogleClicks != nil || lw.SiteVisits != nil || !lensNear(lw.DownloadsFromWeb, 30) || !lensNear(lw.StorePageViewsFromWeb, 0) || lw.DaysReported != 15 {
		t.Fatalf("ledger web = %+v, want only the App Store web numbers of its 15 split days", lw)
	}
	if lw.Note != "No Search Console site is linked to this app. No site-visit numbers for this app's site." {
		t.Fatalf("ledger web note %q", lw.Note)
	}
	if quiet := growthApp(t, g, "product:example-quiet").FunnelLens; quiet == nil || quiet.Web != nil || quiet.Sources != nil {
		t.Fatalf("quiet lens = %+v, want no web funnel and no sources", quiet)
	}
	aw := all.Web
	if aw == nil || strings.Join(aw.Sites, ",") != "example.org" || !lensNear(aw.GoogleClicks, 90) || !lensNear(aw.DownloadsFromWeb, 2*30+30) || !lensNear(aw.SiteVisits, 210) || aw.Note != "" || aw.DaysReported != 30 {
		t.Fatalf("portfolio web = %+v", aw)
	}
	raw, _ := json.Marshal(g)
	if !strings.Contains(string(raw), `"web":null`) || !strings.Contains(string(raw), `"page_views":null`) || strings.Contains(string(raw), `"sites":null`) {
		t.Fatal("web must be null when nothing is known, v1 rows carry page_views null, sites is never null")
	}
}

func TestGrowthLensSplitNeedsEveryPartOfTheSameReport(t *testing.T) {
	split := func(observed map[string]float64, missing []string, edit func(map[string]any)) *growthLensSplit {
		var r growthLensFunnelRow
		if err := json.Unmarshal([]byte(lensSplitLine("900000081", "2026-11-01", observed, missing, edit)), &r); err != nil {
			t.Fatal(err)
		}
		return growthLensSplitOf(&r)
	}
	evidence := func(cell, key string, v any) func(map[string]any) {
		return func(r map[string]any) { r["metric_evidence"].(map[string]any)[cell].(map[string]any)[key] = v }
	}
	observed, missing := lensSplitCells()
	got := split(observed, missing, nil)
	if got == nil || got.cells[0] != [3]float64{60, 10, 4} || got.cells[3] != [3]float64{4, 2, 0} || got.cells[4] != [3]float64{0, 0, 1} || !lensNear(got.searchGets, 6) {
		t.Fatalf("split = %+v", got)
	}
	if got := split(observed, missing, func(r map[string]any) { delete(r["metric_evidence"].(map[string]any), "search_gets") }); got == nil || got.searchGets != nil {
		t.Fatalf("search gets not known = %+v, want the split with unknown search gets", got)
	}
	cases := map[string]func(map[string]any){
		"an unknown part":                   evidence("browse_impressions", "status", "unknown"),
		"a part missing for another reason": evidence("other_source_impressions", "reason", "incomplete_snapshot"),
		"a part from another report":        evidence("other_source_impressions", "source_report_key", "app_store_discovery_and_engagement_detailed"),
		"a part with another population":    evidence("app_referrer_first_time_downloads", "population", "published_first_time_download_counts"),
		"a missing part with a value":       func(r map[string]any) { r["other_source_page_views"] = 0 },
		"a total that is not observed":      evidence("product_page_views", "status", "unknown"),
	}
	for name, edit := range cases {
		if got := split(observed, missing, edit); got != nil {
			t.Fatalf("%s gave a split %+v", name, got)
		}
	}
	more := map[string]float64{}
	for k, v := range observed {
		more[k] = v
	}
	more["browse_impressions"] = 31
	if got := split(more, missing, nil); got != nil {
		t.Fatalf("parts that do not add up to the total gave %+v", got)
	}
	if got := split(observed, append(append([]string{}, missing...), "web_referrer_impressions"), func(r map[string]any) { delete(r, "web_referrer_impressions") }); got != nil {
		t.Fatalf("a part both observed and missing gave %+v", got)
	}
}

func TestGrowthLensSplitRowsKeepOnlySourcesWithNumbers(t *testing.T) {
	rows := growthLensSplitRows([5][3]float64{{1, 0, 0}, {0, 0, 0}, {0, 2, 0}, {0, 0, 0}, {0, 0, 3}}, growthPtr(0))
	ids := []string{}
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	if strings.Join(ids, ",") != "search,web,other" || rows[1].Gets != nil || !lensNear(rows[0].Gets, 0) {
		t.Fatalf("rows %+v, want search, web and other in order, gets on search only", rows)
	}
	if got := growthLensSplitRows([5][3]float64{}, nil); got == nil || len(got) != 0 {
		t.Fatalf("no numbers = %#v, want an empty list", got)
	}
}

func TestGrowthLensGA4MatchesBySlugOrNamedProperty(t *testing.T) {
	c := growthCtx{world: &growthWorld{lens: growthLensInputs{ga4: map[string]*growthLensGA4Property{
		"900": {labels: map[string]bool{"example-plan": true}},
		"901": {labels: map[string]bool{"example-plan-site": true}},
		"902": {labels: map[string]bool{"other": true}},
		"903": {labels: map[string]bool{"Example-Plan": true}},
	}}}}
	g := newGrowthGroup(0)
	if got := c.lensGA4(g, "product:example-plan"); len(got) != 1 || got[0] != c.world.lens.ga4["900"] {
		t.Fatalf("by slug = %v, want only the property labelled exactly example-plan", got)
	}
	g.claims["ga4_property"] = "properties/902"
	g.claims["website"] = "901"
	if got := c.lensGA4(g, "product:example-plan"); len(got) != 2 || got[1] != c.world.lens.ga4["902"] {
		t.Fatalf("with a ga4 fact = %v, want the slug property and the one the fact names", got)
	}
	if got := c.lensGA4(newGrowthGroup(1), "product:nobody"); len(got) != 0 {
		t.Fatalf("no slug and no fact = %v, want none: never guess", got)
	}
}

func lensSubsTSV(rows ...string) string {
	return "App Name\tApp Apple ID\tSubscription Name\tActive Standard Price Subscriptions\tActive Free Trial Introductory Offer Subscriptions\tActive Pay Up Front Introductory Offer Subscriptions\tActive Pay As You Go Introductory Offer Subscriptions\tFree Trial Promotional Offer Subscriptions\tSubscribers\n" +
		strings.Join(rows, "\n") + "\n"
}

func lensEventsTSV(rows ...string) string {
	return "Event Date\tEvent\tApp Name\tApp Apple ID\tSubscription Name\tQuantity\tPaid Service Days Recovered\n" + strings.Join(rows, "\n") + "\n"
}

func TestGrowthFunnelLensSubscriptions(t *testing.T) {
	home := t.TempDir()
	registerExampleApps(t, home, map[string]string{"product:example-plan": "900000091", "product:example-trial": "900000092", "product:example-free": "900000093"})
	var sales, index []string
	for off := 40; off >= 1; off-- {
		day := growthDay(off)
		for _, id := range []string{"900000091", "900000092", "900000093"} {
			sales = append(sales, lensSalesRow(id, day, map[string]any{"first_downloads": 1, "paid_units": 0, "refund_units": 0, "units": 1}))
		}
		index = append(index, salesIndexLine(day, "reported", 3))
	}
	writeASCSeries(t, home, sales...)
	writeASCDaysIndex(t, home, index...)
	file := func(run, name, body string) {
		writeHomeFile(t, home, growthLensSalesRawRel+"/"+run+"/"+name, body)
	}
	d := growthDay
	file(d(9), "subscription-"+d(10)+".tsv", lensSubsTSV("Example\t900000091\tPlan Monthly\t2\t1\t0\t0\t5\t9", "Example\t900000091\tPlan Yearly\t1\t0\t1\t1\t0\t9", "Other\t900000099\tX\t50\t50\t0\t0\t0\t0"))
	file(d(8), "subscription-"+d(9)+".tsv", lensSubsTSV("Example\t900000091\tPlan Monthly\t2\t0\t0\t0\t0\t9"))
	file(d(1), "subscription-"+d(9)+".tsv", lensSubsTSV("Example\t900000091\tPlan Monthly\t3\t0\t0\t0\t0\t9", "Example\t900000092\tTrial Monthly\t0\t1\t0\t0\t0\t1"))
	file(d(7), "subscription-"+d(8)+".tsv", lensSubsTSV("Example\t900000091\tPlan Monthly\tmany\t0\t0\t0\t0\t9"))
	file(d(6), "subscription-"+d(7)+".tsv", lensSubsTSV())
	file(d(5), "subscription-"+d(6)+".no-data.json", `{"available": false}`)
	file(d(4), "subscription-"+d(5)+".tsv", "App Name\tApp Apple ID\tActive Standard Price Subscriptions\nExample\t900000091\t4\n")
	file(d(-1), "subscription-"+d(-1)+".tsv", lensSubsTSV("Example\t900000091\tPlan Monthly\t9\t9\t0\t0\t0\t9"))
	file(d(2), "subscription-event-"+d(3)+".tsv", lensEventsTSV(
		d(3)+"\tStart Introductory Offer\tExample\t900000091\tPlan Monthly\t2\t ",
		d(3)+"\tPaid Subscription from Introductory Offer\tExample\t900000091\tPlan Monthly\t1\t ",
		d(3)+"\tSubscribe\tExample\t900000091\tPlan Monthly\t \t ",
		d(3)+"\tRenew\tExample\t900000091\tPlan Monthly\t3\t ",
		d(3)+"\tRenewal from Billing Retry\tExample\t900000091\tPlan Monthly\t1\t ",
		d(3)+"\tCancel\tExample\t900000091\tPlan Monthly\t1\t ",
		d(3)+"\tRefund\tExample\t900000091\tPlan Monthly\t1\t ",
		d(3)+"\tReactivate\tExample\t900000091\tPlan Monthly\t1\t ",
		d(3)+"\tCanceled from Billing Retry\tExample\t900000091\tPlan Monthly\t4\t ",
		d(3)+"\tStart Introductory Price\tExample\t900000091\tPlan Monthly\t4\t ",
		d(3)+"\tRenew\tExample\t900000091\tPlan Monthly\tbad\t ",
		d(3)+"\tRenew\tOther\t900000099\tX\t7\t "))
	file(d(40), "subscription-event-"+d(45)+".tsv", lensEventsTSV(d(45)+"\tRenew\tExample\t900000091\tPlan Monthly\t1\t "))
	file(d(2), "subscription-event-"+d(4)+".no-data.json", `{"available": false}`)

	g := buildGrowthT(t, home, growthOpts())
	plan := growthApp(t, g, "product:example-plan").FunnelLens.Subscriptions
	if plan == nil {
		t.Fatal("plan has no subscriptions")
	}
	dates := []string{}
	for _, day := range plan.Daily {
		dates = append(dates, day.Date)
	}
	if strings.Join(dates, ",") != strings.Join([]string{d(10), d(9), d(8), d(7), d(5)}, ",") {
		t.Fatalf("daily dates %v, want each report day up to as-of once, oldest first, the no-data day left out", dates)
	}
	day10, day9, day8, day7, day5 := plan.Daily[0], plan.Daily[1], plan.Daily[2], plan.Daily[3], plan.Daily[4]
	if !lensNear(day10.Paying, 5) || !lensNear(day10.Trials, 1) {
		t.Fatalf("day 10 = %+v, want 2+1+1+1 paying (standard and paid offers, not promotional) and 1 trial", day10)
	}
	if !lensNear(day9.Paying, 3) || !lensNear(day9.Trials, 0) {
		t.Fatalf("day 9 = %+v, want the newest run folder's copy", day9)
	}
	if day8.Paying != nil || !lensNear(day8.Trials, 0) {
		t.Fatalf("day 8 = %+v, want unknown paying from a cell that is not a number", day8)
	}
	if !lensNear(day7.Paying, 0) || !lensNear(day7.Trials, 0) {
		t.Fatalf("day 7 = %+v, want zero: the report exists and does not list the app", day7)
	}
	if day5.Paying != nil || day5.Trials != nil || plan.Date != d(5) || plan.Paying != nil {
		t.Fatalf("day 5 = %+v plan %+v, want unknown when the report lacks the columns", day5, plan)
	}
	ev := plan.Events
	if ev == nil || ev.WindowStart != growthApp(t, g, "product:example-plan").FunnelLens.WindowStart || ev.TrialStarts != 2 || ev.TrialConverted != 1 || ev.PaidStarts != 1 ||
		ev.Renewals != 4 || ev.Cancels != 1 || ev.Refunds != 1 || ev.CameBack != 1 || plan.EventsWhyNot != "" {
		t.Fatalf("events = %+v, want the documented names counted by quantity, unknown names and bad quantities left out, the old day outside the window", ev)
	}
	trial := growthApp(t, g, "product:example-trial").FunnelLens.Subscriptions
	if trial == nil || trial.Events != nil || trial.EventsWhyNot != "Apple's subscription event report has no rows for these days yet." || len(trial.Daily) != 5 || !lensNear(trial.Daily[1].Trials, 1) || !lensNear(trial.Daily[0].Trials, 0) {
		t.Fatalf("trial app = %+v", trial)
	}
	if free := growthApp(t, g, "product:example-free").FunnelLens; free == nil || free.Subscriptions != nil {
		t.Fatalf("an app no subscription report names must have null subscriptions: %+v", free)
	}
	if g.FunnelBoard.Lens.Subscriptions != nil {
		t.Fatal("funnel_board.lens.subscriptions must be null")
	}
	none := growthLensSubscriptionsFor(growthLensSubsInputs{states: map[string]growthLensSubsState{d(3): {payingKnown: true, trialsKnown: true, apps: map[string]*growthLensSubsCount{"900000091": {paying: 1}}}}}, []string{"900000091"}, d(0), d(30), d(1))
	if none == nil || none.Events != nil || none.EventsWhyNot != "Apple's subscription event report has not been fetched for these days." || !lensNear(none.Paying, 1) {
		t.Fatalf("no event files = %+v", none)
	}
}

func lensRatingsDoc(appID, day string, checked, failed []string, fronts []map[string]any) string {
	b, _ := json.Marshal(map[string]any{"schema_version": growthLensRatingsSchema, "date": day, "asc_app_id": appID, "rating_count": 1, "average_rating": 4,
		"storefronts_checked": checked, "storefronts_failed": failed, "by_storefront": fronts})
	return string(b)
}

func TestGrowthLensRatingChanges(t *testing.T) {
	home := t.TempDir()
	registerExampleApps(t, home, map[string]string{"product:example-plan": "900000101", "product:example-ledger": "900000102"})
	var sales, index []string
	for off := 60; off >= 1; off-- {
		day := growthDay(off)
		us := 2.0
		if off <= 20 {
			us = 6
		}
		sales = append(sales, lensCountrySales("900000101", day, map[string][3]float64{"US": {us, 1, 5}, "GB": {1, 0, 0}}, nil),
			lensCountrySales("900000102", day, map[string][3]float64{"US": {1, 0, 0}}, nil))
		index = append(index, salesIndexLine(day, "reported", 2))
	}
	writeASCSeries(t, home, sales...)
	writeASCDaysIndex(t, home, index...)
	writeHomeFile(t, home, growthLensChangeLogRel, `{"date":"`+growthDay(20)+`","app":"product:example-ledger","kind":"store_page","label":"New pictures"}`+"\n")
	checked := []string{"US", "GB", "FR"}
	f := func(day int, failed []string, fronts ...map[string]any) {
		lensRatingsFile(t, home, "900000101", growthDay(day), lensRatingsDoc("900000101", growthDay(day), checked, failed, fronts))
	}
	us := func(avg float64, n int) map[string]any {
		return map[string]any{"country": "US", "average": avg, "count": n}
	}
	f(52, []string{"FR"}, us(4.62, 10))
	f(50, nil, us(4.64, 10), map[string]any{"country": "GB", "average": 5, "count": 1}, map[string]any{"country": "FR", "average": 3, "count": 1}, map[string]any{"country": "DE", "average": 4, "count": 2})
	f(21, nil, us(4.64, 10), map[string]any{"country": "GB", "average": 5, "count": 1})
	f(20, nil, us(4.66, 11), map[string]any{"country": "GB", "average": 4.96, "count": 2})
	f(19, nil, us(4.71, 12), map[string]any{"country": "GB", "average": 4.5, "count": 2})
	f(-1, nil, us(1, 99))

	g := buildGrowthT(t, home, growthOpts())
	plan := growthApp(t, g, "product:example-plan").FunnelLens
	var ratings []GrowthLensChange
	for _, c := range plan.Changes {
		if c.Kind == "rating" {
			ratings = append(ratings, c)
		} else if c.Country != "" {
			t.Fatalf("non-rating change %+v carries a country", c)
		}
	}
	labels := []string{}
	for _, c := range ratings {
		labels = append(labels, c.Date+" "+c.Label+" "+c.Detail)
	}
	wantLabels := []string{growthDay(19) + " 4.5 ★ in GB from 5.0", growthDay(20) + " 4.7 ★ in US from 4.6", growthDay(50) + " 5.0 ★ in GB first rating"}
	if strings.Join(labels, "|") != strings.Join(wantLabels, "|") {
		t.Fatalf("rating changes %v, want %v: FR failed the day before, DE was not checked, GB 4.96 still shows 5.0, the day past as-of is left out", labels, wantLabels)
	}
	usChange := ratings[1]
	if usChange.Country != "US" || usChange.Source != "ratings" || usChange.Metric != "downloads" || usChange.SettleDays != 0 || usChange.WindowDays != 14 || usChange.ProductID != "product:example-plan" {
		t.Fatalf("US change = %+v", usChange)
	}
	if usChange.Before.Events != 28 || usChange.After.Events != 84 || usChange.After.Start != growthDay(20) {
		t.Fatalf("US windows %+v / %+v, want US downloads only (2 then 6 a day), settle 0", usChange.Before, usChange.After)
	}
	if !lensNear(usChange.PaidPer100Before, 50) || !lensNear(usChange.PaidPer100After, 100.0/6) {
		t.Fatalf("US paid per 100 %v/%v, want the US paid over US downloads", *usChange.PaidPer100Before, *usChange.PaidPer100After)
	}
	if usChange.Verdict != growthLensConfounded || strings.Join(usChange.Overlaps, ",") != "4.5 ★ in GB" {
		t.Fatalf("US verdict %s overlaps %v, want confounded by the same app's GB change only, not the other app's store page", usChange.Verdict, usChange.Overlaps)
	}
	if !strings.HasPrefix(usChange.Sentence, "Rating 4.7 ★ in US, from 4.6 (") || !strings.Contains(usChange.Sentence, "6.0 downloads in US a day in the 14 days after, 2.0 in the 14 days before.") {
		t.Fatalf("US sentence %q", usChange.Sentence)
	}
	gbFirst := ratings[2]
	if gbFirst.Verdict != growthLensNoChange || gbFirst.Before.Days != 10 || gbFirst.Before.Events != 10 || gbFirst.After.Events != 14 || len(gbFirst.Overlaps) != 0 {
		t.Fatalf("GB first rating = %+v, want GB downloads judged alone", gbFirst)
	}
	if !strings.Contains(gbFirst.Sentence, "Too few") && !strings.HasSuffix(gbFirst.Sentence, "No clear change.") {
		t.Fatalf("GB sentence %q", gbFirst.Sentence)
	}
	for _, c := range growthApp(t, g, "product:example-ledger").FunnelLens.Changes {
		if c.Verdict == growthLensConfounded {
			t.Fatalf("the other app's change %+v must not be confounded by this app's rating", c)
		}
	}
	count := 0
	for _, c := range g.FunnelBoard.Lens.Changes {
		if c.Kind == "rating" {
			count++
		}
	}
	if count != 3 {
		t.Fatalf("portfolio has %d rating changes, want 3", count)
	}
	raw, _ := json.Marshal(g.FunnelBoard.Lens.Changes)
	if !strings.Contains(string(raw), `"country":"US"`) || !strings.Contains(string(raw), `"country":""`) {
		t.Fatalf("changes JSON must carry country on every change: %s", raw)
	}
}

func TestGrowthLensRatingChangesNeedAKnownDayBefore(t *testing.T) {
	avg := func(v float64) *float64 { return &v }
	files := map[string]map[string]growthLensRatingFile{"900000111": {
		"2026-11-01": {fronts: map[string]growthLensRatingFront{"US": {count: 3, average: avg(4.04)}, "CA": {count: 0}}},
		"2026-11-02": {fronts: map[string]growthLensRatingFront{"US": {count: 3, average: avg(4.05)}, "CA": {count: 1, average: nil}, "JP": {count: 1, average: avg(5)}}},
		"2026-11-03": {fronts: map[string]growthLensRatingFront{"US": {count: 4, average: avg(4.149)}, "CA": {count: 2, average: avg(3)}}},
		"2026-11-04": {fronts: map[string]growthLensRatingFront{"US": {count: 9, average: avg(2)}}},
	}}
	got := growthLensRatingChanges(files, []string{"900000111"}, "2026-11-03")
	labels := []string{}
	for _, c := range got {
		labels = append(labels, c.date+" "+c.label+" "+c.detail)
	}
	if strings.Join(labels, "|") != "2026-11-02 4.1 ★ in US from 4.0" {
		t.Fatalf("changes %v, want US 4.04 to 4.05 only: CA has no average on its first rated day and 3.0 the next day is not a first rating, JP has no day before, 4.149 still shows 4.1", labels)
	}
}

func TestGrowthLensGoogleCountsEachDayOnceFromTheRawFile(t *testing.T) {
	home := t.TempDir()
	lines := []string{
		`{"site":"sc-domain:example.org","date":"2026-11-10","pulled_at":"2026-11-12T06:00:00Z","clicks":4,"impressions":100}`,
		`{"site":"sc-domain:example.org","date":"2026-11-10","pulled_at":"2026-11-14T06:00:00Z","clicks":6,"impressions":140}`,
		`{"site":"sc-domain:example.org","date":"2026-11-10","pulled_at":"2026-11-13T06:00:00Z","clicks":5,"impressions":120}`,
		`{"site":"https://Example.org/","date":"2026-11-11","pulled_at":"2026-11-14T06:00:00Z","clicks":2,"impressions":30}`,
		`{"site":"sc-domain:example.org","date":"2026-11-12","pulled_at":"2026-11-14T06:00:00Z","clicks":-1,"impressions":30}`,
		`{"site":"sc-domain:other.org","date":"2026-11-10","pulled_at":"2026-11-14T06:00:00Z","clicks":50,"impressions":900}`,
		`not json`,
	}
	writeHomeFile(t, home, growthLensGSCRel, strings.Join(lines, "\n")+"\n")
	gsc, err := loadGrowthLensGSC(home)
	if err != nil {
		t.Fatal(err)
	}
	days := gsc["example.org"]
	if len(days) != 2 || days["2026-11-10"].clicks != 6 || days["2026-11-10"].impressions != 140 || days["2026-11-11"].clicks != 2 {
		t.Fatalf("example.org days = %+v, want the newest pull of each day, sites named plainly, bad rows skipped", days)
	}
	c := growthCtx{world: &growthWorld{lens: growthLensInputs{gsc: gsc}}}
	g := newGrowthGroup(0)
	g.webSites = map[string]bool{"example.org": true}
	g.daily["gsc_clicks"] = map[string]float64{"2026-11-10": 1}
	g.daily["gsc_impressions"] = map[string]float64{"2026-11-10": 1}
	w := c.lensWeb(g, GrowthApp{ProductID: "product:example-plan"}, nil, "2026-11-01", "2026-11-30")
	if w == nil || !lensNear(w.GoogleClicks, 8) || !lensNear(w.GoogleImpressions, 170) {
		t.Fatalf("web = %+v, want the raw file's 6+2 clicks and 140+30 impressions, not the ledger copy", w)
	}
	g2 := newGrowthGroup(1)
	g2.webSites = map[string]bool{"example.net": true}
	g2.daily["gsc_clicks"] = map[string]float64{"2026-11-10": 3}
	g2.daily["gsc_impressions"] = map[string]float64{"2026-11-10": 40}
	if w := c.lensWeb(g2, GrowthApp{ProductID: "product:example-net"}, nil, "2026-11-01", "2026-11-30"); w == nil || !lensNear(w.GoogleClicks, 3) {
		t.Fatalf("a site the raw file lacks = %+v, want the ledger copy", w)
	}
}
