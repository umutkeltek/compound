package product

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGrowthReadingKeywordsAmongVersions(t *testing.T) {
	s := lensSeriesFor("2026-12-01")
	s.sellsNothing = false
	day := "2026-10-22"
	lensDays(s.downloads, day, 14, 1, 19)
	lensDays(s.downloads, day, -2, -15, 17)
	s.downloads[growthLensShift(day, -1)] += 9
	s.downloads[growthLensShift(day, 2)] += 10
	all := []growthLensChangeIn{lensChange(day, "store_card", "New keywords")}
	for i, version := range []string{"1.8.8", "1.8.9", "1.8.10", "1.8.11", "1.8.12", "1.9.0"} {
		all = append(all, lensChange(growthLensShift(day, i), "version", version))
	}
	got := growthLensEvaluate("example", all[0], all, 0, s)
	if got.Before.Events != 275 || got.After.Events != 248 || got.Verdict != growthLensNoChange || len(got.Overlaps) != 0 {
		t.Fatalf("keywords among versions: %+v", got)
	}
}

func TestGrowthReadingAdsAndCountries(t *testing.T) {
	day := "2026-11-30"
	s := lensSeriesFor("2026-12-20")
	lensDays(s.downloads, day, 14, -14, 15)
	all := []growthLensChangeIn{lensChange(day, "ads", "A"), lensChange(day, "ads", "B"), lensChange(day, "ads", "C"), lensChange("2026-11-29", "store_card", "Keywords")}
	for i := 0; i < 3; i++ {
		got := growthLensEvaluate("example", all[i], all, i, s)
		if len(got.Overlaps) != 3 || got.Verdict != growthLensConfounded {
			t.Fatalf("ads: %+v", got)
		}
	}
	all[0].country = "AA"
	all[1].country = "BB"
	all[2].country = "AA"
	got := growthLensEvaluate("example", all[0], all, 0, s)
	if len(got.Overlaps) != 2 || containsString(got.Overlaps, "B") {
		t.Fatalf("countries: %+v", got)
	}
}

func TestGrowthReadingVersionAndPrice(t *testing.T) {
	s := lensSeriesFor("2026-12-20")
	s.sellsNothing = false
	lensDays(s.paid, "2026-11-30", 14, -20, 2)
	all := []growthLensChangeIn{lensChange("2026-11-30", "version", "2.0"), lensChange("2026-11-28", "price", "Price")}
	got := growthLensEvaluate("example", all[0], all, 0, s)
	if got.Verdict != growthLensConfounded || len(got.Overlaps) != 1 {
		t.Fatalf("version: %+v", got)
	}
}

func TestGrowthReadingLimitsMatchTries(t *testing.T) {
	cases := []struct {
		before             float64
		up, down, rise, fa int
	}{
		{230, 276, 188, 20, 18}, {20, 36, 8, 80, 60}, {5, 15, -1, 200, -1}, {6, 17, -1, 183, -1},
		{9.5, 23, 2, 130, 80}, {16.5, 31, 5, 94, 69}, {29, 48, 15, 66, 48}, {12.5, 25, 3, 108, 75},
		{100, 131, 73, 31, 27}, {1000, 1091, 913, 9, 9},
	}
	for _, c := range cases {
		got := growthLensReadableCountOf(c.before, true)
		if !got.Readable || *got.RiseTo != c.up || *got.RisePct != c.rise {
			t.Fatalf("%v rise: %+v", c.before, got)
		}
		if c.down < 0 {
			if got.FallTo != nil || got.FallPct != nil {
				t.Fatalf("%v fall: %+v", c.before, got)
			}
		} else if got.FallTo == nil || *got.FallTo != c.down || *got.FallPct != c.fa {
			t.Fatalf("%v fall: %+v", c.before, got)
		}
	}
	for _, before := range []float64{0, 1.5, 2.5, 4.5} {
		if got := growthLensReadableCountOf(before, true); got.Readable || got.RiseTo != nil {
			t.Fatalf("%v: %+v", before, got)
		}
	}
}

