package product

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	StoreReportFresh         = "fresh"
	StoreReportGaps          = "gaps"
	StoreReportStale         = "stale"
	StoreReportNotFinal      = "not_final"
	StoreReportNotCaptured   = "not_captured"
	StoreReportNotApplicable = "not_applicable"
)

const storeReportsDefaultDays = 60

const storeReportDayGrace = 3

type StoreReportCoverage struct {
	ReportID     string   `json:"report_id"`
	State        string   `json:"state"`
	Scope        string   `json:"scope"`
	FirstDay     string   `json:"first_day"`
	NewestDay    string   `json:"newest_day"`
	AppNewestDay string   `json:"app_newest_day,omitempty"`
	DaysPresent  int      `json:"days_present"`
	MissingDays  []string `json:"missing_days"`
	NotFinalDays []string `json:"not_final_days"`
	Note         string   `json:"note"`
}

type storeSeriesRow struct {
	app, day, collected string
	final               *bool
	observed            map[string]bool
}

type storeReportFound struct {
	report     StoreReport
	captured   bool
	answered   map[string]string
	notFinal   map[string]bool
	appDays    map[string]map[string]bool
	seriesDays map[string]bool
	index      map[string]ascSalesDayIndexRow
}

type storeReportScan struct {
	cat      *storeReportCatalog
	asOf     time.Time
	found    map[string]*storeReportFound
	appsSeen map[string]map[string]bool
}

func scanStoreReports(homePath string, asOf time.Time, cutoff growthCutoff, salesDays []ascSalesDayIndexRow) (*storeReportScan, error) {
	cat, err := loadStoreReportCatalog(homePath)
	if err != nil {
		return nil, err
	}
	salesFetched := map[string]string{}
	for _, d := range salesDays {
		salesFetched[d.Date] = max(salesFetched[d.Date], d.FetchedOn)
	}
	s := &storeReportScan{cat: cat, asOf: asOf, found: map[string]*storeReportFound{}, appsSeen: map[string]map[string]bool{}}
	asOfStr := growthDayStr(asOf)
	cache := map[string][]storeSeriesRow{}
	for _, r := range cat.Reports {
		f := &storeReportFound{report: r, answered: map[string]string{}, notFinal: map[string]bool{}, appDays: map[string]map[string]bool{}, seriesDays: map[string]bool{}, index: map[string]ascSalesDayIndexRow{}}
		s.found[r.ID] = f
		if se := r.Capture.Series; se != nil {
			key := se.Path + "\x00" + se.AppField + "\x00" + se.DayField
			rows, ok := cache[key]
			if !ok {
				var err error
				if rows, err = readStoreSeries(filepath.Join(homePath, filepath.FromSlash(se.Path)), se.AppField, se.DayField); err != nil {
					return nil, err
				}
				cache[key] = rows
			}
			for _, row := range rows {
				collected := row.collected
				if se.Path == filepath.ToSlash(growthASCSalesSeriesRel) {
					collected = salesCollected(collected, salesFetched[row.day])
				}
				if row.day > asOfStr || !cutoff.includes(collected) {
					continue
				}
				if len(se.Cells) > 0 && !row.anyObserved(se.Cells) {
					continue
				}
				f.seriesDays[row.day] = true
				if f.appDays[row.app] == nil {
					f.appDays[row.app] = map[string]bool{}
				}
				f.appDays[row.app][row.day] = true
				if s.appsSeen[row.app] == nil {
					s.appsSeen[row.app] = map[string]bool{}
				}
				s.appsSeen[row.app][r.ID] = true
				if se.DayScope == "account" {
					f.answered[row.day] = "reported"
					if row.final != nil && !*row.final {
						f.notFinal[row.day] = true
					}
				}
			}
			if se.DaysIndex != "" && se.DayScope == "account" {
				idx := salesDays
				if se.DaysIndex != filepath.ToSlash(growthASCSalesDaysIndexRel) {
					idx = nil
					err := readJSONL(filepath.Join(homePath, filepath.FromSlash(se.DaysIndex)), func(line []byte) error {
						var d ascSalesDayIndexRow
						if json.Unmarshal(line, &d) == nil {
							if _, ok := parseGrowthDay(strings.TrimSpace(d.Date)); ok {
								d.Date = strings.TrimSpace(d.Date)
								idx = append(idx, d)
							}
						}
						return nil
					})
					if err != nil {
						return nil, err
					}
				}
				for _, d := range idx {
					if d.Date > asOfStr || !cutoff.includes(d.FetchedOn) {
						continue
					}
					f.index[d.Date] = d
					f.markAnswered(d.Date, d.Status)
					if d.Final != nil {
						f.notFinal[d.Date] = !*d.Final
					}
				}
			}
		}
		if fc := r.Capture.Files; fc != nil {
			re := regexp.MustCompile(fc.PeriodPattern)
			for _, g := range fc.Globs {
				matches, err := filepath.Glob(filepath.Join(homePath, filepath.FromSlash(g)))
				if err != nil {
					return nil, err
				}
				for _, m := range matches {
					if !cutoff.reportFile(m) {
						continue
					}
					base := filepath.Base(m)
					sub := re.FindStringSubmatch(base)
					if sub == nil {
						continue
					}
					period := sub[1]
					if span, ok := storePeriodSpan(r.Grain, period); !ok || growthDayStr(span.start) > asOfStr {
						continue
					}
					status := "reported"
					if strings.Contains(base, ".no-sales.") {
						status = "no_sales"
					}
					f.markAnswered(period, status)
				}
			}
		}
		f.captured = len(f.answered) > 0 || len(f.appDays) > 0
	}
	return s, nil
}

