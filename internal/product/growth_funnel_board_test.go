package product

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func init() {
	ascFunnelCellSource["sessions"] = struct{ key, name, population string }{"app_sessions_standard", "App Sessions Standard", "published_session_counts"}
	ascFunnelCellSource["app_installs"] = struct{ key, name, population string }{"app_store_installation_and_deletion_standard", "App Store Installation and Deletion Standard", "published_install_counts"}
	ascFunnelCellSource["subscription_trial_starts"] = struct{ key, name, population string }{"app_store_subscription_event_report_standard", "App Store Subscription Event Report Standard", "published_subscription_trial_start_counts"}
	ascFunnelCellSource["subscription_renewals"] = struct{ key, name, population string }{"app_store_subscription_event_report_standard", "App Store Subscription Event Report Standard", "published_subscription_renewal_counts"}
}

type funnelBoardFixture struct {
	WindowDays  int         `json:"window_days"`
	WindowStart string      `json:"window_start"`
	WindowEnd   string      `json:"window_end"`
	Apps        []GrowthApp `json:"apps"`
}

func loadFunnelBoardFixture(t *testing.T) (funnelBoardFixture, *GrowthFunnelBoard) {
	t.Helper()
	raw, err := os.ReadFile("../../fixtures/product/growth-funnel-board.json")
	if err != nil {
		t.Fatal(err)
	}
	var f funnelBoardFixture
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	return f, buildGrowthFunnelBoard(f.Apps, f.WindowStart, f.WindowEnd, f.WindowDays)
}

func boardRow(t *testing.T, b *GrowthFunnelBoard, id string) GrowthFunnelBoardApp {
	t.Helper()
	for _, a := range b.Apps {
		if a.ProductID == id {
			return a
		}
	}
	t.Fatalf("%s is not on the board: %+v", id, b.Apps)
	return GrowthFunnelBoardApp{}
}

func boardTransition(t *testing.T, a GrowthFunnelBoardApp, id string) GrowthFunnelTransition {
	t.Helper()
	for _, tr := range a.Transitions {
		if tr.ID == id {
			return tr
		}
	}
	t.Fatalf("%s has no transition %s: %+v", a.ProductID, id, a.Transitions)
	return GrowthFunnelTransition{}
}

func nearPtr(v *float64, want, tol float64) bool { return v != nil && math.Abs(*v-want) <= tol }

