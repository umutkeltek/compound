package product

import (
	"encoding/json"
	"math"
	"path/filepath"
	"strings"
)

var growthLensGA4Rel = filepath.Join("private", "metrics", "raw", "ga4", "series.jsonl")

type GrowthLensWeb struct {
	WindowStart           string   `json:"window_start"`
	WindowEnd             string   `json:"window_end"`
	Sites                 []string `json:"sites"`
	GoogleImpressions     *float64 `json:"google_impressions"`
	GoogleClicks          *float64 `json:"google_clicks"`
	SiteVisits            *float64 `json:"site_visits"`
	StorePageViewsFromWeb *float64 `json:"store_page_views_from_web"`
	DownloadsFromWeb      *float64 `json:"downloads_from_web"`
	DaysReported          int      `json:"days_reported"`
	Note                  string   `json:"note"`
	days                  map[string]bool
}

type growthLensGA4Property struct {
	labels map[string]bool
	days   map[string]growthLensGA4Day
}

type growthLensGA4Day struct {
	sessions float64
	pulledAt string
}

type growthLensGA4Line struct {
	Property string   `json:"property"`
	Label    string   `json:"label"`
	Date     string   `json:"date"`
	PulledAt string   `json:"pulled_at"`
	Sessions *float64 `json:"sessions"`
}

func loadGrowthLensGA4(homePath string, cutoff growthCutoff) (map[string]*growthLensGA4Property, error) {
	out := map[string]*growthLensGA4Property{}
	err := readJSONL(filepath.Join(homePath, growthLensGA4Rel), func(line []byte) error {
		var l growthLensGA4Line
		if json.Unmarshal(line, &l) != nil || !cutoff.includes(l.PulledAt) || l.Sessions == nil || *l.Sessions < 0 || math.IsNaN(*l.Sessions) || math.IsInf(*l.Sessions, 0) {
			return nil
		}
		property, date := strings.TrimSpace(l.Property), strings.TrimSpace(l.Date)
		if _, ok := parseGrowthDay(date); !ok || property == "" {
			return nil
		}
		p := out[property]
		if p == nil {
			p = &growthLensGA4Property{labels: map[string]bool{}, days: map[string]growthLensGA4Day{}}
			out[property] = p
		}
		if label := strings.TrimSpace(l.Label); label != "" {
			p.labels[label] = true
		}
		if prev, ok := p.days[date]; ok && prev.pulledAt > l.PulledAt {
			return nil
		}
		p.days[date] = growthLensGA4Day{sessions: *l.Sessions, pulledAt: l.PulledAt}
		return nil
	})
	return out, err
}

var growthLensGSCRel = filepath.Join("private", "metrics", "raw", "gsc", "series.jsonl")

type growthLensGSCDay struct {
	clicks, impressions float64
	pulledAt            string
}

type growthLensGSCLine struct {
	Site        string   `json:"site"`
	Date        string   `json:"date"`
	PulledAt    string   `json:"pulled_at"`
	Clicks      *float64 `json:"clicks"`
	Impressions *float64 `json:"impressions"`
}

func growthLensGoodCount(v *float64) bool {
	return v != nil && *v >= 0 && !math.IsNaN(*v) && !math.IsInf(*v, 0)
}

func loadGrowthLensGSC(homePath string, cutoff growthCutoff) (map[string]map[string]growthLensGSCDay, error) {
	out := map[string]map[string]growthLensGSCDay{}
	err := readJSONL(filepath.Join(homePath, growthLensGSCRel), func(line []byte) error {
		var l growthLensGSCLine
		if json.Unmarshal(line, &l) != nil || !cutoff.includes(l.PulledAt) || !growthLensGoodCount(l.Clicks) || !growthLensGoodCount(l.Impressions) {
			return nil
		}
		site, date := growthLensSiteName(l.Site), strings.TrimSpace(l.Date)
		if _, ok := parseGrowthDay(date); !ok || site == "" {
			return nil
		}
		days := out[site]
		if days == nil {
			days = map[string]growthLensGSCDay{}
			out[site] = days
		}
		if prev, ok := days[date]; ok && prev.pulledAt > l.PulledAt {
			return nil
		}
		days[date] = growthLensGSCDay{clicks: *l.Clicks, impressions: *l.Impressions, pulledAt: l.PulledAt}
		return nil
	})
	return out, err
}

func growthLensSiteName(site string) string {
	site = strings.ToLower(strings.TrimSpace(site))
	site = strings.TrimPrefix(site, "sc-domain:")
	site = strings.TrimPrefix(strings.TrimPrefix(site, "https://"), "http://")
	return strings.TrimSuffix(site, "/")
}

func (g *growthGroup) noteWebSites(metric string, refs []string) {
	if !strings.HasPrefix(metric, "gsc_") {
		return
	}
	for _, ref := range refs {
		site, ok := strings.CutPrefix(strings.TrimSpace(ref), "gsc:site:")
		if site = growthLensSiteName(site); !ok || site == "" {
			continue
		}
		if g.webSites == nil {
			g.webSites = map[string]bool{}
		}
		g.webSites[site] = true
	}
}

