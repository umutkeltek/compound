package product

import (
	"slices"
	"strconv"
	"testing"
)

var pdlawSalesMetrics = []string{
	"app_store_connect_developer_proceeds_usd",
	"app_store_connect_units",
	"app_store_connect_app_units",
	"app_store_connect_iap_units",
	"app_store_connect_first_downloads",
	"app_store_connect_redownloads",
	"app_store_connect_updates",
	"app_store_connect_refund_units",
	"app_store_connect_sales_trial_starts",
	"app_store_connect_sales_paid_starts",
	"app_store_connect_sales_renewals",
}

type pdlawSalesWorld struct {
	rows  []growthSalesRow
	index []ascSalesDayIndexRow
	ids   map[string]map[*growthGroup]bool
	apps  []*growthGroup
	asOf  string
}

func pdlawSalesCarry(row *growthSalesRow, metric string, v *float64) {
	switch metric {
	case "app_store_connect_developer_proceeds_usd":
		row.DeveloperProceedsUSD = v
	case "app_store_connect_units":
		row.Units = v
	case "app_store_connect_app_units":
		row.AppUnits = v
	case "app_store_connect_iap_units":
		row.IAPUnits = v
	case "app_store_connect_first_downloads":
		row.FirstDownloads = v
	case "app_store_connect_redownloads":
		row.Redownloads = v
	case "app_store_connect_updates":
		row.Updates = v
	case "app_store_connect_refund_units":
		row.RefundUnits = v
	case "app_store_connect_sales_trial_starts":
		row.TrialStarts = v
	case "app_store_connect_sales_paid_starts":
		row.PaidStarts = v
	case "app_store_connect_sales_renewals":
		row.Renewals = v
	}
}

func (w pdlawSalesWorld) rowsOn(day string) int {
	n := 0
	for _, r := range w.rows {
		if r.Date == day {
			n++
		}
	}
	return n
}

func (w pdlawSalesWorld) carries(day, metric string) bool {
	for _, r := range w.rows {
		if r.Date != day {
			continue
		}
		for _, mv := range growthASCSalesValues(r) {
			if mv.metric == metric && mv.v != nil {
				return true
			}
		}
	}
	return false
}

func (w pdlawSalesWorld) sole(g *growthGroup) bool {
	named := false
	for _, groups := range w.ids {
		if !groups[g] {
			continue
		}
		if len(groups) != 1 {
			return false
		}
		named = true
	}
	return named
}

func (w pdlawSalesWorld) firstListing(g *growthGroup) string {
	first := ""
	for id, groups := range w.ids {
		if !groups[g] {
			continue
		}
		for _, r := range w.rows {
			if r.AppleIdentifier == id && (first == "" || r.Date < first) {
				first = r.Date
			}
		}
	}
	for metric, byDate := range g.signals {
		if !slices.Contains(pdlawSalesMetrics, metric) {
			continue
		}
		for day, pv := range byDate {
			if pv.v > 0 && (first == "" || day < first) {
				first = day
			}
		}
	}
	return first
}

func (w pdlawSalesWorld) complete(d ascSalesDayIndexRow) bool {
	switch d.Status {
	case "reported":
		return d.SeriesRows != nil && *d.SeriesRows == w.rowsOn(d.Date)
	case "no_sales":
		return w.rowsOn(d.Date) == 0 && (d.SeriesRows == nil || *d.SeriesRows == 0)
	}
	return false
}

func (w pdlawSalesWorld) reportCovers(day string) bool {
	for _, d := range w.index {
		if d.Date == day && w.complete(d) {
			return true
		}
	}
	return false
}

func (w pdlawSalesWorld) zero(g *growthGroup, day, metric string) bool {
	first := w.firstListing(g)
	if !w.sole(g) || first == "" || day < first || day > w.asOf {
		return false
	}
	for _, m := range pdlawSalesMetrics {
		if _, onFile := g.signals[m][day]; onFile {
			return false
		}
	}
	if !w.reportCovers(day) {
		return false
	}
	if w.rowsOn(day) > 0 {
		return w.carries(day, metric)
	}
	for back := 0; back <= 40; back++ {
		if w.carries(pdlawDayBefore(day, back), metric) {
			return true
		}
	}
	return false
}

