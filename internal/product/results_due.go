package product

import (
	"sort"
	"strings"
	"time"

	"compound/internal/mem"
)

type ResultDue struct {
	ProductID          string   `json:"product_id"`
	HypothesisID       string   `json:"hypothesis_id"`
	ChangeEvent        string   `json:"change_event,omitempty"`
	ExpectedEffect     string   `json:"expected_effect"`
	ObservationWindow  string   `json:"observation_window,omitempty"`
	CreatedAt          string   `json:"created_at,omitempty"`
	SignalIDs          []string `json:"signal_ids"`
	ReviewPlanCommands []string `json:"review_plan_commands,omitempty"`
}

func ResultsDue(homePath string, store *mem.Store, now time.Time) ([]ResultDue, error) {
	inventory, err := loadReportInventory(homePath)
	if err != nil {
		return nil, err
	}
	return inventory.resultsDue(store, now)
}

func (inventory *reportInventory) resultsDue(store *mem.Store, now time.Time) ([]ResultDue, error) {
	groups, err := inventory.authorityGroups(store)
	if err != nil {
		return nil, err
	}
	var out []ResultDue
	for _, group := range groups {
		seen := map[string]int{}
		var rows []ResultDue
		for _, spelling := range group.spellings {
			opts := DoctorOptions{Now: now}
			if opts.Now.IsZero() {
				opts.Now = time.Now()
			}
			tl, err := inventory.timeline(spelling)
			if err != nil {
				return nil, err
			}
			doctor, err := doctorForTimeline(inventory.home, tl, opts)
			if err != nil {
				return nil, err
			}
			for _, h := range doctor.PendingReview {
				id := strings.TrimSpace(h.ID)
				if _, ok := seen[id]; ok || id == "" {
					continue
				}
				seen[id] = len(rows)
				rows = append(rows, ResultDue{ProductID: group.id, HypothesisID: id, ChangeEvent: h.ChangeEvent, ExpectedEffect: h.ExpectedEffect, ObservationWindow: h.ObservationWindow, CreatedAt: h.CreatedAt})
			}
			for _, ready := range doctor.ReviewReady {
				if i, ok := seen[strings.TrimSpace(ready.HypothesisID)]; ok {
					rows[i].SignalIDs = append(rows[i].SignalIDs, ready.SignalID)
					rows[i].ReviewPlanCommands = append(rows[i].ReviewPlanCommands, ready.ReviewPlanCommand)
				}
			}
		}
		for _, row := range rows {
			row.SignalIDs = compact(row.SignalIDs)
			row.ReviewPlanCommands = compact(row.ReviewPlanCommands)
			if row.SignalIDs == nil {
				row.SignalIDs = []string{}
			}
			out = append(out, row)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].ProductID != out[j].ProductID {
			return out[i].ProductID < out[j].ProductID
		}
		return out[i].HypothesisID < out[j].HypothesisID
	})
	return out, nil
}
