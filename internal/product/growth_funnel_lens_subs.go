package product

import (
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var growthLensSalesRawRel = filepath.Join("private", "metrics", "raw", "asc-sales")

var growthLensSubsFileRE = regexp.MustCompile(`^(subscription|subscription-event)-(\d{4}-\d{2}-\d{2})\.(tsv|no-data\.json)$`)

var growthLensPayingColumns = []string{"Active Standard Price Subscriptions", "Active Pay Up Front Introductory Offer Subscriptions", "Active Pay As You Go Introductory Offer Subscriptions"}

const growthLensTrialColumn = "Active Free Trial Introductory Offer Subscriptions"

var growthLensEventKinds = map[string]string{
	"start introductory offer":                  "trial_starts",
	"start free trial":                          "trial_starts",
	"paid subscription from introductory offer": "trial_converted",
	"paid subscription from free trial":         "trial_converted",
	"subscribe":                                 "paid_starts",
	"renew":                                     "renewals",
	"renewal from billing retry":                "renewals",
	"cancel":                                    "cancels",
	"refund":                                    "refunds",
	"reactivate":                                "came_back",
	"reactivate with upgrade":                   "came_back",
	"reactivate with downgrade":                 "came_back",
	"reactivate with crossgrade":                "came_back",
}

type GrowthLensSubscriptions struct {
	Date         string                        `json:"date"`
	Paying       *float64                      `json:"paying"`
	Trials       *float64                      `json:"trials"`
	Daily        []GrowthLensSubscriptionsDay  `json:"daily"`
	Events       *GrowthLensSubscriptionEvents `json:"events"`
	EventsWhyNot string                        `json:"events_why_not"`
}

type GrowthLensSubscriptionsDay struct {
	Date   string   `json:"date"`
	Paying *float64 `json:"paying"`
	Trials *float64 `json:"trials"`
}

type GrowthLensSubscriptionEvents struct {
	WindowStart    string  `json:"window_start"`
	WindowEnd      string  `json:"window_end"`
	TrialStarts    float64 `json:"trial_starts"`
	TrialConverted float64 `json:"trial_converted"`
	PaidStarts     float64 `json:"paid_starts"`
	Renewals       float64 `json:"renewals"`
	Cancels        float64 `json:"cancels"`
	Refunds        float64 `json:"refunds"`
	CameBack       float64 `json:"came_back"`
}

type growthLensSubsInputs struct {
	states map[string]growthLensSubsState
	events map[string]growthLensSubsEvents
}

type growthLensSubsState struct {
	payingKnown, trialsKnown bool
	apps                     map[string]*growthLensSubsCount
}

type growthLensSubsCount struct {
	paying, trials       float64
	payingBad, trialsBad bool
}

type growthLensSubsEvents struct {
	apps map[string]map[string]map[string]float64
}

type growthLensSubsPick struct {
	folder string
	tsv    bool
	path   string
}

func loadGrowthLensSubs(homePath string, cutoff growthCutoff) (growthLensSubsInputs, error) {
	out := growthLensSubsInputs{states: map[string]growthLensSubsState{}, events: map[string]growthLensSubsEvents{}}
	root := filepath.Join(homePath, growthLensSalesRawRel)
	folders, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return out, nil
		}
		return out, err
	}
	picks := map[string]growthLensSubsPick{}
	for _, folder := range folders {
		if !folder.IsDir() || !cutoff.includes(folder.Name()) {
			continue
		}
		files, err := os.ReadDir(filepath.Join(root, folder.Name()))
		if err != nil {
			continue
		}
		for _, f := range files {
			m := growthLensSubsFileRE.FindStringSubmatch(f.Name())
			if m == nil || f.IsDir() {
				continue
			}
			if _, ok := parseGrowthDay(m[2]); !ok {
				continue
			}
			key := m[1] + "|" + m[2]
			pick := growthLensSubsPick{folder: folder.Name(), tsv: m[3] == "tsv", path: filepath.Join(root, folder.Name(), f.Name())}
			prev, seen := picks[key]
			if seen && (prev.folder > pick.folder || (prev.folder == pick.folder && prev.tsv)) {
				continue
			}
			picks[key] = pick
		}
	}
	for _, key := range growthSortedKeys(picks) {
		pick := picks[key]
		stem, day, _ := strings.Cut(key, "|")
		if !pick.tsv {
			if stem == "subscription-event" {
				out.events[day] = growthLensSubsEvents{apps: map[string]map[string]map[string]float64{}}
			}
			continue
		}
		b, err := os.ReadFile(pick.path)
		if err != nil {
			continue
		}
		header, rows := growthLensTSV(b)
		if header == nil {
			continue
		}
		if stem == "subscription" {
			if st, ok := growthLensSubsStateOf(header, rows); ok {
				out.states[day] = st
			}
			continue
		}
		if ev, ok := growthLensSubsEventsOf(header, rows, day); ok {
			out.events[day] = ev
		}
	}
	return out, nil
}

func growthLensTSV(b []byte) (map[string]int, [][]string) {
	lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) == "" {
		return nil, nil
	}
	header := map[string]int{}
	for i, name := range strings.Split(lines[0], "\t") {
		name = strings.TrimSpace(name)
		if _, dup := header[name]; dup {
			return nil, nil
		}
		header[name] = i
	}
	var rows [][]string
	for _, line := range lines[1:] {
		if strings.TrimSpace(line) != "" {
			rows = append(rows, strings.Split(line, "\t"))
		}
	}
	return header, rows
}

func growthLensCell(row []string, i int) (string, bool) {
	if i < 0 || i >= len(row) {
		return "", false
	}
	return strings.TrimSpace(row[i]), true
}