func (w pdlawSalesWorld) newestReport() string {
	newest := ""
	for _, d := range w.index {
		if (d.Status == "reported" || d.Status == "no_sales") && d.Date <= w.asOf && d.Date > newest {
			newest = d.Date
		}
	}
	return newest
}

func pdlawDayBefore(day string, back int) string {
	t, ok := parseGrowthDay(day)
	if !ok {
		return day
	}
	return t.AddDate(0, 0, -back).Format("2006-01-02")
}

func pdlawSignalsOf(g *growthGroup) map[string]map[string]float64 {
	out := map[string]map[string]float64{}
	for metric, byDate := range g.signals {
		out[metric] = map[string]float64{}
		for day, pv := range byDate {
			out[metric][day] = pv.v
		}
	}
	return out
}

func pdlawCloneSignals(signals map[string]map[string]float64) map[string]map[string]float64 {
	out := map[string]map[string]float64{}
	for metric, byDate := range signals {
		out[metric] = map[string]float64{}
		for day, v := range byDate {
			out[metric][day] = v
		}
	}
	return out
}

func pdlawFloatSignals(signals map[string]map[string]float64) map[string]map[string]growthPV {
	out := map[string]map[string]growthPV{}
	for metric, byDate := range signals {
		out[metric] = map[string]growthPV{}
		for day, v := range byDate {
			out[metric][day] = growthPV{v: v}
		}
	}
	return out
}

func (w pdlawSalesWorld) folded(g *growthGroup, own map[string]map[string]float64) map[string]map[string]float64 {
	out := pdlawCloneSignals(own)
	for _, r := range w.rows {
		if r.Date > w.asOf || len(w.ids[r.AppleIdentifier]) != 1 || !w.ids[r.AppleIdentifier][g] {
			continue
		}
		for _, mv := range growthASCSalesValues(r) {
			if mv.v == nil {
				continue
			}
			if out[mv.metric] == nil {
				out[mv.metric] = map[string]float64{}
			}
			out[mv.metric][r.Date] = *mv.v
		}
	}
	return out
}

func pdlawCheckSalesZeroDays(c *pdlawCase, w pdlawSalesWorld) {
	own := make([]map[string]map[string]float64, len(w.apps))
	for i, g := range w.apps {
		if g.signals == nil {
			g.signals = map[string]map[string]growthPV{}
		}
		own[i] = pdlawSignalsOf(g)
	}
	applyGrowthASCSales(w.rows, w.ids, w.asOf)
	applyGrowthASCSalesZeroDays(w.rows, w.index, w.ids, w.asOf)
	for i, g := range w.apps {
		twin := &growthGroup{signals: pdlawFloatSignals(w.folded(g, own[i]))}
		ids := map[string]map[*growthGroup]bool{}
		for id, groups := range w.ids {
			for member := range groups {
				if ids[id] == nil {
					ids[id] = map[*growthGroup]bool{}
				}
				if member == g {
					ids[id][twin] = true
				} else {
					ids[id][member] = true
				}
			}
		}
		model := pdlawSalesWorld{rows: w.rows, index: w.index, ids: ids, apps: []*growthGroup{twin}, asOf: w.asOf}
		want := pdlawCloneSignals(pdlawSignalsOf(twin))
		for _, d := range w.index {
			for _, metric := range pdlawSalesMetrics {
				if _, had := want[metric][d.Date]; had {
					continue
				}
				if model.zero(twin, d.Date, metric) {
					if want[metric] == nil {
						want[metric] = map[string]float64{}
					}
					want[metric][d.Date] = 0
				}
			}
		}
		after := pdlawSignalsOf(g)
		if pdlawJSON(c.t, after) != pdlawJSON(c.t, want) {
			var missing, wrong []string
			for _, metric := range pdlawSortedKeys(want) {
				for _, day := range pdlawSortedKeys(want[metric]) {
					got, ok := after[metric][day]
					if !ok {
						missing = append(missing, metric+" on "+day)
					} else if got != want[metric][day] {
						wrong = append(wrong, metric+" on "+day+" reads "+strconv.FormatFloat(got, 'f', -1, 64)+" not "+strconv.FormatFloat(want[metric][day], 'f', -1, 64))
					}
				}
			}
			for _, metric := range pdlawSortedKeys(after) {
				for _, day := range pdlawSortedKeys(after[metric]) {
					if _, ok := want[metric][day]; !ok {
						wrong = append(wrong, metric+" on "+day+" was gained with "+strconv.FormatFloat(after[metric][day], 'f', -1, 64))
					}
				}
			}
			c.fatalf("app %d differs from the model: missing %v; wrong %v\n%s", i, missing, wrong, pdlawSalesDescribe(c, w, own))
		}
		expected := ""
		if len(w.index) > 0 && len(w.rows) > 0 && model.sole(twin) && model.firstListing(twin) == "" {
			expected = model.newestReport()
		}
		if g.salesUnlisted != expected {
			c.fatalf("app %d reads sales-unlisted %q; want %q: an app no Sales report ever listed is named as such, with the newest report day", i, g.salesUnlisted, expected)
		}
	}
}