func TestGrowthReadableSentence(t *testing.T) {
	var daily []GrowthLensDay
	for i := 0; i < 40; i++ {
		day := growthLensShift("2026-11-01", i)
		daily = append(daily, GrowthLensDay{Date: day, Downloads: growthPtr(0), Paid: growthPtr(0)})
	}
	window := daily[len(daily)-31 : len(daily)-3]
	for i := range window {
		*window[i].Downloads = 16
		*window[i].Paid = 1
	}
	*window[0].Downloads += 12
	*window[0].Paid += 12
	for _, d := range daily[len(daily)-3:] {
		*d.Downloads = 900
	}
	daily = append(daily, GrowthLensDay{Date: "2026-12-11"})
	got := growthLensReadableFrom(daily)
	want := "A two-week reading can show downloads only if they rise 20% or fall 18%, and sales only if they rise 80% or fall 60%."
	if got.Sentence != want || got.WindowStart != "2026-11-10" || got.WindowEnd != "2026-12-07" || got.Downloads.Per14Days != 230 || got.Sales.Per14Days != 20 {
		t.Fatalf("%+v %+v %+v", got, got.Downloads, got.Sales)
	}
	for i := range window {
		*window[i].Paid = 0
	}
	if got := growthLensReadableFrom(daily); got.Sentence != "A two-week reading can show downloads only if they rise 20% or fall 18%; sales are too few to read in two weeks, so they are scored by the month." {
		t.Fatal(got.Sentence)
	}
	for i := range window {
		*window[i].Downloads = 0
	}
	if got := growthLensReadableFrom(daily); got.Sentence != "Too few downloads for a two-week reading: this app is scored by the month." {
		t.Fatal(got.Sentence)
	}
	window[5].Paid = nil
	if got := growthLensReadableFrom(daily); got.Sales != nil {
		t.Fatalf("missing sales day: %+v", got.Sales)
	}
	gap := append(append([]GrowthLensDay{}, daily[:20]...), daily[21:]...)
	if got := growthLensReadableFrom(gap); got.WindowStart != "" || got.Downloads != nil {
		t.Fatalf("gap: %+v", got)
	}
	if got := growthLensReadableFrom(daily[:30]); got.WindowStart != "" || got.Sentence == "" {
		t.Fatalf("short: %+v", got)
	}
}

func TestGrowthKnownByKeepsOnlyAvailableCaptures(t *testing.T) {
	home := t.TempDir()
	const app = "product:example-plan"
	const id = "900000091"
	const day = "2026-08-11"
	registerExampleApps(t, home, map[string]string{app: id})
	writeHomeFile(t, home, StoreAppsMapRel, `[{"asc_app_id":"900000091","product":"product:example-plan"}]`)
	writeASCSeries(t, home, lensSalesRow(id, day, map[string]any{"first_downloads": 4, "paid_units": 2}), lensSalesRow(id, "2026-08-10", map[string]any{"first_downloads": 100}))
	writeASCDaysIndex(t, home, `{"date":"2026-08-11","fetched_on":"2026-08-11","status":"reported","final":true,"series_rows":1}`, `{"date":"2026-08-10","fetched_on":"2026-11-30","status":"reported","final":true,"series_rows":1}`)
	sub := func(collected, paying string) {
		writeHomeFile(t, home, growthLensSalesRawRel+"/"+collected+"/subscription-"+day+".tsv", lensSubsTSV("Example\t"+id+"\tPlan\t"+paying+"\t0\t0\t0\t0\t1"))
	}
	sub("2026-11-30", "1")
	opts := growthOpts()
	opts.AsOf = mustDay(day)
	lens := func() *GrowthFunnelLens {
		t.Helper()
		got := growthApp(t, buildGrowthT(t, home, opts), app).FunnelLens
		if got == nil {
			t.Fatal("missing lens despite a known sales file")
		}
		return got
	}
	if sub := lens().Subscriptions; sub == nil || !lensNear(sub.Paying, 1) {
		t.Fatalf("as-of alone: %+v", sub)
	}
	opts.KnownBy = mustDay(day)
	filtered := lens()
	if sub := filtered.Subscriptions; sub != nil && sub.Paying != nil {
		t.Fatalf("future subscriber: %+v", sub)
	}
	for _, d := range filtered.Daily {
		if d.Date == "2026-08-10" && d.Downloads != nil {
			t.Fatalf("future sales file: %+v", d)
		}
		if d.Date == day && !lensNear(d.Downloads, 4) {
			t.Fatalf("eligible sales file: %+v", d)
		}
	}
	sub(day, "2")
	if sub := lens().Subscriptions; sub == nil || !lensNear(sub.Paying, 2) {
		t.Fatalf("earlier copy lost: %+v", sub)
	}
}