func TestGrowthFunnelBoardReproducesTheSnapshot(t *testing.T) {
	f, b := loadFunnelBoardFixture(t)
	if b.WindowStart != f.WindowStart || b.WindowEnd != f.WindowEnd || b.WindowStart == "" {
		t.Fatalf("board window %s..%s, want the fixture's %s..%s", b.WindowStart, b.WindowEnd, f.WindowStart, f.WindowEnd)
	}
	tap, page, paid := "impressions_to_product_page_views", "product_page_views_to_first_time_downloads", "first_time_downloads_to_purchases"
	if m := b.Middle[tap]; math.Abs(m-0.0389) > 0.0001 {
		t.Fatalf("middle tap rate %.4f, want 3.89%% within rounding", m)
	}
	if m := b.Middle[page]; math.Abs(m-0.482) > 0.0005 {
		t.Fatalf("middle page to download %.4f, want 48.2%%", m)
	}

	ledger := boardRow(t, b, "product:example-ledger")
	tr := boardTransition(t, ledger, paid)
	if ledger.BiggestLeak != nil || ledger.Worth != nil || tr.Tone == growthToneBad || !tr.Judgeable ||
		!nearPtr(tr.Rate, 0.083, 0.0005) || !nearPtr(tr.PreviousRate, 0.108, 0.0005) ||
		tr.ComparisonNote != "too few to call: 42 of 505 against 62 of 575" {
		t.Fatalf("ledger paid comparison %+v, leak %+v, worth %+v", tr, ledger.BiggestLeak, ledger.Worth)
	}

	arcade := boardRow(t, b, "product:example-arcade")
	if l := arcade.BiggestLeak; l == nil || l.Kind != GrowthLeakBelowMiddle || l.TransitionID != page {
		t.Fatalf("arcade leak %+v, want the store page below the middle", l)
	}
	if tr := boardTransition(t, arcade, page); !nearPtr(tr.Rate, 0.148, 0.0005) || !nearPtr(tr.Middle, 0.482, 0.0005) {
		t.Fatalf("arcade page step %+v, want 14.8%% against 48.2%%", tr)
	}
	if w := arcade.Worth; w == nil || w.USDMonth != nil || !nearPtr(w.DownloadsMonth, 51, 0) {
		t.Fatalf("arcade worth %+v, want +51 downloads and no dollar figure", w)
	}

	listener := boardRow(t, b, "product:example-listener")
	if w := listener.Worth; w == nil || !nearPtr(w.USDMonth, 18, 0.5) || !nearPtr(w.DownloadsMonth, 27, 0) {
		t.Fatalf("listener worth %+v, want about $18 and +27 downloads", w)
	}

	if care := boardRow(t, b, "product:example-care"); care.BiggestLeak != nil || care.Worth != nil {
		t.Fatalf("care %+v: a step a few percent under the middle is inside the neutral band, not a leak", care)
	}
	if b.Apps[0].ProductID != "product:example-listener" || b.Apps[1].ProductID != "product:example-arcade" {
		t.Fatalf("ranking %s, %s, %s; want money first, then downloads", b.Apps[0].ProductID, b.Apps[1].ProductID, b.Apps[2].ProductID)
	}
	wantFew := []string{"product:example-couples", "product:example-fishing", "product:example-mileage", "product:example-paycheck", "product:example-sun"}
	if strings.Join(b.TooFew, ",") != strings.Join(wantFew, ",") {
		t.Fatalf("too_few %v, want %v", b.TooFew, wantFew)
	}
	if len(b.FreeByDesign) != 1 || b.FreeByDesign[0] != "product:example-meter" {
		t.Fatalf("free_by_design %v, want the declared free app only", b.FreeByDesign)
	}
}

func TestGrowthFunnelBoardNeverJoinsADarkStep(t *testing.T) {
	f, b := loadFunnelBoardFixture(t)
	stages := map[string]map[string]GrowthFunnelStage{}
	for _, a := range f.Apps {
		stages[a.ProductID] = map[string]GrowthFunnelStage{}
		for _, s := range a.Funnel {
			stages[a.ProductID][s.ID] = s
		}
	}
	for _, a := range b.Apps {
		for _, tr := range a.Transitions {
			for _, id := range []string{tr.From, tr.To} {
				s := stages[a.ProductID][id]
				if s.Value == nil || s.Status == GrowthBlind {
					t.Fatalf("%s transition %s joins dark step %s", a.ProductID, tr.ID, id)
				}
			}
			if tr.Rate != nil && *tr.Rate == 0 && tr.NTo != 0 {
				t.Fatalf("%s transition %s reads zero with %v arrivals", a.ProductID, tr.ID, tr.NTo)
			}
		}
	}
	ledger := stages["product:example-ledger"]
	if s := ledger["opened_app"]; s.Value != nil || s.Status != GrowthBlind {
		t.Fatalf("ledger opened_app %+v must stay dark, never zero", s)
	}
}