func pdlawSalesDescribe(c *pdlawCase, w pdlawSalesWorld, before []map[string]map[string]float64) string {
	index := make([]map[string]any, 0, len(w.index))
	for _, d := range w.index {
		index = append(index, map[string]any{"date": d.Date, "status": d.Status, "series_rows": d.SeriesRows})
	}
	ids := map[string][]int{}
	for id, groups := range w.ids {
		for g := range groups {
			ids[id] = append(ids[id], slices.Index(w.apps, g))
		}
	}
	ledger := map[string]map[string]float64{}
	for i := range w.apps {
		for metric, byDate := range before[i] {
			key := strconv.Itoa(i) + " " + metric
			if ledger[key] == nil {
				ledger[key] = map[string]float64{}
			}
			for day, v := range byDate {
				ledger[key][day] = v
			}
		}
	}
	rows := make([]map[string]any, 0, len(w.rows))
	for _, r := range w.rows {
		fields := map[string]any{"date": r.Date, "app": r.AppleIdentifier}
		for _, mv := range growthASCSalesValues(r) {
			if mv.v != nil {
				fields[mv.metric] = *mv.v
			}
		}
		rows = append(rows, fields)
	}
	return "as_of=" + w.asOf + " ids=" + pdlawJSON(c.t, ids) + " series=" + pdlawJSON(c.t, rows) + " days=" + pdlawJSON(c.t, index) + " ledger=" + pdlawJSON(c.t, ledger)
}

func pdlawSalesWorldOf(c *pdlawCase) pdlawSalesWorld {
	asOfOffset := c.pickInt(0, 0, 1, 2)
	w := pdlawSalesWorld{asOf: pdlawDay(asOfOffset), ids: map[string]map[*growthGroup]bool{}}
	day := func(back int) string { return pdlawDay(asOfOffset + back) }
	for i := 0; i < 1+c.intN(3); i++ {
		w.apps = append(w.apps, &growthGroup{signals: map[string]map[string]growthPV{}})
		w.ids[strconv.Itoa(900000900+i)] = map[*growthGroup]bool{w.apps[i]: true}
	}
	if len(w.apps) >= 2 && c.coin() {
		w.ids["900000909"] = map[*growthGroup]bool{w.apps[0]: true, w.apps[1]: true}
	}
	knownIDs := pdlawSortedKeys(w.ids)
	split, early, late := c.intN(14), pdlawSalesSubset(c, 30), pdlawSalesSubset(c, 70)
	for back := 0; back <= 13; back++ {
		fields := early
		if back <= split {
			fields = late
		}
		for _, id := range knownIDs {
			if c.coin() {
				w.rows = append(w.rows, pdlawSalesRowOf(c, id, day(back), fields))
			}
		}
		if c.intN(8) == 0 {
			w.rows = append(w.rows, pdlawSalesRowOf(c, "900000999", day(back), fields))
		}
	}
	c.shuffle(len(w.rows), func(i, j int) { w.rows[i], w.rows[j] = w.rows[j], w.rows[i] })
	for _, g := range w.apps {
		if c.intN(3) > 0 {
			continue
		}
		from, to, sold := c.intN(14), c.intN(14), c.intN(3) == 0
		for back := min(from, to); back <= max(from, to); back++ {
			for _, metric := range pdlawSalesMetrics {
				v := 0.0
				if sold && c.coin() {
					v = c.pickFloat(1, 2.5)
				}
				if g.signals[metric] == nil {
					g.signals[metric] = map[string]growthPV{}
				}
				g.signals[metric][day(back)] = growthPV{v: v}
			}
		}
	}
	for back := -1; back <= 14; back++ {
		if c.intN(10) == 0 {
			continue
		}
		w.index = append(w.index, pdlawSalesIndexRowOf(c, w, day(back)))
		if c.coin() {
			w.index = append(w.index, pdlawSalesIndexRowOf(c, w, day(back)))
		}
	}
	c.shuffle(len(w.index), func(i, j int) { w.index[i], w.index[j] = w.index[j], w.index[i] })
	return w
}