func TestGrowthKnownByRevisedIndexAndFolder(t *testing.T) {
	cutoff := growthCutoff("2026-08-11")
	index := []ascSalesDayIndexRow{{Date: "2026-08-09", FetchedOn: "2026-08-10", Status: "no_sales"}, {Date: "2026-08-09", FetchedOn: "2026-11-30", Status: "reported"}}
	rows, days := cutoff.sales([]growthSalesRow{{Date: "2026-08-09"}}, index)
	if len(rows) != 0 || len(days) != 0 {
		t.Fatal("a backfilled day became an observed zero", rows, days)
	}
	home := t.TempDir()
	path := filepath.Join("2026-11-30", "report.tsv")
	writeHomeFile(t, home, path, "example")
	old := mustDay("2026-08-01")
	if err := os.Chtimes(filepath.Join(home, path), old, old); err != nil {
		t.Fatal(err)
	}
	if cutoff.reportFile(filepath.Join(home, path)) {
		t.Fatal("old file time overrode its collection folder")
	}
	if cutoff.includes("2026-08-11T23:00:00-04:00") {
		t.Fatal("late UTC collection")
	}
}

func TestGrowthKnownByAnalyticsAndLog(t *testing.T) {
	home := t.TempDir()
	const id = "900000091"
	const day = "2026-08-11"
	const cutoff = growthCutoff(day)
	line := ascFunnelLine(id, day, map[string]float64{"impressions": 50}, nil)
	writeASCFunnelSeries(t, home, strings.Replace(line, "{", `{"pulled_at":"2026-08-11",`, 1), strings.Replace(line, "{", `{"pulled_at":"2026-11-30",`, 1))
	points, err := loadGrowthASCFunnelSeries(home, cutoff)
	if err != nil || len(points) != 2 {
		t.Fatal(points, err)
	}
	cells, err := loadGrowthLensCells(home, cutoff)
	if err != nil || !lensNear(cells[id][day].impressions, 50) {
		t.Fatal(cells, err)
	}
	writeHomeFile(t, home, growthLensChangeLogRel, `{"app":"example","date":"2026-08-01","kind":"store_card","label":"A","recorded_at":"2026-08-11"}
{"app":"example","date":"2026-08-01","kind":"listing","label":"D","recorded_at":"2026-08-11"}
{"app":"example","date":"2026-08-01","kind":"ads","label":"B","recorded_at":"2026-11-30"}
{"app":"example","date":"2026-08-01","kind":"ads","label":"C"}`)
	g := newGrowthGroup(0)
	stamp := mustDay("2026-11-30")
	if err := os.Chtimes(filepath.Join(home, growthLensChangeLogRel), stamp, stamp); err != nil {
		t.Fatal(err)
	}
	changes, err := loadGrowthLensChangeLog(home, nil, func(string) *growthGroup { return g }, cutoff)
	if err != nil || len(changes[g]) != 1 || changes[g][0].kind != "store_card" {
		t.Fatal(changes, err)
	}
}