func (c growthCtx) lensGA4(g *growthGroup, productID string) []*growthLensGA4Property {
	slug := strings.TrimPrefix(productID, "product:")
	named := map[string]bool{}
	for predicate, value := range g.claims {
		if strings.Contains(strings.ToLower(predicate), "ga4") {
			named[strings.TrimPrefix(strings.TrimSpace(value), "properties/")] = true
		}
	}
	var out []*growthLensGA4Property
	for _, id := range growthSortedKeys(c.world.lens.ga4) {
		if p := c.world.lens.ga4[id]; named[id] || p.labels[slug] {
			out = append(out, p)
		}
	}
	return out
}

func growthLensWindowSum(m map[string]float64, from, to string, days map[string]bool) *float64 {
	sum, n := 0.0, 0
	for d, v := range m {
		if d >= from && d <= to {
			sum += v
			n++
			days[d] = true
		}
	}
	if n == 0 {
		return nil
	}
	return growthPtr(sum)
}

func (c growthCtx) lensWeb(g *growthGroup, app GrowthApp, cells map[string][]growthLensCells, from, to string) *GrowthLensWeb {
	w := &GrowthLensWeb{WindowStart: from, WindowEnd: to, Sites: growthSortedKeys(g.webSites), days: map[string]bool{}}
	clicks, impressions := map[string]float64{}, map[string]float64{}
	for _, site := range w.Sites {
		for d, day := range c.world.lens.gsc[site] {
			clicks[d] += day.clicks
			impressions[d] += day.impressions
		}
	}
	if len(clicks) == 0 {
		clicks, impressions = g.daily["gsc_clicks"], g.daily["gsc_impressions"]
	}
	w.GoogleImpressions = growthLensWindowSum(impressions, from, to, w.days)
	w.GoogleClicks = growthLensWindowSum(clicks, from, to, w.days)
	properties := c.lensGA4(g, app.ProductID)
	visits := map[string]float64{}
	for _, p := range properties {
		for d, day := range p.days {
			if d >= from && d <= to {
				visits[d] += day.sessions
			}
		}
	}
	w.SiteVisits = growthLensWindowSum(visits, from, to, w.days)
	views, downloads := map[string]float64{}, map[string]float64{}
	for d, list := range cells {
		for _, cl := range list {
			if cl.split != nil {
				views[d] += cl.split.cells[2][1]
				downloads[d] += cl.split.cells[2][2]
			}
		}
	}
	w.StorePageViewsFromWeb = growthLensWindowSum(views, from, to, w.days)
	w.DownloadsFromWeb = growthLensWindowSum(downloads, from, to, w.days)
	google := w.GoogleImpressions != nil || w.GoogleClicks != nil
	if len(w.Sites) == 0 && !google && len(properties) == 0 && w.StorePageViewsFromWeb == nil {
		return nil
	}
	w.DaysReported = len(w.days)
	var note []string
	switch {
	case len(w.Sites) == 0 && !google:
		note = append(note, "No Search Console site is linked to this app.")
	case !google:
		note = append(note, "No Google numbers for these days.")
	}
	switch {
	case len(properties) == 0:
		note = append(note, "No site-visit numbers for this app's site.")
	case w.SiteVisits == nil:
		note = append(note, "No site-visit numbers for these days.")
	}
	if w.StorePageViewsFromWeb == nil {
		note = append(note, "No App Store numbers by source for these days.")
	}
	w.Note = strings.Join(note, " ")
	return w
}

func growthLensAddPtr(sum **float64, v *float64) {
	if v == nil {
		return
	}
	if *sum == nil {
		*sum = growthPtr(0)
	}
	**sum = growthRound(**sum + *v)
}

func growthLensWebSum(lenses []*GrowthFunnelLens, from, to string) *GrowthLensWeb {
	var out *GrowthLensWeb
	sites := map[string]bool{}
	for _, l := range lenses {
		if l.Web == nil {
			continue
		}
		if out == nil {
			out = &GrowthLensWeb{WindowStart: from, WindowEnd: to, days: map[string]bool{}}
		}
		for _, s := range l.Web.Sites {
			sites[s] = true
		}
		for d := range l.Web.days {
			out.days[d] = true
		}
		growthLensAddPtr(&out.GoogleImpressions, l.Web.GoogleImpressions)
		growthLensAddPtr(&out.GoogleClicks, l.Web.GoogleClicks)
		growthLensAddPtr(&out.SiteVisits, l.Web.SiteVisits)
		growthLensAddPtr(&out.StorePageViewsFromWeb, l.Web.StorePageViewsFromWeb)
		growthLensAddPtr(&out.DownloadsFromWeb, l.Web.DownloadsFromWeb)
	}
	if out == nil {
		return nil
	}
	out.Sites, out.DaysReported = growthSortedKeys(sites), len(out.days)
	var note []string
	if out.GoogleImpressions == nil && out.GoogleClicks == nil {
		note = append(note, "No Google numbers for these days.")
	}
	if out.SiteVisits == nil {
		note = append(note, "No site-visit numbers for these days.")
	}
	if out.StorePageViewsFromWeb == nil {
		note = append(note, "No App Store numbers by source for these days.")
	}
	out.Note = strings.Join(note, " ")
	return out
}
