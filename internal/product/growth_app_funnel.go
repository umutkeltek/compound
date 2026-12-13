package product

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

var (
	appFunnelStepsRel   = filepath.Join("private", "metrics", "raw", "app-funnel", "daily-app-steps.jsonl")
	appFunnelCohortsRel = filepath.Join("private", "metrics", "raw", "app-funnel", "cohorts.jsonl")
	appFunnelCaptureRel = filepath.Join("private", "metrics", "raw", "app-funnel", "capture.json")
)

const appFunnelMetricPrefix = "app_funnel_"

type appFunnelStepRow struct {
	Date     string   `json:"date"`
	AppID    string   `json:"app_id"`
	ASCAppID string   `json:"asc_app_id"`
	Step     string   `json:"step"`
	Installs *float64 `json:"installs"`
	Events   *float64 `json:"events"`
}

type appFunnelCohort struct {
	CohortWeek   string  `json:"cohort_week"`
	AppID        string  `json:"app_id"`
	ASCAppID     string  `json:"asc_app_id"`
	Installs     float64 `json:"installs"`
	Activated7d  float64 `json:"activated_7d"`
	Paywall7d    float64 `json:"paywall_7d"`
	Purchased30d float64 `json:"purchased_30d"`
	RetainedD1   float64 `json:"retained_d1"`
	RetainedD7   float64 `json:"retained_d7"`
	RetainedD30  float64 `json:"retained_d30"`
	Complete     bool    `json:"complete"`
}

type appFunnelApp struct {
	AppID         string `json:"app_id"`
	Name          string `json:"name"`
	ASCAppID      string `json:"asc_app_id"`
	Model         string `json:"model"`
	EventsEnabled *bool  `json:"events_enabled"`
}

type appFunnelCapture struct {
	CheckedAt string         `json:"checked_at"`
	State     string         `json:"state"`
	Apps      []appFunnelApp `json:"apps"`
}

type appFunnelData struct {
	steps   []appFunnelStepRow
	cohorts []appFunnelCohort
	capture appFunnelCapture
}

func loadAppFunnel(homePath string) (appFunnelData, error) {
	var out appFunnelData
	err := readJSONL(filepath.Join(homePath, appFunnelStepsRel), func(line []byte) error {
		var r appFunnelStepRow
		if json.Unmarshal(line, &r) != nil {
			return nil
		}
		r.ASCAppID, r.Date, r.Step = strings.TrimSpace(r.ASCAppID), strings.TrimSpace(r.Date), strings.TrimSpace(r.Step)
		if _, ok := parseGrowthDay(r.Date); !ok || r.ASCAppID == "" || r.Step == "" {
			return nil
		}
		out.steps = append(out.steps, r)
		return nil
	})
	if err != nil {
		return out, err
	}
	err = readJSONL(filepath.Join(homePath, appFunnelCohortsRel), func(line []byte) error {
		var r appFunnelCohort
		if json.Unmarshal(line, &r) != nil {
			return nil
		}
		r.ASCAppID, r.CohortWeek = strings.TrimSpace(r.ASCAppID), strings.TrimSpace(r.CohortWeek)
		if _, ok := parseGrowthDay(r.CohortWeek); !ok || r.ASCAppID == "" {
			return nil
		}
		out.cohorts = append(out.cohorts, r)
		return nil
	})
	if err != nil {
		return out, err
	}
	raw, err := os.ReadFile(filepath.Join(homePath, appFunnelCaptureRel))
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	_ = json.Unmarshal(raw, &out.capture)
	return out, nil
}

func soleGroup(ids map[string]map[*growthGroup]bool, appID string) *growthGroup {
	if len(ids[appID]) != 1 {
		return nil
	}
	for g := range ids[appID] {
		return g
	}
	return nil
}

func applyAppFunnel(d appFunnelData, ids map[string]map[*growthGroup]bool, asOf string) {
	for _, r := range d.steps {
		g := soleGroup(ids, r.ASCAppID)
		if g == nil || r.Date > asOf {
			continue
		}
		v := r.Installs
		if v == nil {
			v = r.Events
		}
		if v == nil {
			continue
		}
		metric := appFunnelMetricPrefix + r.Step
		byDate := g.signals[metric]
		if byDate == nil {
			byDate = map[string]growthPV{}
			g.signals[metric] = byDate
		}
		byDate[r.Date] = growthPV{v: *v}
	}
	for _, c := range d.cohorts {
		if g := soleGroup(ids, c.ASCAppID); g != nil {
			g.funnelCohorts = append(g.funnelCohorts, c)
		}
	}
	for i := range d.capture.Apps {
		a := d.capture.Apps[i]
		if g := soleGroup(ids, strings.TrimSpace(a.ASCAppID)); g != nil {
			g.funnelApp = &a
		}
	}
}

func applyStoreAppsMapEvents(entries []storeAppsMapEntry, ids map[string]map[*growthGroup]bool) {
	for _, e := range entries {
		if strings.TrimSpace(e.inAppEvents) != "none" {
			continue
		}
		if g := soleGroup(ids, e.appID); g != nil {
			g.noEventsByDesign = true
		}
	}
}

func (g *growthGroup) sendsNoEvents() bool {
	return g.noEventsByDesign
}
