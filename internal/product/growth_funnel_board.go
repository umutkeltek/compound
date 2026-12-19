package product

import (
	"fmt"
	"math"
	"sort"
)

type GrowthFunnelBoard struct {
	CameBack     map[string][]GrowthReturnDay `json:"came_back,omitempty"`
	WindowStart  string                       `json:"window_start"`
	WindowEnd    string                       `json:"window_end"`
	Middle       map[string]float64           `json:"middle"`
	Apps         []GrowthFunnelBoardApp       `json:"apps"`
	All          *GrowthFunnelBoardApp        `json:"all"`
	TooFew       []string                     `json:"too_few"`
	FreeByDesign []string                     `json:"free_by_design"`
	Lens         *GrowthFunnelLens            `json:"lens"`
}

type GrowthFunnelBoardApp struct {
	ProductID   string                   `json:"product_id"`
	Name        string                   `json:"name"`
	Model       string                   `json:"model"`
	Transitions []GrowthFunnelTransition `json:"transitions"`
	BiggestLeak *GrowthFunnelLeak        `json:"biggest_leak"`
	Worth       *GrowthFunnelWorth       `json:"worth"`
	AppCount    int                      `json:"app_count,omitempty"`
}

type GrowthFunnelTransition struct {
	ID             string   `json:"id"`
	From           string   `json:"from"`
	To             string   `json:"to"`
	Rate           *float64 `json:"rate"`
	PreviousRate   *float64 `json:"previous_rate"`
	Middle         *float64 `json:"middle"`
	NFrom          float64  `json:"n_from"`
	NTo            float64  `json:"n_to"`
	Judgeable      bool     `json:"judgeable"`
	Tone           string   `json:"tone"`
	ComparisonNote string   `json:"comparison_note,omitempty"`

	rate, previousRate, middle       float64
	hasPrevious, hasMiddle, paidFall bool
}

type GrowthFunnelLeak struct {
	TransitionID string `json:"transition_id"`
	Kind         string `json:"kind"`
	Sentence     string `json:"sentence"`
}

type GrowthFunnelWorth struct {
	USDMonth       *float64 `json:"usd_month"`
	DownloadsMonth *float64 `json:"downloads_month"`
	Basis          string   `json:"basis"`
}

const (
	GrowthLeakBelowMiddle = "below_middle"
	GrowthLeakFell        = "fell"
	growthToneGood        = "good"
	growthToneBad         = "bad"
	growthToneNeutral     = "neutral"
)

const (
	growthBoardMinImpressions = 300
	growthBoardMinFrom        = 30
	growthBoardMinTo          = 3
	growthBoardGoodLift       = 1.15
)

var growthPaidSteps = map[string]bool{"purchases": true, "first_payments": true}

var growthBoardSkipSteps = map[string]bool{"refunds": true, "trials": true, "renewals": true}

var growthStepWords = map[string]string{
	"impressions":          "saw it in the store",
	"product_page_views":   "opened the store page",
	"first_time_downloads": "downloaded",
	"opened_app":           "opened the app",
	"activation":           "reached the value moment",
	"paywall_views":        "reached the paywall",
	"purchases":            "paid",
	"trials":               "started a trial",
	"first_payments":       "made a first payment",
	"renewals":             "renewed",
	"came_back_d7":         "came back on day 7",
}

var growthStepPeople = map[string]string{
	"impressions":          "people who saw it",
	"product_page_views":   "page visitors",
	"first_time_downloads": "downloaders",
	"opened_app":           "people who opened it",
	"activation":           "activated people",
	"paywall_views":        "people at the paywall",
	"purchases":            "buyers",
	"trials":               "trial starters",
	"first_payments":       "first payers",
}

type growthBoardStep struct {
	id       string
	v        float64
	previous *float64
}

func growthBoardSteps(app GrowthApp) []growthBoardStep {
	var out []growthBoardStep
	for _, f := range app.Funnel {
		if f.Value == nil || f.Sample || growthBoardSkipSteps[f.ID] || (f.Status != GrowthMeasured && f.Status != GrowthPartial) {
			continue
		}
		out = append(out, growthBoardStep{id: f.ID, v: *f.Value, previous: f.Previous})
	}
	return out
}