func TestGrowthFunnelBoardAllAppsIsOneFunnel(t *testing.T) {
	_, b := loadFunnelBoardFixture(t)
	all := b.All
	if all == nil || all.AppCount != 13 || all.Name != "All apps" {
		t.Fatalf("all = %+v, want 13 apps with data", all)
	}
	want := map[string][2]float64{
		"impressions_to_product_page_views":          {24498, 1412},
		"product_page_views_to_first_time_downloads": {1412, 688},
		"first_time_downloads_to_purchases":          {688, 49},
	}
	rates := map[string]float64{"impressions_to_product_page_views": 0.058, "product_page_views_to_first_time_downloads": 0.487, "first_time_downloads_to_purchases": 0.071}
	for id, n := range want {
		tr := boardTransition(t, *all, id)
		if tr.NFrom != n[0] || tr.NTo != n[1] || !nearPtr(tr.Rate, rates[id], 0.0006) {
			t.Fatalf("all %s = %+v, want %v -> %v at %.1f%%", id, tr, n[0], n[1], rates[id]*100)
		}
	}
}

func TestGrowthFunnelFollowsTheMoneyModelAndNamesWhatLightsEachDarkStep(t *testing.T) {
	home := t.TempDir()
	registerExampleApps(t, home, map[string]string{"product:example-app": "900000041", "product:example-plan": "900000042"})
	mapPath := filepath.Join(home, filepath.FromSlash(StoreAppsMapRel))
	if err := os.MkdirAll(filepath.Dir(mapPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mapPath, []byte(`{"apps":[{"product_id":"product:example-app","asc_app_id":"900000041","in_app_events":"none"},{"product_id":"product:example-plan","asc_app_id":"900000042"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	yes := true
	var sales, analytics []string
	for off := 40; off >= 1; off-- {
		day := growthDay(off)
		sales = append(sales, salesKindsLine("900000041", day, 10, 0, 0, 1, 5, &yes))
		analytics = append(analytics,
			ascFunnelLine("900000041", day, map[string]float64{"impressions": 100, "product_page_views": 20, "sessions": 40, "app_installs": 3}, nil),
			ascFunnelLine("900000042", day, map[string]float64{"impressions": 50, "subscription_trial_starts": 2, "subscription_renewals": 1}, nil))
	}
	writeASCSeries(t, home, sales...)
	writeASCFunnelSeries(t, home, analytics...)
	g := buildGrowthT(t, home, growthOpts())

	app := growthApp(t, g, "product:example-app")
	if app.Model != GrowthModelOneTime || len(app.Funnel) != len(growthModelSteps[GrowthModelOneTime]) {
		t.Fatalf("one-time app model %q with %d steps", app.Model, len(app.Funnel))
	}
	stage := map[string]GrowthFunnelStage{}
	for _, s := range app.Funnel {
		stage[s.ID] = s
	}
	for _, id := range []string{"activation", "paywall_views"} {
		if s := stage[id]; s.Status != GrowthBlind || s.Value != nil || s.Note != growthNoTrackingNote {
			t.Fatalf("%s = %+v, want dark with the no-tracking reason", id, s)
		}
	}
	opened := stage["opened_app"]
	if opened.Status != GrowthPartial || !opened.Sample || opened.Value == nil || !strings.Contains(opened.Note, "Installs") {
		t.Fatalf("opened_app = %+v, want Apple installs as a partial sample", opened)
	}
	if d := stage["first_time_downloads"]; d.Value == nil || *opened.Value > *d.Value {
		t.Fatalf("opened_app %v exceeds downloads %+v: sessions leaked into the step", *opened.Value, d)
	}
	if r := stage["refunds"]; r.Status == GrowthBlind && !strings.Contains(r.Note, "Sales report") {
		t.Fatalf("refunds = %+v, a dark refunds step must name the Sales report", r)
	}
	if d := stage["first_time_downloads"]; d.Previous == nil || d.WindowStart == "" {
		t.Fatalf("downloads = %+v, want a window and the window before it", d)
	}

	plan := growthApp(t, g, "product:example-plan")
	if plan.Model != GrowthModelOneTime || plan.ModelSource != growthModelUnknown {
		t.Fatalf("an app with no Sales report reads %q from %q, want the one-time steps marked unknown", plan.Model, plan.ModelSource)
	}
	if g.FunnelBoard == nil {
		t.Fatal("growth has no funnel_board")
	}
	for _, row := range g.FunnelBoard.Apps {
		for _, tr := range row.Transitions {
			if tr.From == "opened_app" || tr.To == "opened_app" {
				t.Fatalf("a sampled step joined transition %s", tr.ID)
			}
		}
	}
}

func TestGrowthFunnelSubscriptionStepsReadAppleEvents(t *testing.T) {
	home := t.TempDir()
	registerExampleApps(t, home, map[string]string{"product:example-plan": "900000043"})
	yes := true
	var sales, analytics []string
	for off := 40; off >= 1; off-- {
		day := growthDay(off)
		sales = append(sales, salesKindsLine("900000043", day, 3, 0, 0, 0, 0, &yes))
		analytics = append(analytics, ascFunnelLine("900000043", day, map[string]float64{"subscription_trial_starts": 2, "subscription_renewals": 1}, nil))
	}
	writeASCSeries(t, home, sales...)
	writeASCFunnelSeries(t, home, analytics...)
	raw := strings.ReplaceAll(sales[len(sales)-1], `"iap_units"`, `"product_types":{"IAY":1},"iap_units"`)
	writeASCSeries(t, home, append(sales[:len(sales)-1], raw)...)
	app := growthApp(t, buildGrowthT(t, home, growthOpts()), "product:example-plan")
	if app.Model != GrowthModelSubscription || app.ModelSource != growthModelFromSales {
		t.Fatalf("model %q from %q, want a subscription read from the Sales report", app.Model, app.ModelSource)
	}
	stage := map[string]GrowthFunnelStage{}
	for _, s := range app.Funnel {
		stage[s.ID] = s
	}
	if s := stage["trials"]; s.Value == nil || *s.Value != 60 || !strings.Contains(s.Note, "Subscription event report") {
		t.Fatalf("trials = %+v, want 60 from Apple's event report", s)
	}
	if s := stage["renewals"]; s.Value == nil || *s.Value != 30 {
		t.Fatalf("renewals = %+v, want 30", s)
	}
	if s := stage["first_payments"]; s.Status != GrowthBlind || !strings.Contains(s.Note, "Sales report") {
		t.Fatalf("first_payments = %+v, want dark and naming its source", s)
	}
}

func TestGrowthFunnelSubscriptionStepsReadTheSalesReport(t *testing.T) {
	home := t.TempDir()
	registerExampleApps(t, home, map[string]string{"product:example-plan": "900000044"})
	mapPath := filepath.Join(home, filepath.FromSlash(StoreAppsMapRel))
	if err := os.MkdirAll(filepath.Dir(mapPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mapPath, []byte(`{"apps":[{"product_id":"product:example-plan","asc_app_id":"900000044","in_app_events":"none"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	yes := true
	var sales, analytics []string
	for off := 40; off >= 1; off-- {
		day := growthDay(off)
		row := map[string]any{
			"date": day, "apple_identifier": "900000044", "title": "Example Plan", "final": yes,
			"units": 5, "app_units": 4, "iap_units": 1, "first_downloads": 4, "redownloads": 0, "updates": 0, "other_units": 0,
			"developer_proceeds_usd": 1, "product_types": map[string]float64{"1": 4, "IAY": 1},
			"subscription_trial_starts": 0, "subscription_paid_starts": 0, "subscription_renewals": 0,
		}
		switch off % 3 {
		case 0:
			row["subscription_trial_starts"] = 1
		case 1:
			row["subscription_paid_starts"] = 1
		default:
			row["subscription_renewals"] = 1
		}
		line, _ := json.Marshal(row)
		sales = append(sales, string(line))
		analytics = append(analytics, ascFunnelLine("900000044", day, map[string]float64{"impressions": 30, "product_page_views": 6}, nil))
	}
	writeASCSeries(t, home, sales...)
	writeASCFunnelSeries(t, home, analytics...)
	g := buildGrowthT(t, home, growthOpts())
	app := growthApp(t, g, "product:example-plan")
	if app.Model != GrowthModelSubscription {
		t.Fatalf("model %q, want a subscription", app.Model)
	}
	stage := map[string]GrowthFunnelStage{}
	for _, s := range app.Funnel {
		stage[s.ID] = s
	}
	for id, want := range map[string]float64{"trials": 10, "first_payments": 10, "renewals": 10} {
		s := stage[id]
		if s.Status != GrowthMeasured || s.Value == nil || *s.Value != want || !strings.Contains(s.Note, "Sales report (exact)") {
			t.Fatalf("%s = %+v, want %v measured from the Sales report", id, s, want)
		}
	}
	if s := stage["opened_app"]; s.Status != GrowthBlind || s.Note != growthInstallsBlindNote {
		t.Fatalf("opened_app = %+v, want dark for Apple's reason, not the no-tracking promise", s)
	}
	if s := stage["activation"]; s.Note != growthNoTrackingNote {
		t.Fatalf("activation = %+v, want the no-tracking reason", s)
	}
	var row *GrowthFunnelBoardApp
	for i := range g.FunnelBoard.Apps {
		if g.FunnelBoard.Apps[i].ProductID == "product:example-plan" {
			row = &g.FunnelBoard.Apps[i]
		}
	}
	if row == nil {
		t.Fatalf("board apps = %+v, want the plan on the board", g.FunnelBoard.Apps)
	}
	pay := boardTransition(t, *row, "first_time_downloads_to_first_payments")
	if pay.NFrom != 120 || pay.NTo != 10 {
		t.Fatalf("downloads to first payments = %+v, want 10 of 120", pay)
	}
	for _, tr := range row.Transitions {
		if tr.From == "trials" || tr.To == "trials" || tr.From == "renewals" || tr.To == "renewals" {
			t.Fatalf("transition %s uses a step that is not a share of the step before it", tr.ID)
		}
	}
}

func TestGrowthFunnelReadsTheAppFunnelBridge(t *testing.T) {
	home := t.TempDir()
	registerExampleApps(t, home, map[string]string{"product:example-free": "900000051", "product:example-quiet": "900000052"})
	dir := filepath.Join(home, "private", "metrics", "raw", "app-funnel")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var steps []string
	for off := 90; off >= 0; off-- {
		for step, n := range map[string]int{"first_open": 10, "activated": 1} {
			steps = append(steps, `{"date":"`+growthDay(off)+`","app_id":"free","asc_app_id":"900000051","step":"`+step+`","installs":`+strconv.Itoa(n)+`,"events":99}`)
		}
	}
	var cohorts []string
	var weeks []string
	for off := 90; off >= 0; off-- {
		if d, _ := parseGrowthDay(growthDay(off)); d.Weekday() == 1 {
			weeks = append(weeks, growthDay(off))
			cohorts = append(cohorts, `{"cohort_week":"`+growthDay(off)+`","app_id":"free","asc_app_id":"900000051","installs":70,"activated_7d":20,"paywall_7d":0,"purchased_30d":0,"retained_d1":30,"retained_d7":12,"retained_d30":5,"complete":false}`)
		}
	}
	cohort := strings.Join(cohorts, "\n")
	capture := `{"state":"ok","apps":[{"app_id":"free","asc_app_id":"900000051","model":"free"},{"app_id":"quiet","asc_app_id":"900000052","model":"mixed","events_enabled":false}]}`
	for name, body := range map[string]string{"daily-app-steps.jsonl": strings.Join(steps, "\n") + "\n", "cohorts.jsonl": cohort + "\n", "capture.json": capture} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	g := buildGrowthT(t, home, growthOpts())
	free := growthApp(t, g, "product:example-free")
	if free.Model != GrowthModelFree || free.ModelSource != growthModelFromAppFunnel {
		t.Fatalf("model %q from %q, want free from the app-funnel registry", free.Model, free.ModelSource)
	}
	stage := map[string]GrowthFunnelStage{}
	for _, s := range free.Funnel {
		stage[s.ID] = s
	}
	if s := stage["opened_app"]; s.Value == nil || *s.Value != 300 || s.Sample || s.Status != GrowthMeasured {
		t.Fatalf("opened_app = %+v, want 300 first opens counted by app-funnel", s)
	}
	if s := stage["activation"]; s.Value == nil || *s.Value != 30 || !strings.Contains(s.Note, "app-funnel") {
		t.Fatalf("activation = %+v, want 30 installs from app-funnel", s)
	}
	want := 0.0
	asOf := growthDayStr(growthOpts().AsOf)
	for _, w := range weeks {
		d, _ := parseGrowthDay(w)
		if w >= stage["opened_app"].WindowStart && w <= stage["opened_app"].WindowEnd && growthDayStr(d.AddDate(0, 0, 13)) <= asOf {
			want += 12
		}
	}
	if s := stage["came_back_d7"]; want == 0 || s.Value == nil || *s.Value != want {
		t.Fatalf("came_back_d7 = %+v, want %v from cohorts whose day 7 has passed", s, want)
	}
	quiet := growthApp(t, g, "product:example-quiet")
	if quiet.Model != GrowthModelOneTime || quiet.ModelSource != growthModelFromAppFunnel {
		t.Fatalf("a mixed app that sold no plan reads %q from %q, want one-time steps from the registry", quiet.Model, quiet.ModelSource)
	}
	for _, s := range quiet.Funnel {
		if (s.ID == "activation" || s.ID == "paywall_views") && (s.Note == growthNoTrackingNote || !strings.Contains(s.Note, "app-funnel")) {
			t.Fatalf("%s note %q: an app not sending events yet must say what lights it, not claim a no-tracking promise", s.ID, s.Note)
		}
	}
	if g.FunnelBoard == nil || g.FunnelBoard.WindowStart == "" {
		t.Fatalf("funnel_board = %+v, want a dated board", g.FunnelBoard)
	}
	capture = strings.Replace(capture, `"model":"free"`, `"model":"free","events_enabled":true`, 1)
	if err := os.WriteFile(filepath.Join(dir, "capture.json"), []byte(capture), 0o644); err != nil {
		t.Fatal(err)
	}
	g = buildGrowthT(t, home, growthOpts())
	returns := g.FunnelBoard.CameBack
	if len(returns) != 1 || len(returns[free.ProductID]) != 3 {
		t.Fatalf("enabled apps = %+v", returns)
	}
	for _, row := range returns[free.ProductID] {
		if row.Status != "too few" || row.Opened != nil || row.MainAction != nil {
			t.Fatalf("weekly activity leaked into return days: %+v", row)
		}
	}
}

func TestGrowthPaidDropEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, paidStep                               string
		buyers, visitors, priorBuyers, priorVisitors float64
		fell                                         bool
		note                                         string
	}{
		{"sparse", "purchases", 1, 54, 3, 68, false, "too few to call: 1 of 54 against 3 of 68"},
		{"two-sided threshold", "purchases", 0, 30, 4, 30, false, "too few to call: 0 of 30 against 4 of 30"},
		{"zero buyers", "purchases", 0, 100, 10, 100, true, ""},
		{"modest drop", "first_payments", 30, 450, 53, 528, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := GrowthApp{ProductID: "example", Name: "Example", Funnel: []GrowthFunnelStage{
				{ID: "impressions", Status: GrowthMeasured, Value: growthPtr(1000)},
				{ID: "first_time_downloads", Status: GrowthMeasured, Value: &tc.visitors, Previous: &tc.priorVisitors},
				{ID: tc.paidStep, Status: GrowthMeasured, Value: &tc.buyers, Previous: &tc.priorBuyers},
			}}
			b := buildGrowthFunnelBoard([]GrowthApp{app}, "", "", 28)
			row := boardRow(t, b, app.ProductID)
			paid := boardTransition(t, row, growthTransitionID("first_time_downloads", tc.paidStep))
			if !paid.Judgeable {
				t.Fatalf("missed eligible paid step %+v", paid)
			}
			if tc.fell {
				if row.BiggestLeak == nil || row.BiggestLeak.Kind != GrowthLeakFell || row.BiggestLeak.TransitionID != paid.ID || paid.Tone != growthToneBad {
					t.Fatalf("want a paid fall, got leak %+v, step %+v", row.BiggestLeak, paid)
				}
			} else if row.BiggestLeak != nil || row.Worth != nil || paid.Tone == growthToneBad {
				t.Fatalf("inconclusive paid step reported as a leak: %+v", row)
			}
			if tc.note != "" {
				var output strings.Builder
				RenderGrowthText(&output, Growth{FunnelBoard: b})
				if !strings.Contains(output.String(), tc.note) {
					t.Fatalf("missing comparison in text: %s", output.String())
				}
				body, err := json.Marshal(paid)
				if err != nil || !strings.Contains(string(body), tc.note) {
					t.Fatalf("want %q in %s, err %v", tc.note, body, err)
				}
			}
		})
	}
}

func TestGrowthFisherThreshold(t *testing.T) {
	if growthFisherBelowTenth(0, 9, 1, 1) {
		t.Fatal("p exactly 1/10 must be inconclusive")
	}
	if !growthFisherBelowTenth(0, 10, 1, 1) {
		t.Fatal("p exactly 1/11 must qualify")
	}
	if growthFisherBelowTenth(0, 100, 12, 10) || growthFisherBelowTenth(0.5, 100, 10, 100) {
		t.Fatal("non-binomial counts cannot support a paid fall")
	}
}

func TestGrowthReturnDays(t *testing.T) {
	for _, model := range []string{GrowthModelOneTime, GrowthModelSubscription, GrowthModelFree} {
		enabled := true
		g := &growthGroup{funnelApp: &appFunnelApp{Model: model, EventsEnabled: &enabled}, daily: map[string]map[string]float64{}}
		c := growthCtx{opts: growthOpts()}
		c.opts.WindowDays = 30
		add := func(day, offset, n, opens, actions int) {
			for name, value := range map[string]int{"installs": n, "open": opens, "action": actions} {
				key := appFunnelMetricPrefix + "return_d" + strconv.Itoa(day) + "_" + name
				if g.daily[key] == nil {
					g.daily[key] = map[string]float64{}
				}
				g.daily[key][growthDay(offset)] = float64(value)
			}
		}
		add(1, 2, 29, 10, 5)
		add(1, 1, 100, 90, 80)
		add(7, 8, 18, 4, 1)
		add(7, 10, 12, 3, 0)
		add(7, 38, 100, 90, 80)
		add(28, 29, 31, 0, 0)
		stages := c.funnel(g, GrowthProfile{})
		if len(stages) < 6 || stages[4].ID != "activation" || stages[5].ID != "came_back" {
			t.Fatalf("%s stages = %+v", model, stages)
		}
		raw, err := json.Marshal(stages[5])
		if err != nil {
			t.Fatal(err)
		}
		var stage struct {
			Returns []map[string]any `json:"returns"`
		}
		if err = json.Unmarshal(raw, &stage); err != nil {
			t.Fatal(err)
		}
		r := stage.Returns
		if len(r) != 3 || r[0]["status"] != "too few" || r[0]["opened"] != nil || r[0]["installs"] != nil || r[1]["day"] != 7.0 || r[1]["installs"] != 30.0 || r[1]["opened"] != 7.0 || r[1]["main_action"] != 1.0 || r[2]["main_action"] != 0.0 {
			t.Fatalf("return counts = %s", raw)
		}
		g.noEventsByDesign = true
		for _, s := range c.funnel(g, GrowthProfile{}) {
			if s.ID == "came_back" {
				t.Fatal("no-tracking app has a return stage")
			}
		}
	}
}