func pdlawSalesSubset(c *pdlawCase, kinds int) []string {
	var out []string
	for i, metric := range pdlawSalesMetrics {
		keep := c.intN(100) < 75
		if i >= 4 {
			keep = c.intN(100) < kinds
		}
		if keep {
			out = append(out, metric)
		}
	}
	return out
}

func pdlawSalesRowOf(c *pdlawCase, id, day string, fields []string) growthSalesRow {
	row := growthSalesRow{Date: day, AppleIdentifier: id}
	for _, metric := range fields {
		v := c.pickFloat(0, 1, 2.5, 300)
		pdlawSalesCarry(&row, metric, &v)
	}
	if c.coin() {
		final := c.coin()
		row.Final = &final
	}
	return row
}

func pdlawSalesIndexRowOf(c *pdlawCase, w pdlawSalesWorld, day string) ascSalesDayIndexRow {
	count := w.rowsOn(day)
	row := ascSalesDayIndexRow{Date: day, Status: c.pick("reported", "reported", "reported", "reported", "reported", "reported", "no_sales", "no_sales", "pending", "", "failed")}
	n := count
	switch c.intN(7) {
	case 0:
		return row
	case 1:
		n = max(count-1, 0)
	case 2:
		n = count + 1
	}
	row.SeriesRows = &n
	return row
}

func pdlawFloat(v float64) *float64 { return &v }

func pdlawCount(n int) *int { return &n }

func pdlawSalesReportedDays(w *pdlawSalesWorld, backs ...int) {
	for _, back := range backs {
		n := w.rowsOn(pdlawDay(back))
		w.index = append(w.index, ascSalesDayIndexRow{Date: pdlawDay(back), Status: "reported", SeriesRows: &n})
	}
}

func pdlawSalesQuietApp(id string) (*growthGroup, map[string]map[*growthGroup]bool) {
	g := &growthGroup{signals: map[string]map[string]growthPV{}}
	return g, map[string]map[*growthGroup]bool{id: {g: true}}
}