func growthTransitionID(from, to string) string { return from + "_to_" + to }

func growthBoardTransitions(steps []growthBoardStep) []GrowthFunnelTransition {
	var out []GrowthFunnelTransition
	for i := 1; i < len(steps); i++ {
		a, b := steps[i-1], steps[i]
		t := GrowthFunnelTransition{ID: growthTransitionID(a.id, b.id), From: a.id, To: b.id, NFrom: a.v, NTo: b.v, Tone: growthToneNeutral}
		if a.v > 0 {
			t.rate = b.v / a.v
			t.Rate = growthPtr(t.rate)
		}
		if a.previous != nil && b.previous != nil && *a.previous > 0 {
			t.previousRate, t.hasPrevious = *b.previous / *a.previous, true
			t.PreviousRate = growthPtr(t.previousRate)
		}
		enoughTo := b.v >= growthBoardMinTo
		if growthPaidSteps[b.id] && b.previous != nil && *b.previous >= growthBoardMinTo {
			enoughTo = true
		}
		t.Judgeable = t.Rate != nil && a.v >= growthBoardMinFrom && enoughTo
		if growthPaidSteps[b.id] && t.Rate != nil && t.hasPrevious && t.rate < t.previousRate {
			t.paidFall = t.Judgeable && growthFisherBelowTenth(b.v, a.v, *b.previous, *a.previous)
			if !t.paidFall {
				t.ComparisonNote = fmt.Sprintf("too few to call: %v of %v against %v of %v", b.v, a.v, *b.previous, *a.previous)
			}
		}
		out = append(out, t)
	}
	return out
}

func growthStageValue(app GrowthApp, id string) (float64, bool) {
	for _, f := range app.Funnel {
		if f.ID == id && f.Value != nil && !f.Sample && (f.Status == GrowthMeasured || f.Status == GrowthPartial) {
			return *f.Value, true
		}
	}
	return 0, false
}

func growthFreeByDesign(app GrowthApp) bool {
	return app.Model == GrowthModelFree && (app.ModelSource == growthModelFromAppFunnel || app.ModelSource == growthModelFromProfile)
}

func growthMedian(xs []float64) float64 {
	sort.Float64s(xs)
	n := len(xs)
	if n%2 == 1 {
		return xs[n/2]
	}
	return (xs[n/2-1] + xs[n/2]) / 2
}

func buildGrowthFunnelBoard(apps []GrowthApp, windowStart, windowEnd string, windowDays int) *GrowthFunnelBoard {
	board := &GrowthFunnelBoard{WindowStart: windowStart, WindowEnd: windowEnd, Middle: map[string]float64{}, Apps: []GrowthFunnelBoardApp{}, TooFew: []string{}, FreeByDesign: []string{}}
	type entry struct {
		app   GrowthApp
		steps []growthBoardStep
		ts    []GrowthFunnelTransition
	}
	var judged []entry
	pool := map[string][]float64{}
	for _, app := range apps {
		for _, stage := range app.Funnel {
			if stage.ID == "came_back" {
				if board.CameBack == nil {
					board.CameBack = map[string][]GrowthReturnDay{}
				}
				board.CameBack[app.ProductID] = stage.Returns
			}
		}
		steps := growthBoardSteps(app)
		if len(steps) == 0 {
			continue
		}
		impressions, _ := growthStageValue(app, "impressions")
		if impressions < growthBoardMinImpressions {
			board.TooFew = append(board.TooFew, app.ProductID)
			continue
		}
		e := entry{app: app, steps: steps, ts: growthBoardTransitions(steps)}
		for _, t := range e.ts {
			if t.Rate != nil {
				pool[t.ID] = append(pool[t.ID], t.rate)
			}
		}
		if growthFreeByDesign(app) {
			board.FreeByDesign = append(board.FreeByDesign, app.ProductID)
			continue
		}
		judged = append(judged, e)
	}
	middle := map[string]float64{}
	for id, rates := range pool {
		middle[id] = growthMedian(rates)
		board.Middle[id] = growthRound(middle[id])
	}
	month := 30.0 / float64(max(windowDays, 1))
	for _, e := range judged {
		row := GrowthFunnelBoardApp{ProductID: e.app.ProductID, Name: e.app.Name, Model: e.app.Model, Transitions: e.ts}
		for i := range row.Transitions {
			t := &row.Transitions[i]
			if m, ok := middle[t.ID]; ok {
				t.Middle, t.middle, t.hasMiddle = growthPtr(m), m, true
				if t.Judgeable && t.rate > m*growthBoardGoodLift {
					t.Tone = growthToneGood
				}
			}
		}
		row.BiggestLeak, row.Worth = growthBiggestLeak(e.app, row.Transitions, windowStart, windowEnd, month)
		if row.BiggestLeak != nil {
			for i := range row.Transitions {
				if row.Transitions[i].ID == row.BiggestLeak.TransitionID {
					row.Transitions[i].Tone = growthToneBad
				}
			}
		}
		board.Apps = append(board.Apps, row)
	}
	sort.SliceStable(board.Apps, func(i, j int) bool {
		a, b := board.Apps[i], board.Apps[j]
		au, bu := growthWorthUSD(a.Worth), growthWorthUSD(b.Worth)
		if au != bu {
			return au > bu
		}
		ad, bd := growthWorthDownloads(a.Worth), growthWorthDownloads(b.Worth)
		if ad != bd {
			return ad > bd
		}
		return a.ProductID < b.ProductID
	})
	sort.Strings(board.TooFew)
	sort.Strings(board.FreeByDesign)
	board.All = growthBoardAll(apps)
	return board
}

