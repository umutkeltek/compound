package product

import (
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var growthLensChangeLogRel = filepath.Join("private", "metrics", "raw", "app-changes", "changes.jsonl")

const (
	growthLensWindow       = 14
	growthLensMinAfterDays = 7
	growthLensMinEvents    = 10
	growthLensAlpha        = 0.05
	growthLensAlertAlpha   = 0.01
	growthLensRecentDays   = 7
	growthLensBaseDays     = 28
	growthLensMinBaseDays  = 21
	growthLensStoppedDays  = 3
	growthLensStoppedRate  = 2
)

const (
	growthLensUp         = "up"
	growthLensDown       = "down"
	growthLensNoChange   = "no_detectable_change"
	growthLensTooFew     = "too_few_events"
	growthLensTooEarly   = "too_early"
	growthLensConfounded = "confounded"
)

const (
	growthLensFromSales = "sales_report"
	growthLensFromLog   = "change_log"
	growthLensHigh      = "high"
	growthLensWatch     = "watch"
)

var growthLensSettle = map[string]int{"price": 0, "ads": 0, "app": 0, "version": 2, "store_page": 2, "store_card": 2}

var growthLensKindMetric = map[string]string{"version": "paid", "price": "paid", "app": "paid", "store_page": "downloads", "store_card": "downloads", "ads": "downloads", "rating": "downloads"}

var growthLensKindWords = map[string]string{"store_page": "Store page", "store_card": "Store card", "ads": "Ads", "app": "App change"}

var growthLensCheckIDs = []string{"downloads", "paid", "refunds", "views", "stopped"}

var growthLensAppleIDRE = regexp.MustCompile(`^\d+$`)

type GrowthFunnelLens struct {
	WindowStart   string                   `json:"window_start"`
	WindowEnd     string                   `json:"window_end"`
	Sources       *GrowthLensSources       `json:"sources"`
	Countries     *GrowthLensCountries     `json:"countries"`
	Changes       []GrowthLensChange       `json:"changes"`
	Alerts        []GrowthLensAlert        `json:"alerts"`
	Checks        []GrowthLensCheck        `json:"checks"`
	Daily         []GrowthLensDay          `json:"daily"`
	Runs          []GrowthLensRun          `json:"runs"`
	Ads           *GrowthLensAds           `json:"ads"`
	Ratings       *GrowthLensRatings       `json:"ratings"`
	Web           *GrowthLensWeb           `json:"web"`
	Subscriptions *GrowthLensSubscriptions `json:"subscriptions"`
	Readable      *GrowthLensReadable      `json:"readable"`
	Buyers        *GrowthLensBuyers        `json:"buyers"`
}

type GrowthLensBuyers struct {
	MainProducts   []string            `json:"main_products"`
	Main           float64             `json:"main"`
	Other          float64             `json:"other"`
	Total          float64             `json:"total"`
	FirstDownloads float64             `json:"first_downloads"`
	MainPer100     *float64            `json:"main_per_100"`
	Products       []GrowthLensProduct `json:"products"`
	Days           int                 `json:"days"`
}

type GrowthLensProduct struct {
	ProductID string  `json:"product_id"`
	BuyersNet float64 `json:"buyers_net"`
	Main      bool    `json:"main"`
}

func growthLensBuyersFrom(rows []growthSalesRow, from, to string) *GrowthLensBuyers {
	out := &GrowthLensBuyers{MainProducts: []string{}, Products: []GrowthLensProduct{}}
	main, by, days := map[string]bool{}, map[string]float64{}, map[string]bool{}
	for _, r := range rows {
		if r.Date < from || r.Date > to || r.MainProduct == "" {
			continue
		}
		days[r.Date] = true
		main[r.MainProduct] = true
		out.Main += *r.MainBuyersNet
		out.Other += *r.OtherBuyersNet
		out.Total += *r.BuyersNet
		if r.FirstDownloads != nil {
			out.FirstDownloads += *r.FirstDownloads
		}
		for sku, v := range r.BuyersNetBySKU {
			by[sku] += v
		}
	}
	if len(main) == 0 {
		return nil
	}
	out.MainProducts = growthSortedKeys(main)
	out.Main, out.Other, out.Total, out.FirstDownloads = growthRound(out.Main), growthRound(out.Other), growthRound(out.Total), growthRound(out.FirstDownloads)
	out.Days = len(days)
	if out.FirstDownloads > 0 {
		v := growthLensRound(100*out.Main/out.FirstDownloads, 1)
		out.MainPer100 = &v
	}
	for _, sku := range growthSortedKeys(by) {
		out.Products = append(out.Products, GrowthLensProduct{ProductID: sku, BuyersNet: growthRound(by[sku]), Main: main[sku]})
	}
	return out
}

type GrowthLensSources struct {
	DaysReported int                   `json:"days_reported"`
	Rows         []GrowthLensSourceRow `json:"rows"`
	days         map[string]bool
	split        bool
	v1Rows       []GrowthLensSourceRow
	v1Days       map[string]bool
	searchGets   *float64
}

type GrowthLensSourceRow struct {
	ID          string   `json:"id"`
	Impressions float64  `json:"impressions"`
	Gets        *float64 `json:"gets"`
	Downloads   float64  `json:"downloads"`
	PageViews   *float64 `json:"page_views"`
}

type GrowthLensCountries struct {
	Rows  []GrowthLensCountry    `json:"rows"`
	Total GrowthLensCountryTotal `json:"total"`
}

type GrowthLensCountry struct {
	Country     string  `json:"country"`
	Downloads   float64 `json:"downloads"`
	Paid        float64 `json:"paid"`
	ProceedsUSD float64 `json:"proceeds_usd"`
}

type GrowthLensCountryTotal struct {
	Downloads   float64 `json:"downloads"`
	Paid        float64 `json:"paid"`
	ProceedsUSD float64 `json:"proceeds_usd"`
}

type GrowthLensSpan struct {
	Start  string  `json:"start"`
	End    string  `json:"end"`
	Days   int     `json:"days"`
	Events float64 `json:"events"`
	PerDay float64 `json:"per_day"`
}

type GrowthLensChange struct {
	ProductID        string         `json:"product_id"`
	Date             string         `json:"date"`
	Kind             string         `json:"kind"`
	Label            string         `json:"label"`
	Detail           string         `json:"detail"`
	Source           string         `json:"source"`
	Metric           string         `json:"metric"`
	SettleDays       int            `json:"settle_days"`
	WindowDays       int            `json:"window_days"`
	Before           GrowthLensSpan `json:"before"`
	After            GrowthLensSpan `json:"after"`
	PaidPer100Before *float64       `json:"paid_per_100_before"`
	PaidPer100After  *float64       `json:"paid_per_100_after"`
	PValue           *float64       `json:"p_value"`
	Verdict          string         `json:"verdict"`
	ReadyOn          string         `json:"ready_on"`
	Overlaps         []string       `json:"overlaps"`
	Sentence         string         `json:"sentence"`
	Country          string         `json:"country"`
}

type GrowthLensAlert struct {
	ProductID string   `json:"product_id"`
	Kind      string   `json:"kind"`
	Severity  string   `json:"severity"`
	Date      string   `json:"date"`
	Observed  float64  `json:"observed"`
	Expected  float64  `json:"expected"`
	PValue    *float64 `json:"p_value"`
	Sentence  string   `json:"sentence"`
}

type GrowthLensCheck struct {
	ID     string `json:"id"`
	Ran    bool   `json:"ran"`
	WhyNot string `json:"why_not"`
}

type GrowthLensDay struct {
	Date        string   `json:"date"`
	Impressions *float64 `json:"impressions"`
	PageViews   *float64 `json:"page_views"`
	Downloads   *float64 `json:"downloads"`
	Paid        *float64 `json:"paid"`
}

type growthLensCells struct {
	impressions, searchImpressions, gets, searchGets, downloads, searchDownloads, pageViews *float64
	split                                                                                   *growthLensSplit
}

type growthLensChangeIn struct {
	date, kind, label, detail, source, country string
}

type growthLensInputs struct {
	cells   map[string]map[string]growthLensCells
	log     map[*growthGroup][]growthLensChangeIn
	ratings map[string]map[string]growthLensRatingFile
	ga4     map[string]*growthLensGA4Property
	gsc     map[string]map[string]growthLensGSCDay
	subs    growthLensSubsInputs
}

type growthLensFunnelRow struct {
	ascFunnelSeriesRow
	growthLensSplitRow
	Gets                     *float64 `json:"gets"`
	SearchImpressions        *float64 `json:"search_impressions"`
	SearchGets               *float64 `json:"search_gets"`
	SearchFirstTimeDownloads *float64 `json:"search_first_time_downloads"`
}

type growthLensLogLine struct {
	RecordedAt string `json:"recorded_at"`
	Date       string `json:"date"`
	App        string `json:"app"`
	Kind       string `json:"kind"`
	Label      string `json:"label"`
	Detail     string `json:"detail"`
}

type growthLensSeries struct {
	downloads, paid, buyersNet, refunds, impressions, pageViews map[string]float64
	end, asOf                                                   string
	sellsNothing                                                bool
	byCountry                                                   map[string]growthLensCountrySeries
}

type growthLensRecent struct {
	end                  string
	recent, base         float64
	recentDays, baseDays int
}

func loadGrowthLensInputs(homePath string, ids map[string]map[*growthGroup]bool, lookup func(string) *growthGroup, cutoff growthCutoff) (growthLensInputs, error) {
	cells, err := loadGrowthLensCells(homePath, cutoff)
	if err != nil {
		return growthLensInputs{}, err
	}
	log, err := loadGrowthLensChangeLog(homePath, ids, lookup, cutoff)
	if err != nil {
		return growthLensInputs{}, err
	}
	ratings, err := loadGrowthLensRatings(homePath, cutoff)
	if err != nil {
		return growthLensInputs{}, err
	}
	ga4, err := loadGrowthLensGA4(homePath, cutoff)
	if err != nil {
		return growthLensInputs{}, err
	}
	gsc, err := loadGrowthLensGSC(homePath, cutoff)
	if err != nil {
		return growthLensInputs{}, err
	}
	subs, err := loadGrowthLensSubs(homePath, cutoff)
	if err != nil {
		return growthLensInputs{}, err
	}
	return growthLensInputs{cells: cells, log: log, ratings: ratings, ga4: ga4, gsc: gsc, subs: subs}, nil
}

func growthLensCellContract(cell string, row *growthLensFunnelRow) (ascFunnelMetricContract, bool) {
	engagement := func(population string, v *float64) ascFunnelMetricContract {
		return ascFunnelMetricContract{Population: population, ReportBase: "app_store_discovery_and_engagement", ReportName: "App Store Discovery and Engagement", Value: func(ascFunnelSeriesRow) *float64 { return v }}
	}
	switch cell {
	case "gets":
		return engagement("published_get_tap_counts", row.Gets), true
	case "search_impressions":
		return engagement("published_search_impression_counts", row.SearchImpressions), true
	case "search_gets":
		return engagement("published_search_get_tap_counts", row.SearchGets), true
	case "search_first_time_downloads":
		return ascFunnelMetricContract{Population: "published_search_first_time_download_counts", ReportBase: "app_downloads", ReportName: "App Downloads", Value: func(ascFunnelSeriesRow) *float64 { return row.SearchFirstTimeDownloads }}, true
	}
	contract, err := ascFunnelMetric(cell)
	return contract, err == nil
}

func loadGrowthLensCells(homePath string, cutoff growthCutoff) (map[string]map[string]growthLensCells, error) {
	var rows []growthLensFunnelRow
	count := map[string]int{}
	err := readJSONL(filepath.Join(homePath, growthASCFunnelSeriesRel), func(line []byte) error {
		var r growthLensFunnelRow
		if json.Unmarshal(line, &r) != nil || !cutoff.includes(r.PulledAt) {
			return nil
		}
		r.ASCAppID, r.Date = strings.TrimSpace(r.ASCAppID), strings.TrimSpace(r.Date)
		if _, ok := parseGrowthDay(r.Date); !ok || r.ASCAppID == "" {
			return nil
		}
		count[r.ASCAppID+"|"+r.Date]++
		rows = append(rows, r)
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]growthLensCells{}
	for i := range rows {
		r := &rows[i]
		if count[r.ASCAppID+"|"+r.Date] != 1 {
			continue
		}
		observed := func(cell string) *float64 {
			contract, ok := growthLensCellContract(cell, r)
			if !ok {
				return nil
			}
			v, err := ascFunnelObservedValue(r.ascFunnelSeriesRow, cell, contract)
			if err != nil {
				return nil
			}
			return &v
		}
		if out[r.ASCAppID] == nil {
			out[r.ASCAppID] = map[string]growthLensCells{}
		}
		out[r.ASCAppID][r.Date] = growthLensCells{
			impressions: observed("impressions"), searchImpressions: observed("search_impressions"),
			gets: observed("gets"), searchGets: observed("search_gets"),
			downloads: observed("first_time_downloads"), searchDownloads: observed("search_first_time_downloads"),
			pageViews: observed("product_page_views"), split: growthLensSplitOf(r),
		}
	}
	return out, nil
}

func loadGrowthLensChangeLog(homePath string, ids map[string]map[*growthGroup]bool, lookup func(string) *growthGroup, cutoff growthCutoff) (map[*growthGroup][]growthLensChangeIn, error) {
	out := map[*growthGroup][]growthLensChangeIn{}
	logPath := filepath.Join(homePath, growthLensChangeLogRel)
	available := cutoff.fileAvailable(logPath)
	err := readJSONL(logPath, func(line []byte) error {
		var l growthLensLogLine
		if json.Unmarshal(line, &l) != nil || !(cutoff.includes(l.RecordedAt) || l.RecordedAt == "" && available) {
			return nil
		}
		date, app, kind, label := strings.TrimSpace(l.Date), strings.TrimSpace(l.App), strings.TrimSpace(l.Kind), strings.TrimSpace(l.Label)
		if _, ok := parseGrowthDay(date); !ok || app == "" || label == "" {
			return nil
		}
		if _, ok := growthLensSettle[kind]; !ok {
			return nil
		}
		var g *growthGroup
		if growthLensAppleIDRE.MatchString(app) {
			if len(ids[app]) == 1 {
				for only := range ids[app] {
					g = only
				}
			}
		} else if lookup != nil {
			g = lookup(app)
		}
		if g == nil {
			return nil
		}
		out[g] = append(out[g], growthLensChangeIn{date: date, kind: kind, label: label, detail: strings.TrimSpace(l.Detail), source: growthLensFromLog})
		return nil
	})
	return out, err
}

func (c growthCtx) funnelLens(g *growthGroup, app GrowthApp) *GrowthFunnelLens {
	if c.world == nil || !app.Profile.isStoreApp() {
		return nil
	}
	asOf := growthDayStr(c.opts.AsOf)
	linked := map[string]bool{}
	for _, id := range linkedAppIDs(c.world.identity, g) {
		linked[id] = true
	}
	var rows []growthSalesRow
	for _, r := range c.world.ascSales {
		if linked[r.AppleIdentifier] && r.Date <= asOf {
			rows = append(rows, r)
		}
	}
	cells := map[string][]growthLensCells{}
	for _, id := range growthSortedKeys(linked) {
		for d, cl := range c.world.lens.cells[id] {
			if d <= asOf {
				cells[d] = append(cells[d], cl)
			}
		}
	}
	if len(rows) == 0 && len(cells) == 0 {
		return nil
	}
	s := c.lensSeries(g, rows, cells)
	_, from, to := c.funnelWindow()
	lens := &GrowthFunnelLens{WindowStart: from, WindowEnd: to, Sources: growthLensSourcesFrom(cells, from, to), Countries: growthLensCountriesFrom(rows, from, to), Buyers: growthLensBuyersFrom(rows, from, to)}
	found := growthLensDetect(rows)
	known := map[string]bool{}
	for _, ch := range found {
		known[ch.kind+"|"+ch.label+"|"+ch.date] = true
	}
	for _, ch := range c.world.lens.log[g] {
		if !known[ch.kind+"|"+ch.label+"|"+ch.date] {
			found = append(found, ch)
		}
	}
	rated := growthLensRatingChanges(c.world.lens.ratings, growthSortedKeys(linked), asOf)
	found = append(found, rated...)
	s.byCountry = growthLensCountriesOf(rows, s, rated)
	lens.Changes = growthLensChanges(app.ProductID, found, s, c.day(c.opts.SeriesDays-1))
	lens.Alerts, lens.Checks = growthLensAlerts(app.ProductID, s)
	lens.Daily = growthLensDaily(s, c.opts.AsOf, c.opts.SeriesDays)
	lens.Readable = growthLensReadableFrom(lens.Daily)
	lens.Runs = growthLensRuns(app.ProductID, found, s, c.day(c.opts.SeriesDays-1))
	lens.Ads = growthLensAdsFrom(app.ProductID, g.lensAds, lens.Countries, from, to)
	lens.Ratings = growthLensRatingsFor(c.world.lens.ratings, growthSortedKeys(linked), asOf)
	lens.Web = c.lensWeb(g, app, cells, from, to)
	lens.Subscriptions = growthLensSubscriptionsFor(c.world.lens.subs, growthSortedKeys(linked), asOf, from, to)
	return lens
}

func (c growthCtx) lensSeries(g *growthGroup, rows []growthSalesRow, cells map[string][]growthLensCells) growthLensSeries {
	asOf := growthDayStr(c.opts.AsOf)
	buyers := g.daily[growthBuyersNetMetric]
	if len(g.mainProducts) > 0 {
		buyers = g.daily[growthMainBuyersMetric]
	}
	s := growthLensSeries{buyersNet: buyers, downloads: map[string]float64{}, paid: map[string]float64{}, refunds: map[string]float64{},
		impressions: map[string]float64{}, pageViews: map[string]float64{}, end: c.day(c.storeEnd), asOf: asOf, sellsNothing: true}
	for d, list := range cells {
		for _, cl := range list {
			if cl.impressions != nil {
				s.impressions[d] += *cl.impressions
			}
			if cl.pageViews != nil {
				s.pageViews[d] += *cl.pageViews
			}
		}
	}
	fields := []struct {
		m   map[string]float64
		get func(growthSalesRow) *float64
	}{
		{s.downloads, func(r growthSalesRow) *float64 { return r.FirstDownloads }},
		{s.paid, growthSalesRow.mainPaidUnits},
		{s.refunds, func(r growthSalesRow) *float64 { return r.RefundUnits }},
	}
	own, first := map[string]bool{}, ""
	for _, r := range rows {
		own[r.Date] = true
		if first == "" || r.Date < first {
			first = r.Date
		}
		for _, f := range fields {
			if v := f.get(r); v != nil {
				f.m[r.Date] += *v
			}
		}
	}
	perDay := map[string]int{}
	carried := map[string]map[int]bool{}
	firstCarried := map[int]string{}
	for _, r := range c.world.ascSales {
		perDay[r.Date]++
		for i, f := range fields {
			if f.get(r) == nil {
				continue
			}
			if carried[r.Date] == nil {
				carried[r.Date] = map[int]bool{}
			}
			carried[r.Date][i] = true
			if day, ok := firstCarried[i]; !ok || r.Date < day {
				firstCarried[i] = r.Date
			}
		}
	}
	sole := false
	for _, only := range growthSalesSoleApps(storeAppGroups(c.world.identity)) {
		sole = sole || only == g
	}
	for _, d := range c.world.salesDays {
		if !sole || first == "" || !growthSalesDayExists[d.Status] || d.Date > asOf || d.Date < first || own[d.Date] || !growthSalesDayComplete(d, perDay[d.Date]) {
			continue
		}
		for i, f := range fields {
			known := carried[d.Date][i]
			if perDay[d.Date] == 0 {
				day, ok := firstCarried[i]
				known = ok && day <= d.Date
			}
			if known {
				f.m[d.Date] += 0
			}
		}
	}
	for _, v := range s.paid {
		if v > 0 {
			s.sellsNothing = false
			break
		}
	}
	return s
}

func growthLensShift(day string, n int) string {
	t, ok := parseGrowthDay(day)
	if !ok {
		return ""
	}
	return growthDayStr(t.AddDate(0, 0, n))
}

func growthLensShort(day string) string {
	t, ok := parseGrowthDay(day)
	if !ok {
		return day
	}
	return t.Format("Jan 2")
}

func growthLensSum(m map[string]float64, start, end string) (float64, int) {
	from, ok1 := parseGrowthDay(start)
	to, ok2 := parseGrowthDay(end)
	if !ok1 || !ok2 {
		return 0, 0
	}
	sum, days := 0.0, 0
	for t := from; !t.After(to); t = t.AddDate(0, 0, 1) {
		if v, ok := m[growthDayStr(t)]; ok {
			sum += v
			days++
		}
	}
	return sum, days
}

func growthLensAt(m map[string]float64, day string) *float64 {
	if v, ok := m[day]; ok {
		return growthPtr(v)
	}
	return nil
}

func growthBinomTwoSided(k, n int, p float64) float64 {
	if n <= 0 {
		return 1
	}
	k = min(max(k, 0), n)
	if p <= 0 || p >= 1 {
		if (p <= 0 && k == 0) || (p >= 1 && k == n) {
			return 1
		}
		return 0
	}
	ln, _ := math.Lgamma(float64(n + 1))
	lp, lq := math.Log(p), math.Log1p(-p)
	logPMF := func(i int) float64 {
		a, _ := math.Lgamma(float64(i + 1))
		b, _ := math.Lgamma(float64(n - i + 1))
		return ln - a - b + float64(i)*lp + float64(n-i)*lq
	}
	limit := logPMF(k) + math.Log1p(1e-9)
	sum := 0.0
	for i := 0; i <= n; i++ {
		if l := logPMF(i); l <= limit {
			sum += math.Exp(l)
		}
	}
	return math.Min(1, sum)
}

func growthLensP(p float64) *float64 {
	v, err := strconv.ParseFloat(strconv.FormatFloat(p, 'g', 3, 64), 64)
	if err != nil {
		return nil
	}
	return &v
}

func growthLensRound(v float64, places int) float64 {
	f := math.Pow(10, float64(places))
	return math.Round(v*f) / f
}

func growthLensPrice(p float64) string { return fmt.Sprintf("$%.2f", p) }

func growthLensDetect(rows []growthSalesRow) []growthLensChangeIn {
	versions := map[string]map[string]float64{}
	prices := map[string]map[string]float64{}
	for _, r := range rows {
		for v, units := range r.Versions {
			if units <= 0 || strings.TrimSpace(v) == "" {
				continue
			}
			if versions[r.Date] == nil {
				versions[r.Date] = map[string]float64{}
			}
			versions[r.Date][strings.TrimSpace(v)] += units
		}
		for sku, p := range r.USPrices {
			if p <= 0 {
				continue
			}
			if prices[sku] == nil {
				prices[sku] = map[string]float64{}
			}
			prices[sku][r.Date] = p
		}
	}
	var out []growthLensChangeIn
	var seen map[string]bool
	for _, d := range growthSortedKeys(versions) {
		if seen == nil {
			seen = map[string]bool{}
			for v := range versions[d] {
				seen[v] = true
			}
			continue
		}
		for _, v := range growthSortedKeys(versions[d]) {
			if !seen[v] {
				seen[v] = true
				out = append(out, growthLensChangeIn{date: d, kind: "version", label: v, source: growthLensFromSales})
			}
		}
	}
	for _, sku := range growthSortedKeys(prices) {
		prev := 0.0
		for _, d := range growthSortedKeys(prices[sku]) {
			p := prices[sku][d]
			if prev > 0 && math.Abs(p-prev) >= 0.005 {
				out = append(out, growthLensChangeIn{date: d, kind: "price", label: growthLensPrice(p), detail: "from " + growthLensPrice(prev), source: growthLensFromSales})
			}
			prev = p
		}
	}
	return out
}

func growthLensSpanOf(m map[string]float64, start, end, dataEnd string) GrowthLensSpan {
	sp := GrowthLensSpan{Start: start}
	if end > dataEnd {
		end = dataEnd
	}
	if end < start {
		return sp
	}
	sp.End = end
	sum, days := growthLensSum(m, start, end)
	sp.Days, sp.Events = days, growthRound(math.Max(sum, 0))
	if days > 0 {
		sp.PerDay = growthLensRound(sp.Events/float64(days), 2)
	}
	return sp
}

func growthLensPaidPer100(s growthLensSeries, sp GrowthLensSpan) *float64 {
	if sp.End == "" {
		return nil
	}
	downloads, dd := growthLensSum(s.downloads, sp.Start, sp.End)
	paid, pd := growthLensSum(s.buyersNet, sp.Start, sp.End)
	if dd == 0 || pd == 0 || downloads <= 0 {
		return nil
	}
	v := growthLensRound(100*paid/downloads, 1)
	return &v
}

func growthLensChanges(productID string, found []growthLensChangeIn, s growthLensSeries, from string) []GrowthLensChange {
	sort.SliceStable(found, func(i, j int) bool {
		a, b := found[i], found[j]
		if a.date != b.date {
			return a.date < b.date
		}
		if a.kind != b.kind {
			return a.kind < b.kind
		}
		return a.label < b.label
	})
	out := []GrowthLensChange{}
	for i, ch := range found {
		if ch.date < from || ch.date > s.asOf {
			continue
		}
		out = append(out, growthLensEvaluate(productID, ch, found, i, s))
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Date > out[j].Date })
	return out
}

func (ch growthLensChangeIn) metric(sellsNothing bool) string {
	if ch.kind == "version" && sellsNothing {
		return "downloads"
	}
	return growthLensKindMetric[ch.kind]
}

func growthLensEvaluate(productID string, ch growthLensChangeIn, all []growthLensChangeIn, self int, s growthLensSeries) GrowthLensChange {
	settle := growthLensSettle[ch.kind]
	metric := ch.metric(s.sellsNothing)
	m := s.paid
	if metric == "downloads" {
		m = s.downloads
	}
	ps := s
	if ch.country != "" {
		cs := s.byCountry[ch.country]
		m, ps.downloads, ps.buyersNet = cs.downloads, cs.downloads, cs.paid
	}
	out := GrowthLensChange{ProductID: productID, Date: ch.date, Kind: ch.kind, Label: ch.label, Detail: ch.detail, Source: ch.source,
		Metric: metric, SettleDays: settle, WindowDays: growthLensWindow, Overlaps: []string{}, Country: ch.country}
	out.Before = growthLensSpanOf(m, growthLensShift(ch.date, -growthLensWindow), growthLensShift(ch.date, -1), s.end)
	afterStart := growthLensShift(ch.date, settle)
	out.After = growthLensSpanOf(m, afterStart, growthLensShift(afterStart, growthLensWindow-1), s.end)
	out.PaidPer100Before, out.PaidPer100After = growthLensPaidPer100(ps, out.Before), growthLensPaidPer100(ps, out.After)
	overlapEnd := out.After.End
	if overlapEnd < ch.date {
		overlapEnd = ch.date
	}
	for i, o := range all {
		if metric == "downloads" && (o.metric(s.sellsNothing) != metric || ch.country != "" && o.country != "" && ch.country != o.country) {
			continue
		}
		if i != self && o.date >= out.Before.Start && o.date <= overlapEnd && !containsString(out.Overlaps, o.label) {
			out.Overlaps = append(out.Overlaps, o.label)
		}
	}
	out.PValue, out.Verdict = growthLensJudge(out.Before, out.After)
	switch {
	case out.Verdict == growthLensTooEarly:
		out.ReadyOn = growthLensShift(afterStart, growthLensMinAfterDays-1)
	case len(out.Overlaps) > 0:
		out.Verdict = growthLensConfounded
	}
	out.Sentence = growthLensChangeSentence(out)
	return out
}

func growthLensJudge(beforeSpan, afterSpan GrowthLensSpan) (*float64, string) {
	before, after := beforeSpan.Events, afterSpan.Events
	if afterSpan.Days < growthLensMinAfterDays {
		return nil, growthLensTooEarly
	}
	if beforeSpan.Days < growthLensMinAfterDays || before+after < growthLensMinEvents {
		return nil, growthLensTooFew
	}
	p := 1.0
	if beforeSpan.Days > 0 {
		p = growthBinomTwoSided(int(math.Round(after)), int(math.Round(before+after)), float64(afterSpan.Days)/float64(beforeSpan.Days+afterSpan.Days))
	}
	if p >= growthLensAlpha {
		return growthLensP(p), growthLensNoChange
	}
	if beforeSpan.Days == 0 || after/float64(afterSpan.Days) > before/float64(beforeSpan.Days) {
		return growthLensP(p), growthLensUp
	}
	return growthLensP(p), growthLensDown
}

func growthLensHead(ch GrowthLensChange) string {
	when := growthLensShort(ch.Date)
	switch ch.Kind {
	case "version":
		return fmt.Sprintf("Version %s (%s)", ch.Label, when)
	case "price":
		if ch.Detail != "" {
			return fmt.Sprintf("Price %s, %s (%s)", ch.Label, ch.Detail, when)
		}
		return fmt.Sprintf("Price %s (%s)", ch.Label, when)
	case "rating":
		return fmt.Sprintf("Rating %s, %s (%s)", ch.Label, ch.Detail, when)
	}
	return fmt.Sprintf("%s: %s (%s)", growthLensKindWords[ch.Kind], ch.Label, when)
}

func growthLensChangeSentence(ch GrowthLensChange) string {
	head := growthLensHead(ch)
	if ch.Verdict == growthLensTooEarly {
		return fmt.Sprintf("%s: too early to tell; %d of the %d days needed after it have final numbers, and the 7th is %s.", head, ch.After.Days, growthLensMinAfterDays, growthLensShort(ch.ReadyOn))
	}
	noun, many := "paid", "sales"
	if ch.Metric == "downloads" {
		noun, many = "downloads", "downloads"
	}
	if ch.Country != "" {
		noun, many = noun+" in "+ch.Country, many+" in "+ch.Country
	}
	nums := fmt.Sprintf("%s: %.1f %s a day in the %s after, %.1f in the %s before.", head, ch.After.PerDay, noun, growthDays(ch.After.Days), ch.Before.PerDay, growthDays(ch.Before.Days))
	switch ch.Verdict {
	case growthLensConfounded:
		if len(ch.Overlaps) == 1 {
			return fmt.Sprintf("%s Another change came in the same weeks (%s), so this one cannot be read on its own.", nums, ch.Overlaps[0])
		}
		return fmt.Sprintf("%s Other changes came in the same weeks (%s), so this one cannot be read on its own.", nums, strings.Join(ch.Overlaps, ", "))
	case growthLensTooFew:
		if ch.Before.Days < growthLensMinAfterDays {
			return fmt.Sprintf("%s Only %s with numbers before it, too few to compare.", nums, growthDays(ch.Before.Days))
		}
		return fmt.Sprintf("%s Too few %s to tell.", nums, many)
	case growthLensUp:
		return nums + " Clearly up."
	case growthLensDown:
		return nums + " Clearly down."
	}
	if ch.After.Days < ch.WindowDays {
		return nums + " No clear change yet."
	}
	return nums + " No clear change."
}

func growthLensRead(m map[string]float64, end string, recent int) growthLensRecent {
	r := growthLensRecent{end: end}
	r.recent, r.recentDays = growthLensSum(m, growthLensShift(end, -(recent-1)), end)
	r.base, r.baseDays = growthLensSum(m, growthLensShift(end, -(growthLensRecentDays+growthLensBaseDays-1)), growthLensShift(end, -growthLensRecentDays))
	return r
}

func growthLensWhyNot(m map[string]float64, r growthLensRecent, need int) string {
	switch {
	case len(m) == 0 || r.end == "":
		return "no data yet"
	case r.baseDays < growthLensMinBaseDays:
		return fmt.Sprintf("fewer than %d days of history", growthLensMinBaseDays)
	case r.recentDays < need && need > 1:
		return fmt.Sprintf("the last %d days are not all reported", need)
	case r.recentDays < need:
		return fmt.Sprintf("no data in the last %d days", growthLensRecentDays)
	}
	return ""
}

func growthLensAbout(v float64) string {
	if v >= 10 {
		return growthThousands(fmt.Sprintf("%.0f", v))
	}
	return strconv.FormatFloat(growthLensRound(v, 1), 'f', -1, 64)
}

func growthLensDaysTo(r growthLensRecent, want int) string {
	if r.recentDays == want {
		return fmt.Sprintf("the %d days to %s", want, growthLensShort(r.end))
	}
	return fmt.Sprintf("the %d reported days to %s", r.recentDays, growthLensShort(r.end))
}

func growthLensTest(r growthLensRecent) (observed, expected, p float64) {
	observed = math.Max(r.recent, 0)
	base := math.Max(r.base, 0)
	expected = base / float64(r.baseDays) * float64(r.recentDays)
	p = growthBinomTwoSided(int(math.Round(observed)), int(math.Round(observed+base)), float64(r.recentDays)/float64(r.recentDays+r.baseDays))
	return
}

func growthLensFell(productID, kind, lead string, r growthLensRecent, minExpected float64) *GrowthLensAlert {
	observed, expected, p := growthLensTest(r)
	if p >= growthLensAlertAlpha || observed >= 0.5*expected || expected < minExpected {
		return nil
	}
	severity := growthLensWatch
	if observed <= 0.25*expected {
		severity = growthLensHigh
	}
	return &GrowthLensAlert{ProductID: productID, Kind: kind, Severity: severity, Date: r.end, Observed: growthRound(observed), Expected: growthLensRound(expected, 1), PValue: growthLensP(p),
		Sentence: fmt.Sprintf("%s: %s in %s, against about %s expected from the 4 weeks before.", lead, growthNum(observed), growthLensDaysTo(r, growthLensRecentDays), growthLensAbout(expected))}
}

func growthLensAlerts(productID string, s growthLensSeries) ([]GrowthLensAlert, []GrowthLensCheck) {
	alerts := []GrowthLensAlert{}
	checks := []GrowthLensCheck{}
	check := func(id string, m map[string]float64, r growthLensRecent, need int, fire func() *GrowthLensAlert) {
		why := growthLensWhyNot(m, r, need)
		checks = append(checks, GrowthLensCheck{ID: id, Ran: why == "", WhyNot: why})
		if why == "" {
			if a := fire(); a != nil {
				alerts = append(alerts, *a)
			}
		}
	}
	downloads := growthLensRead(s.downloads, s.end, growthLensRecentDays)
	check("downloads", s.downloads, downloads, 1, func() *GrowthLensAlert {
		return growthLensFell(productID, "downloads_fell", "Downloads fell", downloads, 10)
	})
	paid := growthLensRead(s.paid, s.end, growthLensRecentDays)
	check("paid", s.paid, paid, 1, func() *GrowthLensAlert {
		return growthLensFell(productID, "paid_fell", "Sales fell", paid, 5)
	})
	refunds := growthLensRead(s.refunds, s.end, growthLensRecentDays)
	check("refunds", s.refunds, refunds, 1, func() *GrowthLensAlert {
		observed, expected, p := growthLensTest(refunds)
		if observed < 3 || p >= growthLensAlertAlpha || observed <= expected {
			return nil
		}
		severity := growthLensWatch
		if observed >= 3*expected {
			severity = growthLensHigh
		}
		return &GrowthLensAlert{ProductID: productID, Kind: "refunds_jumped", Severity: severity, Date: refunds.end, Observed: growthRound(observed), Expected: growthLensRound(expected, 1), PValue: growthLensP(p),
			Sentence: fmt.Sprintf("Refunds jumped: %s in %s, against about %s expected from the 4 weeks before.", growthNum(observed), growthLensDaysTo(refunds, growthLensRecentDays), growthLensAbout(expected))}
	})
	views := growthLensRead(s.impressions, latestKeyUpTo(s.impressions, s.asOf), growthLensRecentDays)
	check("views", s.impressions, views, 1, func() *GrowthLensAlert {
		return growthLensFell(productID, "views_fell", "App Store views fell", views, 100)
	})
	stopped := growthLensRead(s.downloads, s.end, growthLensStoppedDays)
	check("stopped", s.downloads, stopped, growthLensStoppedDays, func() *GrowthLensAlert {
		rate := math.Max(stopped.base, 0) / float64(stopped.baseDays)
		if stopped.recent > 0 || rate < growthLensStoppedRate {
			return nil
		}
		expected := rate * growthLensStoppedDays
		return &GrowthLensAlert{ProductID: productID, Kind: "downloads_stopped", Severity: growthLensHigh, Date: stopped.end, Observed: 0, Expected: growthLensRound(expected, 1),
			Sentence: fmt.Sprintf("Downloads stopped: none in the %d days to %s, after about %s a day in the 4 weeks before.", growthLensStoppedDays, growthLensShort(stopped.end), growthLensAbout(rate))}
	})
	growthLensSortAlerts(alerts)
	return alerts, checks
}

func growthLensSortAlerts(alerts []GrowthLensAlert) {
	rank := map[string]int{growthLensHigh: 0, growthLensWatch: 1}
	sort.SliceStable(alerts, func(i, j int) bool {
		a, b := alerts[i], alerts[j]
		if rank[a.Severity] != rank[b.Severity] {
			return rank[a.Severity] < rank[b.Severity]
		}
		if a.Date != b.Date {
			return a.Date > b.Date
		}
		if a.ProductID != b.ProductID {
			return a.ProductID < b.ProductID
		}
		return a.Kind < b.Kind
	})
}

func growthLensDaily(s growthLensSeries, asOf time.Time, n int) []GrowthLensDay {
	out := make([]GrowthLensDay, 0, n)
	for off := n - 1; off >= 0; off-- {
		d := growthDayStr(asOf.AddDate(0, 0, -off))
		day := GrowthLensDay{Date: d, Impressions: growthLensAt(s.impressions, d), PageViews: growthLensAt(s.pageViews, d)}
		if d <= s.end {
			day.Downloads, day.Paid = growthLensAt(s.downloads, d), growthLensAt(s.paid, d)
		}
		out = append(out, day)
	}
	return out
}

func growthLensSourcesFrom(cells map[string][]growthLensCells, from, to string) *GrowthLensSources {
	src := &GrowthLensSources{days: map[string]bool{}}
	var total, search [3]float64
	for d, list := range cells {
		if d < from || d > to {
			continue
		}
		for _, c := range list {
			if c.impressions == nil || c.searchImpressions == nil || c.gets == nil || c.searchGets == nil || c.downloads == nil || c.searchDownloads == nil {
				continue
			}
			total[0], total[1], total[2] = total[0]+*c.impressions, total[1]+*c.gets, total[2]+*c.downloads
			search[0], search[1], search[2] = search[0]+*c.searchImpressions, search[1]+*c.searchGets, search[2]+*c.searchDownloads
			src.days[d] = true
		}
	}
	if len(src.days) > 0 {
		src.DaysReported = len(src.days)
		src.Rows = []GrowthLensSourceRow{
			{ID: "search", Impressions: growthRound(search[0]), Gets: growthPtr(search[1]), Downloads: growthRound(search[2])},
			{ID: "other", Impressions: growthRound(total[0] - search[0]), Gets: growthPtr(total[1] - search[1]), Downloads: growthRound(total[2] - search[2])},
		}
	}
	src.v1Rows, src.v1Days = src.Rows, src.days
	growthLensSplitSources(src, cells, from, to)
	if !src.split && len(src.days) == 0 {
		return nil
	}
	return src
}

func growthLensCountriesFrom(rows []growthSalesRow, from, to string) *GrowthLensCountries {
	by := map[string]*GrowthLensCountry{}
	carried := false
	get := func(code string) *GrowthLensCountry {
		if by[code] == nil {
			by[code] = &GrowthLensCountry{Country: code}
		}
		return by[code]
	}
	for _, r := range rows {
		if r.Date < from || r.Date > to {
			continue
		}
		paid := r.buyerCountries()
		if paid == nil {
			return nil
		}
		carried = true
		for code, v := range r.CountryDownloads {
			get(code).Downloads += v
		}
		for code, v := range paid {
			get(code).Paid += v
		}
		for code, v := range r.CountryProceedsUSD {
			get(code).ProceedsUSD += v
		}
	}
	if !carried {
		return nil
	}
	list := make([]GrowthLensCountry, 0, len(by))
	for _, c := range by {
		list = append(list, *c)
	}
	return growthLensCountryList(list)
}

func growthLensCountryList(list []GrowthLensCountry) *GrowthLensCountries {
	out := &GrowthLensCountries{Rows: []GrowthLensCountry{}}
	for _, c := range list {
		c.Downloads, c.Paid, c.ProceedsUSD = growthRound(c.Downloads), growthRound(c.Paid), growthLensRound(c.ProceedsUSD, 2)
		if c.Downloads == 0 && c.Paid == 0 && c.ProceedsUSD == 0 {
			continue
		}
		out.Rows = append(out.Rows, c)
		out.Total.Downloads += c.Downloads
		out.Total.Paid += c.Paid
		out.Total.ProceedsUSD += c.ProceedsUSD
	}
	sort.Slice(out.Rows, func(i, j int) bool {
		a, b := out.Rows[i], out.Rows[j]
		if a.Downloads != b.Downloads {
			return a.Downloads > b.Downloads
		}
		if a.Paid != b.Paid {
			return a.Paid > b.Paid
		}
		return a.Country < b.Country
	})
	out.Total.Downloads, out.Total.Paid, out.Total.ProceedsUSD = growthRound(out.Total.Downloads), growthRound(out.Total.Paid), growthLensRound(out.Total.ProceedsUSD, 2)
	return out
}

func growthLensPortfolio(apps []GrowthApp, from, to string) *GrowthFunnelLens {
	var lenses []*GrowthFunnelLens
	for _, a := range apps {
		if a.FunnelLens != nil {
			lenses = append(lenses, a.FunnelLens)
		}
	}
	if len(lenses) == 0 {
		return nil
	}
	out := &GrowthFunnelLens{WindowStart: from, WindowEnd: to, Changes: []GrowthLensChange{}, Alerts: []GrowthLensAlert{}, Checks: []GrowthLensCheck{}, Daily: []GrowthLensDay{}, Runs: []GrowthLensRun{}}
	var adRows []GrowthLensAdsRow
	countries := map[string]*GrowthLensCountry{}
	carried := false
	daily := map[string]*GrowthLensDay{}
	add := func(sum **float64, v *float64) {
		if v == nil {
			return
		}
		if *sum == nil {
			*sum = growthPtr(0)
		}
		**sum = growthRound(**sum + *v)
	}
	for _, l := range lenses {
		if l.Countries != nil {
			carried = true
			for _, c := range l.Countries.Rows {
				if countries[c.Country] == nil {
					countries[c.Country] = &GrowthLensCountry{Country: c.Country}
				}
				countries[c.Country].Downloads += c.Downloads
				countries[c.Country].Paid += c.Paid
				countries[c.Country].ProceedsUSD += c.ProceedsUSD
			}
		}
		out.Changes = append(out.Changes, l.Changes...)
		out.Alerts = append(out.Alerts, l.Alerts...)
		out.Runs = append(out.Runs, l.Runs...)
		if l.Ads != nil {
			adRows = append(adRows, l.Ads.Rows...)
		}
		for _, d := range l.Daily {
			if daily[d.Date] == nil {
				daily[d.Date] = &GrowthLensDay{Date: d.Date}
				out.Daily = append(out.Daily, GrowthLensDay{Date: d.Date})
			}
			sum := daily[d.Date]
			add(&sum.Impressions, d.Impressions)
			add(&sum.PageViews, d.PageViews)
			add(&sum.Downloads, d.Downloads)
			add(&sum.Paid, d.Paid)
		}
	}
	out.Sources = growthLensSourcesSum(lenses)
	out.Web = growthLensWebSum(lenses, from, to)
	if carried {
		list := make([]GrowthLensCountry, 0, len(countries))
		for _, c := range countries {
			list = append(list, *c)
		}
		out.Countries = growthLensCountryList(list)
	}
	sort.SliceStable(out.Daily, func(i, j int) bool { return out.Daily[i].Date < out.Daily[j].Date })
	for i := range out.Daily {
		out.Daily[i] = *daily[out.Daily[i].Date]
	}
	sort.SliceStable(out.Changes, func(i, j int) bool {
		a, b := out.Changes[i], out.Changes[j]
		if a.Date != b.Date {
			return a.Date > b.Date
		}
		if a.ProductID != b.ProductID {
			return a.ProductID < b.ProductID
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.Label < b.Label
	})
	growthLensSortAlerts(out.Alerts)
	growthLensSortRuns(out.Runs)
	out.Ads = growthLensAdsOf(adRows, from, to)
	for _, id := range growthLensCheckIDs {
		c := GrowthLensCheck{ID: id}
		for _, l := range lenses {
			for _, lc := range l.Checks {
				if lc.ID != id {
					continue
				}
				if lc.Ran {
					c.Ran, c.WhyNot = true, ""
				} else if !c.Ran && c.WhyNot == "" {
					c.WhyNot = lc.WhyNot
				}
			}
		}
		out.Checks = append(out.Checks, c)
	}
	return out
}
