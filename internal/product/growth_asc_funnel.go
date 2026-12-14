package product

import (
	"encoding/json"
	"path/filepath"
	"strings"
)

var growthASCFunnelSeriesRel = filepath.Join("private", "metrics", "raw", "asc-funnel", "daily-app-series.jsonl")

var growthASCFunnelCells = []struct{ cell, metric, report string }{
	{"impressions", "app_store_connect_impressions", "discovery_and_engagement"},
	{"product_page_views", "app_store_connect_product_page_views", "discovery_and_engagement"},
	{"first_time_downloads", "app_store_connect_first_time_downloads", "downloads"},
	{"sessions", growthSessionsMetric, "sessions"},
	{"app_installs", "app_store_connect_app_installs", "installs_deletions"},
	{"app_deletions", "app_store_connect_app_deletions", "installs_deletions"},
	{"subscription_trial_starts", growthTrialStartsMetric, "subscription_events"},
	{"subscription_paid_starts", growthPaidStartsMetric, "subscription_events"},
	{"subscription_renewals", growthRenewalsMetric, "subscription_events"},
	{"subscription_churn", "app_store_connect_subscription_churn", "subscription_events"},
	{"subscription_active", "app_store_connect_subscription_active", "subscription_state"},
}

const (
	growthSessionsMetric    = "app_store_connect_sessions"
	growthTrialStartsMetric = "app_store_connect_subscription_trial_starts"
	growthPaidStartsMetric  = "app_store_connect_subscription_paid_starts"
	growthRenewalsMetric    = "app_store_connect_subscription_renewals"
)

type growthASCFunnelPoint struct {
	appID, date, metric string
	v                   float64
}

func loadGrowthASCFunnelSeries(homePath string, cutoff growthCutoff) ([]growthASCFunnelPoint, error) {
	var rows []ascFunnelSeriesRow
	count := map[string]int{}
	err := readJSONL(filepath.Join(homePath, growthASCFunnelSeriesRel), func(line []byte) error {
		var r ascFunnelSeriesRow
		if json.Unmarshal(line, &r) != nil || !cutoff.includes(r.PulledAt) {
			return nil
		}
		r.ASCAppID, r.Date = strings.TrimSpace(r.ASCAppID), strings.TrimSpace(r.Date)
		if r.ASCAppID == "" || r.Date == "" {
			return nil
		}
		if _, ok := parseGrowthDay(r.Date); !ok {
			return nil
		}
		count[r.ASCAppID+"|"+r.Date]++
		rows = append(rows, r)
		return nil
	})
	if err != nil {
		return nil, err
	}
	var out []growthASCFunnelPoint
	for _, r := range rows {
		if count[r.ASCAppID+"|"+r.Date] != 1 {
			continue
		}
		out = append(out, growthASCFunnelPoint{appID: r.ASCAppID, date: r.Date})
		for _, c := range growthASCFunnelCells {
			contract, err := ascFunnelMetric(c.cell)
			if err != nil {
				continue
			}
			v, err := ascFunnelObservedValue(r, c.cell, contract)
			if err != nil {
				continue
			}
			out = append(out, growthASCFunnelPoint{appID: r.ASCAppID, date: r.Date, metric: c.metric, v: v})
		}
	}
	return out, nil
}

func applyGrowthASCFunnel(points []growthASCFunnelPoint, ids map[string]map[*growthGroup]bool, asOf string) {
	published := map[string]map[string]bool{}
	for _, p := range points {
		if p.metric == "" {
			continue
		}
		for _, c := range growthASCFunnelCells {
			if c.metric == p.metric {
				if published[c.report] == nil {
					published[c.report] = map[string]bool{}
				}
				published[c.report][p.date] = true
			}
		}
	}
	for _, p := range points {
		if p.date > asOf || len(ids[p.appID]) != 1 {
			continue
		}
		for g := range ids[p.appID] {
			if p.metric == "" {
				for _, c := range growthASCFunnelCells {
					if published[c.report][p.date] && p.date > g.reported[c.metric] {
						g.reported[c.metric] = p.date
					}
				}
				continue
			}
			byDate := g.signals[p.metric]
			if byDate == nil {
				byDate = map[string]growthPV{}
				g.signals[p.metric] = byDate
			}
			byDate[p.date] = growthPV{v: p.v}
		}
	}
}