func TestLaw_GrowthSales_ZeroDaysFillOnlyWhatACompleteReportOmits(t *testing.T) {
	c := pdlawStart(t)
	g, ids := pdlawSalesQuietApp("900000100")
	w := pdlawSalesWorld{asOf: pdlawDay(0), ids: ids, apps: []*growthGroup{g}, rows: []growthSalesRow{
		{Date: pdlawDay(12), AppleIdentifier: "900000100", Units: pdlawFloat(1), DeveloperProceedsUSD: pdlawFloat(2)},
		{Date: pdlawDay(10), AppleIdentifier: "900000100", Units: pdlawFloat(2), DeveloperProceedsUSD: pdlawFloat(4)},
	}}
	pdlawSalesReportedDays(&w, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14)
	pdlawCheckSalesZeroDays(c, w)
	units := pdlawSignalsOf(g)["app_store_connect_units"]
	for _, back := range []int{0, 5, 9} {
		if v, ok := units[pdlawDay(back)]; !ok || v != 0 {
			t.Fatalf("a listed app reads units=%v on reported day %d; want a known zero", v, back)
		}
	}
	for _, back := range []int{13, 14} {
		if _, ok := units[pdlawDay(back)]; ok {
			t.Fatalf("a day before the app's first row became zero: %v", units)
		}
	}
	if v, ok := units[pdlawDay(10)]; !ok || v != 2 {
		t.Fatalf("the app's own row was not kept: %v", units)
	}
	if _, ok := pdlawSignalsOf(g)["app_store_connect_redownloads"]; ok {
		t.Fatalf("a field the series never carries became zero: %v", pdlawSignalsOf(g))
	}

	g, ids = pdlawSalesQuietApp("900000100")
	w = pdlawSalesWorld{asOf: pdlawDay(0), ids: ids, apps: []*growthGroup{g}, rows: []growthSalesRow{{Date: pdlawDay(3), AppleIdentifier: "900000100", Units: pdlawFloat(1)}}}
	w.index = []ascSalesDayIndexRow{{Date: pdlawDay(0), Status: "reported", SeriesRows: nil}, {Date: pdlawDay(1), Status: "reported", SeriesRows: pdlawCount(1)}, {Date: pdlawDay(2), Status: "reported", SeriesRows: pdlawCount(0)}, {Date: pdlawDay(3), Status: "reported", SeriesRows: pdlawCount(1)}}
	pdlawCheckSalesZeroDays(c, w)
	units = pdlawSignalsOf(g)["app_store_connect_units"]
	if len(units) != 2 {
		t.Fatalf("a day whose index row does not count its series rows exactly became zero: %v", units)
	}
	if v, ok := units[pdlawDay(2)]; !ok || v != 0 {
		t.Fatalf("a counted reported day without the app's row is not zero: %v", units)
	}

	g, ids = pdlawSalesQuietApp("900000100")
	other := &growthGroup{signals: map[string]map[string]growthPV{}}
	ids["900000109"] = map[*growthGroup]bool{g: true, other: true}
	w = pdlawSalesWorld{asOf: pdlawDay(0), ids: ids, apps: []*growthGroup{g, other}, rows: []growthSalesRow{{Date: pdlawDay(3), AppleIdentifier: "900000100", Units: pdlawFloat(1)}}}
	pdlawSalesReportedDays(&w, 0, 1, 2, 3)
	pdlawCheckSalesZeroDays(c, w)
	if len(pdlawSignalsOf(g)["app_store_connect_units"]) != 1 {
		t.Fatalf("an app that a shared store id also names got zero days: %v", pdlawSignalsOf(g))
	}

	g, ids = pdlawSalesQuietApp("900000100")
	g.signals["app_store_connect_developer_proceeds_usd"] = map[string]growthPV{pdlawDay(30): {}, pdlawDay(20): {}}
	w = pdlawSalesWorld{asOf: pdlawDay(0), ids: ids, apps: []*growthGroup{g}, rows: []growthSalesRow{{Date: pdlawDay(1), AppleIdentifier: "900000999", Units: pdlawFloat(1)}}}
	pdlawSalesReportedDays(&w, 0, 1, 2, 3, 4)
	pdlawCheckSalesZeroDays(c, w)
	if g.salesUnlisted != pdlawDay(0) || len(pdlawSignalsOf(g)["app_store_connect_units"]) != 0 {
		t.Fatalf("an app known only from zero ledger rows: unlisted=%q units=%v; want named unlisted through %s and no zero day", g.salesUnlisted, pdlawSignalsOf(g)["app_store_connect_units"], pdlawDay(0))
	}

	g, ids = pdlawSalesQuietApp("900000100")
	w = pdlawSalesWorld{asOf: pdlawDay(0), ids: ids, apps: []*growthGroup{g}, rows: []growthSalesRow{{Date: pdlawDay(1), AppleIdentifier: "900000100", Units: pdlawFloat(1)}}}
	pdlawCheckSalesZeroDays(c, w)
	if g.salesUnlisted != "" || pdlawJSON(t, pdlawSignalsOf(g)) != pdlawJSON(t, map[string]map[string]float64{"app_store_connect_units": {pdlawDay(1): 1}}) {
		t.Fatalf("without a days index nothing is filled: unlisted=%q signals=%v", g.salesUnlisted, pdlawSignalsOf(g))
	}

	g, ids = pdlawSalesQuietApp("900000100")
	w = pdlawSalesWorld{asOf: pdlawDay(0), ids: ids, apps: []*growthGroup{g}, rows: []growthSalesRow{{Date: pdlawDay(5), AppleIdentifier: "900000100", Units: pdlawFloat(1)}}, index: []ascSalesDayIndexRow{{Date: pdlawDay(0), Status: "no_sales"}, {Date: pdlawDay(1), Status: "no_sales", SeriesRows: pdlawCount(0)}}}
	pdlawCheckSalesZeroDays(c, w)
	if v, ok := pdlawSignalsOf(g)["app_store_connect_units"][pdlawDay(1)]; !ok || v != 0 {
		t.Fatalf("a no-sales day after the app's first row is not zero: %v", pdlawSignalsOf(g))
	}

	for i := 0; i < c.iterations(800); i++ {
		pdlawCheckSalesZeroDays(c, pdlawSalesWorldOf(c))
	}
}