func growthWorthUSD(w *GrowthFunnelWorth) float64 {
	if w == nil || w.USDMonth == nil {
		return -1
	}
	return *w.USDMonth
}

func growthWorthDownloads(w *GrowthFunnelWorth) float64 {
	if w == nil || w.DownloadsMonth == nil {
		return -1
	}
	return *w.DownloadsMonth
}

type growthLeakCandidate struct {
	t      GrowthFunnelTransition
	kind   string
	target float64
	worth  *GrowthFunnelWorth
}

func growthBiggestLeak(app GrowthApp, ts []GrowthFunnelTransition, from, to string, month float64) (*GrowthFunnelLeak, *GrowthFunnelWorth) {
	var below, fell *growthLeakCandidate
	for i, t := range ts {
		if !t.Judgeable {
			continue
		}
		if t.hasMiddle && t.rate*growthBoardGoodLift < t.middle && !growthPaidSteps[t.To] {
			gap := (t.middle - t.rate) / t.middle
			if below == nil || gap > (below.t.middle-below.t.rate)/below.t.middle {
				below = &growthLeakCandidate{t: t, kind: GrowthLeakBelowMiddle, target: t.middle}
				below.worth = growthLeakWorth(app, ts, i, t.middle, from, to, month)
			}
		}
		if t.paidFall {
			drop := (t.previousRate - t.rate) / t.previousRate
			if fell == nil || drop > (fell.t.previousRate-fell.t.rate)/fell.t.previousRate {
				fell = &growthLeakCandidate{t: t, kind: GrowthLeakFell, target: t.previousRate}
				fell.worth = growthLeakWorth(app, ts, i, t.previousRate, from, to, month)
			}
		}
	}
	pick := below
	if fell != nil && (pick == nil || growthWorthUSD(fell.worth) > growthWorthUSD(pick.worth) ||
		(growthWorthUSD(fell.worth) == growthWorthUSD(pick.worth) && growthWorthDownloads(fell.worth) > growthWorthDownloads(pick.worth))) {
		pick = fell
	}
	if pick == nil {
		return nil, nil
	}
	return &GrowthFunnelLeak{TransitionID: pick.t.ID, Kind: pick.kind, Sentence: growthLeakSentence(pick.t, pick.kind)}, pick.worth
}

func growthRatePct(v float64) string {
	return fmt.Sprintf("%.1f%%", v*100)
}