func growthLensCount(row []string, i int) (float64, bool) {
	s, ok := growthLensCell(row, i)
	if !ok {
		return 0, false
	}
	if s == "" {
		return 0, true
	}
	v, err := strconv.ParseFloat(strings.ReplaceAll(s, ",", ""), 64)
	if err != nil || v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

func growthLensSubsStateOf(header map[string]int, rows [][]string) (growthLensSubsState, bool) {
	appCol, ok := header["App Apple ID"]
	if !ok {
		return growthLensSubsState{}, false
	}
	st := growthLensSubsState{payingKnown: true, apps: map[string]*growthLensSubsCount{}}
	payCols := make([]int, 0, len(growthLensPayingColumns))
	for _, name := range growthLensPayingColumns {
		i, ok := header[name]
		st.payingKnown = st.payingKnown && ok
		payCols = append(payCols, i)
	}
	trialCol, trialsKnown := header[growthLensTrialColumn]
	st.trialsKnown = trialsKnown
	for _, row := range rows {
		id, ok := growthLensCell(row, appCol)
		if !ok || id == "" {
			continue
		}
		c := st.apps[id]
		if c == nil {
			c = &growthLensSubsCount{}
			st.apps[id] = c
		}
		if st.payingKnown {
			for _, i := range payCols {
				v, ok := growthLensCount(row, i)
				c.paying += v
				c.payingBad = c.payingBad || !ok
			}
		}
		if st.trialsKnown {
			v, ok := growthLensCount(row, trialCol)
			c.trials += v
			c.trialsBad = c.trialsBad || !ok
		}
	}
	return st, true
}

func growthLensSubsEventsOf(header map[string]int, rows [][]string, day string) (growthLensSubsEvents, bool) {
	appCol, ok1 := header["App Apple ID"]
	eventCol, ok2 := header["Event"]
	if !ok1 || !ok2 {
		return growthLensSubsEvents{}, false
	}
	dateCol, hasDate := header["Event Date"]
	qtyCol, hasQty := header["Quantity"]
	ev := growthLensSubsEvents{apps: map[string]map[string]map[string]float64{}}
	for _, row := range rows {
		id, ok := growthLensCell(row, appCol)
		name, _ := growthLensCell(row, eventCol)
		if !ok || id == "" || name == "" {
			continue
		}
		date := day
		if hasDate {
			if d, ok := growthLensCell(row, dateCol); ok {
				if _, valid := parseGrowthDay(d); valid {
					date = d
				}
			}
		}
		qty := 1.0
		if hasQty {
			s, _ := growthLensCell(row, qtyCol)
			v, ok := growthLensCount(row, qtyCol)
			if !ok {
				continue
			}
			if s != "" {
				qty = v
			}
		}
		if ev.apps[id] == nil {
			ev.apps[id] = map[string]map[string]float64{}
		}
		if ev.apps[id][date] == nil {
			ev.apps[id][date] = map[string]float64{}
		}
		ev.apps[id][date][""] += qty
		if kind := growthLensEventKinds[strings.ToLower(name)]; kind != "" {
			ev.apps[id][date][kind] += qty
		}
	}
	return ev, true
}

func growthLensSubscriptionsFor(in growthLensSubsInputs, ids []string, asOf, from, to string) *GrowthLensSubscriptions {
	out := &GrowthLensSubscriptions{Daily: []GrowthLensSubscriptionsDay{}}
	seen := false
	for _, day := range growthSortedKeys(in.states) {
		if day > asOf {
			continue
		}
		st := in.states[day]
		paying, trials := 0.0, 0.0
		payBad, trialBad := !st.payingKnown, !st.trialsKnown
		for _, id := range ids {
			if c := st.apps[id]; c != nil {
				seen = true
				paying, trials = paying+c.paying, trials+c.trials
				payBad, trialBad = payBad || c.payingBad, trialBad || c.trialsBad
			}
		}
		d := GrowthLensSubscriptionsDay{Date: day}
		if !payBad {
			d.Paying = growthPtr(paying)
		}
		if !trialBad {
			d.Trials = growthPtr(trials)
		}
		out.Daily = append(out.Daily, d)
	}
	counts := map[string]float64{}
	fetched, rows := false, false
	for day, ev := range in.events {
		if day >= from && day <= to {
			fetched = true
		}
		for _, id := range ids {
			for date, kinds := range ev.apps[id] {
				if date > asOf {
					continue
				}
				seen = true
				if date < from || date > to {
					continue
				}
				rows = true
				for kind, v := range kinds {
					counts[kind] += v
				}
			}
		}
	}
	if !seen {
		return nil
	}
	sort.SliceStable(out.Daily, func(i, j int) bool { return out.Daily[i].Date < out.Daily[j].Date })
	if n := len(out.Daily); n > 0 {
		out.Date, out.Paying, out.Trials = out.Daily[n-1].Date, out.Daily[n-1].Paying, out.Daily[n-1].Trials
	}
	switch {
	case rows:
		out.Events = &GrowthLensSubscriptionEvents{WindowStart: from, WindowEnd: to, TrialStarts: counts["trial_starts"], TrialConverted: counts["trial_converted"],
			PaidStarts: counts["paid_starts"], Renewals: counts["renewals"], Cancels: counts["cancels"], Refunds: counts["refunds"], CameBack: counts["came_back"]}
	case fetched:
		out.EventsWhyNot = "Apple's subscription event report has no rows for these days yet."
	default:
		out.EventsWhyNot = "Apple's subscription event report has not been fetched for these days."
	}
	return out
}