func (f *storeReportFound) markAnswered(period, status string) {
	if status != "reported" && status != "no_sales" {
		return
	}
	if f.answered[period] == "reported" {
		return
	}
	f.answered[period] = status
}

func (r storeSeriesRow) anyObserved(cells []string) bool {
	for _, c := range cells {
		if r.observed[c] {
			return true
		}
	}
	return false
}

func readStoreSeries(path, appField, dayField string) ([]storeSeriesRow, error) {
	var out []storeSeriesRow
	err := readJSONL(path, func(line []byte) error {
		var m map[string]json.RawMessage
		if json.Unmarshal(line, &m) != nil {
			return nil
		}
		row := storeSeriesRow{app: jsonScalar(m, appField), day: jsonScalar(m, dayField), collected: jsonScalar(m, "fetched_on", "pulled_at")}
		if row.app == "" {
			return nil
		}
		if _, ok := parseGrowthDay(row.day); !ok {
			return nil
		}
		if raw, ok := m["final"]; ok {
			var b bool
			if json.Unmarshal(raw, &b) == nil {
				row.final = &b
			}
		}
		if raw, ok := m["metric_evidence"]; ok {
			var ev map[string]struct {
				Status string `json:"status"`
			}
			if json.Unmarshal(raw, &ev) == nil {
				row.observed = map[string]bool{}
				for cell, e := range ev {
					if e.Status == "observed" {
						row.observed[cell] = true
					}
				}
			}
		}
		out = append(out, row)
		return nil
	})
	return out, err
}

type storeSpan struct{ start, end time.Time }

func storePeriodSpan(grain, label string) (storeSpan, bool) {
	switch grain {
	case "day":
		t, ok := parseGrowthDay(label)
		return storeSpan{t, t}, ok
	case "month":
		t, err := time.Parse("2006-01", label)
		if err != nil {
			return storeSpan{}, false
		}
		return storeSpan{t, t.AddDate(0, 1, -1)}, true
	case "fiscal_month":
		return appleFiscalPeriod(label)
	case "week":
		t, ok := parseGrowthDay(label)
		if !ok || t.Weekday() != time.Monday {
			return storeSpan{}, false
		}
		return storeSpan{t, t.AddDate(0, 0, 6)}, true
	}
	return storeSpan{}, false
}

func storePeriodOf(grain string, t time.Time) string {
	switch grain {
	case "day":
		return growthDayStr(t)
	case "month":
		return t.Format("2006-01")
	case "fiscal_month":
		return appleFiscalLabel(t)
	case "week":
		return growthDayStr(t.AddDate(0, 0, -((int(t.Weekday()) + 6) % 7)))
	}
	return ""
}

var appleFiscalWeeks = [12]int{5, 4, 4, 5, 4, 4, 5, 4, 4, 5, 4, 4}

func appleFiscalYearStart(fy int) time.Time {
	t := time.Date(fy-1, time.September, 30, 0, 0, 0, 0, time.UTC)
	for t.Weekday() != time.Saturday {
		t = t.AddDate(0, 0, -1)
	}
	return t.AddDate(0, 0, 1)
}

func appleFiscalPeriod(label string) (storeSpan, bool) {
	t, err := time.Parse("2006-01", label)
	if err != nil {
		return storeSpan{}, false
	}
	fy, p := t.Year(), int(t.Month())
	start := appleFiscalYearStart(fy)
	for i := 0; i < p-1; i++ {
		start = start.AddDate(0, 0, 7*appleFiscalWeeks[i])
	}
	end := start.AddDate(0, 0, 7*appleFiscalWeeks[p-1]-1)
	if p == 12 {
		end = appleFiscalYearStart(fy+1).AddDate(0, 0, -1)
	}
	return storeSpan{start, end}, true
}