func growthLeakSentence(t GrowthFunnelTransition, kind string) string {
	who, did := growthStepPeople[t.From], growthStepWords[t.To]
	if who == "" {
		who = "people"
	}
	if kind == GrowthLeakFell {
		return fmt.Sprintf("Fewer %s %s: %s, down from %s in the window before.", who, did, growthRatePct(*t.Rate), growthRatePct(*t.PreviousRate))
	}
	return fmt.Sprintf("Fewer %s %s than in your other apps: %s, against a middle of %s.", who, did, growthRatePct(*t.Rate), growthRatePct(*t.Middle))
}

func growthLeakWorth(app GrowthApp, ts []GrowthFunnelTransition, at int, target float64, from, to string, month float64) *GrowthFunnelWorth {
	t := ts[at]
	extra := (target - t.rate) * t.NFrom
	w := &GrowthFunnelWorth{}
	paidAt := -1
	for i := at; i < len(ts); i++ {
		if growthPaidSteps[ts[i].To] {
			paidAt = i
			break
		}
	}
	downloadsAt := -1
	for i := at; i < len(ts); i++ {
		if ts[i].To == "first_time_downloads" {
			downloadsAt = i
			break
		}
	}
	if downloadsAt >= 0 {
		d := extra
		for i := at + 1; i <= downloadsAt; i++ {
			d *= growthRate(ts[i])
		}
		d = math.Floor(d * month)
		w.DownloadsMonth = &d
	}
	purchases, hasPurchases := app.Kpis["iap_units"], false
	proceeds := app.Kpis["proceeds_usd"]
	if purchases.Value != nil && *purchases.Value >= growthBoardMinTo && proceeds.Value != nil {
		hasPurchases = true
	}
	if paidAt >= 0 && hasPurchases {
		u := extra
		for i := at + 1; i <= paidAt; i++ {
			u *= growthRate(ts[i])
		}
		u = math.Round(u * (*proceeds.Value / *purchases.Value) * month)
		w.USDMonth = &u
	}
	if w.USDMonth == nil && w.DownloadsMonth == nil {
		return nil
	}
	w.Basis = growthWorthBasis(t, target, from, to, w)
	return w
}

func growthRate(t GrowthFunnelTransition) float64 { return t.rate }

func growthWorthBasis(t GrowthFunnelTransition, target float64, from, to string, w *GrowthFunnelWorth) string {
	s := fmt.Sprintf("If this step went from %s to %s on %s %s from %s to %s, with every later step unchanged", growthRatePct(*t.Rate), growthRatePct(target), growthThousands(fmt.Sprintf("%.0f", t.NFrom)), growthStepPeople[t.From], from, to)
	if w.USDMonth != nil {
		s += ", at the window's proceeds per purchase"
	}
	return s + ". Downloads are rounded down."
}

func growthBoardAll(apps []GrowthApp) *GrowthFunnelBoardApp {
	ids := []string{"impressions", "product_page_views", "first_time_downloads", "purchases"}
	sum := map[string]float64{}
	prev := map[string]float64{}
	prevAll := map[string]bool{}
	count := 0
	for _, id := range ids {
		prevAll[id] = true
	}
	for _, app := range apps {
		seen := false
		for _, id := range ids {
			v, ok := growthStageValue(app, id)
			var p *float64
			if id == "purchases" {
				if k := app.Kpis["iap_units"]; k.Value != nil {
					v, ok, p = *k.Value, true, k.Previous
				}
			} else if ok {
				for _, f := range app.Funnel {
					if f.ID == id {
						p = f.Previous
					}
				}
			}
			if !ok {
				continue
			}
			seen = true
			sum[id] += v
			if p != nil {
				prev[id] += *p
			} else {
				prevAll[id] = false
			}
		}
		if seen {
			count++
		}
	}
	if count == 0 {
		return nil
	}
	var steps []growthBoardStep
	for _, id := range ids {
		s := growthBoardStep{id: id, v: sum[id]}
		if prevAll[id] {
			p := prev[id]
			s.previous = &p
		}
		steps = append(steps, s)
	}
	return &GrowthFunnelBoardApp{ProductID: "all", Name: "All apps", Model: "mixed", Transitions: growthBoardTransitions(steps), AppCount: count}
}
