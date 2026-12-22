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
			var pending []HypothesisCandidate
			for _, h := range inventory.hypotheses[spelling] {
				if hypothesisNeedsResult(h) {
					pending = append(pending, h)
				}
			}
			sort.SliceStable(pending, func(i, j int) bool { return pending[i].ID < pending[j].ID })
			for _, h := range pending {
				id := strings.TrimSpace(h.ID)
				if _, ok := seen[id]; ok || id == "" {
					continue
				}
				seen[id] = len(rows)
				rows = append(rows, ResultDue{ProductID: group.id, HypothesisID: id, ChangeEvent: h.ChangeEvent, ExpectedEffect: h.ExpectedEffect, ObservationWindow: h.ObservationWindow, CreatedAt: h.CreatedAt})
			}
			for _, ready := range reviewReadySignals(pending, inventory.signals[spelling]) {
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