func appleFiscalLabel(t time.Time) string {
	fy := t.Year()
	if !t.Before(appleFiscalYearStart(fy + 1)) {
		fy++
	}
	for p := 1; p <= 12; p++ {
		label := time.Date(fy, time.Month(p), 1, 0, 0, 0, 0, time.UTC).Format("2006-01")
		if span, _ := appleFiscalPeriod(label); !t.After(span.end) {
			return label
		}
	}
	return ""
}

func (s *storeReportScan) coverage(reportID string, appIDs []string, account bool, days int) StoreReportCoverage {
	f := s.found[reportID]
	r := f.report
	cov := StoreReportCoverage{ReportID: reportID, Scope: "none", MissingDays: []string{}, NotFinalDays: []string{}}
	if r.Capture.None() {
		cov.State, cov.Note = StoreReportNotCaptured, "No collector captures this report."
		return cov
	}
	cov.Scope = "account"
	if se := r.Capture.Series; se != nil && se.DayScope == "app" {
		cov.Scope = "app"
	}
	if !account && len(appIDs) == 0 {
		cov.State, cov.Note = StoreReportNotApplicable, "No store app id is linked to this product."
		return cov
	}
	if !f.captured {
		cov.State, cov.Note = StoreReportNotCaptured, "The catalog names a capture, but nothing was found under the Compound home."
		return cov
	}
	appPresent := map[string]bool{}
	for _, id := range appIDs {
		for d := range f.appDays[id] {
			appPresent[d] = true
		}
	}
	if account {
		for _, byDay := range f.appDays {
			for d := range byDay {
				appPresent[d] = true
			}
		}
	}
	present := appPresent
	if cov.Scope == "account" {
		present = map[string]bool{}
		for p := range f.answered {
			present[p] = true
		}
		if !account {
			cov.AppNewestDay = newestKey(appPresent)
		}
	}
	if len(present) == 0 {
		cov.State, cov.Note = StoreReportNotCaptured, "The capture has no rows for this app."
		return cov
	}
	labels := growthSortedKeys(present)
	cov.FirstDay, cov.NewestDay = labels[0], labels[len(labels)-1]
	firstSpan, _ := storePeriodSpan(r.Grain, cov.FirstDay)

	lag := r.PublishedAfter.LagDays
	windowStart := s.asOf.AddDate(0, 0, -(days - 1))
	var windowLabels []string
	seen := map[string]bool{}
	for t := windowStart; !t.After(s.asOf); t = t.AddDate(0, 0, 1) {
		if l := storePeriodOf(r.Grain, t); l != "" && !seen[l] {
			seen[l] = true
			windowLabels = append(windowLabels, l)
		}
	}
	lastDue, presentDue, flagged := "", 0, 0
	for _, l := range windowLabels {
		span, ok := storePeriodSpan(r.Grain, l)
		if !ok {
			continue
		}
		due := int(s.asOf.Sub(span.end).Hours()/24) > lag
		switch {
		case !due:
			cov.NotFinalDays = append(cov.NotFinalDays, l)
		case present[l]:
			presentDue++
			lastDue = l
			if f.notFinal[l] {
				cov.NotFinalDays = append(cov.NotFinalDays, l)
				flagged++
			}
		default:
			lastDue = l
			if span.start.After(firstSpan.start) {
				cov.MissingDays = append(cov.MissingDays, l)
			}
		}
	}
	cov.DaysPresent = presentDue
	newestSpan, _ := storePeriodSpan(r.Grain, cov.NewestDay)
	lastDueSpan, hasDue := storePeriodSpan(r.Grain, lastDue)
	grace := 0
	if r.Grain == "day" {
		grace = storeReportDayGrace
	}
	switch {
	case hasDue && int(lastDueSpan.start.Sub(newestSpan.end).Hours()/24) > grace:
		cov.State = StoreReportStale
		cov.Note = "The newest captured " + storeGrainNoun(r.Grain) + " is " + cov.NewestDay + "; " + lastDue + " should be published by now."
	case len(cov.MissingDays) > 0:
		cov.State = StoreReportGaps
		cov.Note = growthCount(float64(len(cov.MissingDays)), storeGrainNoun(r.Grain), storeGrainNoun(r.Grain)+"s") + " missing in the window."
	case flagged > 0 || (presentDue == 0 && len(cov.NotFinalDays) > 0):
		cov.State = StoreReportNotFinal
		cov.Note = "Some " + storeGrainNoun(r.Grain) + "s are captured but not final yet."
	default:
		cov.State = StoreReportFresh
	}
	return cov
}

func storeGrainNoun(grain string) string {
	switch grain {
	case "day":
		return "day"
	case "week":
		return "week"
	}
	return "period"
}

func newestKey(m map[string]bool) string {
	newest := ""
	for k := range m {
		if k > newest {
			newest = k
		}
	}
	return newest
}

func (s *storeReportScan) sortedAppsSeen() []string {
	ids := make([]string, 0, len(s.appsSeen))
	for id := range s.appsSeen {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}
